package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/onprs/ByebyeOCS-Tiku/tikutest"
	"github.com/onprs/ByebyeOCS-Lite/internal/accounts"
	"github.com/onprs/ByebyeOCS-Lite/internal/auth"
	"github.com/onprs/ByebyeOCS-Lite/internal/config"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/events"
	"github.com/onprs/ByebyeOCS-Lite/internal/runner"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
	"github.com/onprs/ByebyeOCS-Lite/internal/tikumgr"
)

func TestAPIAuthSettingsAndTikuLifecycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "api.db"))
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer st.Close()

	key, _ := crypto.LoadOrCreateMasterKey(filepath.Join(dir, "master.key"))
	cipher, _ := crypto.NewCipher(key)
	cfg := config.Defaults()
	cfg.Tiku.AllowLoopbackUpstreams = true

	authSvc := auth.NewService(st, auth.Options{SessionTTL: 24 * time.Hour})
	pacing, err := runner.NewRuntimeController(ctx, st, cfg)
	if err != nil {
		t.Fatalf("初始化 pacing 失败: %v", err)
	}
	bus := events.NewBus()
	upstream := tikutest.NewFakeUpstream(t, func(_ tikutest.ChatRequest) tikutest.ChatReply {
		return tikutest.ChatReply{Content: "<answer>B</answer>", PromptTokens: 20, CompletionTokens: 5, TotalTokens: 25}
	})
	tikuMgr, err := tikumgr.NewManager(ctx, st, cipher, cfg.Tiku, pacing, tikumgr.Options{Client: upstream.NewClient(t)})
	if err != nil {
		t.Fatalf("初始化题库失败: %v", err)
	}
	accSvc := accounts.NewService(st, cipher, nil, nil, bus, nil)
	sched := runner.NewScheduler(st, accSvc, nil, nil, tikuMgr, pacing, bus)

	srv := NewServer(Dependencies{
		Version:   "test",
		Store:     st,
		Auth:      authSvc,
		Accounts:  accSvc,
		Scheduler: sched,
		Pacing:    pacing,
		Tiku:      tikuMgr,
		Bus:       bus,
	})

	// 1. 未认证访问受保护接口返回 401
	rec := doJSON(srv, http.MethodGet, "/api/v1/dashboard", nil, nil, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录访问应返回 401，实际: %d", rec.Code)
	}

	// 2. 跨站 Origin 写请求被 CSRF 拦截返回 403
	rec = doJSON(srv, http.MethodPost, "/api/v1/auth/setup", map[string]string{"password": "StrongPassword123"}, nil, "https://evil.example")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("跨站 Origin 应返回 403，实际: %d", rec.Code)
	}

	// 3. 首次初始化管理员密码并签发 Cookie
	rec = doJSON(srv, http.MethodPost, "/api/v1/auth/setup", map[string]string{"password": "StrongPassword123"}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("初始化密码失败: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("初始化后应签发 Session Cookie")
	}

	// 4. 重复初始化被拒绝返回 409
	rec = doJSON(srv, http.MethodPost, "/api/v1/auth/setup", map[string]string{"password": "AnotherPassword123"}, nil, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("重复初始化应返回 409，实际: %d", rec.Code)
	}

	// 5. 携带 Cookie 访问总览与热调整并发参数
	rec = doJSON(srv, http.MethodGet, "/api/v1/dashboard", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("读取总览失败: %d", rec.Code)
	}
	rec = doJSON(srv, http.MethodPut, "/api/v1/settings/runtime", map[string]any{
		"global_concurrency":        32,
		"per_account_concurrency":   8,
		"chapter_concurrency":       12,
		"request_interval_ms":       200,
		"request_interval_floor_ms": 80,
		"tiku_concurrency":          10,
		"tiku_cache_ttl_days":       60,
	}, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("更新运行参数失败: %d %s", rec.Code, rec.Body.String())
	}
	if pacing.GlobalConcurrency() != 32 || pacing.PerAccountConcurrency() != 8 {
		t.Fatalf("热调整并发参数未即时生效: global=%d per=%d", pacing.GlobalConcurrency(), pacing.PerAccountConcurrency())
	}

	// 6. 通过 API 添加模型并执行在线查题
	rec = doJSON(srv, http.MethodPost, "/api/v1/tiku/models", map[string]any{
		"id":                "api-gpt",
		"display_name":      "API 测试模型",
		"protocol":          "openai-chat",
		"base_url":          upstream.BaseURL,
		"model":             "gpt-4o",
		"api_key":           "secret-key",
		"max_output_tokens": 1024,
	}, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("添加模型失败: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(srv, http.MethodPost, "/api/v1/tiku/query", map[string]any{
		"model_id": "api-gpt",
		"mode":     "cache_first",
		"type":     "single",
		"title":    "HTTP 200 代表什么？",
		"options":  "A. 重定向\nB. 请求成功",
	}, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("在线查题失败: %d %s", rec.Code, rec.Body.String())
	}
	var queryOut struct {
		Result struct {
			Answer string `json:"answer"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &queryOut); err != nil || queryOut.Result.Answer != "B" {
		t.Fatalf("查题结果异常: %s", rec.Body.String())
	}

	// 7. 改密后旧 Cookie 自动失效
	rec = doJSON(srv, http.MethodPost, "/api/v1/auth/password", map[string]string{
		"current_password": "StrongPassword123",
		"new_password":     "NewStrongPassword456",
	}, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("修改密码失败: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(srv, http.MethodGet, "/api/v1/dashboard", nil, cookies, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("改密后旧会话应当立即失效，实际状态码: %d", rec.Code)
	}
}

func doJSON(h http.Handler, method, path string, body any, cookies []*http.Cookie, origin string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
