package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
)

// PlanScope 描述创建学习计划时选定的课程、章节与任务类型范围。
type PlanScope struct {
	CourseIDs  []string `json:"course_ids"`
	ChapterIDs []string `json:"chapter_ids,omitempty"` // 可选，为空代表所选课程的全部开放章节
	TaskKinds  []string `json:"task_kinds,omitempty"`  // 可选：video / audio / document / quiz
}

// PlanProgress 表示服务端聚合的计划总进度（不受分页影响）。
type PlanProgress struct {
	Total       int `json:"total"`
	Confirmed   int `json:"confirmed"`
	Running     int `json:"running"`
	Verifying   int `json:"verifying"`
	Pending     int `json:"pending"`
	Attention   int `json:"attention"`
	Closed      int `json:"closed"`
	Unsupported int `json:"unsupported"`
}

// Plan 表示针对某个学习通账号的一项托管刷课计划。
type Plan struct {
	ID          string       `json:"id"`
	AccountID   string       `json:"account_id"`
	AccountName string       `json:"account_name,omitempty"`
	Name        string       `json:"name"`
	Status      string       `json:"status"` // running / paused / completed / archived
	Scope       PlanScope    `json:"scope"`
	QuizEnabled bool         `json:"quiz_enabled"`
	QuizModelID string       `json:"quiz_model_id"`
	QuizMode    string       `json:"quiz_mode"` // cache_first / always_llm
	Progress    PlanProgress `json:"progress"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// PlanTask 表示计划内需要推进的单个学习通任务点。
type PlanTask struct {
	ID                  string     `json:"id"`
	PlanID              string     `json:"plan_id"`
	AccountID           string     `json:"account_id"`
	CourseID            string     `json:"course_id"`
	CourseTitle         string     `json:"course_title"`
	ExternalCourseID    string     `json:"external_course_id"`
	ExternalClassID     string     `json:"external_class_id"`
	CPI                 string     `json:"cpi"`
	ChapterExternalID   string     `json:"chapter_external_id"`
	ChapterTitle        string     `json:"chapter_title"`
	CardIndex           int        `json:"card_index"`
	ObjectID            string     `json:"object_id"`
	TaskPointID         string     `json:"task_point_id"`
	TaskKey             string     `json:"task_key"`
	Kind                string     `json:"kind"`
	Title               string     `json:"title"`
	DurationSeconds     float64    `json:"duration_seconds"`
	Status              string     `json:"status"` // pending / running / verifying / confirmed / attention / closed / unsupported
	ObservationFraction *float64   `json:"observation_fraction,omitempty"`
	ObservationPosition *float64   `json:"observation_position,omitempty"`
	ObservationNote     string     `json:"observation_note,omitempty"`
	ObservationAt       *time.Time `json:"observation_at,omitempty"`
	PlatformCheckStatus string     `json:"platform_check_status,omitempty"`
	PlatformCheckNote   string     `json:"platform_check_note,omitempty"`
	PlatformCheckedAt   *time.Time `json:"platform_checked_at,omitempty"`
	Attempts            int        `json:"attempts"`
	AnswerRetryGen      int        `json:"answer_retry_gen"`
	NextRetryAt         *time.Time `json:"next_retry_at,omitempty"`
	LastErrorCode       string     `json:"last_error_code,omitempty"`
	LastErrorClass      string     `json:"last_error_class,omitempty"`
	LastErrorDetail     string     `json:"last_error_detail,omitempty"`
	SortOrder           int        `json:"sort_order"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// QuizRun 持久化单张试卷的查题与提交状态，确保不重复最终提交。
type QuizRun struct {
	ID                string    `json:"id"`
	TaskID            string    `json:"task_id"`
	Fingerprint       string    `json:"fingerprint"`
	State             string    `json:"state"` // querying / submitting / submitted / submission_unknown
	TotalQuestions    int       `json:"total_questions"`
	AnsweredQuestions int       `json:"answered_questions"`
	QueryIDs          []string  `json:"query_ids"`
	AnswersJSON       string    `json:"answers_json"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// TaskFilter 用于列表查询计划内任务。
type TaskFilter struct {
	PlanID    string
	AccountID string
	Status    string
	Kind      string
	Search    string
	Limit     int
	Offset    int
}

// BuildTaskKey 构造账号内稳定的任务点去重键。
func BuildTaskKey(extCourseID, extClassID, chapterExtID, taskPointID, objectID string) string {
	return extCourseID + "/" + extClassID + "/" + chapterExtID + "/" + taskPointID + "/" + objectID
}

// CreatePlan 原子创建学习计划并按当前课程快照生成待执行任务点列表。
func (s *Store) CreatePlan(ctx context.Context, plan Plan, tasks []PlanTask) (Plan, error) {
	now := time.Now().UTC()
	if plan.ID == "" {
		plan.ID = crypto.NewID()
	}
	if plan.Status == "" {
		plan.Status = "running"
	}
	if plan.QuizMode == "" {
		plan.QuizMode = "cache_first"
	}
	plan.CreatedAt = now
	plan.UpdatedAt = now
	scopeRaw, err := json.Marshal(plan.Scope)
	if err != nil {
		return Plan{}, err
	}

	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO plans(
	id, account_id, name, status, scope_json,
	quiz_enabled, quiz_model_id, quiz_mode, created_at, updated_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			plan.ID, plan.AccountID, plan.Name, plan.Status, string(scopeRaw),
			boolToInt(plan.QuizEnabled), plan.QuizModelID, plan.QuizMode,
			formatTime(plan.CreatedAt), formatTime(plan.UpdatedAt))
		if err != nil {
			return err
		}

		for i, task := range tasks {
			if task.ID == "" {
				task.ID = crypto.NewID()
			}
			task.PlanID = plan.ID
			task.AccountID = plan.AccountID
			if task.Status == "" {
				task.Status = "pending"
			}
			task.SortOrder = i + 1
			_, err := tx.ExecContext(ctx, `
INSERT OR IGNORE INTO plan_tasks(
	id, plan_id, account_id, course_id, course_title,
	external_course_id, external_class_id, cpi,
	chapter_external_id, chapter_title, card_index,
	object_id, task_point_id, task_key, kind, title,
	duration_seconds, status, platform_check_status, platform_checked_at,
	sort_order, created_at, updated_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				task.ID, task.PlanID, task.AccountID, task.CourseID, task.CourseTitle,
				task.ExternalCourseID, task.ExternalClassID, task.CPI,
				task.ChapterExternalID, task.ChapterTitle, task.CardIndex,
				task.ObjectID, task.TaskPointID, task.TaskKey, task.Kind, task.Title,
				task.DurationSeconds, task.Status, task.PlatformCheckStatus, formatOptionalTime(task.PlatformCheckedAt),
				task.SortOrder, formatTime(now), formatTime(now))
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Plan{}, err
	}
	created, err := s.GetPlan(ctx, plan.ID)
	if err != nil {
		return Plan{}, err
	}
	if created == nil {
		return plan, nil
	}
	return *created, nil
}

