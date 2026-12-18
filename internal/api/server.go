// Package api 提供 ByebyeOCS-Lite 的 REST API、SSE 实时推流与内嵌前端托管路由。
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/onprs/ByebyeOCS-Lite/internal/accounts"
	"github.com/onprs/ByebyeOCS-Lite/internal/auth"
	"github.com/onprs/ByebyeOCS-Lite/internal/events"
	"github.com/onprs/ByebyeOCS-Lite/internal/runner"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
	"github.com/onprs/ByebyeOCS-Lite/internal/tikumgr"
	"github.com/onprs/ByebyeOCS-Lite/internal/webui"
)

// Dependencies 汇聚 HTTP 层所需的核心业务服务。
type Dependencies struct {
	Version   string
	Store     *store.Store
	Auth      *auth.Service
	Accounts  *accounts.Service
	Scheduler *runner.Scheduler
	Pacing    *runner.RuntimeController
	Tiku      *tikumgr.Manager
	Bus       *events.Bus
	UIHandler http.Handler
}

// Server 封装全部 HTTP 路由与安全中间件。
type Server struct {
	deps Dependencies
	mux  *http.ServeMux
}

// NewServer 构造 HTTP 路由处理器。
func NewServer(deps Dependencies) *Server {
	if deps.UIHandler == nil {
		deps.UIHandler = webui.Handler()
	}
	s := &Server{
		deps: deps,
		mux:  http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	// 公开认证与健康检查
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/v1/auth/setup", s.withCSRF(s.handleAuthSetup))
	s.mux.HandleFunc("POST /api/v1/auth/login", s.withCSRF(s.handleAuthLogin))
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.withAuth(s.handleAuthLogout))
	s.mux.HandleFunc("POST /api/v1/auth/password", s.withAuth(s.handleChangePassword))

	// 总览与 SSE 实时推流
	s.mux.HandleFunc("GET /api/v1/dashboard", s.withAuth(s.handleDashboard))
	s.mux.HandleFunc("GET /api/v1/events", s.withAuth(s.handleEvents))

	// 学习通托管账号与课程
	s.mux.HandleFunc("GET /api/v1/accounts", s.withAuth(s.handleListAccounts))
	s.mux.HandleFunc("POST /api/v1/accounts", s.withAuth(s.handleAddAccount))
	s.mux.HandleFunc("DELETE /api/v1/accounts/{id}", s.withAuth(s.handleDeleteAccount))
	s.mux.HandleFunc("POST /api/v1/accounts/{id}/sync", s.withAuth(s.handleSyncAccount))
	s.mux.HandleFunc("GET /api/v1/accounts/{id}/courses", s.withAuth(s.handleListAccountCourses))
	s.mux.HandleFunc("GET /api/v1/courses/{id}/chapters", s.withAuth(s.handleListCourseChapters))
	s.mux.HandleFunc("GET /api/v1/courses/{id}/cover", s.withAuth(s.handleCourseCover))

	// 学习计划与任务队列
	s.mux.HandleFunc("GET /api/v1/plans", s.withAuth(s.handleListPlans))
	s.mux.HandleFunc("POST /api/v1/plans", s.withAuth(s.handleCreatePlan))
	s.mux.HandleFunc("GET /api/v1/plans/{id}", s.withAuth(s.handleGetPlan))
	s.mux.HandleFunc("POST /api/v1/plans/{id}/pause", s.withAuth(s.handlePausePlan))
	s.mux.HandleFunc("POST /api/v1/plans/{id}/resume", s.withAuth(s.handleResumePlan))
	s.mux.HandleFunc("PATCH /api/v1/plans/{id}/quiz", s.withAuth(s.handleUpdatePlanQuiz))
	s.mux.HandleFunc("DELETE /api/v1/plans/{id}", s.withAuth(s.handleArchivePlan))
	s.mux.HandleFunc("GET /api/v1/tasks", s.withAuth(s.handleListTasks))
	s.mux.HandleFunc("POST /api/v1/tasks/{id}/reschedule", s.withAuth(s.handleRescheduleTask))

	// 题库模型管理、在线查题与精确缓存
	s.mux.HandleFunc("GET /api/v1/tiku/models", s.withAuth(s.handleListTikuModels))
	s.mux.HandleFunc("POST /api/v1/tiku/models", s.withAuth(s.handleSaveTikuModel))
	s.mux.HandleFunc("DELETE /api/v1/tiku/models/{id}", s.withAuth(s.handleDeleteTikuModel))
	s.mux.HandleFunc("PATCH /api/v1/tiku/models/{id}/disabled", s.withAuth(s.handleToggleTikuModel))
	s.mux.HandleFunc("PUT /api/v1/tiku/slots", s.withAuth(s.handleUpdateTikuSlots))
	s.mux.HandleFunc("POST /api/v1/tiku/discover", s.withAuth(s.handleDiscoverTikuModels))
	s.mux.HandleFunc("POST /api/v1/tiku/reachability", s.withAuth(s.handleCheckTikuReachability))
	s.mux.HandleFunc("POST /api/v1/tiku/models/{id}/test", s.withAuth(s.handleTestTikuModel))
	s.mux.HandleFunc("POST /api/v1/tiku/query", s.withAuth(s.handleTikuQuery))
	s.mux.HandleFunc("GET /api/v1/tiku/queries", s.withAuth(s.handleListTikuQueries))
	s.mux.HandleFunc("GET /api/v1/tiku/cache", s.withAuth(s.handleListTikuCache))
	s.mux.HandleFunc("POST /api/v1/tiku/cache/{id}/invalidate", s.withAuth(s.handleInvalidateTikuCache))

	// 运行参数热调节
	s.mux.HandleFunc("GET /api/v1/settings/runtime", s.withAuth(s.handleGetRuntimeSettings))
	s.mux.HandleFunc("PUT /api/v1/settings/runtime", s.withAuth(s.handleUpdateRuntimeSettings))

	// 内嵌 Web 控制台（非 /api/ 路径全部交由 SPA 处理）
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "not_found", "接口不存在")
			return
		}
		s.deps.UIHandler.ServeHTTP(w, r)
	})
}

