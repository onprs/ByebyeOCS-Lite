package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/accounts"
	"github.com/onprs/ByebyeOCS-Lite/internal/crypto"
	"github.com/onprs/ByebyeOCS-Lite/internal/events"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
)

// Platform 抽象学习通只读核验与测验交互能力（*chaoxing.Platform 直接满足）。
type Platform interface {
	WorkPlatform
	CheckTask(ctx context.Context, sessionBytes []byte, ref chaoxing.PlatformTaskRef) (chaoxing.PlatformCheck, error)
	Verify(ctx context.Context, request chaoxing.VerificationRequest) (chaoxing.PlatformCheck, error)
	CurrentRequestInterval() time.Duration
	CurrentRequestThrottles() int64
	CurrentRequestCount() int64
}

// MediaExecutor 抽象视频、音频与文档原生 HTTP 执行器（*chaoxing.HTTPExecutor 直接满足）。
type MediaExecutor interface {
	Capabilities() chaoxing.ExecutorCapabilities
	Execute(ctx context.Context, request chaoxing.ExecutionRequest) (chaoxing.ExecutionResult, error)
}

// RuntimeMetrics 描述调度器与上游适配器的实时性能指标。
type RuntimeMetrics struct {
	ActiveTasks          int            `json:"active_tasks"`
	GlobalConcurrency    int            `json:"global_concurrency"`
	PerAccountLimit      int            `json:"per_account_concurrency"`
	ActiveByAccount      map[string]int `json:"active_by_account"`
	CurrentIntervalMS    int64          `json:"current_interval_ms"`
	UpstreamRequestCount int64          `json:"upstream_request_count"`
	UpstreamThrottles    int64          `json:"upstream_throttles"`
	SSESubscribers       int            `json:"sse_subscribers"`
}

type activeWorker struct {
	taskID    string
	planID    string
	accountID string
	taskKey   string
	cancel    context.CancelFunc
}

// Scheduler 是高并发多账号调度引擎，按账号内稳定任务键细粒度并发推进学习任务。
type Scheduler struct {
	store    *store.Store
	accounts *accounts.Service
	platform Platform
	media    MediaExecutor
	quiz     *QuizExecutor
	pacing   *RuntimeController
	bus      *events.Bus

	wakeCh chan struct{}
	stopCh chan struct{}
	doneCh chan struct{}

	mu           sync.Mutex
	started      bool
	rootCtx      context.Context
	rootCancel   context.CancelFunc
	activeByID   map[string]*activeWorker
	activeByKey  map[string]string // accountID|taskKey -> taskID
	accountCount map[string]int
	wg           sync.WaitGroup
}

// NewScheduler 构造高并发学习调度器。
func NewScheduler(
	s *store.Store,
	accSvc *accounts.Service,
	platform Platform,
	media MediaExecutor,
	answerer WorkAnswerer,
	pacing *RuntimeController,
	bus *events.Bus,
) *Scheduler {
	return &Scheduler{
		store:        s,
		accounts:     accSvc,
		platform:     platform,
		media:        media,
		quiz:         NewQuizExecutor(s, platform, answerer),
		pacing:       pacing,
		bus:          bus,
		wakeCh:       make(chan struct{}, 1),
		stopCh:       make(chan struct{}),
		doneCh:       make(chan struct{}),
		activeByID:   make(map[string]*activeWorker),
		activeByKey:  make(map[string]string),
		accountCount: make(map[string]int),
	}
}

// Start 恢复上次异常中断的任务并启动事件驱动调度循环。
func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = true
	s.rootCtx, s.rootCancel = context.WithCancel(ctx)
	s.mu.Unlock()

	_, _ = s.store.RecoverRunningTasksOnBoot(ctx)
	_ = s.store.ResetStaleAccountSyncStates(ctx)

	go s.loop()
	s.Wake()
	return nil
}

