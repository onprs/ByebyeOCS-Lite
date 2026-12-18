package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	chaoxing "github.com/onprs/ByebyeOCS-Chaoxing"
	"github.com/onprs/ByebyeOCS-Lite/internal/accounts"
	"github.com/onprs/ByebyeOCS-Lite/internal/runner"
	"github.com/onprs/ByebyeOCS-Lite/internal/store"
)

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	items, err := s.deps.Store.ListAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取学习通账号列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": items})
}

func (s *Server) handleAddAccount(w http.ResponseWriter, r *http.Request) {
	var body accounts.AddOrRefreshInput
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	saved, err := s.deps.Accounts.AddOrRefresh(r.Context(), body)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, chaoxing.ErrInvalidCredentials) {
			status = http.StatusUnauthorized
		} else {
			var failure *chaoxing.Failure
			if errors.As(err, &failure) && failure != nil {
				switch failure.Class {
				case chaoxing.FailureRateLimited:
					status = http.StatusTooManyRequests
				case chaoxing.FailureVerificationNeeded, chaoxing.FailureForbidden:
					status = http.StatusForbidden
				case chaoxing.FailureTransient:
					status = http.StatusBadGateway
				}
			}
		}
		writeError(w, status, "account_verify_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": saved})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "缺少账号标识")
		return
	}
	s.deps.Accounts.CancelSync(id)
	s.deps.Scheduler.CancelAccount(id)
	if err := s.deps.Store.DeleteAccount(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "删除账号失败")
		return
	}
	s.deps.Bus.Publish("account.deleted", map[string]any{"account_id": id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSyncAccount(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	acc, err := s.deps.Store.GetAccount(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "查询账号失败")
		return
	}
	if acc == nil {
		writeError(w, http.StatusNotFound, "not_found", "托管账号不存在")
		return
	}
	if err := s.deps.Accounts.TriggerSync(id); err != nil {
		writeError(w, http.StatusBadRequest, "sync_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "message": "已开始同步课程目录与任务点"})
}

func (s *Server) handleListAccountCourses(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	courses, err := s.deps.Store.ListCourses(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取课程列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"courses": courses})
}

func (s *Server) handleListCourseChapters(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	course, err := s.deps.Store.GetCourse(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取课程详情失败")
		return
	}
	if course == nil {
		writeError(w, http.StatusNotFound, "not_found", "课程不存在")
		return
	}
	chapters, err := s.deps.Store.ListCourseChapters(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取章节目录失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"course":   course,
		"chapters": chapters,
	})
}

func (s *Server) handleCourseCover(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	data, err := s.deps.Store.GetCourseCover(r.Context(), id)
	if err != nil || len(data) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
}

func (s *Server) handleListPlans(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	includeArchived := r.URL.Query().Get("include_archived") == "true"
	plans, err := s.deps.Store.ListPlans(r.Context(), accountID, includeArchived)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取学习计划失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plans": plans})
}

func (s *Server) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	var body runner.CreatePlanInput
	body.AutoStart = true
	if err := decodeJSON(r, &body, 2<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	plan, err := s.deps.Scheduler.CreatePlan(r.Context(), body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "create_plan_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"plan": plan})
}

func (s *Server) handleGetPlan(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	plan, err := s.deps.Store.GetPlan(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取计划详情失败")
		return
	}
	if plan == nil {
		writeError(w, http.StatusNotFound, "not_found", "学习计划不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": plan})
}

func (s *Server) handlePausePlan(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.deps.Store.UpdatePlanStatus(r.Context(), id, "paused"); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "学习计划不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "暂停计划失败")
		return
	}
	s.deps.Scheduler.CancelPlan(id)
	plan, _ := s.deps.Store.GetPlan(r.Context(), id)
	s.deps.Bus.Publish("plan.updated", map[string]any{"plan": plan})
	writeJSON(w, http.StatusOK, map[string]any{"plan": plan})
}

func (s *Server) handleResumePlan(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.deps.Store.UpdatePlanStatus(r.Context(), id, "running"); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "学习计划不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "恢复计划失败")
		return
	}
	plan, _ := s.deps.Store.GetPlan(r.Context(), id)
	s.deps.Bus.Publish("plan.updated", map[string]any{"plan": plan})
	s.deps.Scheduler.Wake()
	writeJSON(w, http.StatusOK, map[string]any{"plan": plan})
}