func (s *Server) withCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.deps.Auth.VerifySameOrigin(r) {
			writeError(w, http.StatusForbidden, "origin_rejected", "跨站请求来源未获授权")
			return
		}
		next(w, r)
	}
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.deps.Auth.VerifySameOrigin(r) {
			writeError(w, http.StatusForbidden, "origin_rejected", "跨站请求来源未获授权")
			return
		}
		if _, err := s.deps.Auth.ValidateRequest(r.Context(), r); err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "请先登录管理控制台")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": s.deps.Version,
		"time":    time.Now().UTC(),
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	initialized, err := s.deps.Auth.IsInitialized(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取系统状态失败")
		return
	}
	authenticated := false
	if initialized {
		if _, err := s.deps.Auth.ValidateRequest(r.Context(), r); err == nil {
			authenticated = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":   initialized,
		"authenticated": authenticated,
		"version":       s.deps.Version,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	token, err := s.deps.Auth.SetupPassword(r.Context(), body.Password, r.UserAgent())
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, auth.ErrAlreadyInitialized) {
			status = http.StatusConflict
		}
		writeError(w, status, "setup_failed", err.Error())
		return
	}
	s.deps.Auth.SetSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	token, err := s.deps.Auth.Login(r.Context(), body.Password, auth.ClientIP(r), r.UserAgent())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			writeError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
		case errors.Is(err, auth.ErrNotInitialized):
			writeError(w, http.StatusPreconditionRequired, "not_initialized", err.Error())
		default:
			writeError(w, http.StatusUnauthorized, "invalid_password", err.Error())
		}
		return
	}
	s.deps.Auth.SetSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	_ = s.deps.Auth.Logout(r.Context(), r)
	s.deps.Auth.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	token, err := s.deps.Auth.ChangePassword(r.Context(), body.CurrentPassword, body.NewPassword, r.UserAgent())
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, auth.ErrInvalidPassword) {
			status = http.StatusUnauthorized
		}
		writeError(w, status, "change_password_failed", err.Error())
		return
	}
	s.deps.Auth.SetSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := s.deps.Store.GetDashboardStats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取总览数据失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stats":    stats,
		"metrics":  s.deps.Scheduler.Metrics(),
		"settings": s.deps.Pacing.Snapshot(),
		"version":  s.deps.Version,
	})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "sse_unsupported", "当前连接不支持实时流推送")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, cancel := s.deps.Bus.Subscribe()
	defer cancel()

	// 连接建立即刻推送一次当前指标快照
	if initData, err := json.Marshal(map[string]any{
		"metrics": s.deps.Scheduler.Metrics(),
	}); err == nil {
		_, _ = fmt.Fprintf(w, "event: connected\ndata: %s\n\n", initData)
		flusher.Flush()
	}

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprintf(w, ": ping %d\n\n", time.Now().Unix())
			flusher.Flush()
		case evt, open := <-ch:
			if !open {
				return
			}
			_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", evt.ID, evt.Type, evt.Payload)
			flusher.Flush()
		}
	}
}

func (s *Server) handleGetRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": s.deps.Pacing.Snapshot(),
		"metrics":  s.deps.Scheduler.Metrics(),
	})
}

func (s *Server) handleUpdateRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	current := s.deps.Pacing.Snapshot()
	if err := decodeJSON(r, &current, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	saved, err := s.deps.Pacing.Update(r.Context(), current)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_settings", err.Error())
		return
	}
	s.deps.Bus.Publish("settings.updated", map[string]any{"settings": saved})
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": saved,
		"metrics":  s.deps.Scheduler.Metrics(),
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

func decodeJSON(r *http.Request, dst any, maxBytes int64) error {
	if r.Body == nil {
		return errors.New("请求体为空")
	}
	limited := io.LimitReader(r.Body, maxBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return errors.New("读取请求体失败")
	}
	if int64(len(raw)) > maxBytes {
		return errors.New("请求体超出大小限制")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return errors.New("请求体不能为空")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("JSON 参数格式无效")
	}
	return nil
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return v
}