// Stop 优雅停止调度循环并取消等待所有在途任务安全退出。
func (s *Scheduler) Stop(timeout time.Duration) {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	cancel := s.rootCancel
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	select {
	case <-s.doneCh:
	case <-time.After(timeout):
	}
	waitDone := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(timeout):
	}
}

// Wake 非阻塞唤醒调度器立即扫描可执行任务。
func (s *Scheduler) Wake() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

// CancelPlan 立即中止指定计划下所有正在运行的在途任务。
func (s *Scheduler) CancelPlan(planID string) {
	s.mu.Lock()
	var cancels []context.CancelFunc
	for _, w := range s.activeByID {
		if w.planID == planID {
			cancels = append(cancels, w.cancel)
		}
	}
	s.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

// CancelAccount 立即中止指定账号下所有正在运行的在途任务。
func (s *Scheduler) CancelAccount(accountID string) {
	s.mu.Lock()
	var cancels []context.CancelFunc
	for _, w := range s.activeByID {
		if w.accountID == accountID {
			cancels = append(cancels, w.cancel)
		}
	}
	s.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

// Metrics 返回当前调度器与学习通上游节奏的实时观测快照。
func (s *Scheduler) Metrics() RuntimeMetrics {
	s.mu.Lock()
	active := len(s.activeByID)
	byAcc := make(map[string]int, len(s.accountCount))
	for k, v := range s.accountCount {
		if v > 0 {
			byAcc[k] = v
		}
	}
	s.mu.Unlock()

	m := RuntimeMetrics{
		ActiveTasks:       active,
		GlobalConcurrency: s.pacing.GlobalConcurrency(),
		PerAccountLimit:   s.pacing.PerAccountConcurrency(),
		ActiveByAccount:   byAcc,
		SSESubscribers:    s.bus.Subscribers(),
	}
	if s.platform != nil {
		m.CurrentIntervalMS = s.platform.CurrentRequestInterval().Milliseconds()
		m.UpstreamRequestCount = s.platform.CurrentRequestCount()
		m.UpstreamThrottles = s.platform.CurrentRequestThrottles()
	}
	return m
}

// CreatePlanInput 描述新建托管刷课计划的请求参数。
type CreatePlanInput struct {
	AccountID   string          `json:"account_id"`
	Name        string          `json:"name"`
	Scope       store.PlanScope `json:"scope"`
	QuizEnabled bool            `json:"quiz_enabled"`
	QuizModelID string          `json:"quiz_model_id"`
	QuizMode    string          `json:"quiz_mode"`
	AutoStart   bool            `json:"auto_start"`
}

// CreatePlan 根据已同步课程快照生成任务队列并创建学习计划。
func (s *Scheduler) CreatePlan(ctx context.Context, input CreatePlanInput) (store.Plan, error) {
	if strings.TrimSpace(input.AccountID) == "" {
		return store.Plan{}, errors.New("请选择学习通账号")
	}
	acc, err := s.store.GetAccount(ctx, input.AccountID)
	if err != nil {
		return store.Plan{}, err
	}
	if acc == nil {
		return store.Plan{}, errors.New("所选学习通账号不存在")
	}
	if len(input.Scope.CourseIDs) == 0 {
		return store.Plan{}, errors.New("请至少选择一门进行中的课程")
	}
	kindAllow := make(map[string]bool)
	if len(input.Scope.TaskKinds) == 0 {
		kindAllow["video"] = true
		kindAllow["audio"] = true
		kindAllow["document"] = true
		if input.QuizEnabled {
			kindAllow["quiz"] = true
		}
	} else {
		for _, k := range input.Scope.TaskKinds {
			kindAllow[strings.TrimSpace(k)] = true
		}
	}
	chapterAllow := make(map[string]bool, len(input.Scope.ChapterIDs))
	for _, cid := range input.Scope.ChapterIDs {
		if trimmed := strings.TrimSpace(cid); trimmed != "" {
			chapterAllow[trimmed] = true
		}
	}

	tasks := make([]store.PlanTask, 0)
	seenKeys := make(map[string]bool)
	courseNames := make([]string, 0, len(input.Scope.CourseIDs))

	for _, courseID := range input.Scope.CourseIDs {
		course, err := s.store.GetCourse(ctx, courseID)
		if err != nil {
			return store.Plan{}, err
		}
		if course == nil || course.AccountID != input.AccountID {
			return store.Plan{}, errors.New("所选课程不属于该账号或不存在")
		}
		if course.PlatformState == "closed" {
			return store.Plan{}, fmt.Errorf("课程《%s》已在平台结束，无法加入学习计划", course.Title)
		}
		courseNames = append(courseNames, course.Title)

		chapters, err := s.store.ListCourseChapters(ctx, course.ID)
		if err != nil {
			return store.Plan{}, err
		}
		for _, ch := range chapters {
			if ch.IsGroup || ch.Closed {
				continue
			}
			if len(chapterAllow) > 0 && !chapterAllow[ch.ExternalID] && !chapterAllow[ch.ID] {
				continue
			}
			for _, att := range ch.Attachments {
				// 跳过普通学习资料（无任务点编号）与已确认关闭的任务点。
				if att.TaskPointID == "" || att.PlatformClosed {
					continue
				}
				if !kindAllow[att.Kind] {
					continue
				}
				taskKey := store.BuildTaskKey(course.ExternalCourseID, course.ExternalClassID, ch.ExternalID, att.TaskPointID, att.ObjectID)
				if seenKeys[taskKey] {
					continue
				}
				seenKeys[taskKey] = true

				status := "pending"
				checkStatus := ""
				if att.PassedKnown && att.Passed {
					status = "confirmed"
					checkStatus = chaoxing.CheckConfirmed
				} else if att.Kind == "other" || (!slices.Contains([]string{"video", "audio", "document", "quiz"}, att.Kind)) {
					status = "unsupported"
				} else if att.Kind == "quiz" && !input.QuizEnabled {
					continue
				}

				title := strings.TrimSpace(att.Title)
				if title == "" {
					title = fmt.Sprintf("%s (%s)", ch.Title, att.Kind)
				}
				tasks = append(tasks, store.PlanTask{
					ID:                  crypto.NewID(),
					CourseID:            course.ID,
					CourseTitle:         course.Title,
					ExternalCourseID:    course.ExternalCourseID,
					ExternalClassID:     course.ExternalClassID,
					CPI:                 course.CPI,
					ChapterExternalID:   ch.ExternalID,
					ChapterTitle:        ch.Title,
					CardIndex:           att.CardIndex,
					ObjectID:            att.ObjectID,
					TaskPointID:         att.TaskPointID,
					TaskKey:             taskKey,
					Kind:                att.Kind,
					Title:               title,
					DurationSeconds:     att.DurationSeconds,
					Status:              status,
					PlatformCheckStatus: checkStatus,
					PlatformCheckedAt:   att.ProgressCheckedAt,
				})
			}
		}
	}

	if len(tasks) == 0 {
		return store.Plan{}, errors.New("所选课程范围内未发现符合条件的任务点，请先同步课程或调整任务类型")
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		if len(courseNames) == 1 {
			name = courseNames[0]
		} else {
			name = fmt.Sprintf("%s 等 %d 门课程", courseNames[0], len(courseNames))
		}
	}
	planStatus := "running"
	if !input.AutoStart {
		planStatus = "paused"
	}
	quizMode := strings.TrimSpace(input.QuizMode)
	if quizMode != "cache_first" && quizMode != "always_llm" {
		quizMode = "cache_first"
	}

	created, err := s.store.CreatePlan(ctx, store.Plan{
		AccountID:   input.AccountID,
		Name:        name,
		Status:      planStatus,
		Scope:       input.Scope,
		QuizEnabled: input.QuizEnabled,
		QuizModelID: strings.TrimSpace(input.QuizModelID),
		QuizMode:    quizMode,
	}, tasks)
	if err != nil {
		return store.Plan{}, err
	}
	if _, err := s.store.MaybeCompletePlan(ctx, created.ID); err == nil {
		if refreshed, _ := s.store.GetPlan(ctx, created.ID); refreshed != nil {
			created = *refreshed
		}
	}
	s.bus.Publish("plan.updated", map[string]any{"plan": created})
	if created.Status == "running" {
		s.Wake()
	}
	return created, nil
}

func (s *Scheduler) loop() {
	defer close(s.doneCh)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		s.dispatchOnce()
		select {
		case <-s.rootCtx.Done():
			return
		case <-s.wakeCh:
		case <-ticker.C:
		}
	}
}

func (s *Scheduler) dispatchOnce() {
	globalLimit := s.pacing.GlobalConcurrency()
	perAccLimit := s.pacing.PerAccountConcurrency()

	s.mu.Lock()
	availableGlobal := globalLimit - len(s.activeByID)
	s.mu.Unlock()
	if availableGlobal <= 0 {
		return
	}

	queryCtx, cancel := context.WithTimeout(s.rootCtx, 5*time.Second)
	candidates, err := s.store.ListRunnableTasks(queryCtx, time.Now().UTC(), max(availableGlobal*2, 32))
	cancel()
	if err != nil || len(candidates) == 0 {
		return
	}

	for _, cand := range candidates {
		if s.rootCtx.Err() != nil {
			return
		}
		if !s.tryReserveAndLaunch(cand, globalLimit, perAccLimit) {
			continue
		}
	}
}

func (s *Scheduler) tryReserveAndLaunch(cand store.RunnableTask, globalLimit, perAccLimit int) bool {
	dedupeKey := cand.Task.AccountID + "|" + cand.Task.TaskKey

	s.mu.Lock()
	if len(s.activeByID) >= globalLimit {
		s.mu.Unlock()
		return false
	}
	if s.accountCount[cand.Task.AccountID] >= perAccLimit {
		s.mu.Unlock()
		return false
	}
	if _, exists := s.activeByID[cand.Task.ID]; exists {
		s.mu.Unlock()
		return false
	}
	if _, dup := s.activeByKey[dedupeKey]; dup {
		s.mu.Unlock()
		return false
	}

	workerCtx, workerCancel := context.WithCancel(s.rootCtx)
	w := &activeWorker{
		taskID:    cand.Task.ID,
		planID:    cand.Task.PlanID,
		accountID: cand.Task.AccountID,
		taskKey:   dedupeKey,
		cancel:    workerCancel,
	}
	s.activeByID[cand.Task.ID] = w
	s.activeByKey[dedupeKey] = cand.Task.ID
	s.accountCount[cand.Task.AccountID]++
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer func() {
			workerCancel()
			s.mu.Lock()
			delete(s.activeByID, cand.Task.ID)
			delete(s.activeByKey, dedupeKey)
			if s.accountCount[cand.Task.AccountID] > 0 {
				s.accountCount[cand.Task.AccountID]--
			}
			s.mu.Unlock()
			s.wg.Done()
			s.Wake()
		}()
		s.runTask(workerCtx, cand)
	}()
	return true
}

