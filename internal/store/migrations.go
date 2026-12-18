package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		name:    "initial_schema",
		sql: `
CREATE TABLE IF NOT EXISTS kv_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_sessions (
	token_hash TEXT PRIMARY KEY,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	last_seen_at TEXT NOT NULL,
	user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_admin_sessions_expires ON admin_sessions(expires_at);

CREATE TABLE IF NOT EXISTS accounts (
	id TEXT PRIMARY KEY,
	subject TEXT NOT NULL UNIQUE,
	namespace TEXT NOT NULL DEFAULT '',
	display_name TEXT NOT NULL DEFAULT '',
	school TEXT NOT NULL DEFAULT '',
	account_hint TEXT NOT NULL DEFAULT '',
	session_ciphertext BLOB NOT NULL,
	session_expires_at TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'active',
	last_error TEXT NOT NULL DEFAULT '',
	sync_status TEXT NOT NULL DEFAULT 'idle',
	sync_message TEXT NOT NULL DEFAULT '',
	last_sync_at TEXT,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS courses (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	external_course_id TEXT NOT NULL,
	external_class_id TEXT NOT NULL,
	cpi TEXT NOT NULL,
	title TEXT NOT NULL,
	teacher TEXT NOT NULL DEFAULT '',
	term TEXT NOT NULL DEFAULT '',
	platform_state TEXT NOT NULL DEFAULT 'active',
	cover_jpeg BLOB,
	platform_modified_at INTEGER NOT NULL DEFAULT 0,
	total_tasks INTEGER NOT NULL DEFAULT 0,
	completed_tasks INTEGER NOT NULL DEFAULT 0,
	synced_at TEXT,
	updated_at TEXT NOT NULL,
	UNIQUE(account_id, external_course_id, external_class_id)
);
CREATE INDEX IF NOT EXISTS idx_courses_account ON courses(account_id);

CREATE TABLE IF NOT EXISTS chapters (
	id TEXT PRIMARY KEY,
	course_id TEXT NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
	external_id TEXT NOT NULL,
	parent_external_id TEXT NOT NULL DEFAULT '',
	number TEXT NOT NULL DEFAULT '',
	is_group INTEGER NOT NULL DEFAULT 0,
	closed INTEGER NOT NULL DEFAULT 0,
	title TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	UNIQUE(course_id, external_id)
);
CREATE INDEX IF NOT EXISTS idx_chapters_course ON chapters(course_id, sort_order);

CREATE TABLE IF NOT EXISTS attachments (
	id TEXT PRIMARY KEY,
	course_id TEXT NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
	chapter_external_id TEXT NOT NULL,
	card_index INTEGER NOT NULL DEFAULT 0,
	object_id TEXT NOT NULL,
	task_point_id TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	duration_seconds REAL NOT NULL DEFAULT 0,
	played_seconds REAL NOT NULL DEFAULT 0,
	passed INTEGER NOT NULL DEFAULT 0,
	passed_known INTEGER NOT NULL DEFAULT 0,
	platform_closed INTEGER NOT NULL DEFAULT 0,
	sort_order INTEGER NOT NULL DEFAULT 0,
	progress_checked_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_attachments_course ON attachments(course_id, chapter_external_id, sort_order);

CREATE TABLE IF NOT EXISTS resource_cache (
	cache_key TEXT PRIMARY KEY,
	indexes_json TEXT NOT NULL,
	expires_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS plans (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'running',
	scope_json TEXT NOT NULL DEFAULT '{}',
	quiz_enabled INTEGER NOT NULL DEFAULT 0,
	quiz_model_id TEXT NOT NULL DEFAULT '',
	quiz_mode TEXT NOT NULL DEFAULT 'cache_first',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_plans_account ON plans(account_id);
CREATE INDEX IF NOT EXISTS idx_plans_status ON plans(status);

CREATE TABLE IF NOT EXISTS plan_tasks (
	id TEXT PRIMARY KEY,
	plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	course_id TEXT NOT NULL,
	course_title TEXT NOT NULL DEFAULT '',
	external_course_id TEXT NOT NULL,
	external_class_id TEXT NOT NULL,
	cpi TEXT NOT NULL,
	chapter_external_id TEXT NOT NULL,
	chapter_title TEXT NOT NULL DEFAULT '',
	card_index INTEGER NOT NULL DEFAULT 0,
	object_id TEXT NOT NULL,
	task_point_id TEXT NOT NULL,
	task_key TEXT NOT NULL,
	kind TEXT NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	duration_seconds REAL NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'pending',
	observation_fraction REAL,
	observation_position REAL,
	observation_note TEXT NOT NULL DEFAULT '',
	observation_at TEXT,
	platform_check_status TEXT NOT NULL DEFAULT '',
	platform_check_note TEXT NOT NULL DEFAULT '',
	platform_checked_at TEXT,
	attempts INTEGER NOT NULL DEFAULT 0,
	answer_retry_gen INTEGER NOT NULL DEFAULT 0,
	next_retry_at TEXT,
	last_error_code TEXT NOT NULL DEFAULT '',
	last_error_class TEXT NOT NULL DEFAULT '',
	last_error_detail TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	UNIQUE(plan_id, task_key)
);
CREATE INDEX IF NOT EXISTS idx_plan_tasks_plan ON plan_tasks(plan_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_plan_tasks_status ON plan_tasks(status, next_retry_at);
CREATE INDEX IF NOT EXISTS idx_plan_tasks_account_key ON plan_tasks(account_id, task_key);

CREATE TABLE IF NOT EXISTS quiz_runs (
	id TEXT PRIMARY KEY,
	task_id TEXT NOT NULL REFERENCES plan_tasks(id) ON DELETE CASCADE,
	fingerprint TEXT NOT NULL,
	state TEXT NOT NULL DEFAULT 'querying',
	total_questions INTEGER NOT NULL DEFAULT 0,
	answered_questions INTEGER NOT NULL DEFAULT 0,
	query_ids_json TEXT NOT NULL DEFAULT '[]',
	answers_json TEXT NOT NULL DEFAULT '[]',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	UNIQUE(task_id, fingerprint)
);

CREATE TABLE IF NOT EXISTS tiku_models (
	id TEXT PRIMARY KEY,
	display_name TEXT NOT NULL,
	protocol TEXT NOT NULL,
	vendor TEXT NOT NULL DEFAULT '',
	base_url TEXT NOT NULL,
	model_name TEXT NOT NULL,
	api_key_ciphertext BLOB,
	vision INTEGER NOT NULL DEFAULT 0,
	audio INTEGER NOT NULL DEFAULT 0,
	tool_call INTEGER NOT NULL DEFAULT 0,
	reasoning INTEGER NOT NULL DEFAULT 0,
	context_window INTEGER NOT NULL DEFAULT 0,
	max_output_tokens INTEGER NOT NULL DEFAULT 4096,
	disabled INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tiku_requests (
	idempotency_key TEXT PRIMARY KEY,
	request_id TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	state TEXT NOT NULL,
	response_json BLOB,
	error_code TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tiku_requests_request_id ON tiku_requests(request_id);

CREATE TABLE IF NOT EXISTS tiku_cache (
	id TEXT PRIMARY KEY,
	cache_key TEXT NOT NULL,
	offering_id TEXT NOT NULL,
	prompt_version TEXT NOT NULL,
	normalization_version TEXT NOT NULL,
	scope TEXT NOT NULL,
	scope_key_hash TEXT NOT NULL,
	question_title TEXT NOT NULL,
	question_options TEXT NOT NULL DEFAULT '',
	question_type TEXT NOT NULL DEFAULT '',
	images_digest TEXT NOT NULL DEFAULT '',
	audios_digest TEXT NOT NULL DEFAULT '',
	audio_digests_json TEXT NOT NULL DEFAULT '[]',
	answer TEXT NOT NULL,
	source_request_id TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL,
	invalidated_at TEXT,
	invalidation_reason TEXT NOT NULL DEFAULT '',
	invalidated_by TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tiku_cache_key ON tiku_cache(cache_key);
CREATE INDEX IF NOT EXISTS idx_tiku_cache_created ON tiku_cache(created_at DESC);

CREATE TABLE IF NOT EXISTS tiku_audio_transcriptions (
	id TEXT PRIMARY KEY,
	cache_key TEXT NOT NULL,
	scope TEXT NOT NULL,
	scope_key_hash TEXT NOT NULL,
	audio_digest TEXT NOT NULL,
	model_id TEXT NOT NULL,
	prompt_version TEXT NOT NULL,
	transcript TEXT NOT NULL,
	source_request_id TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL,
	invalidated_at TEXT,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tiku_audio_key ON tiku_audio_transcriptions(cache_key);

CREATE TABLE IF NOT EXISTS tiku_model_calls (
	id TEXT PRIMARY KEY,
	request_id TEXT NOT NULL,
	slot TEXT NOT NULL,
	model_id TEXT NOT NULL,
	input_tokens INTEGER,
	output_tokens INTEGER,
	total_tokens INTEGER,
	usage_complete INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL,
	latency_ms INTEGER NOT NULL DEFAULT 0,
	error_code TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tiku_model_calls_req ON tiku_model_calls(request_id);

CREATE TABLE IF NOT EXISTS tiku_queries (
	request_id TEXT PRIMARY KEY,
	idempotency_key TEXT NOT NULL,
	offering_id TEXT NOT NULL,
	mode TEXT NOT NULL,
	scope TEXT NOT NULL,
	scope_key_hash TEXT NOT NULL,
	status TEXT NOT NULL,
	answer TEXT NOT NULL DEFAULT '',
	cache_hit INTEGER NOT NULL DEFAULT 0,
	cache_entry_id TEXT,
	cache_created_at TEXT,
	usage_json BLOB,
	latency_ms INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	completed_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tiku_queries_created ON tiku_queries(created_at DESC);

CREATE TABLE IF NOT EXISTS tiku_model_tests (
	id TEXT PRIMARY KEY,
	model_id TEXT NOT NULL,
	kind TEXT NOT NULL,
	status TEXT NOT NULL,
	error_code TEXT NOT NULL DEFAULT '',
	latency_ms INTEGER NOT NULL DEFAULT 0,
	cost_confirmed INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);
`,
	},
}

func (s *Store) migrate(ctx context.Context) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	applied_at TEXT NOT NULL
);`); err != nil {
			return err
		}
		var current int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
			return err
		}
		for _, m := range migrations {
			if m.version <= current {
				continue
			}
			if _, err := tx.ExecContext(ctx, m.sql); err != nil {
				return fmt.Errorf("迁移 %d (%s) 失败: %w", m.version, m.name, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`,
				m.version, m.name, formatTime(time.Now())); err != nil {
				return err
			}
		}
		return nil
	})
}
