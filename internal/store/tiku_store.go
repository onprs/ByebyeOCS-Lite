package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	tiku "github.com/onprs/ByebyeOCS-Tiku"
)

// StoredModel 表示持久化在 SQLite 中的题库模型规格与加密密钥。
type StoredModel struct {
	ID               string    `json:"id"`
	DisplayName      string    `json:"display_name"`
	Protocol         string    `json:"protocol"`
	Vendor           string    `json:"vendor"`
	BaseURL          string    `json:"base_url"`
	ModelName        string    `json:"model"`
	APIKeyCiphertext []byte    `json:"-"`
	HasAPIKey        bool      `json:"has_api_key"`
	Vision           bool      `json:"vision"`
	Audio            bool      `json:"audio"`
	ToolCall         bool      `json:"tool_call"`
	Reasoning        bool      `json:"reasoning"`
	Context          int       `json:"context"`
	MaxOutputTokens  int       `json:"max_output_tokens"`
	Disabled         bool      `json:"disabled"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// ToTikuModel 转换为 ByebyeOCS-Tiku 运行时模型定义。
func (m StoredModel) ToTikuModel() tiku.Model {
	return tiku.Model{
		ID:              m.ID,
		DisplayName:     m.DisplayName,
		Protocol:        m.Protocol,
		Vendor:          m.Vendor,
		BaseURL:         m.BaseURL,
		Model:           m.ModelName,
		Vision:          m.Vision,
		Audio:           m.Audio,
		ToolCall:        m.ToolCall,
		Reasoning:       m.Reasoning,
		Context:         m.Context,
		Disabled:        m.Disabled,
		MaxOutputTokens: m.MaxOutputTokens,
	}
}

// TikuQueryRow 是供控制台展示的查题历史条目。
type TikuQueryRow struct {
	RequestID      string          `json:"request_id"`
	OfferingID     string          `json:"offering_id"`
	Mode           string          `json:"mode"`
	Status         string          `json:"status"`
	Answer         string          `json:"answer"`
	CacheHit       bool            `json:"cache_hit"`
	CacheEntryID   *string         `json:"cache_entry_id,omitempty"`
	Usage          json.RawMessage `json:"usage,omitempty"`
	LatencyMS      int64           `json:"latency_ms"`
	CreatedAt      time.Time       `json:"created_at"`
	CompletedAt    time.Time       `json:"completed_at"`
}

// TikuCacheRow 是供控制台管理的精确答案缓存条目。
type TikuCacheRow struct {
	ID                 string     `json:"id"`
	CacheKey           string     `json:"cache_key"`
	OfferingID         string     `json:"offering_id"`
	QuestionTitle      string     `json:"question_title"`
	QuestionOptions    string     `json:"question_options"`
	QuestionType       string     `json:"question_type"`
	Answer             string     `json:"answer"`
	ExpiresAt          time.Time  `json:"expires_at"`
	InvalidatedAt      *time.Time `json:"invalidated_at,omitempty"`
	InvalidationReason string     `json:"invalidation_reason,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

// UpsertModel 保存或更新题库上游模型配置（含加密后的 API Key）。
func (s *Store) UpsertModel(ctx context.Context, m StoredModel, keepExistingKey bool) error {
	now := time.Now().UTC()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tiku_models WHERE id = ?`, m.ID).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			if keepExistingKey {
				_, err := tx.ExecContext(ctx, `
UPDATE tiku_models SET
	display_name = ?, protocol = ?, vendor = ?, base_url = ?, model_name = ?,
	vision = ?, audio = ?, tool_call = ?, reasoning = ?, context_window = ?,
	max_output_tokens = ?, disabled = ?, updated_at = ?
WHERE id = ?`,
					m.DisplayName, m.Protocol, m.Vendor, m.BaseURL, m.ModelName,
					boolToInt(m.Vision), boolToInt(m.Audio), boolToInt(m.ToolCall), boolToInt(m.Reasoning),
					m.Context, m.MaxOutputTokens, boolToInt(m.Disabled), formatTime(now), m.ID)
				return err
			}
			_, err := tx.ExecContext(ctx, `
UPDATE tiku_models SET
	display_name = ?, protocol = ?, vendor = ?, base_url = ?, model_name = ?,
	api_key_ciphertext = ?, vision = ?, audio = ?, tool_call = ?, reasoning = ?,
	context_window = ?, max_output_tokens = ?, disabled = ?, updated_at = ?
WHERE id = ?`,
				m.DisplayName, m.Protocol, m.Vendor, m.BaseURL, m.ModelName,
				m.APIKeyCiphertext, boolToInt(m.Vision), boolToInt(m.Audio), boolToInt(m.ToolCall),
				boolToInt(m.Reasoning), m.Context, m.MaxOutputTokens, boolToInt(m.Disabled), formatTime(now), m.ID)
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO tiku_models(
	id, display_name, protocol, vendor, base_url, model_name, api_key_ciphertext,
	vision, audio, tool_call, reasoning, context_window, max_output_tokens,
	disabled, created_at, updated_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			m.ID, m.DisplayName, m.Protocol, m.Vendor, m.BaseURL, m.ModelName, m.APIKeyCiphertext,
			boolToInt(m.Vision), boolToInt(m.Audio), boolToInt(m.ToolCall), boolToInt(m.Reasoning),
			m.Context, m.MaxOutputTokens, boolToInt(m.Disabled), formatTime(now), formatTime(now))
		return err
	})
}

// ListModels 返回全部配置的题库模型。
func (s *Store) ListModels(ctx context.Context) ([]StoredModel, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, display_name, protocol, vendor, base_url, model_name, api_key_ciphertext,
	vision, audio, tool_call, reasoning, context_window, max_output_tokens, disabled,
	created_at, updated_at
FROM tiku_models ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]StoredModel, 0)
	for rows.Next() {
		var m StoredModel
		var vision, audio, toolCall, reasoning, disabled int
		var createdAt, updatedAt string
		if err := rows.Scan(
			&m.ID, &m.DisplayName, &m.Protocol, &m.Vendor, &m.BaseURL, &m.ModelName, &m.APIKeyCiphertext,
			&vision, &audio, &toolCall, &reasoning, &m.Context, &m.MaxOutputTokens, &disabled,
			&createdAt, &updatedAt,
		); err != nil {
			return nil, err
		}
		m.HasAPIKey = len(m.APIKeyCiphertext) > 0
		m.Vision = vision == 1
		m.Audio = audio == 1
		m.ToolCall = toolCall == 1
		m.Reasoning = reasoning == 1
		m.Disabled = disabled == 1
		m.CreatedAt = parseTime(createdAt)
		m.UpdatedAt = parseTime(updatedAt)
		items = append(items, m)
	}
	return items, rows.Err()
}

// GetModel 读取单个模型配置。
func (s *Store) GetModel(ctx context.Context, id string) (*StoredModel, error) {
	var m StoredModel
	var vision, audio, toolCall, reasoning, disabled int
	var createdAt, updatedAt string
	err := s.db.QueryRowContext(ctx, `
SELECT id, display_name, protocol, vendor, base_url, model_name, api_key_ciphertext,
	vision, audio, tool_call, reasoning, context_window, max_output_tokens, disabled,
	created_at, updated_at
FROM tiku_models WHERE id = ?`, id).Scan(
		&m.ID, &m.DisplayName, &m.Protocol, &m.Vendor, &m.BaseURL, &m.ModelName, &m.APIKeyCiphertext,
		&vision, &audio, &toolCall, &reasoning, &m.Context, &m.MaxOutputTokens, &disabled,
		&createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.HasAPIKey = len(m.APIKeyCiphertext) > 0
	m.Vision = vision == 1
	m.Audio = audio == 1
	m.ToolCall = toolCall == 1
	m.Reasoning = reasoning == 1
	m.Disabled = disabled == 1
	m.CreatedAt = parseTime(createdAt)
	m.UpdatedAt = parseTime(updatedAt)
	return &m, nil
}

// DeleteModel 删除模型配置。
func (s *Store) DeleteModel(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM tiku_models WHERE id = ?`, id)
		return err
	})
}

