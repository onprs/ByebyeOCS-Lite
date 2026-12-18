package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
)

// Course 表示一门已同步的学习通课程。
type Course struct {
	ID                 string     `json:"id"`
	AccountID          string     `json:"account_id"`
	ExternalCourseID   string     `json:"external_course_id"`
	ExternalClassID    string     `json:"external_class_id"`
	CPI                string     `json:"cpi"`
	Title              string     `json:"title"`
	Teacher            string     `json:"teacher"`
	Term               string     `json:"term"`
	PlatformState      string     `json:"platform_state"`
	HasCover           bool       `json:"has_cover"`
	PlatformModifiedAt int64      `json:"platform_modified_at"`
	TotalTasks         int        `json:"total_tasks"`
	CompletedTasks     int        `json:"completed_tasks"`
	SyncedAt           *time.Time `json:"synced_at,omitempty"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// Chapter 表示课程目录节点（含分组节点和关闭状态）。
type Chapter struct {
	ID               string       `json:"id"`
	CourseID         string       `json:"course_id"`
	ExternalID       string       `json:"external_id"`
	ParentExternalID string       `json:"parent_external_id"`
	Number           string       `json:"number"`
	IsGroup          bool         `json:"is_group"`
	Closed           bool         `json:"closed"`
	Title            string       `json:"title"`
	SortOrder        int          `json:"sort_order"`
	Attachments      []Attachment `json:"attachments,omitempty"`
}

// Attachment 表示章节下的任务点或普通资料附件。
type Attachment struct {
	ID                string     `json:"id"`
	CourseID          string     `json:"course_id"`
	ChapterExternalID string     `json:"chapter_external_id"`
	CardIndex         int        `json:"card_index"`
	ObjectID          string     `json:"object_id"`
	TaskPointID       string     `json:"task_point_id"`
	Kind              string     `json:"kind"`
	Title             string     `json:"title"`
	DurationSeconds   float64    `json:"duration_seconds"`
	PlayedSeconds     float64    `json:"played_seconds"`
	Passed            bool       `json:"passed"`
	PassedKnown       bool       `json:"passed_known"`
	PlatformClosed    bool       `json:"platform_closed"`
	SortOrder         int        `json:"sort_order"`
	ProgressCheckedAt *time.Time `json:"progress_checked_at,omitempty"`
}

// UpsertCourseSummaries 批量保存课程列表概要，保留已有章节和封面。
func (s *Store) UpsertCourseSummaries(ctx context.Context, accountID string, items []chaoxing.PlatformCourse) ([]Course, error) {
	now := time.Now().UTC()
	out := make([]Course, 0, len(items))
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		for _, item := range items {
			state := item.PlatformState
			if state == "" {
				state = "active"
			}
			var existingID string
			err := tx.QueryRowContext(ctx, `
SELECT id FROM courses WHERE account_id = ? AND external_course_id = ? AND external_class_id = ?`,
				accountID, item.ExternalCourseID, item.ExternalClassID).Scan(&existingID)
			if err == nil {
				_, err = tx.ExecContext(ctx, `
UPDATE courses SET cpi = ?, title = ?, teacher = ?, term = ?, platform_state = ?, updated_at = ?
WHERE id = ?`,
					item.CPI, item.Title, item.Teacher, item.Term, state, formatTime(now), existingID)
				if err != nil {
					return err
				}
				out = append(out, Course{
					ID: existingID, AccountID: accountID,
					ExternalCourseID: item.ExternalCourseID, ExternalClassID: item.ExternalClassID,
					CPI: item.CPI, Title: item.Title, Teacher: item.Teacher, Term: item.Term,
					PlatformState: state, UpdatedAt: now,
				})
				continue
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			id := crypto.NewID()
			_, err = tx.ExecContext(ctx, `
INSERT INTO courses(
	id, account_id, external_course_id, external_class_id, cpi,
	title, teacher, term, platform_state, updated_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				id, accountID, item.ExternalCourseID, item.ExternalClassID, item.CPI,
				item.Title, item.Teacher, item.Term, state, formatTime(now))
			if err != nil {
				return err
			}
			out = append(out, Course{
				ID: id, AccountID: accountID,
				ExternalCourseID: item.ExternalCourseID, ExternalClassID: item.ExternalClassID,
				CPI: item.CPI, Title: item.Title, Teacher: item.Teacher, Term: item.Term,
				PlatformState: state, UpdatedAt: now,
			})
		}
		return nil
	})
	return out, err
}

