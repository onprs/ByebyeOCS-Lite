package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
	"github.com/onprs/ByebyeOCS-Lite/internal/tikumgr"
)

// WorkPlatform 抽象学习通测验取题与防重放提交接口（*chaoxing.Platform 直接满足）。
type WorkPlatform interface {
	BeginWorkSession(ctx context.Context, raw []byte) (context.Context, func(), error)
	ReadWork(ctx context.Context, sessionBytes []byte, task chaoxing.PlatformTaskRef) (chaoxing.WorkSheet, error)
	SubmitWork(ctx context.Context, sessionBytes []byte, task chaoxing.PlatformTaskRef, fingerprint string, answers []chaoxing.WorkAnswer, beforePost func(context.Context) error) (chaoxing.WorkSubmission, error)
}

// WorkAnswerer 抽象题库作答接口（*tikumgr.Manager 直接满足）。
type WorkAnswerer interface {
	AnswerWorkQuestion(ctx context.Context, idempotencyKey, modelID, mode string, question chaoxing.WorkQuestion) (tikumgr.WorkAnswerResult, error)
}

// QuizExecutor 编排全自动取题、幂等查题、确定性选项映射与防重放提交。
type QuizExecutor struct {
	store    *store.Store
	platform WorkPlatform
	answerer WorkAnswerer
}

// NewQuizExecutor 构造全自动章节测验执行器。
func NewQuizExecutor(s *store.Store, platform WorkPlatform, answerer WorkAnswerer) *QuizExecutor {
	return &QuizExecutor{
		store:    s,
		platform: platform,
		answerer: answerer,
	}
}

// ExecuteQuiz 执行单个章节测验任务；完成后由调度器执行独立平台核验。
func (e *QuizExecutor) ExecuteQuiz(
	ctx context.Context,
	sessionBytes []byte,
	runnable store.RunnableTask,
	reportObs func(context.Context, chaoxing.Observation),
) (chaoxing.ExecutionResult, error) {
	if !runnable.QuizEnabled {
		return chaoxing.ExecutionResult{}, chaoxing.Fail(chaoxing.FailureCapabilityMissing, "当前学习计划未启用章节测验自动作答")
	}
	if e.answerer == nil {
		return chaoxing.ExecutionResult{}, chaoxing.Fail(chaoxing.FailureCapabilityMissing, "题库引擎尚未初始化")
	}
	mode := runnable.QuizMode
	if mode != "cache_first" && mode != "always_llm" {
		mode = "cache_first"
	}

	taskRef := taskToPlatformRef(runnable.Task)
	workCtx, cleanup, err := e.platform.BeginWorkSession(ctx, sessionBytes)
	if err != nil {
		return chaoxing.ExecutionResult{}, err
	}
	defer cleanup()

	reportStep(workCtx, reportObs, 0.05, "正在读取试卷与还原字形…")
	sheet, err := e.platform.ReadWork(workCtx, sessionBytes, taskRef)
	if err != nil {
		return chaoxing.ExecutionResult{}, err
	}
	if sheet.Submitted {
		return quizCompleted("平台显示测验已提交，正在核验结果"), nil
	}
	if err := validateWorkSheet(sheet); err != nil {
		return chaoxing.ExecutionResult{}, err
	}

	run, err := e.store.PrepareQuizRun(workCtx, runnable.Task.ID, sheet.Fingerprint, len(sheet.Questions))
	if err != nil {
		return chaoxing.ExecutionResult{}, chaoxing.Fail(chaoxing.FailureTransient, "初始化测验持久化记录失败")
	}
	if run.State == "submitted" {
		return quizCompleted("测验此前已提交，正在核验结果"), nil
	}
	if run.State != "querying" {
		return chaoxing.ExecutionResult{}, chaoxing.Fail(chaoxing.FailureSubmissionUnknown, "前次提交状态尚未明确，仅执行平台核验不重复提交")
	}

	total := len(sheet.Questions)
	answers := make([]chaoxing.WorkAnswer, 0, total)
	cacheHits := 0

	for idx, question := range sheet.Questions {
		if workCtx.Err() != nil {
			return chaoxing.ExecutionResult{StopAcknowledged: true}, chaoxing.Fail(chaoxing.FailureStopped, "测验任务已停止")
		}
		qDigest := sha256.Sum256([]byte(question.ID))
		idemKey := "lite-quiz/" + run.ID + "/" + hex.EncodeToString(qDigest[:])

		res, qErr := e.answerer.AnswerWorkQuestion(workCtx, idemKey, runnable.QuizModelID, mode, question)
		var mapped chaoxing.WorkAnswer
		mappingFailed := false
		if qErr == nil {
			mapped, qErr = chaoxing.MapWorkAnswer(question, res.Answer)
			mappingFailed = qErr != nil
		}

		// 若用户显式触发过重查答案（最多 3 代），对映射失败/结果不明/空答案使用新代次幂等键重查。
		var failure *chaoxing.Failure
		shouldRecover := runnable.Task.AnswerRetryGen > 0 && runnable.Task.AnswerRetryGen <= 3 &&
			(mappingFailed || (errors.As(qErr, &failure) && (failure.Code == "answer_result_unknown" || failure.Code == "answer_empty")))
		if qErr != nil && shouldRecover {
			recoveryKey := idemKey + "/recovery/" + strconv.Itoa(runnable.Task.AnswerRetryGen)
			res, qErr = e.answerer.AnswerWorkQuestion(workCtx, recoveryKey, runnable.QuizModelID, mode, question)
			mappingFailed = false
			if qErr == nil {
				mapped, qErr = chaoxing.MapWorkAnswer(question, res.Answer)
				mappingFailed = qErr != nil
			}
		}

		if qErr != nil {
			if mappingFailed {
				return chaoxing.ExecutionResult{}, &chaoxing.Failure{
					Code:   "answer_mapping_failed",
					Class:  chaoxing.FailureAnswerUnavailable,
					Detail: fmt.Sprintf("第 %d/%d 题已取得答案，但无法唯一映射到平台选项", idx+1, total),
				}
			}
			return chaoxing.ExecutionResult{}, qErr
		}
		if res.CacheHit {
			cacheHits++
		}
		_ = e.store.RecordQuizAnswerProgress(workCtx, run.ID, res.QueryID, idx+1)
		answers = append(answers, mapped)

		frac := 0.1 + 0.8*float64(idx+1)/float64(total)
		note := fmt.Sprintf("已完成作答 %d/%d 题（缓存命中 %d）", idx+1, total, cacheHits)
		reportStep(workCtx, reportObs, frac, note)
	}

	reportStep(workCtx, reportObs, 0.95, "全部题目已匹配，正在提交试卷…")
	begun := false
	submission, submitErr := e.platform.SubmitWork(workCtx, sessionBytes, taskRef, sheet.Fingerprint, answers, func(postCtx context.Context) error {
		if err := e.store.BeginQuizSubmission(postCtx, run.ID, answers); err != nil {
			return chaoxing.Fail(chaoxing.FailureSubmissionUnknown, err.Error())
		}
		begun = true
		return nil
	})
	if !begun {
		if submitErr != nil {
			return chaoxing.ExecutionResult{}, submitErr
		}
		if submission.AlreadySubmitted {
			return quizCompleted("平台显示测验已提交，正在核验结果"), nil
		}
		return chaoxing.ExecutionResult{}, chaoxing.Fail(chaoxing.FailureSubmissionUnknown, "测验提交状态缺失，正在核验")
	}

	finalState := "submitted"
	if submitErr != nil || (!submission.Accepted && !submission.AlreadySubmitted) {
		finalState = "submission_unknown"
		var failure *chaoxing.Failure
		if errors.As(submitErr, &failure) && failure.Class != chaoxing.FailureSubmissionUnknown {
			// 适配器明确确认未产生最终提交时，允许安全回退为 querying。
			finalState = "querying"
		}
	}

	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	persistErr := e.store.FinishQuizSubmission(persistCtx, run.ID, finalState)
	cancel()
	if persistErr != nil {
		return chaoxing.ExecutionResult{}, chaoxing.Fail(chaoxing.FailureSubmissionUnknown, "测验提交状态持久化失败，转为核验")
	}
	if finalState == "submission_unknown" {
		return chaoxing.ExecutionResult{}, chaoxing.Fail(chaoxing.FailureSubmissionUnknown, "测验提交结果尚未明确，等待独立核验")
	}
	if submitErr != nil {
		return chaoxing.ExecutionResult{}, submitErr
	}
	return quizCompleted(fmt.Sprintf("已提交 %d 题（缓存命中 %d），等待平台核验", total, cacheHits)), nil
}