// ListPlans 返回未归档的学习计划列表及其聚合进度。
func (s *Store) ListPlans(ctx context.Context, accountID string, includeArchived bool) ([]Plan, error) {
	query := `
SELECT
	p.id, p.account_id, COALESCE(a.display_name, a.account_hint, ''),
	p.name, p.status, p.scope_json, p.quiz_enabled, p.quiz_model_id, p.quiz_mode,
	p.created_at, p.updated_at
FROM plans p
LEFT JOIN accounts a ON a.id = p.account_id
WHERE 1=1`
	args := []any{}
	if accountID != "" {
		query += ` AND p.account_id = ?`
		args = append(args, accountID)
	}
	if !includeArchived {
		query += ` AND p.status != 'archived'`
	}
	query += ` ORDER BY p.created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	plans := make([]Plan, 0)
	for rows.Next() {
		var p Plan
		var scopeRaw, createdAt, updatedAt string
		var quizEnabled int
		if err := rows.Scan(
			&p.ID, &p.AccountID, &p.AccountName,
			&p.Name, &p.Status, &scopeRaw, &quizEnabled, &p.QuizModelID, &p.QuizMode,
			&createdAt, &updatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		p.QuizEnabled = quizEnabled == 1
		_ = json.Unmarshal([]byte(scopeRaw), &p.Scope)
		p.CreatedAt = parseTime(createdAt)
		p.UpdatedAt = parseTime(updatedAt)
		plans = append(plans, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range plans {
		progress, err := s.GetPlanProgress(ctx, plans[i].ID)
		if err != nil {
			return nil, err
		}
		plans[i].Progress = progress
	}
	return plans, nil
}

// GetPlan 读取单个计划及其聚合进度。
func (s *Store) GetPlan(ctx context.Context, planID string) (*Plan, error) {
	var p Plan
	var scopeRaw, createdAt, updatedAt string
	var quizEnabled int
	err := s.db.QueryRowContext(ctx, `
SELECT
	p.id, p.account_id, COALESCE(a.display_name, a.account_hint, ''),
	p.name, p.status, p.scope_json, p.quiz_enabled, p.quiz_model_id, p.quiz_mode,
	p.created_at, p.updated_at
FROM plans p
LEFT JOIN accounts a ON a.id = p.account_id
WHERE p.id = ?`, planID).Scan(
		&p.ID, &p.AccountID, &p.AccountName,
		&p.Name, &p.Status, &scopeRaw, &quizEnabled, &p.QuizModelID, &p.QuizMode,
		&createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.QuizEnabled = quizEnabled == 1
	_ = json.Unmarshal([]byte(scopeRaw), &p.Scope)
	p.CreatedAt = parseTime(createdAt)
	p.UpdatedAt = parseTime(updatedAt)
	p.Progress, err = s.GetPlanProgress(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// GetPlanProgress 汇总计划下全部任务的状态计数（不计入 closed 到有效完成率分母时前端可自由处理）。
func (s *Store) GetPlanProgress(ctx context.Context, planID string) (PlanProgress, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT status, COUNT(*) FROM plan_tasks WHERE plan_id = ? GROUP BY status`, planID)
	if err != nil {
		return PlanProgress{}, err
	}
	defer rows.Close()
	var p PlanProgress
	for rows.Next() {
		var status string
		var cnt int
		if err := rows.Scan(&status, &cnt); err != nil {
			return PlanProgress{}, err
		}
		switch status {
		case "confirmed":
			p.Confirmed += cnt
			p.Total += cnt
		case "running":
			p.Running += cnt
			p.Total += cnt
		case "verifying":
			p.Verifying += cnt
			p.Total += cnt
		case "pending":
			p.Pending += cnt
			p.Total += cnt
		case "attention":
			p.Attention += cnt
			p.Total += cnt
		case "closed":
			p.Closed += cnt
		case "unsupported":
			p.Unsupported += cnt
			p.Total += cnt
		default:
			p.Total += cnt
		}
	}
	return p, rows.Err()
}

