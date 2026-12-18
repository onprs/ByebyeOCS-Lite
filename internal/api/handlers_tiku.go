package api

import (
	"net/http"
	"strings"

	"github.com/onprs/ByebyeOCS-Lite/internal/tikumgr"
	tiku "github.com/onprs/ByebyeOCS-Tiku"
)

func (s *Server) handleListTikuModels(w http.ResponseWriter, r *http.Request) {
	items, slots, err := s.deps.Tiku.ListModels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "获取模型列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"models":    items,
		"slots":     slots,
		"protocols": tiku.Protocols,
	})
}

func (s *Server) handleSaveTikuModel(w http.ResponseWriter, r *http.Request) {
	var body tikumgr.SaveModelInput
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	saved, err := s.deps.Tiku.SaveModel(r.Context(), body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "save_model_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"model": saved})
}

func (s *Server) handleDeleteTikuModel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "缺少模型标识")
		return
	}
	if err := s.deps.Tiku.DeleteModel(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "删除模型失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleToggleTikuModel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Disabled bool `json:"disabled"`
	}
	if err := decodeJSON(r, &body, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.deps.Tiku.SetModelDisabled(r.Context(), id, body.Disabled); err != nil {
		tErr := tiku.AsError(err)
		writeError(w, tErr.HTTPStatus, tErr.Code, tErr.Message)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpdateTikuSlots(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DefaultModelID string `json:"default_model_id"`
		CaptionModelID string `json:"caption_model_id"`
		AudioModelID   string `json:"audio_model_id"`
	}
	if err := decodeJSON(r, &body, 64<<10); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.deps.Tiku.UpdateSlots(r.Context(), body.DefaultModelID, body.CaptionModelID, body.AudioModelID); err != nil {
		writeError(w, http.StatusBadRequest, "update_slots_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDiscoverTikuModels(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Protocol        string `json:"protocol"`
		BaseURL         string `json:"base_url"`
		APIKey          string `json:"api_key"`
		Vendor          string `json:"vendor"`
		ExistingModelID string `json:"existing_model_id"`
	}
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	models, err := s.deps.Tiku.DiscoverModels(r.Context(), body.Protocol, body.BaseURL, body.APIKey, body.Vendor, body.ExistingModelID)
	if err != nil {
		tErr := tiku.AsError(err)
		status := tErr.HTTPStatus
		if status == http.StatusInternalServerError {
			status = http.StatusBadRequest
		}
		writeError(w, status, tErr.Code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) handleCheckTikuReachability(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Protocol        string `json:"protocol"`
		BaseURL         string `json:"base_url"`
		APIKey          string `json:"api_key"`
		ExistingModelID string `json:"existing_model_id"`
	}
	if err := decodeJSON(r, &body, 1<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.deps.Tiku.CheckReachability(r.Context(), body.Protocol, body.BaseURL, body.APIKey, body.ExistingModelID); err != nil {
		tErr := tiku.AsError(err)
		status := tErr.HTTPStatus
		if status == http.StatusInternalServerError {
			status = http.StatusBadGateway
		}
		writeError(w, status, tErr.Code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reachable": true})
}

func (s *Server) handleTestTikuModel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Kind        string `json:"kind"`
		ConfirmCost bool   `json:"confirm_cost"`
	}
	_ = decodeJSON(r, &body, 64<<10)
	res, err := s.deps.Tiku.TestModel(r.Context(), id, body.Kind, body.ConfirmCost)
	if err != nil {
		tErr := tiku.AsError(err)
		writeError(w, tErr.HTTPStatus, tErr.Code, tErr.Message)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func (s *Server) handleTikuQuery(w http.ResponseWriter, r *http.Request) {
	var body tikumgr.ManualQueryInput
	if err := decodeJSON(r, &body, 20<<20); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	resp, err := s.deps.Tiku.ManualQuery(r.Context(), body)
	if err != nil {
		tErr := tiku.AsError(err)
		writeError(w, tErr.HTTPStatus, tErr.Code, tErr.Message)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": resp})
}

func (s *Server) handleListTikuQueries(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 30)
	offset := queryInt(r, "offset", 0)
	items, total, err := s.deps.Store.ListTikuQueries(r.Context(), limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取查询历史失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"queries":     items,
		"total_count": total,
	})
}

func (s *Server) handleListTikuCache(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	search := strings.TrimSpace(q.Get("search"))
	onlyActive := q.Get("include_invalidated") != "true"
	limit := queryInt(r, "limit", 30)
	offset := queryInt(r, "offset", 0)
	items, total, err := s.deps.Store.ListTikuCacheEntries(r.Context(), search, onlyActive, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取缓存列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries":     items,
		"total_count": total,
	})
}

func (s *Server) handleInvalidateTikuCache(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Reason string `json:"reason"`
	}
	_ = decodeJSON(r, &body, 64<<10)
	targetID, ok, err := s.deps.Tiku.InvalidateCache(r.Context(), id, body.Reason)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "失效缓存失败")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "缓存条目不存在或已失效")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": targetID})
}