// ListTikuQueries 分页列出最近的题库查询历史。
func (s *Store) ListTikuQueries(ctx context.Context, limit, offset int) ([]TikuQueryRow, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tiku_queries`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT request_id, offering_id, mode, status, answer, cache_hit, cache_entry_id, usage_json, latency_ms, created_at, completed_at
FROM tiku_queries ORDER BY created_at DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]TikuQueryRow, 0)
	for rows.Next() {
		var r TikuQueryRow
		var cacheHit int
		var cacheEntryID sql.NullString
		var usageRaw []byte
		var createdAt, completedAt string
		if err := rows.Scan(&r.RequestID, &r.OfferingID, &r.Mode, &r.Status, &r.Answer, &cacheHit, &cacheEntryID, &usageRaw, &r.LatencyMS, &createdAt, &completedAt); err != nil {
			return nil, 0, err
		}
		r.CacheHit = cacheHit == 1
		if cacheEntryID.Valid {
			v := cacheEntryID.String
			r.CacheEntryID = &v
		}
		if len(usageRaw) > 0 {
			r.Usage = json.RawMessage(usageRaw)
		}
		r.CreatedAt = parseTime(createdAt)
		r.CompletedAt = parseTime(completedAt)
		items = append(items, r)
	}
	return items, total, rows.Err()
}

// ListTikuCacheEntries 分页列出精确答案缓存条目（支持关键字筛选）。
func (s *Store) ListTikuCacheEntries(ctx context.Context, search string, onlyActive bool, limit, offset int) ([]TikuCacheRow, int, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	if offset < 0 {
		offset = 0
	}
	where := []string{"1=1"}
	args := []any{}
	if onlyActive {
		where = append(where, "invalidated_at IS NULL")
	}
	if strings.TrimSpace(search) != "" {
		pat := "%" + strings.TrimSpace(search) + "%"
		where = append(where, "(question_title LIKE ? OR answer LIKE ?)")
		args = append(args, pat, pat)
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tiku_cache WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
SELECT id, cache_key, offering_id, question_title, question_options, question_type, answer,
	expires_at, invalidated_at, invalidation_reason, created_at
FROM tiku_cache WHERE `+whereSQL+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]TikuCacheRow, 0)
	for rows.Next() {
		var r TikuCacheRow
		var expAt, createdAt string
		var invAt sql.NullString
		if err := rows.Scan(&r.ID, &r.CacheKey, &r.OfferingID, &r.QuestionTitle, &r.QuestionOptions, &r.QuestionType, &r.Answer, &expAt, &invAt, &r.InvalidationReason, &createdAt); err != nil {
			return nil, 0, err
		}
		r.ExpiresAt = parseTime(expAt)
		r.InvalidatedAt = parseOptionalTime(invAt)
		r.CreatedAt = parseTime(createdAt)
		items = append(items, r)
	}
	return items, total, rows.Err()
}

