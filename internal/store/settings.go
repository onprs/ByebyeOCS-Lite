package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// RuntimeSettings 表示可在 Web 控制台实时热更新并持久化的运行参数。
type RuntimeSettings struct {
	GlobalConcurrency      int    `json:"global_concurrency"`
	PerAccountConcurrency  int    `json:"per_account_concurrency"`
	ChapterConcurrency     int    `json:"chapter_concurrency"`
	RequestIntervalMS      int    `json:"request_interval_ms"`
	RequestIntervalFloorMS int    `json:"request_interval_floor_ms"`
	TikuConcurrency        int    `json:"tiku_concurrency"`
	TikuDefaultModelID     string `json:"tiku_default_model_id"`
	TikuCaptionModelID     string `json:"tiku_caption_model_id"`
	TikuAudioModelID       string `json:"tiku_audio_model_id"`
	TikuCacheTTLDays       int    `json:"tiku_cache_ttl_days"`
}

// AdminSession 描述一条管理员登录会话记录。
type AdminSession struct {
	TokenHash  string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
	UserAgent  string
}

const (
	KeyAdminPasswordHash = "admin.password_hash"
	KeyRuntimeSettings   = "runtime.settings"
)

// GetSetting 读取 KV 配置；不存在时返回 ("", false, nil)。
func (s *Store) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM kv_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SetSetting 写入或更新 KV 配置。
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO kv_settings(key, value, updated_at) VALUES(?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, value, formatTime(time.Now()))
		return err
	})
}

// LoadRuntimeSettings 读取已持久化的运行参数；不存在时返回 (defaults, nil)。
func (s *Store) LoadRuntimeSettings(ctx context.Context, defaults RuntimeSettings) (RuntimeSettings, error) {
	raw, ok, err := s.GetSetting(ctx, KeyRuntimeSettings)
	if err != nil || !ok {
		return defaults, err
	}
	merged := defaults
	if err := json.Unmarshal([]byte(raw), &merged); err != nil {
		return defaults, err
	}
	return merged, nil
}

// SaveRuntimeSettings 持久化运行参数。
func (s *Store) SaveRuntimeSettings(ctx context.Context, settings RuntimeSettings) error {
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, KeyRuntimeSettings, string(raw))
}

// CreateAdminSession 保存新的管理员会话并顺带清理已过期会话。
func (s *Store) CreateAdminSession(ctx context.Context, sess AdminSession) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		now := formatTime(time.Now())
		_, _ = tx.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at <= ?`, now)
		_, err := tx.ExecContext(ctx, `
INSERT INTO admin_sessions(token_hash, created_at, expires_at, last_seen_at, user_agent)
VALUES(?, ?, ?, ?, ?)`,
			sess.TokenHash, formatTime(sess.CreatedAt), formatTime(sess.ExpiresAt), formatTime(sess.LastSeenAt), sess.UserAgent)
		return err
	})
}

// GetAdminSession 查询有效管理员会话；不存在或已过期时返回 (nil, nil)。
func (s *Store) GetAdminSession(ctx context.Context, tokenHash string) (*AdminSession, error) {
	var createdAt, expiresAt, lastSeenAt, ua string
	err := s.db.QueryRowContext(ctx, `
SELECT created_at, expires_at, last_seen_at, user_agent
FROM admin_sessions WHERE token_hash = ?`, tokenHash).Scan(&createdAt, &expiresAt, &lastSeenAt, &ua)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	exp := parseTime(expiresAt)
	if time.Now().UTC().After(exp) {
		_ = s.DeleteAdminSession(ctx, tokenHash)
		return nil, nil
	}
	return &AdminSession{
		TokenHash:  tokenHash,
		CreatedAt:  parseTime(createdAt),
		ExpiresAt:  exp,
		LastSeenAt: parseTime(lastSeenAt),
		UserAgent:  ua,
	}, nil
}

// TouchAdminSession 更新管理员会话最近活跃时间。
func (s *Store) TouchAdminSession(ctx context.Context, tokenHash string, now time.Time) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE admin_sessions SET last_seen_at = ? WHERE token_hash = ?`, formatTime(now), tokenHash)
		return err
	})
}

// DeleteAdminSession 吊销单条管理员会话。
func (s *Store) DeleteAdminSession(ctx context.Context, tokenHash string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash = ?`, tokenHash)
		return err
	})
}

// DeleteAllAdminSessions 吊销全部管理员会话（改密后调用）。
func (s *Store) DeleteAllAdminSessions(ctx context.Context) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM admin_sessions`)
		return err
	})
}