// SaveCourseCover 写入已安全重编码的课程封面 JPEG。
func (s *Store) SaveCourseCover(ctx context.Context, courseID string, jpegBytes []byte) error {
	if len(jpegBytes) == 0 {
		return nil
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE courses SET cover_jpeg = ? WHERE id = ?`, jpegBytes, courseID)
		return err
	})
}

// GetCourseCover 读取课程封面 JPEG 字节流。
func (s *Store) GetCourseCover(ctx context.Context, courseID string) ([]byte, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT cover_jpeg FROM courses WHERE id = ?`, courseID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return data, err
}

// LoadCourseStructureHint 读取上一次同步的结构指纹，用于增量加速 DiscoverCourseWithHint。
func (s *Store) LoadCourseStructureHint(ctx context.Context, courseID string) (chaoxing.CourseStructureHint, error) {
	var modifiedAt int64
	if err := s.db.QueryRowContext(ctx, `SELECT platform_modified_at FROM courses WHERE id = ?`, courseID).Scan(&modifiedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return chaoxing.CourseStructureHint{}, nil
		}
		return chaoxing.CourseStructureHint{}, err
	}
	if modifiedAt <= 0 {
		return chaoxing.CourseStructureHint{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT external_id FROM chapters WHERE course_id = ? AND is_group = 0 AND closed = 0`, courseID)
	if err != nil {
		return chaoxing.CourseStructureHint{}, err
	}
	indexes := make(map[string][]int)
	for rows.Next() {
		var extID string
		if err := rows.Scan(&extID); err != nil {
			rows.Close()
			return chaoxing.CourseStructureHint{}, err
		}
		indexes[extID] = []int{}
	}
	rows.Close()

	attRows, err := s.db.QueryContext(ctx, `SELECT DISTINCT chapter_external_id, card_index FROM attachments WHERE course_id = ? ORDER BY chapter_external_id, card_index`, courseID)
	if err != nil {
		return chaoxing.CourseStructureHint{}, err
	}
	defer attRows.Close()
	for attRows.Next() {
		var chapID string
		var cardIdx int
		if err := attRows.Scan(&chapID, &cardIdx); err != nil {
			return chaoxing.CourseStructureHint{}, err
		}
		if _, ok := indexes[chapID]; ok {
			indexes[chapID] = append(indexes[chapID], cardIdx)
		}
	}
	return chaoxing.CourseStructureHint{
		ModifiedAt: modifiedAt,
		Indexes:    indexes,
	}, attRows.Err()
}

// SaveCourseSnapshot 原子保存一门课的完整目录与附件快照。
// 会保留历史已知的 platform_closed 标记及关闭章节的原附件，不会用空快照覆盖已存在任务。
func (s *Store) SaveCourseSnapshot(ctx context.Context, courseID string, snapshot chaoxing.PlatformCourseSnapshot) error {
	now := time.Now().UTC()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		// 读取先前已标记为 platform_closed 的任务点，同步重建时不丢失关闭事实。
		closedMap := make(map[string]bool)
		prevRows, err := tx.QueryContext(ctx, `SELECT chapter_external_id, task_point_id, object_id FROM attachments WHERE course_id = ? AND platform_closed = 1`, courseID)
		if err != nil {
			return err
		}
		for prevRows.Next() {
			var chapID, tpID, objID string
			if err := prevRows.Scan(&chapID, &tpID, &objID); err != nil {
				prevRows.Close()
				return err
			}
			closedMap[chapID+"|"+tpID+"|"+objID] = true
		}
		prevRows.Close()

		// 保留被标记为关闭章节的既有附件（学习通关闭章节不返回隐藏卡片）。
		closedChapterAtts := make(map[string][]Attachment)
		for _, ch := range snapshot.Chapters {
			if ch.Closed && len(ch.Attachments) == 0 {
				arows, err := tx.QueryContext(ctx, `
SELECT chapter_external_id, card_index, object_id, task_point_id, kind, title,
	duration_seconds, played_seconds, passed, passed_known, platform_closed, sort_order, progress_checked_at
FROM attachments WHERE course_id = ? AND chapter_external_id = ? ORDER BY sort_order`, courseID, ch.ExternalID)
				if err != nil {
					return err
				}
				var list []Attachment
				for arows.Next() {
					var a Attachment
					var passed, passedKnown, pClosed int
					var checkedAt sql.NullString
					if err := arows.Scan(&a.ChapterExternalID, &a.CardIndex, &a.ObjectID, &a.TaskPointID, &a.Kind, &a.Title,
						&a.DurationSeconds, &a.PlayedSeconds, &passed, &passedKnown, &pClosed, &a.SortOrder, &checkedAt); err != nil {
						arows.Close()
						return err
					}
					a.Passed = passed == 1
					a.PassedKnown = passedKnown == 1
					a.PlatformClosed = pClosed == 1
					a.ProgressCheckedAt = parseOptionalTime(checkedAt)
					list = append(list, a)
				}
				arows.Close()
				if len(list) > 0 {
					closedChapterAtts[ch.ExternalID] = list
				}
			}
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE course_id = ?`, courseID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM chapters WHERE course_id = ?`, courseID); err != nil {
			return err
		}

		totalTasks := 0
		completedTasks := 0

		for _, ch := range snapshot.Chapters {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO chapters(id, course_id, external_id, parent_external_id, number, is_group, closed, title, sort_order)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				crypto.NewID(), courseID, ch.ExternalID, ch.ParentExternalID, ch.Number,
				boolToInt(ch.IsGroup), boolToInt(ch.Closed), ch.Title, ch.SortOrder); err != nil {
				return err
			}

			if ch.Closed && len(ch.Attachments) == 0 {
				for _, prev := range closedChapterAtts[ch.ExternalID] {
					if _, err := tx.ExecContext(ctx, `
INSERT INTO attachments(
	id, course_id, chapter_external_id, card_index, object_id, task_point_id, kind, title,
	duration_seconds, played_seconds, passed, passed_known, platform_closed, sort_order, progress_checked_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
						crypto.NewID(), courseID, ch.ExternalID, prev.CardIndex, prev.ObjectID, prev.TaskPointID, prev.Kind, prev.Title,
						prev.DurationSeconds, prev.PlayedSeconds, boolToInt(prev.Passed), boolToInt(prev.PassedKnown),
						1, prev.SortOrder, formatOptionalTime(prev.ProgressCheckedAt)); err != nil {
						return err
					}
				}
				continue
			}

			for _, att := range ch.Attachments {
				pClosed := closedMap[ch.ExternalID+"|"+att.TaskPointID+"|"+att.ObjectID]
				if _, err := tx.ExecContext(ctx, `
INSERT INTO attachments(
	id, course_id, chapter_external_id, card_index, object_id, task_point_id, kind, title,
	duration_seconds, played_seconds, passed, passed_known, platform_closed, sort_order, progress_checked_at
) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					crypto.NewID(), courseID, ch.ExternalID, att.CardIndex, att.ObjectID, att.TaskPointID, att.Kind, att.Title,
					att.DurationSeconds, att.PlayedSeconds, boolToInt(att.Passed), boolToInt(att.PassedKnown),
					boolToInt(pClosed), att.SortOrder, formatOptionalTime(att.ProgressCheckedAt)); err != nil {
					return err
				}
				// 只有非关闭章节、带任务点编号且未标记平台关闭的附件才计入任务统计。
				if att.TaskPointID != "" && !ch.Closed && !pClosed {
					totalTasks++
					if att.PassedKnown && att.Passed {
						completedTasks++
					}
				}
			}
		}

		_, err = tx.ExecContext(ctx, `
UPDATE courses SET
	title = CASE WHEN ? != '' THEN ? ELSE title END,
	teacher = CASE WHEN ? != '' THEN ? ELSE teacher END,
	term = CASE WHEN ? != '' THEN ? ELSE term END,
	platform_modified_at = ?,
	total_tasks = ?,
	completed_tasks = ?,
	synced_at = ?,
	updated_at = ?
WHERE id = ?`,
			snapshot.Title, snapshot.Title,
			snapshot.Teacher, snapshot.Teacher,
			snapshot.Term, snapshot.Term,
			snapshot.PlatformModifiedAt,
			totalTasks, completedTasks,
			formatTime(now), formatTime(now), courseID)
		return err
	})
}

// MarkAttachmentPassed 更新快照中对应任务点的完成事实。
func (s *Store) MarkAttachmentPassed(ctx context.Context, courseID, chapterExtID, taskPointID, objectID string, passed bool, checkedAt time.Time) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE attachments
SET passed = ?, passed_known = 1, progress_checked_at = ?
WHERE course_id = ? AND chapter_external_id = ? AND task_point_id = ? AND object_id = ?`,
			boolToInt(passed), formatTime(checkedAt), courseID, chapterExtID, taskPointID, objectID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
UPDATE courses SET
	completed_tasks = (
		SELECT COUNT(*) FROM attachments a
		JOIN chapters ch ON ch.course_id = a.course_id AND ch.external_id = a.chapter_external_id
		WHERE a.course_id = courses.id AND a.task_point_id != '' AND ch.closed = 0 AND a.platform_closed = 0 AND a.passed_known = 1 AND a.passed = 1
	)
WHERE id = ?`, courseID)
		return err
	})
}

// MarkAttachmentPlatformClosed 标记某任务点在学习通侧已关闭。
func (s *Store) MarkAttachmentPlatformClosed(ctx context.Context, courseID, chapterExtID, taskPointID, objectID string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE attachments SET platform_closed = 1
WHERE course_id = ? AND chapter_external_id = ? AND task_point_id = ? AND object_id = ?`,
			courseID, chapterExtID, taskPointID, objectID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
UPDATE courses SET
	total_tasks = (
		SELECT COUNT(*) FROM attachments a
		JOIN chapters ch ON ch.course_id = a.course_id AND ch.external_id = a.chapter_external_id
		WHERE a.course_id = courses.id AND a.task_point_id != '' AND ch.closed = 0 AND a.platform_closed = 0
	),
	completed_tasks = (
		SELECT COUNT(*) FROM attachments a
		JOIN chapters ch ON ch.course_id = a.course_id AND ch.external_id = a.chapter_external_id
		WHERE a.course_id = courses.id AND a.task_point_id != '' AND ch.closed = 0 AND a.platform_closed = 0 AND a.passed_known = 1 AND a.passed = 1
	)
WHERE id = ?`, courseID)
		return err
	})
}

// ListCourses 列出指定账号（或全部账号）的课程。
func (s *Store) ListCourses(ctx context.Context, accountID string) ([]Course, error) {
	query := `
SELECT id, account_id, external_course_id, external_class_id, cpi, title, teacher, term,
	platform_state, CASE WHEN cover_jpeg IS NOT NULL AND length(cover_jpeg) > 0 THEN 1 ELSE 0 END,
	platform_modified_at, total_tasks, completed_tasks, synced_at, updated_at
FROM courses`
	args := []any{}
	if accountID != "" {
		query += ` WHERE account_id = ?`
		args = append(args, accountID)
	}
	query += ` ORDER BY CASE WHEN platform_state = 'closed' THEN 1 ELSE 0 END ASC, title ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]Course, 0)
	for rows.Next() {
		var c Course
		var hasCover int
		var syncedAt sql.NullString
		var updatedAt string
		if err := rows.Scan(
			&c.ID, &c.AccountID, &c.ExternalCourseID, &c.ExternalClassID, &c.CPI,
			&c.Title, &c.Teacher, &c.Term, &c.PlatformState, &hasCover,
			&c.PlatformModifiedAt, &c.TotalTasks, &c.CompletedTasks, &syncedAt, &updatedAt,
		); err != nil {
			return nil, err
		}
		c.HasCover = hasCover == 1
		c.SyncedAt = parseOptionalTime(syncedAt)
		c.UpdatedAt = parseTime(updatedAt)
		result = append(result, c)
	}
	return result, rows.Err()
}