// UpdatePlanStatus 更新计划状态（running / paused / completed / archived）。
func (s *Store) UpdatePlanStatus(ctx context.Context, planID, status string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE plans SET status = ?, updated_at = ? WHERE id = ?`,
			status, formatTime(time.Now()), planID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
}

// UpdatePlanQuizConfig 更新计划的题库作答策略。
func (s *Store) UpdatePlanQuizConfig(ctx context.Context, planID string, enabled bool, modelID, mode string) error {
	if mode == "" {
		mode = "cache_first"
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
UPDATE plans SET quiz_enabled = ?, quiz_model_id = ?, quiz_mode = ?, updated_at = ? WHERE id = ?`,
			boolToInt(enabled), modelID, mode, formatTime(time.Now()), planID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
}

// ListPlanTasks 按条件分页查询任务点。
func (s *Store) ListPlanTasks(ctx context.Context, f TaskFilter) ([]PlanTask, int, error) {
	where := []string{"p.status != 'archived'"}
	args := []any{}
	if f.PlanID != "" {
		where = append(where, "t.plan_id = ?")
		args = append(args, f.PlanID)
	}
	if f.AccountID != "" {
		where = append(where, "t.account_id = ?")
		args = append(args, f.AccountID)
	}
	if f.Status != "" {
		if f.Status == "active" {
			where = append(where, "t.status IN ('running','verifying')")
		} else {
			where = append(where, "t.status = ?")
			args = append(args, f.Status)
		}
	}
	if f.Kind != "" {
		where = append(where, "t.kind = ?")
		args = append(args, f.Kind)
	}
	if strings.TrimSpace(f.Search) != "" {
		pattern := "%" + strings.TrimSpace(f.Search) + "%"
		where = append(where, "(t.title LIKE ? OR t.course_title LIKE ? OR t.chapter_title LIKE ?)")
		args = append(args, pattern, pattern, pattern)
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM plan_tasks t JOIN plans p ON p.id = t.plan_id WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	query := fmt.Sprintf(`
SELECT
	t.id, t.plan_id, t.account_id, t.course_id, t.course_title,
	t.external_course_id, t.external_class_id, t.cpi,
	t.chapter_external_id, t.chapter_title, t.card_index,
	t.object_id, t.task_point_id, t.task_key, t.kind, t.title,
	t.duration_seconds, t.status,
	t.observation_fraction, t.observation_position, t.observation_note, t.observation_at,
	t.platform_check_status, t.platform_check_note, t.platform_checked_at,
	t.attempts, t.answer_retry_gen, t.next_retry_at,
	t.last_error_code, t.last_error_class, t.last_error_detail,
	t.sort_order, t.created_at, t.updated_at
FROM plan_tasks t
JOIN plans p ON p.id = t.plan_id
WHERE %s
ORDER BY
	CASE t.status
		WHEN 'running' THEN 0
		WHEN 'verifying' THEN 1
		WHEN 'attention' THEN 2
		WHEN 'pending' THEN 3
		WHEN 'confirmed' THEN 4
		WHEN 'closed' THEN 5
		ELSE 6
	END ASC,
	t.sort_order ASC
LIMIT ? OFFSET ?`, whereSQL)
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]PlanTask, 0)
	for rows.Next() {
		item, err := scanPlanTask(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

// GetPlanTask 读取单个任务详情。
func (s *Store) GetPlanTask(ctx context.Context, taskID string) (*PlanTask, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT
	id, plan_id, account_id, course_id, course_title,
	external_course_id, external_class_id, cpi,
	chapter_external_id, chapter_title, card_index,
	object_id, task_point_id, task_key, kind, title,
	duration_seconds, status,
	observation_fraction, observation_position, observation_note, observation_at,
	platform_check_status, platform_check_note, platform_checked_at,
	attempts, answer_retry_gen, next_retry_at,
	last_error_code, last_error_class, last_error_detail,
	sort_order, created_at, updated_at
FROM plan_tasks WHERE id = ?`, taskID)
	task, err := scanPlanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &task, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPlanTask(s rowScanner) (PlanTask, error) {
	var t PlanTask
	var obsFrac, obsPos sql.NullFloat64
	var obsAt, checkedAt, nextRetryAt sql.NullString
	var createdAt, updatedAt string
	err := s.Scan(
		&t.ID, &t.PlanID, &t.AccountID, &t.CourseID, &t.CourseTitle,
		&t.ExternalCourseID, &t.ExternalClassID, &t.CPI,
		&t.ChapterExternalID, &t.ChapterTitle, &t.CardIndex,
		&t.ObjectID, &t.TaskPointID, &t.TaskKey, &t.Kind, &t.Title,
		&t.DurationSeconds, &t.Status,
		&obsFrac, &obsPos, &t.ObservationNote, &obsAt,
		&t.PlatformCheckStatus, &t.PlatformCheckNote, &checkedAt,
		&t.Attempts, &t.AnswerRetryGen, &nextRetryAt,
		&t.LastErrorCode, &t.LastErrorClass, &t.LastErrorDetail,
		&t.SortOrder, &createdAt, &updatedAt,
	)
	if err != nil {
		return PlanTask{}, err
	}
	if obsFrac.Valid {
		v := obsFrac.Float64
		t.ObservationFraction = &v
	}
	if obsPos.Valid {
		v := obsPos.Float64
		t.ObservationPosition = &v
	}
	t.ObservationAt = parseOptionalTime(obsAt)
	t.PlatformCheckedAt = parseOptionalTime(checkedAt)
	t.NextRetryAt = parseOptionalTime(nextRetryAt)
	t.CreatedAt = parseTime(createdAt)
	t.UpdatedAt = parseTime(updatedAt)
	return t, nil
}

// RunnableTask 携带调度器运行一个任务点所需的计划策略。
type RunnableTask struct {
	Task        PlanTask
	QuizEnabled bool
	QuizModelID string
	QuizMode    string
}

// ListRunnableTasks 列出当前处于 running 计划中、所属账号有效且到达执行时间的候选任务。
func (s *Store) ListRunnableTasks(ctx context.Context, now time.Time, limit int) ([]RunnableTask, error) {
	if limit <= 0 {
		limit = 128
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT
	t.id, t.plan_id, t.account_id, t.course_id, t.course_title,
	t.external_course_id, t.external_class_id, t.cpi,
	t.chapter_external_id, t.chapter_title, t.card_index,
	t.object_id, t.task_point_id, t.task_key, t.kind, t.title,
	t.duration_seconds, t.status,
	t.observation_fraction, t.observation_position, t.observation_note, t.observation_at,
	t.platform_check_status, t.platform_check_note, t.platform_checked_at,
	t.attempts, t.answer_retry_gen, t.next_retry_at,
	t.last_error_code, t.last_error_class, t.last_error_detail,
	t.sort_order, t.created_at, t.updated_at,
	p.quiz_enabled, p.quiz_model_id, p.quiz_mode
FROM plan_tasks t
JOIN plans p ON p.id = t.plan_id
JOIN accounts a ON a.id = t.account_id
WHERE p.status = 'running'
	AND a.status = 'active'
	AND t.status IN ('pending', 'verifying')
	AND (t.next_retry_at IS NULL OR t.next_retry_at <= ?)
ORDER BY
	CASE t.status WHEN 'verifying' THEN 0 ELSE 1 END ASC,
	t.sort_order ASC
LIMIT ?`, formatTime(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]RunnableTask, 0)
	for rows.Next() {
		var r RunnableTask
		var t PlanTask
		var obsFrac, obsPos sql.NullFloat64
		var obsAt, checkedAt, nextRetryAt sql.NullString
		var createdAt, updatedAt string
		var quizEnabled int
		if err := rows.Scan(
			&t.ID, &t.PlanID, &t.AccountID, &t.CourseID, &t.CourseTitle,
			&t.ExternalCourseID, &t.ExternalClassID, &t.CPI,
			&t.ChapterExternalID, &t.ChapterTitle, &t.CardIndex,
			&t.ObjectID, &t.TaskPointID, &t.TaskKey, &t.Kind, &t.Title,
			&t.DurationSeconds, &t.Status,
			&obsFrac, &obsPos, &t.ObservationNote, &obsAt,
			&t.PlatformCheckStatus, &t.PlatformCheckNote, &checkedAt,
			&t.Attempts, &t.AnswerRetryGen, &nextRetryAt,
			&t.LastErrorCode, &t.LastErrorClass, &t.LastErrorDetail,
			&t.SortOrder, &createdAt, &updatedAt,
			&quizEnabled, &r.QuizModelID, &r.QuizMode,
		); err != nil {
			return nil, err
		}
		if obsFrac.Valid {
			v := obsFrac.Float64
			t.ObservationFraction = &v
		}
		if obsPos.Valid {
			v := obsPos.Float64
			t.ObservationPosition = &v
		}
		t.ObservationAt = parseOptionalTime(obsAt)
		t.PlatformCheckedAt = parseOptionalTime(checkedAt)
		t.NextRetryAt = parseOptionalTime(nextRetryAt)
		t.CreatedAt = parseTime(createdAt)
		t.UpdatedAt = parseTime(updatedAt)
		r.Task = t
		r.QuizEnabled = quizEnabled == 1
		result = append(result, r)
	}
	return result, rows.Err()
}

// RecoverRunningTasksOnBoot 启动恢复：将中断的 running 普通任务复位为 pending；
// 若存在已进入 submitting/submitted 的测验则转为 verifying，严禁重复最终提交。
func (s *Store) RecoverRunningTasksOnBoot(ctx context.Context) (int, error) {
	now := formatTime(time.Now())
	var recovered int
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res1, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET status = 'verifying', updated_at = ?
WHERE status = 'running' AND EXISTS (
	SELECT 1 FROM quiz_runs q WHERE q.task_id = plan_tasks.id AND q.state IN ('submitting','submitted','submission_unknown')
)`, now)
		if err != nil {
			return err
		}
		n1, _ := res1.RowsAffected()

		res2, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET status = 'pending', next_retry_at = NULL, updated_at = ?
WHERE status = 'running'`, now)
		if err != nil {
			return err
		}
		n2, _ := res2.RowsAffected()
		recovered = int(n1 + n2)
		return nil
	})
	return recovered, err
}

