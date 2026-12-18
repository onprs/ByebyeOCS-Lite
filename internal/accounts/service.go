// Package accounts 管理多学习通托管账号的登录核验、加密会话存取与高并发课程同步。
package accounts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/events"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
)

// Verifier 抽象学习通登录凭据核验能力，便于测试注入夹具。
type Verifier interface {
	Verify(ctx context.Context, credentials chaoxing.Credentials) (chaoxing.VerifiedSubject, error)
}

// Platform 抽象学习通只读课程与目录发现能力。
type Platform interface {
	ListCourses(ctx context.Context, sessionBytes []byte) ([]chaoxing.PlatformCourse, error)
	DiscoverCourseWithHint(ctx context.Context, sessionBytes []byte, course chaoxing.PlatformCourseRef, hint chaoxing.CourseStructureHint) (chaoxing.PlatformCourseSnapshot, error)
	FetchCourseCover(ctx context.Context, source string) (chaoxing.CourseCoverImage, error)
}

// Service 管理托管学习通账号及其课程快照同步。
type Service struct {
	store    *store.Store
	cipher   *crypto.Cipher
	verifier Verifier
	platform Platform
	bus      *events.Bus
	onWake   func()

	syncMu  sync.Mutex
	syncing map[string]context.CancelFunc
}

// NewService 构造账号与课程同步服务。
func NewService(s *store.Store, cipher *crypto.Cipher, verifier Verifier, platform Platform, bus *events.Bus, onWake func()) *Service {
	return &Service{
		store:    s,
		cipher:   cipher,
		verifier: verifier,
		platform: platform,
		bus:      bus,
		onWake:   onWake,
		syncing:  make(map[string]context.CancelFunc),
	}
}

// AddOrRefreshInput 表示添加或重新验证学习通账号的一次性凭据输入；密码绝不落盘。
type AddOrRefreshInput struct {
	School   string `json:"school"`
	Account  string `json:"account"`
	Password string `json:"password"`
	AutoSync bool   `json:"auto_sync"`
}

// AddOrRefresh 验证学习通账号凭据并加密保存序列化会话，若账号已存在则刷新会话。
func (s *Service) AddOrRefresh(ctx context.Context, input AddOrRefreshInput) (store.Account, error) {
	accountStr := strings.TrimSpace(input.Account)
	if accountStr == "" || strings.TrimSpace(input.Password) == "" {
		return store.Account{}, errors.New("请输入学习通账号与密码")
	}
	if s.verifier == nil {
		return store.Account{}, errors.New("学习通身份验证器未初始化")
	}
	verified, err := s.verifier.Verify(ctx, chaoxing.Credentials{
		School:   strings.TrimSpace(input.School),
		Account:  accountStr,
		Password: input.Password,
	})
	if err != nil {
		return store.Account{}, err
	}
	if len(verified.Session) == 0 || strings.TrimSpace(verified.Subject) == "" {
		return store.Account{}, errors.New("学习通未返回有效的身份主体与会话")
	}
	ciphertext, err := s.cipher.Encrypt(verified.Session, sessionAAD(verified.Subject))
	if err != nil {
		return store.Account{}, fmt.Errorf("加密保存学习通会话失败: %w", err)
	}
	displayName := strings.TrimSpace(verified.DisplayName)
	if displayName == "" {
		displayName = crypto.MaskAccount(accountStr)
	}
	saved, err := s.store.UpsertAccount(ctx, store.Account{
		ID:                crypto.NewID(),
		Subject:           verified.Subject,
		Namespace:         verified.Namespace,
		DisplayName:       displayName,
		School:            strings.TrimSpace(verified.School),
		AccountHint:       crypto.MaskAccount(accountStr),
		SessionCiphertext: ciphertext,
		SessionExpiresAt:  verified.ExpiresAt,
		Status:            "active",
		SyncStatus:        "idle",
	})
	if err != nil {
		return store.Account{}, err
	}
	s.bus.Publish("account.updated", map[string]any{"account": saved})
	if s.onWake != nil {
		s.onWake()
	}
	if input.AutoSync {
		_ = s.TriggerSync(saved.ID)
	}
	return saved, nil
}