func (s *Scheduler) runTask(ctx context.Context, runnable store.RunnableTask) {
	task := runnable.Task
	initialStatus := task.Status

	if err := s.store.MarkTaskRunning(ctx, task.ID); err != nil {
		return
	}
	s.publishTaskState(task.PlanID, task.ID, "running", nil, "开始执行任务…")

	sessionBytes, acc, err := s.accounts.DecryptSession(ctx, task.AccountID)
	if err != nil {
		s.finishError(task, chaoxing.Fail(chaoxing.FailureIdentityInvalid, "无法读取账号会话，请重新验证学习通账号"))
		return
	}
	if acc.Status != "active" {
		s.finishError(task, chaoxing.Fail(chaoxing.FailureIdentityInvalid, "当前账号状态不可用，请重新登录学习通"))
		return
	}

	ref := taskToPlatformRef(task)

	// 若任务已处于 verifying（如重启前已提交测验），直接跳过执行并仅执行平台独立核验。
	if initialStatus == "verifying" {
		s.verifyTaskCompletion(ctx, sessionBytes, task, true)
		return
	}

	// 1. 执行前只读核验：已经完成的任务直接确认，已关闭的任务直接标记关闭。
	preCheck, preErr := s.platform.CheckTask(ctx, sessionBytes, ref)
	if preErr != nil {
		var failure *chaoxing.Failure
		if errors.As(preErr, &failure) && failure.Class == chaoxing.FailurePlatformClosed {
			s.finishPlatformClosed(task, failure.Error())
			return
		}
		// 文档任务卡片可能不含明确完成字段，仅在明确错误时中断
		if errors.As(preErr, &failure) && (failure.Class == chaoxing.FailureIdentityInvalid ||
			failure.Class == chaoxing.FailureVerificationNeeded ||
			failure.Class == chaoxing.FailureForbidden ||
			failure.Class == chaoxing.FailureRateLimited) {
			s.finishError(task, failure)
			return
		}
	} else if preCheck.Status == chaoxing.CheckConfirmed {
		s.confirmTask(task, preCheck)
		return
	}

	// 2. 分派到原生 HTTP 执行器或全自动章节测验执行器。
	reportObs := func(obsCtx context.Context, obs chaoxing.Observation) {
		_ = s.store.UpdateTaskObservation(obsCtx, task.ID, obs.Fraction, obs.PositionSeconds, obs.Note, obs.ObservedAt)
		s.publishTaskState(task.PlanID, task.ID, "running", obs.Fraction, obs.Note)
	}

	var execRes chaoxing.ExecutionResult
	var execErr error

	switch task.Kind {
	case "video", "audio", "document":
		execRes, execErr = s.media.Execute(ctx, chaoxing.ExecutionRequest{
			Session:              sessionBytes,
			TaskKind:             task.Kind,
			Task:                 ref,
			MediaDurationSeconds: task.DurationSeconds,
			ReportObservation: func(obsCtx context.Context, obs chaoxing.Observation) error {
				reportObs(obsCtx, obs)
				return nil
			},
		})
	case "quiz":
		execRes, execErr = s.quiz.ExecuteQuiz(ctx, sessionBytes, runnable, reportObs)
	default:
		_ = s.store.MarkTaskStatus(ctx, task.ID, "unsupported", "unsupported_kind", string(chaoxing.FailureCapabilityMissing), "当前任务类型暂不支持自动执行", nil, "", "", nil)
		s.finalizePlanUpdate(task.PlanID, task.ID, "unsupported")
		return
	}

	if execErr != nil {
		s.handleExecutionError(ctx, task, execErr)
		return
	}

	// 若执行响应携带平台权威完成事实（如文档“考核点已经完成”），直接确认完成。
	if execRes.PlatformCompletion != nil && execRes.PlatformCompletion.Status == chaoxing.CheckConfirmed {
		s.confirmTask(task, *execRes.PlatformCompletion)
		return
	}

	// 3. 独立平台复核，确认任务真正被学习通记为完成。
	s.verifyTaskCompletion(ctx, sessionBytes, task, false)
}