// MarkTaskRunning 将任务标记为执行中并增加尝试计数。
func (s *Store) MarkTaskRunning(ctx context.Context, taskID string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET status = 'running', attempts = attempts + 1, next_retry_at = NULL,
	last_error_code = '', last_error_class = '', last_error_detail = '', updated_at = ?
WHERE id = ?`, formatTime(time.Now()), taskID)
		return err
	})
}

// UpdateTaskObservation 写入执行器实时观察记录（不构成平台完成确认）。
func (s *Store) UpdateTaskObservation(ctx context.Context, taskID string, fraction, position *float64, note string, observedAt time.Time) error {
	var fracVal, posVal sql.NullFloat64
	if fraction != nil {
		fracVal = sql.NullFloat64{Float64: *fraction, Valid: true}
	}
	if position != nil {
		posVal = sql.NullFloat64{Float64: *position, Valid: true}
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET observation_fraction = COALESCE(?, observation_fraction),
	observation_position = COALESCE(?, observation_position),
	observation_note = ?, observation_at = ?, updated_at = ?
WHERE id = ?`, fracVal, posVal, note, formatTime(observedAt), formatTime(time.Now()), taskID)
		return err
	})
}

// MarkTaskConfirmed 写入平台独立核验确认完成事实。
func (s *Store) MarkTaskConfirmed(ctx context.Context, taskID, checkStatus, checkNote string, checkedAt time.Time) error {
	one := 1.0
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET status = 'confirmed',
	observation_fraction = COALESCE(observation_fraction, ?),
	platform_check_status = ?, platform_check_note = ?, platform_checked_at = ?,
	next_retry_at = NULL, last_error_code = '', last_error_class = '', last_error_detail = '',
	updated_at = ?
WHERE id = ?`, one, checkStatus, checkNote, formatTime(checkedAt), formatTime(time.Now()), taskID)
		return err
	})
}

// MarkTaskStatus 更新任务最终或重试状态（pending/verifying/attention/closed/unsupported）。
func (s *Store) MarkTaskStatus(ctx context.Context, taskID, status, errCode, errClass, errDetail string, nextRetryAt *time.Time, checkStatus, checkNote string, checkedAt *time.Time) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET status = ?, last_error_code = ?, last_error_class = ?, last_error_detail = ?,
	next_retry_at = ?,
	platform_check_status = CASE WHEN ? != '' THEN ? ELSE platform_check_status END,
	platform_check_note = CASE WHEN ? != '' THEN ? ELSE platform_check_note END,
	platform_checked_at = COALESCE(?, platform_checked_at),
	updated_at = ?
WHERE id = ?`,
			status, errCode, errClass, errDetail, formatOptionalTime(nextRetryAt),
			checkStatus, checkStatus, checkNote, checkNote, formatOptionalTime(checkedAt),
			formatTime(time.Now()), taskID)
		return err
	})
}