// DecryptSession 解密指定账号的学习通序列化会话，供同步与任务执行使用。
func (s *Service) DecryptSession(ctx context.Context, accountID string) ([]byte, *store.Account, error) {
	acc, err := s.store.GetAccount(ctx, accountID)
	if err != nil {
		return nil, nil, err
	}
	if acc == nil {
		return nil, nil, errors.New("托管账号不存在")
	}
	plaintext, err := s.cipher.Decrypt(acc.SessionCiphertext, sessionAAD(acc.Subject))
	if err != nil {
		return nil, acc, err
	}
	return plaintext, acc, nil
}

// TriggerSync 异步启动账号课程同步；同一账号同一时刻仅允许一个同步任务。
func (s *Service) TriggerSync(accountID string) error {
	s.syncMu.Lock()
	if _, running := s.syncing[accountID]; running {
		s.syncMu.Unlock()
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	s.syncing[accountID] = cancel
	s.syncMu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.syncMu.Lock()
			delete(s.syncing, accountID)
			s.syncMu.Unlock()
		}()
		_ = s.SyncNow(ctx, accountID)
	}()
	return nil
}

// SyncNow 同步执行指定账号的完整课程列表与逐门章节/任务点快照发现。
func (s *Service) SyncNow(ctx context.Context, accountID string) error {
	if s.platform == nil {
		return errors.New("学习通平台适配器未初始化")
	}
	sessionBytes, acc, err := s.DecryptSession(ctx, accountID)
	if err != nil {
		return err
	}
	if err := s.store.UpdateAccountSyncState(ctx, accountID, "syncing", "正在读取课程列表…", nil); err != nil {
		return err
	}
	s.bus.Publish("sync.progress", map[string]any{
		"account_id": accountID,
		"status":     "syncing",
		"message":    "正在读取课程列表…",
	})

	courses, err := s.platform.ListCourses(ctx, sessionBytes)
	if err != nil {
		s.handlePlatformError(ctx, accountID, err)
		msg := fmt.Sprintf("读取课程列表失败：%v", err)
		_ = s.store.UpdateAccountSyncState(ctx, accountID, "error", msg, nil)
		s.bus.Publish("sync.progress", map[string]any{
			"account_id": accountID,
			"status":     "error",
			"message":    msg,
		})
		return err
	}

	savedCourses, err := s.store.UpsertCourseSummaries(ctx, accountID, courses)
	if err != nil {
		msg := fmt.Sprintf("保存课程列表失败：%v", err)
		_ = s.store.UpdateAccountSyncState(ctx, accountID, "error", msg, nil)
		return err
	}

	// 建立封面 URL 索引以便缺失封面时后台无 Cookie 抓取
	coverURLs := make(map[string]string, len(courses))
	for _, c := range courses {
		if c.CoverKnown && strings.TrimSpace(c.CoverURL) != "" {
			coverURLs[c.ExternalCourseID+"|"+c.ExternalClassID] = c.CoverURL
		}
	}

	activeCourses := make([]store.Course, 0, len(savedCourses))
	for _, c := range savedCourses {
		if c.PlatformState != "closed" {
			activeCourses = append(activeCourses, c)
		}
	}

	total := len(activeCourses)
	succeeded := 0
	failed := 0

	for i, c := range activeCourses {
		if ctx.Err() != nil {
			break
		}
		progressMsg := fmt.Sprintf("正在同步课程 (%d/%d)：%s", i+1, total, c.Title)
		_ = s.store.UpdateAccountSyncState(ctx, accountID, "syncing", progressMsg, nil)
		s.bus.Publish("sync.progress", map[string]any{
			"account_id": accountID,
			"status":     "syncing",
			"current":    i + 1,
			"total":      total,
			"course":     c.Title,
			"message":    progressMsg,
		})

		hint, _ := s.store.LoadCourseStructureHint(ctx, c.ID)
		ref := chaoxing.PlatformCourseRef{
			ExternalCourseID: c.ExternalCourseID,
			ExternalClassID:  c.ExternalClassID,
			CPI:              c.CPI,
		}
		snapshot, err := s.platform.DiscoverCourseWithHint(ctx, sessionBytes, ref, hint)
		if err != nil {
			failed++
			if stop := s.handlePlatformError(ctx, accountID, err); stop {
				msg := fmt.Sprintf("同步已中止（已完成 %d/%d）：%v", succeeded, total, err)
				_ = s.store.UpdateAccountSyncState(ctx, accountID, "error", msg, nil)
				s.bus.Publish("sync.progress", map[string]any{
					"account_id": accountID,
					"status":     "error",
					"message":    msg,
				})
				return err
			}
			continue
		}
		// 仅在快照包含章节数据时覆盖，防止异常空响应清空已有任务点。
		if len(snapshot.Chapters) > 0 {
			if err := s.store.SaveCourseSnapshot(ctx, c.ID, snapshot); err != nil {
				failed++
				continue
			}
		}
		succeeded++

		// 若该课程尚无本地缓存封面，尝试无 Cookie 安全抓取。
		if coverURL := coverURLs[c.ExternalCourseID+"|"+c.ExternalClassID]; coverURL != "" {
			if existing, _ := s.store.GetCourseCover(ctx, c.ID); len(existing) == 0 {
				if img, coverErr := s.platform.FetchCourseCover(ctx, coverURL); coverErr == nil && len(img.Bytes) > 0 {
					_ = s.store.SaveCourseCover(ctx, c.ID, img.Bytes)
				}
			}
		}
	}

	now := time.Now().UTC()
	finalStatus := "idle"
	finalMsg := fmt.Sprintf("同步完成：%d 门进行中课程（共 %d 门）", succeeded, len(savedCourses))
	if failed > 0 {
		finalStatus = "error"
		finalMsg = fmt.Sprintf("部分完成：成功 %d 门，失败 %d 门（共 %d 门）", succeeded, failed, len(savedCourses))
	}
	_ = s.store.UpdateAccountSyncState(ctx, accountID, finalStatus, finalMsg, &now)
	_ = acc
	s.bus.Publish("sync.progress", map[string]any{
		"account_id": accountID,
		"status":     finalStatus,
		"current":    total,
		"total":      total,
		"message":    finalMsg,
	})
	return nil
}