func (s *Server) handleUpdatePlanQuiz(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		QuizEnabled bool   `json:"quiz_enabled"`
		QuizModelID string `json:"quiz_model_id"`
		QuizMode    string `json:"quiz_mode"`
	}
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	mode := strings.TrimSpace(body.QuizMode)
	if mode == "" {
		mode = "cache_first"
	}
	if mode != "cache_first" && mode != "always_llm" {
		writeError(w, http.StatusBadRequest, "bad_request", "无效的测验缓存策略")
		return
	}
	modelID := strings.TrimSpace(body.QuizModelID)
	if body.QuizEnabled && modelID != "" {
		model, err := s.deps.Store.GetModel(r.Context(), modelID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "校验测验模型失败")
			return
		}
		if model == nil || model.Disabled {
			writeError(w, http.StatusBadRequest, "invalid_model", "所选测验模型不存在或已停用")
			return
		}
	}
	if err := s.deps.Store.UpdatePlanQuizConfig(r.Context(), id, body.QuizEnabled, modelID, mode); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "学习计划不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "更新测验配置失败")
		return
	}
	plan, _ := s.deps.Store.GetPlan(r.Context(), id)
	s.deps.Bus.Publish("plan.updated", map[string]any{"plan": plan})
	s.deps.Scheduler.Wake()
	writeJSON(w, http.StatusOK, map[string]any{"plan": plan})
}

func (s *Server) handleArchivePlan(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.deps.Store.UpdatePlanStatus(r.Context(), id, "archived"); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "学习计划不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "归档计划失败")
		return
	}
	s.deps.Scheduler.CancelPlan(id)
	s.deps.Bus.Publish("plan.archived", map[string]any{"plan_id": id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	items, total, err := s.deps.Store.ListPlanTasks(r.Context(), store.TaskFilter{
		PlanID:    strings.TrimSpace(q.Get("plan_id")),
		AccountID: strings.TrimSpace(q.Get("account_id")),
		Status:    strings.TrimSpace(q.Get("status")),
		Kind:      strings.TrimSpace(q.Get("kind")),
		Search:    strings.TrimSpace(q.Get("search")),
		Limit:     queryInt(r, "limit", 50),
		Offset:    queryInt(r, "offset", 0),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取任务列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tasks":       items,
		"total_count": total,
	})
}

func (s *Server) handleRescheduleTask(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		RecheckAnswer bool `json:"recheck_answer"`
	}
	_ = decodeJSON(r, &body, 64<<10)

	task, err := s.deps.Store.GetPlanTask(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "查询任务失败")
		return
	}
	if task == nil {
		writeError(w, http.StatusNotFound, "not_found", "任务不存在")
		return
	}
	if err := s.deps.Store.RescheduleTask(r.Context(), id, body.RecheckAnswer); err != nil {
		writeError(w, http.StatusBadRequest, "reschedule_failed", err.Error())
		return
	}
	// 如果所属计划已自动标记完成，重新激活为 running
	if plan, _ := s.deps.Store.GetPlan(r.Context(), task.PlanID); plan != nil && plan.Status == "completed" {
		_ = s.deps.Store.UpdatePlanStatus(r.Context(), plan.ID, "running")
	}
	s.deps.Scheduler.Wake()
	updated, _ := s.deps.Store.GetPlanTask(r.Context(), id)
	s.deps.Bus.Publish("task.updated", map[string]any{"plan_id": task.PlanID, "task_id": id})
	writeJSON(w, http.StatusOK, map[string]any{"task": updated})
}