// TikuStore 将 SQLite Store 适配为 ByebyeOCS-Tiku 的持久化 tiku.Store 接口。
type TikuStore struct {
	s *Store
}

var _ tiku.Store = (*TikuStore)(nil)

// TikuStore 返回实现 tiku.Store 接口的持久化适配器。
func (s *Store) TikuStore() *TikuStore {
	return &TikuStore{s: s}
}

func (ts *TikuStore) BeginRequest(ctx context.Context, key, requestID, fingerprint string) (bool, *tiku.RequestRecord, error) {
	now := time.Now().UTC()
	var created bool
	var record *tiku.RequestRecord
	err := ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		existing, err := findTikuRequestTx(ctx, tx, key, requestID)
		if err != nil {
			return err
		}
		if existing != nil {
			record = existing
			created = false
			return nil
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO tiku_requests(idempotency_key, request_id, fingerprint, state, response_json, error_code, created_at, updated_at)
VALUES(?, ?, ?, 'pending', ?, '', ?, ?)`,
			key, requestID, fingerprint, []byte("{}"), formatTime(now), formatTime(now))
		if err != nil {
			return err
		}
		created = true
		record = &tiku.RequestRecord{
			IdempotencyKey: key,
			RequestID:      requestID,
			Fingerprint:    fingerprint,
			State:          "pending",
			Response:       []byte("{}"),
			CreatedAt:      now,
		}
		return nil
	})
	return created, record, err
}

func (ts *TikuStore) FindRequest(ctx context.Context, key, requestID string) (*tiku.RequestRecord, error) {
	var rec tiku.RequestRecord
	var createdAt string
	err := ts.s.db.QueryRowContext(ctx, `
SELECT idempotency_key, request_id, fingerprint, state, response_json, error_code, created_at
FROM tiku_requests WHERE idempotency_key = ? OR (request_id != '' AND request_id = ?) LIMIT 1`, key, requestID).Scan(
		&rec.IdempotencyKey, &rec.RequestID, &rec.Fingerprint, &rec.State, &rec.Response, &rec.ErrorCode, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.CreatedAt = parseTime(createdAt)
	return &rec, nil
}

func findTikuRequestTx(ctx context.Context, tx *sql.Tx, key, requestID string) (*tiku.RequestRecord, error) {
	var rec tiku.RequestRecord
	var createdAt string
	err := tx.QueryRowContext(ctx, `
SELECT idempotency_key, request_id, fingerprint, state, response_json, error_code, created_at
FROM tiku_requests WHERE idempotency_key = ? OR (request_id != '' AND request_id = ?) LIMIT 1`, key, requestID).Scan(
		&rec.IdempotencyKey, &rec.RequestID, &rec.Fingerprint, &rec.State, &rec.Response, &rec.ErrorCode, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.CreatedAt = parseTime(createdAt)
	return &rec, nil
}

func (ts *TikuStore) CompleteRequest(ctx context.Context, key string, response []byte) error {
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE tiku_requests SET state = 'completed', response_json = ?, updated_at = ?
WHERE idempotency_key = ? AND state = 'pending'`, response, formatTime(time.Now()), key)
		return err
	})
}

