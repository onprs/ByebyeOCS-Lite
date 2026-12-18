// Package auth 实现轻量级个人自托管单管理员密码鉴权、会话管理与登录防爆破限流。
package auth

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
)

const SessionCookieName = "byebyeocs_lite_session"

var (
	ErrNotInitialized     = errors.New("系统尚未设置管理员密码")
	ErrAlreadyInitialized = errors.New("管理员密码已初始化")
	ErrInvalidPassword    = errors.New("管理员密码错误")
	ErrRateLimited        = errors.New("登录尝试过于频繁，请稍后再试")
	ErrUnauthorized       = errors.New("未登录或会话已失效")
)

// Options 配置单管理员鉴权服务。
type Options struct {
	SessionTTL     time.Duration
	SecureCookie   bool
	TrustedOrigins []string
}

// Service 管理单管理员初始化、登录会话、改密及防爆破限流。
type Service struct {
	store          *store.Store
	opts           Options
	trustedOrigins map[string]struct{}

	rateMu sync.Mutex
	fails  map[string]*failWindow
}

type failWindow struct {
	count   int
	resetAt time.Time
}

// NewService 构造鉴权服务。
func NewService(s *store.Store, opts Options) *Service {
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 7 * 24 * time.Hour
	}
	trusted := make(map[string]struct{}, len(opts.TrustedOrigins))
	for _, origin := range opts.TrustedOrigins {
		if norm := normalizeOrigin(origin); norm != "" {
			trusted[norm] = struct{}{}
		}
	}
	return &Service{
		store:          s,
		opts:           opts,
		trustedOrigins: trusted,
		fails:          make(map[string]*failWindow),
	}
}

// IsInitialized 返回管理员密码是否已完成初始化。
func (s *Service) IsInitialized(ctx context.Context) (bool, error) {
	hash, ok, err := s.store.GetSetting(ctx, store.KeyAdminPasswordHash)
	if err != nil {
		return false, err
	}
	return ok && strings.TrimSpace(hash) != "", nil
}

// SetupPassword 仅在尚未初始化时设置初始管理员密码并签发首个会话令牌。
func (s *Service) SetupPassword(ctx context.Context, password, userAgent string) (string, error) {
	initialized, err := s.IsInitialized(ctx)
	if err != nil {
		return "", err
	}
	if initialized {
		return "", ErrAlreadyInitialized
	}
	hash, err := crypto.HashPassword(password)
	if err != nil {
		return "", err
	}
	if err := s.store.SetSetting(ctx, store.KeyAdminPasswordHash, hash); err != nil {
		return "", err
	}
	return s.issueSession(ctx, userAgent)
}

// ForceSetPassword 由命令行或环境变量强制设置/重置管理员密码，并吊销全部旧会话。
func (s *Service) ForceSetPassword(ctx context.Context, password string) error {
	hash, err := crypto.HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.store.SetSetting(ctx, store.KeyAdminPasswordHash, hash); err != nil {
		return err
	}
	return s.store.DeleteAllAdminSessions(ctx)
}

// Login 校验管理员密码并签发会话令牌。
func (s *Service) Login(ctx context.Context, password, clientIP, userAgent string) (string, error) {
	if !s.allowAttempt(clientIP) {
		return "", ErrRateLimited
	}
	hash, ok, err := s.store.GetSetting(ctx, store.KeyAdminPasswordHash)
	if err != nil {
		return "", err
	}
	if !ok || strings.TrimSpace(hash) == "" {
		return "", ErrNotInitialized
	}
	if !crypto.VerifyPassword(password, hash) {
		s.recordFailure(clientIP)
		return "", ErrInvalidPassword
	}
	s.clearFailures(clientIP)
	return s.issueSession(ctx, userAgent)
}

// ChangePassword 校验当前密码并替换为新密码，吊销旧会话并签发新会话。
func (s *Service) ChangePassword(ctx context.Context, currentPassword, newPassword, userAgent string) (string, error) {
	hash, ok, err := s.store.GetSetting(ctx, store.KeyAdminPasswordHash)
	if err != nil {
		return "", err
	}
	if !ok || strings.TrimSpace(hash) == "" {
		return "", ErrNotInitialized
	}
	if !crypto.VerifyPassword(currentPassword, hash) {
		return "", ErrInvalidPassword
	}
	newHash, err := crypto.HashPassword(newPassword)
	if err != nil {
		return "", err
	}
	if err := s.store.SetSetting(ctx, store.KeyAdminPasswordHash, newHash); err != nil {
		return "", err
	}
	if err := s.store.DeleteAllAdminSessions(ctx); err != nil {
		return "", err
	}
	return s.issueSession(ctx, userAgent)
}

