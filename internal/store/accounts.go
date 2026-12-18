package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Account 表示托管的一个学习通账号及其加密会话与状态。
type Account struct {
	ID                string     `json:"id"`
	Subject           string     `json:"subject"`
	Namespace         string     `json:"namespace"`
	DisplayName       string     `json:"display_name"`
	School            string     `json:"school"`
	AccountHint       string     `json:"account_hint"`
	SessionCiphertext []byte     `json:"-"`
	SessionExpiresAt  time.Time  `json:"session_expires_at"`
	Status            string     `json:"status"`
	LastError         string     `json:"last_error"`
	SyncStatus        string     `json:"sync_status"`
	SyncMessage       string     `json:"sync_message"`
	LastSyncAt        *time.Time `json:"last_sync_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`

	CourseCount    int `json:"course_count,omitempty"`
	PendingTasks   int `json:"pending_tasks,omitempty"`
	RunningTasks   int `json:"running_tasks,omitempty"`
	CompletedTasks int `json:"completed_tasks,omitempty"`
}

// UpsertAccount 按学习通稳定 Subject 新增或刷新托管账号与加密会话。
func (s *Store) UpsertAccount(ctx context.Context, acc Account) (Account, error) {
	now := time.Now().UTC()
	var saved Account
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var existingID, createdAt string
		err := tx.QueryRowContext(ctx, `SELECT id, created_at FROM accounts WHERE subject = ?`, acc.Subject).Scan(&existingID, &createdAt)
		if err == nil {
			acc.ID = existingID
			acc.CreatedAt = parseTime(createdAt)
			acc.UpdatedAt = now
			_, err = tx.ExecContext(ctx, `
UPDATE accounts SET
	namespace = ?, display_name = ?, school = ?, account_hint = ?,
	session_ciphertext = ?, session_expires_at = ?,
	status = 'active', last_error = '', updated_at = ?
WHERE id = ?`,
				acc.Namespace, acc.DisplayName, acc.School, acc.AccountHint,
				acc.SessionCiphertext, formatTime(acc.SessionExpiresAt),
				formatTime(now), acc.ID)
			if err != nil {
				return err
			}
			saved = acc
			saved.Status = "active"
			saved.LastError = ""
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		acc.CreatedAt = now
		acc.UpdatedAt = now
		if acc.Status == "" {
			acc.Status = "active"
		}
		if acc.SyncStatus == "" {
			acc.SyncStatus = "idle"
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO accounts(
	id, subject, namespace, display_name, school, account_hint,
	session_ciphertext, session_expires_at, status, last_error,
	sync_status, sync_message, last_sync_at, created_at, updated_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			acc.ID, acc.Subject, acc.Namespace, acc.DisplayName, acc.School, acc.AccountHint,
			acc.SessionCiphertext, formatTime(acc.SessionExpiresAt), acc.Status, acc.LastError,
			acc.SyncStatus, acc.SyncMessage, formatOptionalTime(acc.LastSyncAt),
			formatTime(acc.CreatedAt), formatTime(acc.UpdatedAt))
		if err != nil {
			return err
		}
		saved = acc
		return nil
	})
	return saved, err
}

// ListAccounts 返回所有托管账号及附带的课程与任务统计。
func (s *Store) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT
	a.id, a.subject, a.namespace, a.display_name, a.school, a.account_hint,
	a.session_expires_at, a.status, a.last_error, a.sync_status, a.sync_message,
	a.last_sync_at, a.created_at, a.updated_at,
	(SELECT COUNT(*) FROM courses c WHERE c.account_id = a.id) AS course_count,
	(SELECT COUNT(*) FROM plan_tasks t JOIN plans p ON p.id = t.plan_id WHERE t.account_id = a.id AND p.status IN ('running','paused') AND t.status IN ('pending')) AS pending_tasks,
	(SELECT COUNT(*) FROM plan_tasks t JOIN plans p ON p.id = t.plan_id WHERE t.account_id = a.id AND p.status = 'running' AND t.status IN ('running','verifying')) AS running_tasks,
	(SELECT COUNT(*) FROM plan_tasks t JOIN plans p ON p.id = t.plan_id WHERE t.account_id = a.id AND p.status != 'archived' AND t.status = 'confirmed') AS completed_tasks