// CancelSync 取消指定账号正在进行的课程同步（如删除账号前）。
func (s *Service) CancelSync(accountID string) {
	s.syncMu.Lock()
	cancel := s.syncing[accountID]
	s.syncMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// handlePlatformError 按 chaoxing 失败分类更新账号状态，若为致命身份/验证/权限错误返回 true。
func (s *Service) handlePlatformError(ctx context.Context, accountID string, err error) bool {
	var failure *chaoxing.Failure
	if !errors.As(err, &failure) || failure == nil {
		return false
	}
	switch failure.Class {
	case chaoxing.FailureIdentityInvalid:
		_ = s.store.UpdateAccountStatus(ctx, accountID, "identity_invalid", failure.Error())
		s.bus.Publish("account.updated", map[string]any{"account_id": accountID, "status": "identity_invalid"})
		return true
	case chaoxing.FailureVerificationNeeded:
		_ = s.store.UpdateAccountStatus(ctx, accountID, "verification_required", failure.Error())
		s.bus.Publish("account.updated", map[string]any{"account_id": accountID, "status": "verification_required"})
		return true
	case chaoxing.FailureForbidden:
		_ = s.store.UpdateAccountStatus(ctx, accountID, "forbidden", failure.Error())
		s.bus.Publish("account.updated", map[string]any{"account_id": accountID, "status": "forbidden"})
		return true
	default:
		return false
	}
}

func sessionAAD(subject string) string {
	return "account-session:" + subject
}
