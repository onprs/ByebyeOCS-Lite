package auth

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/onprs/ByebyeOCS-Lite/internal/store"
)

func TestAuthLifecycleRateLimitAndSameOrigin(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	svc := NewService(st, Options{
		SessionTTL:     2 * time.Hour,
		TrustedOrigins: []string{"https://panel.example.com"},
	})

	if init, err := svc.IsInitialized(ctx); err != nil || init {
		t.Fatalf("初始状态应当未设置密码: init=%v err=%v", init, err)
	}

	tok1, err := svc.SetupPassword(ctx, "InitialPass#123", "test-agent")
	if err != nil || tok1 == "" {
		t.Fatalf("初始化密码失败: tok=%q err=%v", tok1, err)
	}
	if _, err := svc.SetupPassword(ctx, "AnotherPass#123", "test-agent"); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatalf("重复初始化应返回 ErrAlreadyInitialized，实际: %v", err)
	}

	// 验证连续错误登录触发限流
	for i := 0; i < maxFailedLogins; i++ {
		if _, err := svc.Login(ctx, "WrongPassword", "10.0.0.8", "test"); !errors.Is(err, ErrInvalidPassword) {
			t.Fatalf("第 %d 次错误登录预期 ErrInvalidPassword，实际: %v", i+1, err)
		}
	}
	if _, err := svc.Login(ctx, "InitialPass#123", "10.0.0.8", "test"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("超过阈值后应触发限流，实际: %v", err)
	}

	// 其他来源 IP 登录成功，并支持改密后吊销旧会话
	tok2, err := svc.Login(ctx, "InitialPass#123", "10.0.0.9", "test")
	if err != nil || tok2 == "" {
		t.Fatalf("正确密码登录失败: %v", err)
	}
	tok3, err := svc.ChangePassword(ctx, "InitialPass#123", "ChangedPass#456", "test")
	if err != nil || tok3 == "" {
		t.Fatalf("修改密码失败: %v", err)
	}

	reqOld := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/dashboard", nil)
	reqOld.Header.Set("Authorization", "Bearer "+tok2)
	if _, err := svc.ValidateRequest(ctx, reqOld); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("改密后旧会话应立即失效，实际: %v", err)
	}

	reqNew := httptest.NewRequest("GET", "http://127.0.0.1:8080/api/v1/dashboard", nil)
	reqNew.Header.Set("Authorization", "Bearer "+tok3)
	if _, err := svc.ValidateRequest(ctx, reqNew); err != nil {
		t.Fatalf("新会话应校验通过: %v", err)
	}

	if err := svc.Logout(ctx, reqNew); err != nil {
		t.Fatalf("登出失败: %v", err)
	}
	if _, err := svc.ValidateRequest(ctx, reqNew); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("登出后会话应失效，实际: %v", err)
	}

	// 同源与反代 Origin 校验
	sameReq := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/plans", nil)
	sameReq.Host = "127.0.0.1:8080"
	sameReq.Header.Set("Origin", "http://127.0.0.1:8080")
	if !svc.VerifySameOrigin(sameReq) {
		t.Fatal("同源请求应当放行")
	}

	trustedReq := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/plans", nil)
	trustedReq.Header.Set("Origin", "https://panel.example.com")
	if !svc.VerifySameOrigin(trustedReq) {
		t.Fatal("白名单 Origin 应当放行")
	}

	evilReq := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/v1/plans", nil)
	evilReq.Host = "127.0.0.1:8080"
	evilReq.Header.Set("Origin", "https://attacker.example")
	if svc.VerifySameOrigin(evilReq) {
		t.Fatal("跨站 Origin 应当被拒绝")
	}
}
