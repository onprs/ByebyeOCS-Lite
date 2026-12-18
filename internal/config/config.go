// Package config 负责加载、合并和校验 ByebyeOCS-Lite 运行配置。
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config 是服务启动配置。支持零配置运行，所有字段均具备合理默认值。
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Storage  StorageConfig  `yaml:"storage"`
	Auth     AuthConfig     `yaml:"auth"`
	Learning LearningConfig `yaml:"learning"`
	Tiku     TikuConfig     `yaml:"tiku"`
}

type ServerConfig struct {
	Listen         string   `yaml:"listen"`
	SecureCookie   bool     `yaml:"secure_cookie"`
	TrustedOrigins []string `yaml:"trusted_origins"`
}

type StorageConfig struct {
	DataDir       string `yaml:"data_dir"`
	MasterKeyFile string `yaml:"master_key_file"`
}

type AuthConfig struct {
	SessionTTLHours int `yaml:"session_ttl_hours"`
}

type LearningConfig struct {
	GlobalConcurrency      int    `yaml:"global_concurrency"`
	PerAccountConcurrency  int    `yaml:"per_account_concurrency"`
	ChapterConcurrency     int    `yaml:"chapter_concurrency"`
	RequestIntervalMS      int    `yaml:"request_interval_ms"`
	RequestIntervalFloorMS int    `yaml:"request_interval_floor_ms"`
	SubjectProbeURL        string `yaml:"subject_probe_url"`
	SchoolProbeURL         string `yaml:"school_probe_url"`
	SubjectTTLHours        int    `yaml:"subject_ttl_hours"`
	AllowFakeIP            bool   `yaml:"allow_fake_ip"`
}

type TikuConfig struct {
	Concurrency            int  `yaml:"concurrency"`
	TimeoutSeconds         int  `yaml:"timeout_seconds"`
	MaxOutputTokens        int  `yaml:"max_output_tokens"`
	CacheTTLDays           int  `yaml:"cache_ttl_days"`
	MaxCacheTTLDays        int  `yaml:"max_cache_ttl_days"`
	AllowLoopbackUpstreams bool `yaml:"allow_loopback_upstreams"`
	AllowFakeIP            bool `yaml:"allow_fake_ip"`
}

// Defaults 返回面向个人自托管开箱即用的默认配置。
func Defaults() Config {
	return Config{
		Server: ServerConfig{
			Listen:       "127.0.0.1:8080",
			SecureCookie: false,
		},
		Storage: StorageConfig{
			DataDir: "./data",
		},
		Auth: AuthConfig{
			SessionTTLHours: 168,
		},
		Learning: LearningConfig{
			GlobalConcurrency:      16,
			PerAccountConcurrency:  4,
			ChapterConcurrency:     6,
			RequestIntervalMS:      300,
			RequestIntervalFloorMS: 100,
			SubjectProbeURL:        "https://passport2.chaoxing.com/mooc/accountManage",
			SchoolProbeURL:         "https://i.chaoxing.com/base/cacheUserOrg",
			SubjectTTLHours:        24,
			AllowFakeIP:            false,
		},
		Tiku: TikuConfig{
			Concurrency:            8,
			TimeoutSeconds:         90,
			MaxOutputTokens:        16384,
			CacheTTLDays:           30,
			MaxCacheTTLDays:        365,
			AllowLoopbackUpstreams: true,
			AllowFakeIP:            false,
		},
	}
}

// Load 从可选 YAML 文件加载配置，并应用环境变量覆盖与边界校验。
func Load(path string) (Config, error) {
	cfg := Defaults()
	if strings.TrimSpace(path) != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("读取配置文件失败: %w", err)
		}
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return Config{}, fmt.Errorf("解析配置文件失败: %w", err)
		}
	}
	applyEnv(&cfg)
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("BYEBYEOCS_LISTEN")); v != "" {
		cfg.Server.Listen = v
	}
	if v := strings.TrimSpace(os.Getenv("BYEBYEOCS_DATA_DIR")); v != "" {
		cfg.Storage.DataDir = v
	}
	if v := strings.TrimSpace(os.Getenv("BYEBYEOCS_MASTER_KEY_FILE")); v != "" {
		cfg.Storage.MasterKeyFile = v
	}
	if v, ok := parseEnvBool("BYEBYEOCS_SECURE_COOKIE"); ok {
		cfg.Server.SecureCookie = v
	}
	if v := strings.TrimSpace(os.Getenv("BYEBYEOCS_TRUSTED_ORIGINS")); v != "" {
		parts := strings.Split(v, ",")
		origins := make([]string, 0, len(parts))
		for _, part := range parts {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				origins = append(origins, trimmed)
			}
		}
		cfg.Server.TrustedOrigins = origins
	}
	if v, ok := parseEnvBool("BYEBYEOCS_ALLOW_FAKE_IP"); ok {
		cfg.Learning.AllowFakeIP = v
		cfg.Tiku.AllowFakeIP = v
	}
	if v, ok := parseEnvInt("BYEBYEOCS_GLOBAL_CONCURRENCY"); ok {
		cfg.Learning.GlobalConcurrency = v
	}
	if v, ok := parseEnvInt("BYEBYEOCS_PER_ACCOUNT_CONCURRENCY"); ok {
		cfg.Learning.PerAccountConcurrency = v
	}
	if v, ok := parseEnvInt("BYEBYEOCS_TIKU_CONCURRENCY"); ok {
		cfg.Tiku.Concurrency = v
	}
}