FROM accounts a
ORDER BY a.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]Account, 0)
	for rows.Next() {
		var item Account
		var expAt, createdAt, updatedAt string
		var lastSyncAt sql.NullString
		if err := rows.Scan(
			&item.ID, &item.Subject, &item.Namespace, &item.DisplayName, &item.School, &item.AccountHint,
			&expAt, &item.Status, &item.LastError, &item.SyncStatus, &item.SyncMessage,
			&lastSyncAt, &createdAt, &updatedAt,
			&item.CourseCount, &item.PendingTasks, &item.RunningTasks, &item.CompletedTasks,
		); err != nil {
			return nil, err
		}
		item.SessionExpiresAt = parseTime(expAt)
		item.LastSyncAt = parseOptionalTime(lastSyncAt)
		item.CreatedAt = parseTime(createdAt)
		item.UpdatedAt = parseTime(updatedAt)
		result = append(result, item)
	}
	return result, rows.Err()
}

// GetAccount 读取单个托管账号（包含加密会话密文）。
func (s *Store) GetAccount(ctx context.Context, id string) (*Account, error) {
	var item Account
	var expAt, createdAt, updatedAt string
	var lastSyncAt sql.NullString
	err := s.db.QueryRowContext(ctx, `
SELECT
	id, subject, namespace, display_name, school, account_hint,
	session_ciphertext, session_expires_at, status, last_error,
	sync_status, sync_message, last_sync_at, created_at, updated_at
FROM accounts WHERE id = ?`, id).Scan(
		&item.ID, &item.Subject, &item.Namespace, &item.DisplayName, &item.School, &item.AccountHint,
		&item.SessionCiphertext, &expAt, &item.Status, &item.LastError,
		&item.SyncStatus, &item.SyncMessage, &lastSyncAt, &createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	item.SessionExpiresAt = parseTime(expAt)
	item.LastSyncAt = parseOptionalTime(lastSyncAt)
	item.CreatedAt = parseTime(createdAt)
	item.UpdatedAt = parseTime(updatedAt)
	return &item, nil
}

// UpdateAccountStatus 更新账号可用状态与错误摘要（如会话失效、需要验证、403）。
func (s *Store) UpdateAccountStatus(ctx context.Context, id, status, lastError string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE accounts SET status = ?, last_error = ?, updated_at = ? WHERE id = ?`,
			status, lastError, formatTime(time.Now()), id)
		return err
	})
}

// UpdateAccountSyncState 更新账号的课程同步状态和消息。
func (s *Store) UpdateAccountSyncState(ctx context.Context, id, syncStatus, syncMessage string, syncedAt *time.Time) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if syncedAt != nil {
			_, err := tx.ExecContext(ctx, `
UPDATE accounts SET sync_status = ?, sync_message = ?, last_sync_at = ?, updated_at = ? WHERE id = ?`,
				syncStatus, syncMessage, formatTime(*syncedAt), formatTime(time.Now()), id)
			return err
		}
		_, err := tx.ExecContext(ctx, `
UPDATE accounts SET sync_status = ?, sync_message = ?, updated_at = ? WHERE id = ?`,
			syncStatus, syncMessage, formatTime(time.Now()), id)
		return err
	})
}

// ResetStaleAccountSyncStates 服务启动时把遗留的 syncing 状态复位为 idle。
func (s *Store) ResetStaleAccountSyncStates(ctx context.Context) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE accounts SET sync_status = 'idle', sync_message = '上次同步因服务重启中断' WHERE sync_status = 'syncing'`)
		return err
	})
}

// DeleteAccount 删除托管账号及其级联课程和计划。
func (s *Store) DeleteAccount(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id)
		return err
	})
}