// RescheduleTask 手动重新调度单个任务；recheckAnswer=true 时推进显式答案重查代次（最多 3 代）。
func (s *Store) RescheduleTask(ctx context.Context, taskID string, recheckAnswer bool) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var hasSubmitted int
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM quiz_runs WHERE task_id = ? AND state IN ('submitting','submitted','submission_unknown')`, taskID).Scan(&hasSubmitted); err != nil {
			return err
		}
		targetStatus := "pending"
		if hasSubmitted > 0 {
			// 已经最终提交过的试卷绝不重复提交，只转入平台核验。
			targetStatus = "verifying"
		}
		if recheckAnswer && hasSubmitted == 0 {
			_, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET status = ?, next_retry_at = NULL, attempts = 0,
	answer_retry_gen = CASE WHEN answer_retry_gen < 3 THEN answer_retry_gen + 1 ELSE answer_retry_gen END,
	last_error_code = '', last_error_class = '', last_error_detail = '',
	updated_at = ?
WHERE id = ? AND status != 'running'`, targetStatus, formatTime(time.Now()), taskID)
			return err
		}
		_, err := tx.ExecContext(ctx, `
UPDATE plan_tasks
SET status = ?, next_retry_at = NULL, attempts = 0,
	last_error_code = '', last_error_class = '', last_error_detail = '',
	updated_at = ?
WHERE id = ? AND status != 'running'`, targetStatus, formatTime(time.Now()), taskID)
		return err
	})
}