func (s *Scheduler) verifyTaskCompletion(ctx context.Context, sessionBytes []byte, task store.PlanTask, fromVerifying bool) {
	s.publishTaskState(task.PlanID, task.ID, "verifying", nil, "正在进行平台独立核验…")
	ref := taskToPlatformRef(task)

	// 最多核验 2 次，避免刚上报/刚交卷后平台状态短时间未落库。
	var lastCheck chaoxing.PlatformCheck
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				s.handleCancellation(task, fromVerifying)
				return
			case <-timer.C:
			}
		}
		lastCheck, lastErr = s.platform.Verify(ctx, chaoxing.VerificationRequest{
			Session: sessionBytes,
			Task:    ref,
		})
		if lastErr == nil && lastCheck.Status == chaoxing.CheckConfirmed {
			s.confirmTask(task, lastCheck)
			return
		}
		if lastErr != nil {
			var failure *chaoxing.Failure
			if errors.As(lastErr, &failure) && failure.Class == chaoxing.FailurePlatformClosed {
				s.finishPlatformClosed(task, failure.Error())
				return
			}
			if errors.As(lastErr, &failure) && (failure.Class == chaoxing.FailureIdentityInvalid ||
				failure.Class == chaoxing.FailureVerificationNeeded ||
				failure.Class == chaoxing.FailureForbidden) {
				s.finishError(task, failure)
				return
			}
		}
	}

	now := time.Now().UTC()
	if fromVerifying && task.Attempts < 3 {
		retryAt := now.Add(15 * time.Second)
		_ = s.store.MarkTaskStatus(ctx, task.ID, "verifying", "verify_pending", string(chaoxing.FailureSubmissionUnknown), "平台尚未确认结果，稍后自动再次核验", &retryAt, lastCheck.Status, lastCheck.Note, &now)
		s.finalizePlanUpdate(task.PlanID, task.ID, "verifying")
		return
	}
	detail := "执行已完成，但平台尚未返回确认完成状态"
	if lastErr != nil {
		detail = fmt.Sprintf("平台核验失败：%v", lastErr)
	} else if lastCheck.Note != "" {
		detail = lastCheck.Note
	}
	_ = s.store.MarkTaskStatus(ctx, task.ID, "attention", "unconfirmed", string(chaoxing.FailureTransient), detail, nil, lastCheck.Status, lastCheck.Note, &now)
	s.finalizePlanUpdate(task.PlanID, task.ID, "attention")
}

