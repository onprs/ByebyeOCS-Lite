package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	tiku "github.com/onprs/ByebyeOCS-Tiku"
)

func TestStoreTikuCacheInvalidationAndRebuild(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer st.Close()

	ts := st.TikuStore()
	now := time.Now().UTC()

	// 写入音频转写与精确答案缓存
	if err := ts.PutAudioTranscription(ctx, tiku.AudioTranscription{
		ID:              "tr-1",
		CacheKey:        "audio-key-1",
		Scope:           "shared",
		ScopeKeyHash:    "scope-h",
		AudioDigest:     "digest-a1",
		ModelID:         "whisper-1",
		PromptVersion:   "p1",
		Transcript:      "hello world",
		SourceRequestID: "req-1",
		ExpiresAt:       now.Add(24 * time.Hour),
	}); err != nil {
		t.Fatalf("写入音频转写失败: %v", err)
	}

	entryID, inserted, err := ts.PutCache(ctx, tiku.CacheEntry{
		ID:                   "cache-1",
		CacheKey:             "q-key-1",
		OfferingID:           "gpt-4o",
		PromptVersion:        "p1",
		NormalizationVersion: "n1",
		Scope:                "shared",
		ScopeKeyHash:         "scope-h",
		QuestionTitle:        "测试题目",
		QuestionType:         "single",
		AudioDigests:         []string{"digest-a1"},
		Answer:               "A",
		SourceRequestID:      "req-1",
		ExpiresAt:            now.Add(24 * time.Hour),
	})
	if err != nil || !inserted || entryID != "cache-1" {
		t.Fatalf("写入缓存异常: id=%s inserted=%v err=%v", entryID, inserted, err)
	}

	// 失效缓存应当同时级联失效对应音频转写
	invID, ok, err := ts.InvalidateCache(ctx, "cache-1", "", "wrong_answer", "admin")
	if err != nil || !ok || invID != "cache-1" {
		t.Fatalf("失效缓存失败: id=%s ok=%v err=%v", invID, ok, err)
	}
	if hit, _ := ts.LookupCache(ctx, "q-key-1", now); hit != nil {
		t.Fatal("失效后的缓存不应继续命中")
	}
	if tr, _ := ts.LookupAudioTranscription(ctx, "audio-key-1", now); tr != nil {
		t.Fatal("缓存失效后关联音频转写应当一并失效")
	}

	// 同一 cache_key 失效后应允许重新写入新缓存
	newID, inserted2, err := ts.PutCache(ctx, tiku.CacheEntry{
		ID:                   "cache-2",
		CacheKey:             "q-key-1",
		OfferingID:           "gpt-4o",
		PromptVersion:        "p1",
		NormalizationVersion: "n1",
		Scope:                "shared",
		ScopeKeyHash:         "scope-h",
		QuestionTitle:        "测试题目",
		QuestionType:         "single",
		Answer:               "B",
		SourceRequestID:      "req-2",
		ExpiresAt:            now.Add(24 * time.Hour),
	})
	if err != nil || !inserted2 || newID != "cache-2" {
		t.Fatalf("失效后重建缓存失败: id=%s inserted=%v err=%v", newID, inserted2, err)
	}
	hit, err := ts.LookupCache(ctx, "q-key-1", now)
	if err != nil || hit == nil || hit.Answer != "B" {
		t.Fatalf("重建缓存未生效: %+v / %v", hit, err)
	}
}

func TestRecoverRunningTasksOnBootProtectsSubmittedQuiz(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "recover.db"))
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer st.Close()

	acc, err := st.UpsertAccount(ctx, Account{
		ID:                "acc-1",
		Subject:           "uid-1",
		DisplayName:       "测试用户",
		SessionCiphertext: []byte("cipher"),
		SessionExpiresAt:  time.Now().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("创建账号失败: %v", err)
	}

	_, err = st.CreatePlan(ctx, Plan{
		ID:        "plan-1",
		AccountID: acc.ID,
		Name:      "恢复测试计划",
		Status:    "running",
	}, []PlanTask{
		{
			ID: "task-video", CourseID: "c1", ExternalCourseID: "1", ExternalClassID: "2", CPI: "3",
			ChapterExternalID: "ch1", ObjectID: "obj1", TaskPointID: "tp1", TaskKey: "k-video",
			Kind: "video", Title: "视频1", Status: "running",
		},
		{
			ID: "task-quiz", CourseID: "c1", ExternalCourseID: "1", ExternalClassID: "2", CPI: "3",
			ChapterExternalID: "ch1", ObjectID: "obj2", TaskPointID: "tp2", TaskKey: "k-quiz",
			Kind: "quiz", Title: "测验1", Status: "running",
		},
	})
	if err != nil {
		t.Fatalf("创建计划失败: %v", err)
	}

	run, err := st.PrepareQuizRun(ctx, "task-quiz", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 2)
	if err != nil {
		t.Fatalf("准备测验记录失败: %v", err)
	}
	if err := st.BeginQuizSubmission(ctx, run.ID, []string{"A", "B"}); err != nil {
		t.Fatalf("标记 submitting 失败: %v", err)
	}

	recovered, err := st.RecoverRunningTasksOnBoot(ctx)
	if err != nil || recovered != 2 {
		t.Fatalf("启动恢复异常: recovered=%d err=%v", recovered, err)
	}

	videoTask, _ := st.GetPlanTask(ctx, "task-video")
	quizTask, _ := st.GetPlanTask(ctx, "task-quiz")
	if videoTask.Status != "pending" {
		t.Fatalf("中断的视频任务应回退为 pending，实际: %s", videoTask.Status)
	}
	if quizTask.Status != "verifying" {
		t.Fatalf("已进入提交阶段的测验任务必须转为 verifying 防止重提，实际: %s", quizTask.Status)
	}
}

func TestOpenWithSpecialCharsPathAndMissingPlanReturnsErrNoRows(t *testing.T) {
	ctx := context.Background()
	specialDir := filepath.Join(t.TempDir(), "dir with space #1?2")
	st, err := Open(filepath.Join(specialDir, "lite#test.db"))
	if err != nil {
		t.Fatalf("打开含特殊字符路径数据库失败: %v", err)
	}
	defer st.Close()

	if err := st.UpdatePlanStatus(ctx, "non-existent-plan", "paused"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("更新不存在计划状态应返回 sql.ErrNoRows，实际: %v", err)
	}
	if err := st.UpdatePlanQuizConfig(ctx, "non-existent-plan", true, "m1", "cache_first"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("更新不存在计划测验配置应返回 sql.ErrNoRows，实际: %v", err)
	}
}