// MaybeCompletePlan 检查计划下是否全部任务均已结束（无 pending/running/verifying/attention），若是则自动标记 completed。
func (s *Store) MaybeCompletePlan(ctx context.Context, planID string) (bool, error) {
	var remaining int
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM plan_tasks
WHERE plan_id = ? AND status IN ('pending','running','verifying','attention')`, planID).Scan(&remaining); err != nil {
		return false, err
	}
	if remaining > 0 {
		return false, nil
	}
	var updated bool
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
UPDATE plans SET status = 'completed', updated_at = ?
WHERE id = ? AND status = 'running'`, formatTime(time.Now()), planID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		updated = n > 0
		return nil
	})
	return updated, err
}

// PrepareQuizRun 为任务与试卷指纹准备或读取持久化的测验运行记录。
func (s *Store) PrepareQuizRun(ctx context.Context, taskID, fingerprint string, totalQuestions int) (QuizRun, error) {
	now := time.Now().UTC()
	var run QuizRun
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var queryIDsRaw, createdAt, updatedAt string
		err := tx.QueryRowContext(ctx, `
SELECT id, task_id, fingerprint, state, total_questions, answered_questions, query_ids_json, answers_json, created_at, updated_at
FROM quiz_runs WHERE task_id = ? AND fingerprint = ?`, taskID, fingerprint).Scan(
			&run.ID, &run.TaskID, &run.Fingerprint, &run.State,
			&run.TotalQuestions, &run.AnsweredQuestions, &queryIDsRaw, &run.AnswersJSON, &createdAt, &updatedAt,
		)
		if err == nil {
			_ = json.Unmarshal([]byte(queryIDsRaw), &run.QueryIDs)
			run.CreatedAt = parseTime(createdAt)
			run.UpdatedAt = parseTime(updatedAt)
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		run = QuizRun{
			ID:             crypto.NewID(),
			TaskID:         taskID,
			Fingerprint:    fingerprint,
			State:          "querying",
			TotalQuestions: totalQuestions,
			QueryIDs:       []string{},
			AnswersJSON:    "[]",
			CreatedAt:      now,
			UpdatedAt:      now,
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO quiz_runs(id, task_id, fingerprint, state, total_questions, answered_questions, query_ids_json, answers_json, created_at, updated_at)
VALUES(?, ?, ?, ?, ?, 0, '[]', '[]', ?, ?)`,
			run.ID, run.TaskID, run.Fingerprint, run.State, run.TotalQuestions, formatTime(now), formatTime(now))
		return err
	})
	return run, err
}

// RecordQuizAnswerProgress 记录单题已获取并映射完成的进度与查询 ID。
func (s *Store) RecordQuizAnswerProgress(ctx context.Context, runID, queryID string, answeredCount int) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var raw string
		if err := tx.QueryRowContext(ctx, `SELECT query_ids_json FROM quiz_runs WHERE id = ?`, runID).Scan(&raw); err != nil {
			return err
		}
		var ids []string
		_ = json.Unmarshal([]byte(raw), &ids)
		ids = append(ids, queryID)
		encoded, _ := json.Marshal(ids)
		_, err := tx.ExecContext(ctx, `
UPDATE quiz_runs SET answered_questions = ?, query_ids_json = ?, updated_at = ? WHERE id = ?`,
			answeredCount, string(encoded), formatTime(time.Now()), runID)
		return err
	})
}

// BeginQuizSubmission 在真正向学习通 POST 提交前将状态原子切换为 submitting。
func (s *Store) BeginQuizSubmission(ctx context.Context, runID string, answers any) error {
	encoded, err := json.Marshal(answers)
	if err != nil {
		return err
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
UPDATE quiz_runs SET state = 'submitting', answers_json = ?, updated_at = ?
WHERE id = ? AND state = 'querying'`, string(encoded), formatTime(time.Now()), runID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return errors.New("测验提交状态冲突，禁止重复提交")
		}
		return nil
	})
}