func (ts *TikuStore) FailRequest(ctx context.Context, key, code string) error {
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE tiku_requests SET state = 'failed', error_code = ?, updated_at = ?
WHERE idempotency_key = ? AND state = 'pending'`, code, formatTime(time.Now()), key)
		return err
	})
}

func (ts *TikuStore) MarkUnknown(ctx context.Context, key, code string) error {
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE tiku_requests SET state = 'unknown', error_code = ?, updated_at = ?
WHERE idempotency_key = ? AND state = 'pending'`, code, formatTime(time.Now()), key)
		return err
	})
}

func (ts *TikuStore) LookupCache(ctx context.Context, key string, now time.Time) (*tiku.CacheEntry, error) {
	rows, err := ts.s.db.QueryContext(ctx, `
SELECT id, cache_key, offering_id, prompt_version, normalization_version, scope, scope_key_hash,
	question_title, question_options, question_type, images_digest, audios_digest, audio_digests_json,
	answer, source_request_id, expires_at, created_at
FROM tiku_cache
WHERE cache_key = ? AND invalidated_at IS NULL
ORDER BY created_at DESC`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e tiku.CacheEntry
		var audioDigestsRaw, expAt, createdAt string
		if err := rows.Scan(
			&e.ID, &e.CacheKey, &e.OfferingID, &e.PromptVersion, &e.NormalizationVersion,
			&e.Scope, &e.ScopeKeyHash, &e.QuestionTitle, &e.QuestionOptions, &e.QuestionType,
			&e.ImagesDigest, &e.AudiosDigest, &audioDigestsRaw, &e.Answer, &e.SourceRequestID,
			&expAt, &createdAt,
		); err != nil {
			return nil, err
		}
		e.ExpiresAt = parseTime(expAt)
		e.CreatedAt = parseTime(createdAt)
		_ = json.Unmarshal([]byte(audioDigestsRaw), &e.AudioDigests)
		if e.ExpiresAt.After(now) {
			return &e, nil
		}
	}
	return nil, rows.Err()
}

func (ts *TikuStore) PutCache(ctx context.Context, entry tiku.CacheEntry) (string, bool, error) {
	now := time.Now().UTC()
	var cutoff time.Time
	if entry.MaxAge > 0 {
		cutoff = now.Add(-entry.MaxAge)
	}
	var resultID string
	var inserted bool

	err := ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
SELECT id, expires_at, created_at FROM tiku_cache
WHERE cache_key = ? AND invalidated_at IS NULL`, entry.CacheKey)
		if err != nil {
			return err
		}
		type existingRow struct {
			id      string
			exp     time.Time
			created time.Time
		}
		var existing []existingRow
		for rows.Next() {
			var r existingRow
			var expStr, createdStr string
			if err := rows.Scan(&r.id, &expStr, &createdStr); err != nil {
				rows.Close()
				return err
			}
			r.exp = parseTime(expStr)
			r.created = parseTime(createdStr)
			existing = append(existing, r)
		}
		rows.Close()

		for _, item := range existing {
			if !item.exp.After(now) || (!cutoff.IsZero() && !item.created.After(cutoff)) {
				_, err := tx.ExecContext(ctx, `
UPDATE tiku_cache SET invalidated_at = ?, invalidation_reason = 'expired', invalidated_by = 'system'
WHERE id = ?`, formatTime(now), item.id)
				if err != nil {
					return err
				}
				continue
			}
			resultID = item.id
			inserted = false
			return nil
		}

		if entry.ID == "" {
			entry.ID = tiku.NewUUID()
		}
		if entry.CreatedAt.IsZero() {
			entry.CreatedAt = now
		}
		audioDigestsJSON, _ := json.Marshal(entry.AudioDigests)
		_, err = tx.ExecContext(ctx, `
INSERT INTO tiku_cache(
	id, cache_key, offering_id, prompt_version, normalization_version, scope, scope_key_hash,
	question_title, question_options, question_type, images_digest, audios_digest, audio_digests_json,
	answer, source_request_id, expires_at, created_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			entry.ID, entry.CacheKey, entry.OfferingID, entry.PromptVersion, entry.NormalizationVersion,
			entry.Scope, entry.ScopeKeyHash, entry.QuestionTitle, entry.QuestionOptions, entry.QuestionType,
			entry.ImagesDigest, entry.AudiosDigest, string(audioDigestsJSON),
			entry.Answer, entry.SourceRequestID, formatTime(entry.ExpiresAt), formatTime(entry.CreatedAt))
		if err != nil {
			return err
		}
		resultID = entry.ID
		inserted = true
		return nil
	})
	return resultID, inserted, err
}