func (s *Scheduler) confirmTask(task store.PlanTask, check chaoxing.PlatformCheck) {
	checkedAt := check.CheckedAt
	if checkedAt.IsZero() {
		checkedAt = time.Now().UTC()
	}
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.store.MarkTaskConfirmed(persistCtx, task.ID, check.Status, check.Note, checkedAt)
	_ = s.store.MarkAttachmentPassed(persistCtx, task.CourseID, task.ChapterExternalID, task.TaskPointID, task.ObjectID, true, checkedAt)
	s.finalizePlanUpdate(task.PlanID, task.ID, "confirmed")
}

func (s *Scheduler) finishPlatformClosed(task store.PlanTask, detail string) {
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if detail == "" {
		detail = "该任务点在学习通侧已关闭或未开放"
	}
	_ = s.store.MarkTaskStatus(persistCtx, task.ID, "closed", "platform_closed", string(chaoxing.FailurePlatformClosed), detail, nil, "", "", nil)
	_ = s.store.MarkAttachmentPlatformClosed(persistCtx, task.CourseID, task.ChapterExternalID, task.TaskPointID, task.ObjectID)
	s.finalizePlanUpdate(task.PlanID, task.ID, "closed")
}

func (s *Scheduler) handleExecutionError(ctx context.Context, task store.PlanTask, err error) {
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		s.handleCancellation(task, false)
		return
	}
	var failure *chaoxing.Failure
	if errors.As(err, &failure) && failure != nil {
		if failure.Class == chaoxing.FailureStopped || failure.Class == chaoxing.FailureCancelled {
			s.handleCancellation(task, false)
			return
		}
		if failure.Class == chaoxing.FailurePlatformClosed {
			s.finishPlatformClosed(task, failure.Error())
			return
		}
		s.finishError(task, failure)
		return
	}
	s.finishError(task, chaoxing.Fail(chaoxing.FailureTransient, err.Error()))
}

