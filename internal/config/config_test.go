package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultsAndValidation(t *testing.T) {
	cfg := Defaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("默认配置应当合法: %v", err)
	}

	bad := Defaults()
	bad.Learning.GlobalConcurrency = 0
	if err := bad.Validate(); err == nil {
		t.Fatal("global_concurrency 为 0 应当校验失败")
	}

	bad2 := Defaults()
	bad2.Learning.RequestIntervalFloorMS = bad2.Learning.RequestIntervalMS + 10
	if err := bad2.Validate(); err == nil {
		t.Fatal("interval floor 大于基准间隔应当校验失败")
	}
}

func TestLoadFromYAMLAndEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "config.yaml")
	content := `
server:
  listen: "0.0.0.0:9090"
  secure_cookie: true
learning:
  global_concurrency: 24
tiku:
  concurrency: 6
`
	if err := os.WriteFile(yamlPath, []byte(content), 0o600); err != nil {
		t.Fatalf("写入测试配置失败: %v", err)
	}

	t.Setenv("BYEBYEOCS_LISTEN", "127.0.0.1:19090")
	t.Setenv("BYEBYEOCS_ALLOW_FAKE_IP", "true")
	t.Setenv("BYEBYEOCS_TIKU_CONCURRENCY", "12")

	cfg, err := Load(yamlPath)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if cfg.Server.Listen != "127.0.0.1:19090" {
		t.Fatalf("环境变量未覆盖 listen: got=%s", cfg.Server.Listen)
	}
	if !cfg.Server.SecureCookie || cfg.Learning.GlobalConcurrency != 24 {
		t.Fatalf("YAML 字段未正确加载: %+v", cfg)
	}
	if !cfg.Learning.AllowFakeIP || !cfg.Tiku.AllowFakeIP {
		t.Fatal("BYEBYEOCS_ALLOW_FAKE_IP 应同时作用于 learning 与 tiku")
	}
	if cfg.Tiku.Concurrency != 12 {
		t.Fatalf("BYEBYEOCS_TIKU_CONCURRENCY 未生效: got=%d", cfg.Tiku.Concurrency)
	}
}