func reportStep(ctx context.Context, fn func(context.Context, chaoxing.Observation), fraction float64, note string) {
	if fn == nil {
		return
	}
	f := fraction
	fn(ctx, chaoxing.Observation{
		Fraction:   &f,
		Source:     "chaoxing-quiz",
		ObservedAt: time.Now().UTC(),
		Note:       note,
	})
}

func quizCompleted(note string) chaoxing.ExecutionResult {
	one := 1.0
	return chaoxing.ExecutionResult{
		Completed: true,
		Observation: chaoxing.Observation{
			Fraction:   &one,
			Source:     "chaoxing-quiz",
			ObservedAt: time.Now().UTC(),
			Note:       note,
		},
		Media: chaoxing.MediaEvidence{Available: false},
	}
}

func validateWorkSheet(sheet chaoxing.WorkSheet) error {
	digest, err := hex.DecodeString(sheet.Fingerprint)
	if err != nil || len(digest) != sha256.Size || strings.ToLower(sheet.Fingerprint) != sheet.Fingerprint {
		return chaoxing.Fail(chaoxing.FailureInvalidTask, "试卷缺少有效的防重放指纹")
	}
	if len(sheet.Questions) < 1 || len(sheet.Questions) > 100 {
		return chaoxing.Fail(chaoxing.FailureCapabilityMissing, "试卷题目数量超出支持范围（1-100）")
	}
	seen := make(map[string]bool, len(sheet.Questions))
	for _, q := range sheet.Questions {
		if q.ID == "" || len(q.ID) > 128 || seen[q.ID] || strings.TrimSpace(q.Title) == "" {
			return chaoxing.Fail(chaoxing.FailureInvalidTask, "试卷包含无效的题目编号或空白题干")
		}
		seen[q.ID] = true
		switch q.Type {
		case "single", "multiple":
			if len(q.Options) < 2 || len(q.Options) > 26 {
				return chaoxing.Fail(chaoxing.FailureInvalidTask, "选择题选项数量异常")
			}
		case "judgement", "completion", "short":
		default:
			return chaoxing.Fail(chaoxing.FailureCapabilityMissing, "试卷包含暂不支持的题型："+q.Type)
		}
	}
	return nil
}