// ValidateRequest 检查请求中的 Cookie 或 Authorization Bearer 是否持有有效会话。
func (s *Service) ValidateRequest(ctx context.Context, r *http.Request) (*store.AdminSession, error) {
	token := extractToken(r)
	if token == "" {
		return nil, ErrUnauthorized
	}
	hash := crypto.SHA256Hex(token)
	sess, err := s.store.GetAdminSession(ctx, hash)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, ErrUnauthorized
	}
	// 每 5 分钟节流更新一次活跃时间，避免频繁写 SQLite。
	if time.Since(sess.LastSeenAt) > 5*time.Minute {
		_ = s.store.TouchAdminSession(ctx, hash, time.Now().UTC())
	}
	return sess, nil
}

// Logout 吊销当前请求对应的会话。
func (s *Service) Logout(ctx context.Context, r *http.Request) error {
	token := extractToken(r)
	if token == "" {
		return nil
	}
	return s.store.DeleteAdminSession(ctx, crypto.SHA256Hex(token))
}

// SetSessionCookie 将会话令牌写入安全的 HttpOnly Cookie。
func (s *Service) SetSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	secure := s.opts.SecureCookie || r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.opts.SessionTTL.Seconds()),
	})
}

// ClearSessionCookie 清除浏览器中的会话 Cookie。
func (s *Service) ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := s.opts.SecureCookie || r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// VerifySameOrigin 校验状态变更请求的 Origin/Referer，防御跨站请求伪造。
func (s *Service) VerifySameOrigin(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// 非浏览器或无 Origin 头的同源调用，若携带 Referer 则核对 Referer。
		ref := strings.TrimSpace(r.Header.Get("Referer"))
		if ref == "" {
			return true
		}
		origin = normalizeOrigin(ref)
	} else {
		origin = normalizeOrigin(origin)
	}
	if origin == "" {
		return false
	}
	if _, ok := s.trustedOrigins[origin]; ok {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	reqHost := strings.ToLower(strings.TrimSpace(r.Host))
	if fwdHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwdHost != "" {
		if strings.EqualFold(u.Host, fwdHost) {
			return true
		}
	}
	return strings.EqualFold(u.Host, reqHost)
}

func (s *Service) issueSession(ctx context.Context, userAgent string) (string, error) {
	token, err := crypto.NewToken()
	if err != nil {
		return "", err
	}
	if len(userAgent) > 256 {
		userAgent = userAgent[:256]
	}
	now := time.Now().UTC()
	err = s.store.CreateAdminSession(ctx, store.AdminSession{
		TokenHash:  crypto.SHA256Hex(token),
		CreatedAt:  now,
		ExpiresAt:  now.Add(s.opts.SessionTTL),
		LastSeenAt: now,
		UserAgent:  userAgent,
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func extractToken(r *http.Request) string {
	if c, err := r.Cookie(SessionCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
		return strings.TrimSpace(c.Value)
	}
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		return strings.TrimSpace(authHeader[7:])
	}
	return ""
}

func normalizeOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// ClientIP 提取客户端源地址，用于登录防爆破限流。
func ClientIP(r *http.Request) string {
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); fwd != "" {
		parts := strings.Split(fwd, ",")
		if ip := strings.TrimSpace(parts[0]); ip != "" {
			return ip
		}
	}
	if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
		return realIP
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

const (
	maxFailedLogins = 10
	rateWindow      = 5 * time.Minute
)

func (s *Service) allowAttempt(ip string) bool {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	now := time.Now()
	if len(s.fails) > 2048 {
		for k, v := range s.fails {
			if now.After(v.resetAt) {
				delete(s.fails, k)
			}
		}
	}
	w, ok := s.fails[ip]
	if !ok {
		return true
	}
	if now.After(w.resetAt) {
		delete(s.fails, ip)
		return true
	}
	return w.count < maxFailedLogins
}

func (s *Service) recordFailure(ip string) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	now := time.Now()
	w, ok := s.fails[ip]
	if !ok || now.After(w.resetAt) {
		s.fails[ip] = &failWindow{count: 1, resetAt: now.Add(rateWindow)}
		return
	}
	w.count++
}

func (s *Service) clearFailures(ip string) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	delete(s.fails, ip)
}
