package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/accounts"
	"github.com/onprs/ByebyeOCS-Lite/internal/config"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/events"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
	"github.com/onprs/ByebyeOCS-Lite/internal/tikumgr"
	"github.com/onprs/ByebyeOCS-Tiku/tikutest"
)

type fakePlatform struct {
	mu           sync.Mutex
	confirmed    map[string]bool
	closed       map[string]bool
	submitCounts map[string]int
	reqCount     atomic.Int64
}

func newFakePlatform() *fakePlatform {
	return &fakePlatform{
		confirmed:    make(map[string]bool),
		closed:       make(map[string]bool),
		submitCounts: make(map[string]int),
	}
}

func (f *fakePlatform) BeginWorkSession(ctx context.Context, _ []byte) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

func (f *fakePlatform) CheckTask(_ context.Context, _ []byte, ref chaoxing.PlatformTaskRef) (chaoxing.PlatformCheck, error) {
	f.reqCount.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed[ref.TaskPointID] {
		return chaoxing.PlatformCheck{Status: chaoxing.CheckUnknown}, chaoxing.Fail(chaoxing.FailurePlatformClosed, "测验已截止关闭")
	}
	if f.confirmed[ref.TaskPointID] {
		return chaoxing.PlatformCheck{Status: chaoxing.CheckConfirmed, Passed: true, CheckedAt: time.Now().UTC()}, nil
	}
	return chaoxing.PlatformCheck{Status: chaoxing.CheckUnconfirmed, CheckedAt: time.Now().UTC()}, nil
}

func (f *fakePlatform) Verify(ctx context.Context, req chaoxing.VerificationRequest) (chaoxing.PlatformCheck, error) {
	return f.CheckTask(ctx, req.Session, req.Task)
}

func (f *fakePlatform) ReadWork(_ context.Context, _ []byte, ref chaoxing.PlatformTaskRef) (chaoxing.WorkSheet, error) {
	f.reqCount.Add(1)
	fp := sha256.Sum256([]byte("sheet-" + ref.TaskPointID))
	return chaoxing.WorkSheet{
		Fingerprint: hex.EncodeToString(fp[:]),
		Submitted:   false,
		Questions: []chaoxing.WorkQuestion{
			{
				ID:    "q-1",
				Type:  "single",
				Title: "Go 语言发布于哪一年？",
				Options: []chaoxing.WorkOption{
					{Label: "A", Value: "A", Text: "2009"},
					{Label: "B", Value: "B", Text: "2015"},
				},
			},
		},
	}, nil
}