// FinishQuizSubmission 保存最终提交后的状态（submitted / submission_unknown / querying）。
func (s *Store) FinishQuizSubmission(ctx context.Context, runID, state string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE quiz_runs SET state = ?, updated_at = ? WHERE id = ?`,
			state, formatTime(time.Now()), runID)
		return err
	})
}

// DashboardStats 汇总总览页面需要的全局实时统计指标。
type DashboardStats struct {
	AccountsTotal   int   `json:"accounts_total"`
	AccountsActive  int   `json:"accounts_active"`
	CoursesTotal    int   `json:"courses_total"`
	PlansRunning    int   `json:"plans_running"`
	TasksPending    int   `json:"tasks_pending"`
	TasksRunning    int   `json:"tasks_running"`
	TasksConfirmed  int   `json:"tasks_confirmed"`
	TasksAttention  int   `json:"tasks_attention"`
	TasksClosed     int   `json:"tasks_closed"`
	TikuQueries     int64 `json:"tiku_queries"`
	TikuCacheHits   int64 `json:"tiku_cache_hits"`
	TikuTotalTokens int64 `json:"tiku_total_tokens"`
}

// GetDashboardStats 一次性汇总全局统计。
func (s *Store) GetDashboardStats(ctx context.Context) (DashboardStats, error) {
	var st DashboardStats
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0) FROM accounts`).
		Scan(&st.AccountsTotal, &st.AccountsActive)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM courses`).Scan(&st.CoursesTotal)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM plans WHERE status = 'running'`).Scan(&st.PlansRunning)

	rows, err := s.db.QueryContext(ctx, `
SELECT t.status, COUNT(*) FROM plan_tasks t
JOIN plans p ON p.id = t.plan_id
WHERE p.status != 'archived'
GROUP BY t.status`)
	if err == nil {
		for rows.Next() {
			var status string
			var cnt int
			if rows.Scan(&status, &cnt) == nil {
				switch status {
				case "pending":
					st.TasksPending += cnt
				case "running", "verifying":
					st.TasksRunning += cnt
				case "confirmed":
					st.TasksConfirmed += cnt
				case "attention":
					st.TasksAttention += cnt
				case "closed":
					st.TasksClosed += cnt
				}
			}
		}
		rows.Close()
	}

	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN cache_hit = 1 THEN 1 ELSE 0 END), 0) FROM tiku_queries`).
		Scan(&st.TikuQueries, &st.TikuCacheHits)
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(COALESCE(total_tokens, 0)), 0) FROM tiku_model_calls`).
		Scan(&st.TikuTotalTokens)
	return st, nil
}