// GetCourse 读取单门课程概要。
func (s *Store) GetCourse(ctx context.Context, courseID string) (*Course, error) {
	var c Course
	var hasCover int
	var syncedAt sql.NullString
	var updatedAt string
	err := s.db.QueryRowContext(ctx, `
SELECT id, account_id, external_course_id, external_class_id, cpi, title, teacher, term,
	platform_state, CASE WHEN cover_jpeg IS NOT NULL AND length(cover_jpeg) > 0 THEN 1 ELSE 0 END,
	platform_modified_at, total_tasks, completed_tasks, synced_at, updated_at
FROM courses WHERE id = ?`, courseID).Scan(
		&c.ID, &c.AccountID, &c.ExternalCourseID, &c.ExternalClassID, &c.CPI,
		&c.Title, &c.Teacher, &c.Term, &c.PlatformState, &hasCover,
		&c.PlatformModifiedAt, &c.TotalTasks, &c.CompletedTasks, &syncedAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.HasCover = hasCover == 1
	c.SyncedAt = parseOptionalTime(syncedAt)
	c.UpdatedAt = parseTime(updatedAt)
	return &c, nil
}

// ListCourseChapters 读取课程的多级目录节点及各章节下属附件。
func (s *Store) ListCourseChapters(ctx context.Context, courseID string) ([]Chapter, error) {
	cRows, err := s.db.QueryContext(ctx, `
SELECT id, course_id, external_id, parent_external_id, number, is_group, closed, title, sort_order
FROM chapters WHERE course_id = ? ORDER BY sort_order ASC`, courseID)
	if err != nil {
		return nil, err
	}
	chapters := make([]Chapter, 0)
	byExt := make(map[string]int)
	for cRows.Next() {
		var ch Chapter
		var isGroup, closed int
		if err := cRows.Scan(&ch.ID, &ch.CourseID, &ch.ExternalID, &ch.ParentExternalID, &ch.Number, &isGroup, &closed, &ch.Title, &ch.SortOrder); err != nil {
			cRows.Close()
			return nil, err
		}
		ch.IsGroup = isGroup == 1
		ch.Closed = closed == 1
		byExt[ch.ExternalID] = len(chapters)
		chapters = append(chapters, ch)
	}
	cRows.Close()
	if err := cRows.Err(); err != nil {
		return nil, err
	}

	aRows, err := s.db.QueryContext(ctx, `
SELECT id, course_id, chapter_external_id, card_index, object_id, task_point_id, kind, title,
	duration_seconds, played_seconds, passed, passed_known, platform_closed, sort_order, progress_checked_at
FROM attachments WHERE course_id = ? ORDER BY sort_order ASC`, courseID)
	if err != nil {
		return nil, err
	}
	defer aRows.Close()
	for aRows.Next() {
		var a Attachment
		var passed, passedKnown, pClosed int
		var checkedAt sql.NullString
		if err := aRows.Scan(
			&a.ID, &a.CourseID, &a.ChapterExternalID, &a.CardIndex, &a.ObjectID, &a.TaskPointID,
			&a.Kind, &a.Title, &a.DurationSeconds, &a.PlayedSeconds, &passed, &passedKnown,
			&pClosed, &a.SortOrder, &checkedAt,
		); err != nil {
			return nil, err
		}
		a.Passed = passed == 1
		a.PassedKnown = passedKnown == 1
		a.PlatformClosed = pClosed == 1
		a.ProgressCheckedAt = parseOptionalTime(checkedAt)
		if idx, ok := byExt[a.ChapterExternalID]; ok {
			chapters[idx].Attachments = append(chapters[idx].Attachments, a)
		}
	}
	return chapters, aRows.Err()
}

// ResourceCache 实现 chaoxing.CourseResourceCache（内存 + SQLite 双层缓存），
// 仅缓存共享的章节卡片页码目录，绝不缓存个人学习状态或会话。
type ResourceCache struct {
	store *Store
	mu    sync.RWMutex
	mem   map[string]cachedIndexes
}

type cachedIndexes struct {
	indexes []int
	expires time.Time
}

const maxMemResourceCache = 4096

// NewResourceCache 创建带内存热路径的章节卡片页码缓存。
func (s *Store) NewResourceCache() *ResourceCache {
	return &ResourceCache{
		store: s,
		mem:   make(map[string]cachedIndexes),
	}
}

func (c *ResourceCache) LoadCardIndexes(ctx context.Context, key string) ([]int, time.Time, bool) {
	now := time.Now().UTC()
	c.mu.RLock()
	if item, ok := c.mem[key]; ok {
		c.mu.RUnlock()
		if now.Before(item.expires) {
			copied := append([]int(nil), item.indexes...)
			return copied, item.expires, true
		}
		return nil, time.Time{}, false
	}
	c.mu.RUnlock()

	var raw, expStr string
	err := c.store.db.QueryRowContext(ctx, `SELECT indexes_json, expires_at FROM resource_cache WHERE cache_key = ?`, key).Scan(&raw, &expStr)
	if err != nil {
		return nil, time.Time{}, false
	}
	exp := parseTime(expStr)
	if !now.Before(exp) {
		return nil, time.Time{}, false
	}
	var indexes []int
	if err := json.Unmarshal([]byte(raw), &indexes); err != nil {
		return nil, time.Time{}, false
	}
	c.putMem(key, indexes, exp)
	return append([]int(nil), indexes...), exp, true
}

func (c *ResourceCache) StoreCardIndexes(ctx context.Context, key string, indexes []int, expires time.Time) {
	c.putMem(key, indexes, expires)
	raw, err := json.Marshal(indexes)
	if err != nil {
		return
	}
	_ = c.store.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO resource_cache(cache_key, indexes_json, expires_at) VALUES(?, ?, ?)
ON CONFLICT(cache_key) DO UPDATE SET indexes_json = excluded.indexes_json, expires_at = excluded.expires_at`,
			key, string(raw), formatTime(expires))
		return err
	})
}

func (c *ResourceCache) putMem(key string, indexes []int, expires time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.mem) >= maxMemResourceCache {
		now := time.Now().UTC()
		for k, v := range c.mem {
			if !now.Before(v.expires) {
				delete(c.mem, k)
			}
		}
		if len(c.mem) >= maxMemResourceCache {
			// 随机淘汰约 1/4 保持有界内存
			removed := 0
			for k := range c.mem {
				delete(c.mem, k)
				removed++
				if removed >= maxMemResourceCache/4 {
					break
				}
			}
		}
	}
	c.mem[key] = cachedIndexes{
		indexes: append([]int(nil), indexes...),
		expires: expires,
	}
}