func (ts *TikuStore) InvalidateCache(ctx context.Context, entryID, cacheKey, reason, actor string) (string, bool, error) {
	now := time.Now().UTC()
	var targetID string
	var invalidated bool
	err := ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var scope, scopeKeyHash, audioDigestsRaw string
		var query string
		var arg any
		if entryID != "" {
			query = `SELECT id, scope, scope_key_hash, audio_digests_json FROM tiku_cache WHERE id = ? AND invalidated_at IS NULL LIMIT 1`
			arg = entryID
		} else if cacheKey != "" {
			query = `SELECT id, scope, scope_key_hash, audio_digests_json FROM tiku_cache WHERE cache_key = ? AND invalidated_at IS NULL ORDER BY created_at DESC LIMIT 1`
			arg = cacheKey
		} else {
			return nil
		}
		err := tx.QueryRowContext(ctx, query, arg).Scan(&targetID, &scope, &scopeKeyHash, &audioDigestsRaw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
UPDATE tiku_cache SET invalidated_at = ?, invalidation_reason = ?, invalidated_by = ?
WHERE id = ?`, formatTime(now), reason, actor, targetID)
		if err != nil {
			return err
		}
		var digests []string
		_ = json.Unmarshal([]byte(audioDigestsRaw), &digests)
		for _, digest := range digests {
			_, _ = tx.ExecContext(ctx, `
UPDATE tiku_audio_transcriptions SET invalidated_at = ?
WHERE scope = ? AND scope_key_hash = ? AND audio_digest = ? AND invalidated_at IS NULL`,
				formatTime(now), scope, scopeKeyHash, digest)
		}
		invalidated = true
		return nil
	})
	return targetID, invalidated, err
}

func (ts *TikuStore) LookupAudioTranscription(ctx context.Context, key string, now time.Time) (*tiku.AudioTranscription, error) {
	rows, err := ts.s.db.QueryContext(ctx, `
SELECT id, cache_key, scope, scope_key_hash, audio_digest, model_id, prompt_version, transcript, source_request_id, expires_at, created_at
FROM tiku_audio_transcriptions
WHERE cache_key = ? AND invalidated_at IS NULL
ORDER BY created_at DESC`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item tiku.AudioTranscription
		var expAt, createdAt string
		if err := rows.Scan(
			&item.ID, &item.CacheKey, &item.Scope, &item.ScopeKeyHash, &item.AudioDigest,
			&item.ModelID, &item.PromptVersion, &item.Transcript, &item.SourceRequestID,
			&expAt, &createdAt,
		); err != nil {
			return nil, err
		}
		item.ExpiresAt = parseTime(expAt)
		item.CreatedAt = parseTime(createdAt)
		if item.ExpiresAt.After(now) {
			return &item, nil
		}
	}
	return nil, rows.Err()
}

func (ts *TikuStore) PutAudioTranscription(ctx context.Context, item tiku.AudioTranscription) error {
	now := time.Now().UTC()
	var cutoff time.Time
	if item.MaxAge > 0 {
		cutoff = now.Add(-item.MaxAge)
	}
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
SELECT id, expires_at, created_at FROM tiku_audio_transcriptions
WHERE cache_key = ? AND invalidated_at IS NULL`, item.CacheKey)
		if err != nil {
			return err
		}
		type existingRow struct {
			id      string
			exp     time.Time
			created time.Time
		}
		var existing []existingRow
		for rows.Next() {
			var r existingRow
			var expStr, createdStr string
			if err := rows.Scan(&r.id, &expStr, &createdStr); err != nil {
				rows.Close()
				return err
			}
			r.exp = parseTime(expStr)
			r.created = parseTime(createdStr)
			existing = append(existing, r)
		}
		rows.Close()

		for _, ex := range existing {
			if !ex.exp.After(now) || (!cutoff.IsZero() && !ex.created.After(cutoff)) {
				_, err := tx.ExecContext(ctx, `UPDATE tiku_audio_transcriptions SET invalidated_at = ? WHERE id = ?`, formatTime(now), ex.id)
				if err != nil {
					return err
				}
				continue
			}
			return nil
		}

		if item.ID == "" {
			item.ID = tiku.NewUUID()
		}
		if item.CreatedAt.IsZero() {
			item.CreatedAt = now
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO tiku_audio_transcriptions(
	id, cache_key, scope, scope_key_hash, audio_digest, model_id, prompt_version,
	transcript, source_request_id, expires_at, created_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			item.ID, item.CacheKey, item.Scope, item.ScopeKeyHash, item.AudioDigest,
			item.ModelID, item.PromptVersion, item.Transcript, item.SourceRequestID,
			formatTime(item.ExpiresAt), formatTime(item.CreatedAt))
		return err
	})
}