func parseEnvBool(key string) (bool, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return false, false
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, false
	}
	return v, true
}

func parseEnvInt(key string) (int, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return v, true
}

// Validate 校验全部配置项在安全与性能边界内。
func (c *Config) Validate() error {
	if strings.TrimSpace(c.Server.Listen) == "" {
		return errors.New("server.listen 不能为空")
	}
	if strings.TrimSpace(c.Storage.DataDir) == "" {
		return errors.New("storage.data_dir 不能为空")
	}
	if c.Auth.SessionTTLHours < 1 || c.Auth.SessionTTLHours > 24*90 {
		return errors.New("auth.session_ttl_hours 必须在 1 至 2160 之间")
	}
	if c.Learning.GlobalConcurrency < 1 || c.Learning.GlobalConcurrency > 256 {
		return errors.New("learning.global_concurrency 必须在 1 至 256 之间")
	}
	if c.Learning.PerAccountConcurrency < 1 || c.Learning.PerAccountConcurrency > 64 {
		return errors.New("learning.per_account_concurrency 必须在 1 至 64 之间")
	}
	if c.Learning.ChapterConcurrency < 1 || c.Learning.ChapterConcurrency > 64 {
		return errors.New("learning.chapter_concurrency 必须在 1 至 64 之间")
	}
	if c.Learning.RequestIntervalMS < 50 || c.Learning.RequestIntervalMS > 10000 {
		return errors.New("learning.request_interval_ms 必须在 50 至 10000 之间")
	}
	if c.Learning.RequestIntervalFloorMS < 50 || c.Learning.RequestIntervalFloorMS > c.Learning.RequestIntervalMS {
		return errors.New("learning.request_interval_floor_ms 必须在 50 至 request_interval_ms 之间")
	}
	if c.Learning.SubjectTTLHours < 1 || c.Learning.SubjectTTLHours > 168 {
		return errors.New("learning.subject_ttl_hours 必须在 1 至 168 之间")
	}
	if c.Tiku.Concurrency < 1 || c.Tiku.Concurrency > 32 {
		return errors.New("tiku.concurrency 必须在 1 至 32 之间")
	}
	if c.Tiku.TimeoutSeconds < 5 || c.Tiku.TimeoutSeconds > 600 {
		return errors.New("tiku.timeout_seconds 必须在 5 至 600 之间")
	}
	if c.Tiku.MaxOutputTokens < 64 || c.Tiku.MaxOutputTokens > 32768 {
		return errors.New("tiku.max_output_tokens 必须在 64 至 32768 之间")
	}
	if c.Tiku.CacheTTLDays < 1 || c.Tiku.CacheTTLDays > 3650 {
		return errors.New("tiku.cache_ttl_days 必须在 1 至 3650 之间")
	}
	if c.Tiku.MaxCacheTTLDays < c.Tiku.CacheTTLDays {
		c.Tiku.MaxCacheTTLDays = c.Tiku.CacheTTLDays
	}
	return nil
}

// DBPath 返回 SQLite 数据库文件路径。
func (c Config) DBPath() string {
	return filepath.Join(c.Storage.DataDir, "byebyeocs-lite.db")
}

// MasterKeyPath 返回本地加密主密钥文件路径。
func (c Config) MasterKeyPath() string {
	if strings.TrimSpace(c.Storage.MasterKeyFile) != "" {
		return c.Storage.MasterKeyFile
	}
	return filepath.Join(c.Storage.DataDir, "master.key")
}

// SessionTTL 返回管理员会话过期时长。
func (c Config) SessionTTL() time.Duration {
	return time.Duration(c.Auth.SessionTTLHours) * time.Hour
}
