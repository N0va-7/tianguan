package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"tianguan/internal/task"
)

func writeTaskError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "task not found", nil)
		return
	}
	writeInternalError(w, err)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 50, 200)
	offset := queryInt(r, "offset", 0, 0)
	if r.URL.Query().Get("offset") == "" {
		offset = 0
	}
	items, err := task.NewStore(s.services.DB).List(limit, offset)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limit": limit, "offset": offset})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	item, err := task.NewStore(s.services.DB).Get(r.PathValue("id"))
	if err != nil {
		writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	store := task.NewStore(s.services.DB)
	item, err := store.Get(r.PathValue("id"))
	if err != nil {
		writeTaskError(w, err)
		return
	}
	if item.Status == task.StatusDone || item.Status == task.StatusError || item.Status == task.StatusCancelled {
		writeError(w, http.StatusConflict, "conflict", "task is already finished", map[string]any{"status": item.Status})
		return
	}
	var payload sessionPromptPayload
	_ = json.Unmarshal(item.Payload, &payload)
	cancelled := s.cancelTaskRun(item.ID)
	if !cancelled && payload.SessionID != "" {
		cancelled = s.cancelSessionRun(payload.SessionID)
	}
	if !cancelled && item.Status == task.StatusQueued {
		_ = store.Finish(item.ID, task.StatusCancelled, nil, "cancelled")
		cancelled = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": cancelled, "status": item.Status})
}