func (s *Scheduler) handleCancellation(task store.PlanTask, wasVerifying bool) {
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := "pending"
	if wasVerifying {
		target = "verifying"
	}
	_ = s.store.MarkTaskStatus(persistCtx, task.ID, target, "", "", "", nil, "", "", nil)
	s.finalizePlanUpdate(task.PlanID, task.ID, target)
}

func (s *Scheduler) finishError(task store.PlanTask, failure *chaoxing.Failure) {
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	switch failure.Class {
	case chaoxing.FailureIdentityInvalid, chaoxing.FailureVerificationNeeded, chaoxing.FailureForbidden:
		accStatus := string(failure.Class)
		_ = s.store.UpdateAccountStatus(persistCtx, task.AccountID, accStatus, failure.Error())
		_ = s.store.MarkTaskStatus(persistCtx, task.ID, "attention", failure.Code, string(failure.Class), failure.Error(), nil, "", "", nil)
		s.CancelAccount(task.AccountID)
		s.bus.Publish("account.updated", map[string]any{
			"account_id": task.AccountID,
			"status":     accStatus,
			"last_error": failure.Error(),
		})
		s.finalizePlanUpdate(task.PlanID, task.ID, "attention")

	case chaoxing.FailureSubmissionUnknown:
		retryAt := time.Now().UTC().Add(15 * time.Second)
		_ = s.store.MarkTaskStatus(persistCtx, task.ID, "verifying", failure.Code, string(failure.Class), failure.Error(), &retryAt, "", "", nil)
		s.finalizePlanUpdate(task.PlanID, task.ID, "verifying")

	case chaoxing.FailureRateLimited, chaoxing.FailureTransient:
		if task.Attempts < 3 {
			delay := failure.RetryAfter
			if delay <= 0 {
				delay = time.Duration(task.Attempts+1) * 15 * time.Second
			}
			retryAt := time.Now().UTC().Add(delay)
			_ = s.store.MarkTaskStatus(persistCtx, task.ID, "pending", failure.Code, string(failure.Class), failure.Error(), &retryAt, "", "", nil)
			s.finalizePlanUpdate(task.PlanID, task.ID, "pending")
			return
		}
		_ = s.store.MarkTaskStatus(persistCtx, task.ID, "attention", failure.Code, string(failure.Class), failure.Error(), nil, "", "", nil)
		s.finalizePlanUpdate(task.PlanID, task.ID, "attention")

	default:
		_ = s.store.MarkTaskStatus(persistCtx, task.ID, "attention", failure.Code, string(failure.Class), failure.Error(), nil, "", "", nil)
		s.finalizePlanUpdate(task.PlanID, task.ID, "attention")
	}
}