func (ts *TikuStore) ModelDisabled(ctx context.Context, modelID string) (bool, error) {
	var disabled int
	err := ts.s.db.QueryRowContext(ctx, `SELECT disabled FROM tiku_models WHERE id = ?`, modelID).Scan(&disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return disabled == 1, nil
}

func (ts *TikuStore) SetModelDisabled(ctx context.Context, modelID string, disabled bool) error {
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE tiku_models SET disabled = ?, updated_at = ? WHERE id = ?`,
			boolToInt(disabled), formatTime(time.Now()), modelID)
		return err
	})
}

func (ts *TikuStore) ModelDisabledMap(ctx context.Context) (map[string]bool, error) {
	rows, err := ts.s.db.QueryContext(ctx, `SELECT id, disabled FROM tiku_models`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var id string
		var disabled int
		if err := rows.Scan(&id, &disabled); err != nil {
			return nil, err
		}
		result[id] = disabled == 1
	}
	return result, rows.Err()
}

func (ts *TikuStore) RecordModelCall(ctx context.Context, call tiku.ModelCall) error {
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if call.ID == "" {
			call.ID = tiku.NewUUID()
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO tiku_model_calls(
	id, request_id, slot, model_id, input_tokens, output_tokens, total_tokens,
	usage_complete, status, latency_ms, error_code, created_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			call.ID, call.RequestID, call.Slot, call.ModelID,
			nullableInt64(call.InputTokens), nullableInt64(call.OutputTokens), nullableInt64(call.TotalTokens),
			boolToInt(call.UsageComplete), call.Status, call.LatencyMS, call.ErrorCode, formatTime(time.Now()))
		return err
	})
}

func (ts *TikuStore) RecordQuery(ctx context.Context, fact tiku.QueryFact) error {
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var entryID sql.NullString
		if fact.CacheEntryID != nil {
			entryID = sql.NullString{String: *fact.CacheEntryID, Valid: true}
		}
		_, err := tx.ExecContext(ctx, `
INSERT OR IGNORE INTO tiku_queries(
	request_id, idempotency_key, offering_id, mode, scope, scope_key_hash,
	status, answer, cache_hit, cache_entry_id, cache_created_at,
	usage_json, latency_ms, created_at, completed_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			fact.RequestID, fact.IdempotencyKey, fact.OfferingID, fact.Mode, fact.Scope, fact.ScopeKeyHash,
			fact.Status, fact.Answer, boolToInt(fact.CacheHit), entryID, formatOptionalTime(fact.CacheCreatedAt),
			fact.Usage, fact.LatencyMS, formatTime(fact.CreatedAt), formatTime(fact.CompletedAt))
		return err
	})
}

func (ts *TikuStore) RecordModelTest(ctx context.Context, test tiku.ModelTest) error {
	return ts.s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if test.ID == "" {
			test.ID = tiku.NewUUID()
		}
		if test.CreatedAt.IsZero() {
			test.CreatedAt = time.Now().UTC()
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO tiku_model_tests(id, model_id, kind, status, error_code, latency_ms, cost_confirmed, created_at)
VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
			test.ID, test.ModelID, test.Kind, test.Status, test.ErrorCode, test.LatencyMS,
			boolToInt(test.CostConfirmed), formatTime(test.CreatedAt))
		return err
	})
}

func nullableInt64(v *int64) sql.NullInt64 {
	if v == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: *v, Valid: true}
}