func (f *fakePlatform) SubmitWork(ctx context.Context, _ []byte, ref chaoxing.PlatformTaskRef, _ string, answers []chaoxing.WorkAnswer, beforePost func(context.Context) error) (chaoxing.WorkSubmission, error) {
	f.reqCount.Add(1)
	if beforePost != nil {
		if err := beforePost(ctx); err != nil {
			return chaoxing.WorkSubmission{}, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submitCounts[ref.TaskPointID]++
	if len(answers) == 1 && len(answers[0].Values) == 1 && answers[0].Values[0] == "A" {
		f.confirmed[ref.TaskPointID] = true
		return chaoxing.WorkSubmission{Accepted: true}, nil
	}
	return chaoxing.WorkSubmission{}, chaoxing.Fail(chaoxing.FailurePermanent, "答案不匹配")
}

func (f *fakePlatform) CurrentRequestInterval() time.Duration { return 100 * time.Millisecond }
func (f *fakePlatform) CurrentRequestThrottles() int64        { return 0 }
func (f *fakePlatform) CurrentRequestCount() int64            { return f.reqCount.Load() }

type fakeMediaExecutor struct {
	platform *fakePlatform
	execs    atomic.Int64
}

func (e *fakeMediaExecutor) Capabilities() chaoxing.ExecutorCapabilities {
	return chaoxing.ExecutorCapabilities{
		Name:      "fake-http",
		Enabled:   true,
		TaskKinds: []string{"video", "audio", "document"},
	}
}

func (e *fakeMediaExecutor) Execute(ctx context.Context, req chaoxing.ExecutionRequest) (chaoxing.ExecutionResult, error) {
	e.execs.Add(1)
	if req.ReportObservation != nil {
		half := 0.5
		_ = req.ReportObservation(ctx, chaoxing.Observation{Fraction: &half, Source: "fake", ObservedAt: time.Now().UTC(), Note: "播放中 50%"})
	}
	e.platform.mu.Lock()
	e.platform.confirmed[req.Task.TaskPointID] = true
	e.platform.mu.Unlock()

	one := 1.0
	res := chaoxing.ExecutionResult{
		Completed: true,
		Observation: chaoxing.Observation{
			Fraction:   &one,
			Source:     "fake",
			ObservedAt: time.Now().UTC(),
			Note:       "上报完成",
		},
	}
	if req.TaskKind == "document" {
		res.PlatformCompletion = &chaoxing.PlatformCheck{
			Status:    chaoxing.CheckConfirmed,
			Passed:    true,
			CheckedAt: time.Now().UTC(),
			Source:    "chaoxing.document",
			Note:      "考核点已经完成",
		}
	}
	return res, nil
}

func TestSchedulerEndToEndMediaQuizAndClosedTasks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "sched.db"))
	if err != nil {
		t.Fatalf("打开 SQLite 失败: %v", err)
	}
	defer st.Close()

	key, _ := crypto.LoadOrCreateMasterKey(filepath.Join(dir, "master.key"))
	cipher, _ := crypto.NewCipher(key)
	cfg := config.Defaults()
	cfg.Tiku.AllowLoopbackUpstreams = true
	pacing, err := NewRuntimeController(ctx, st, cfg)
	if err != nil {
		t.Fatalf("初始化 pacing 失败: %v", err)
	}
	bus := events.NewBus()

	// 准备题库夹具与模型
	upstream := tikutest.NewFakeUpstream(t, func(_ tikutest.ChatRequest) tikutest.ChatReply {
		return tikutest.ChatReply{Content: "<answer>A</answer>", PromptTokens: 40, CompletionTokens: 8, TotalTokens: 48}
	})
	tikuMgr, err := tikumgr.NewManager(ctx, st, cipher, cfg.Tiku, pacing, tikumgr.Options{Client: upstream.NewClient(t)})
	if err != nil {
		t.Fatalf("初始化题库失败: %v", err)
	}
	_, err = tikuMgr.SaveModel(ctx, tikumgr.SaveModelInput{
		ID: "test-llm", DisplayName: "测试模型", Protocol: "openai-chat",
		BaseURL: upstream.BaseURL, Model: "gpt-4o", APIKey: "sk-test", MaxOutputTokens: 1024,
	})
	if err != nil {
		t.Fatalf("保存模型失败: %v", err)
	}

	// 准备托管账号与课程快照（1个视频、1个文档、1个自动测验、1个平台已关闭测验）
	sessionCT, _ := cipher.Encrypt([]byte(`{"cookies":[]}`), "account-session:uid-100")
	acc, err := st.UpsertAccount(ctx, store.Account{
		ID: "acc-1", Subject: "uid-100", DisplayName: "测试同学",
		SessionCiphertext: sessionCT, SessionExpiresAt: time.Now().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("创建账号失败: %v", err)
	}
	courses, err := st.UpsertCourseSummaries(ctx, acc.ID, []chaoxing.PlatformCourse{
		{ExternalCourseID: "1001", ExternalClassID: "2001", CPI: "3001", Title: "Go 并发实践", PlatformState: "active"},
	})
	if err != nil || len(courses) != 1 {
		t.Fatalf("创建课程失败: %v", err)
	}
	if err := st.SaveCourseSnapshot(ctx, courses[0].ID, chaoxing.PlatformCourseSnapshot{
		Title: "Go 并发实践",
		Chapters: []chaoxing.PlatformChapter{
			{
				ExternalID: "ch-1", Title: "第一章", SortOrder: 1,
				Attachments: []chaoxing.PlatformAttachment{
					{CardIndex: 0, ObjectID: "obj-v1", TaskPointID: "tp-video", Kind: "video", Title: "导学视频", DurationSeconds: 120, SortOrder: 1},
					{CardIndex: 0, ObjectID: "obj-d1", TaskPointID: "tp-doc", Kind: "document", Title: "课程讲义", SortOrder: 2},
					{CardIndex: 0, ObjectID: "obj-q1", TaskPointID: "tp-quiz", Kind: "quiz", Title: "章节测验", SortOrder: 3},
					{CardIndex: 0, ObjectID: "obj-q2", TaskPointID: "tp-closed", Kind: "quiz", Title: "已截止测验", SortOrder: 4},
				},
			},
		},
	}); err != nil {
		t.Fatalf("保存快照失败: %v", err)
	}

	plat := newFakePlatform()
	plat.closed["tp-closed"] = true
	mediaExec := &fakeMediaExecutor{platform: plat}
	accSvc := accounts.NewService(st, cipher, nil, nil, bus, nil)
	sched := NewScheduler(st, accSvc, plat, mediaExec, tikuMgr, pacing, bus)

	if err := sched.Start(ctx); err != nil {
		t.Fatalf("启动调度器失败: %v", err)
	}
	defer sched.Stop(3 * time.Second)

	plan, err := sched.CreatePlan(ctx, CreatePlanInput{
		AccountID:   acc.ID,
		Name:        "端到端测试计划",
		Scope:       store.PlanScope{CourseIDs: []string{courses[0].ID}, TaskKinds: []string{"video", "document", "quiz"}},
		QuizEnabled: true,
		QuizModelID: "test-llm",
		QuizMode:    "cache_first",
		AutoStart:   true,
	})
	if err != nil {
		t.Fatalf("创建计划失败: %v", err)
	}

	// 等待计划自动完成
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		p, err := st.GetPlan(ctx, plan.ID)
		if err == nil && p != nil && p.Status == "completed" {
			if p.Progress.Confirmed != 3 || p.Progress.Closed != 1 {
				t.Fatalf("完成计数不符预期: %+v", p.Progress)
			}
			if plat.submitCounts["tp-quiz"] != 1 {
				t.Fatalf("测验应当只提交恰好 1 次，实际: %d", plat.submitCounts["tp-quiz"])
			}
			if mediaExec.execs.Load() != 2 {
				t.Fatalf("视频与文档应各执行 1 次，实际: %d", mediaExec.execs.Load())
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	p, _ := st.GetPlan(ctx, plan.ID)
	t.Fatalf("计划未在预期时间内完成，当前状态: %+v", p)
}