func (s *Scheduler) publishTaskState(planID, taskID, status string, fraction *float64, note string) {
	s.bus.Publish("task.progress", map[string]any{
		"plan_id":  planID,
		"task_id":  taskID,
		"status":   status,
		"fraction": fraction,
		"note":     note,
	})
}

func (s *Scheduler) finalizePlanUpdate(planID, taskID, status string) {
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.store.MaybeCompletePlan(persistCtx, planID)
	plan, _ := s.store.GetPlan(persistCtx, planID)
	s.bus.Publish("task.updated", map[string]any{
		"plan_id": planID,
		"task_id": taskID,
		"status":  status,
	})
	if plan != nil {
		s.bus.Publish("plan.updated", map[string]any{"plan": plan})
	}
}

func taskToPlatformRef(t store.PlanTask) chaoxing.PlatformTaskRef {
	return chaoxing.PlatformTaskRef{
		CardIndex: t.CardIndex,
		Course: chaoxing.PlatformCourseRef{
			ExternalCourseID: t.ExternalCourseID,
			ExternalClassID:  t.ExternalClassID,
			CPI:              t.CPI,
		},
		ChapterExternalID: t.ChapterExternalID,
		ObjectID:          t.ObjectID,
		TaskPointID:       t.TaskPointID,
	}
}
