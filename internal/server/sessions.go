package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"tianguan/internal/agent"
	"tianguan/internal/session"
	"tianguan/internal/task"
	"tianguan/internal/tool"
)

func queryInt(r *http.Request, name string, def, max int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || v <= 0 {
		return def
	}
	if max > 0 && v > max {
		return max
	}
	return v
}

func writeInternalError(w http.ResponseWriter, err error) {
	writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
}

func writeSessionError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "session not found", nil)
		return
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "unknown permission mode"):
		writeError(w, http.StatusBadRequest, "invalid_argument", msg, nil)
	case strings.Contains(msg, "is busy"):
		writeError(w, http.StatusConflict, "busy", msg, nil)
	case strings.Contains(msg, "provider "):
		writeError(w, http.StatusBadGateway, "upstream_error", msg, nil)
	case errors.Is(err, context.Canceled):
		writeError(w, http.StatusConflict, "aborted", "session run aborted", nil)
	default:
		writeInternalError(w, err)
	}
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 50, 200)
	offset := queryInt(r, "offset", 0, 0)
	if r.URL.Query().Get("offset") == "" {
		offset = 0
	}
	var caseID *string
	if v := r.URL.Query().Get("case_id"); v != "" {
		caseID = &v
	}
	items, err := s.services.Session.ListFiltered(limit, offset, caseID)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	total, err := s.services.Session.Count(caseID)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

type createSessionRequest struct {
	Agent   string  `json:"agent"`
	Title   string  `json:"title,omitempty"`
	CaseID  *string `json:"case_id,omitempty"`
	Workdir string  `json:"workdir,omitempty"`
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	if req.Agent == "" {
		req.Agent = "sentinel"
	}
	if _, ok := s.services.AgentsSnapshot().Get(req.Agent); !ok {
		writeError(w, http.StatusBadRequest, "invalid_argument", fmt.Sprintf("agent %q not found", req.Agent), map[string]any{"field": "agent"})
		return
	}
	workdir := req.Workdir
	if workdir == "" {
		workdir = s.services.Workdir
	}
	abs, err := filepath.Abs(workdir)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), map[string]any{"field": "workdir"})
		return
	}
	if req.CaseID != nil {
		resolvedCase, err := s.services.Cases.Get(r.Context(), *req.CaseID)
		if err != nil {
			writeCaseError(w, err)
			return
		}
		caseID := resolvedCase.ID
		req.CaseID = &caseID
	}
	sess, err := s.services.Session.Create(req.Agent, req.Title, abs, req.CaseID)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "foreign key") {
			writeError(w, http.StatusBadRequest, "invalid_argument", "case_id does not reference an existing case", map[string]any{"field": "case_id"})
			return
		}
		writeInternalError(w, err)
		return
	}
	if req.CaseID != nil {
		_, _, _ = s.services.Cases.Link(r.Context(), *req.CaseID, "session", sess.ID, actorFromIdentity(identityFrom(r.Context())))
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) getSessionOr404(w http.ResponseWriter, id string) *session.Session {
	sess, err := s.services.Session.Get(id)
	if err != nil {
		writeSessionError(w, err)
		return nil
	}
	return sess
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	sess := s.getSessionOr404(w, r.PathValue("id"))
	if sess != nil {
		writeJSON(w, http.StatusOK, sess)
	}
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	sess := s.getSessionOr404(w, r.PathValue("id"))
	if sess == nil {
		return
	}
	s.runMu.Lock()
	_, active := s.runCancels[sess.ID]
	s.runMu.Unlock()
	if active || sess.Status == session.StatusBusy {
		writeError(w, http.StatusConflict, "busy", "cannot delete a session while it is running", nil)
		return
	}
	if err := s.services.Session.Delete(sess.ID); err != nil {
		writeSessionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleSessionMessages(w http.ResponseWriter, r *http.Request) {
	sess := s.getSessionOr404(w, r.PathValue("id"))
	if sess == nil {
		return
	}
	messages, err := s.services.Session.Messages(sess.ID)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sess, "messages": messages})
}

func (s *Server) handleSessionStatus(w http.ResponseWriter, r *http.Request) {
	sess := s.getSessionOr404(w, r.PathValue("id"))
	if sess == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": sess.Status, "is_processing": sess.Status == session.StatusBusy, "usage": sess.Usage,
	})
}

type promptRequest struct {
	Text            string         `json:"text"`
	JSONSchema      map[string]any `json:"json_schema,omitempty"`
	MaxSteps        int            `json:"max_steps,omitempty"`
	MaxBudgetUSD    float64        `json:"max_budget,omitempty"`
	PermissionMode  string         `json:"permission_mode,omitempty"`
	AllowedTools    []string       `json:"allowed_tools,omitempty"`
	DisallowedTools []string       `json:"disallowed_tools,omitempty"`
	Model           string         `json:"model,omitempty"`
}

type sessionPromptPayload struct {
	SessionID string        `json:"session_id"`
	Text      string        `json:"text"`
	Options   promptRequest `json:"options"`
}

func modelOverride(model string) *agent.ModelRef {
	if strings.TrimSpace(model) == "" {
		return nil
	}
	ref := &agent.ModelRef{}
	if strings.Contains(model, "/") {
		parts := strings.SplitN(model, "/", 2)
		ref.Provider, ref.Model = parts[0], parts[1]
	} else {
		ref.Model = model
	}
	return ref
}

func (s *Server) runOptionsFor(req promptRequest) (session.RunOptions, error) {
	mode := req.PermissionMode
	if mode == "" {
		mode = string(tool.ModeDefault)
	}
	allowed := tool.SplitGlobs(req.AllowedTools)
	disallowed := tool.SplitGlobs(req.DisallowedTools)
	perm, err := tool.NewPermissionChecker(tool.PermissionMode(mode), allowed, disallowed, true)
	if err != nil {
		return session.RunOptions{}, err
	}
	return session.RunOptions{
		ModelOverride:   modelOverride(req.Model),
		MaxSteps:        req.MaxSteps,
		MaxBudgetUSD:    req.MaxBudgetUSD,
		Permission:      perm,
		AllowedTools:    allowed,
		DisallowedTools: disallowed,
		ResponseSchema:  req.JSONSchema,
	}, nil
}

func (s *Server) registerRun(sessionID string, cancel context.CancelFunc) bool {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.closing {
		return false
	}
	if _, exists := s.runCancels[sessionID]; exists {
		return false
	}
	s.runCancels[sessionID] = cancel
	return true
}

func (s *Server) unregisterRun(sessionID string) {
	s.runMu.Lock()
	delete(s.runCancels, sessionID)
	s.runMu.Unlock()
}

func (s *Server) cancelSessionRun(sessionID string) bool {
	s.runMu.Lock()
	cancel := s.runCancels[sessionID]
	s.runMu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

func (s *Server) executePrompt(ctx context.Context, sessionID string, req promptRequest) (*session.RunResult, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	opts, err := s.runOptionsFor(req)
	if err != nil {
		return nil, err
	}
	opts.Emit = func(ev session.Event) {
		s.hub.PublishSession(sessionID, ev)
	}
	return s.services.Runner.Run(ctx, sessionID, req.Text, opts)
}

func (s *Server) handleSessionPrompt(w http.ResponseWriter, r *http.Request) {
	sess := s.getSessionOr404(w, r.PathValue("id"))
	if sess == nil {
		return
	}
	var req promptRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "text must not be empty", map[string]any{"field": "text"})
		return
	}
	wait := r.URL.Query().Get("wait") != "false"
	if wait {
		runCtx, cancel := context.WithCancel(r.Context())
		if !s.registerRun(sess.ID, cancel) {
			cancel()
			writeError(w, http.StatusConflict, "busy", "session is busy", nil)
			return
		}
		defer s.unregisterRun(sess.ID)
		result, err := s.executePrompt(runCtx, sess.ID, req)
		cancel()
		if err != nil {
			writeSessionError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}

	tasks := task.NewStore(s.services.DB)
	payload := sessionPromptPayload{SessionID: sess.ID, Text: req.Text, Options: req}
	runCtx, cancelRun := context.WithCancel(context.Background())
	if !s.registerRun(sess.ID, cancelRun) {
		cancelRun()
		writeError(w, http.StatusConflict, "busy", "session is busy", nil)
		return
	}
	item, err := tasks.Create("session_prompt", payload)
	if err != nil {
		s.unregisterRun(sess.ID)
		cancelRun()
		writeInternalError(w, err)
		return
	}
	s.runMu.Lock()
	if s.closing {
		s.runMu.Unlock()
		s.unregisterRun(sess.ID)
		cancelRun()
		_ = tasks.Finish(item.ID, task.StatusError, nil, "server is shutting down")
		writeError(w, http.StatusServiceUnavailable, "shutting_down", "server is shutting down", nil)
		return
	}
	s.taskMu.Lock()
	s.taskCancels[item.ID] = cancelRun
	s.taskMu.Unlock()
	s.tasksWG.Add(1)
	s.runMu.Unlock()
	go func() {
		defer s.tasksWG.Done()
		s.runPromptTask(item.ID, payload, runCtx, cancelRun)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"task_id": item.ID, "status": item.Status})
}

func (s *Server) cancelTaskRun(taskID string) bool {
	s.taskMu.Lock()
	cancel := s.taskCancels[taskID]
	s.taskMu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (s *Server) finishTaskRun(taskID string) {
	s.taskMu.Lock()
	delete(s.taskCancels, taskID)
	s.taskMu.Unlock()
}

func (s *Server) runPromptTask(taskID string, payload sessionPromptPayload, runCtx context.Context, cancelRun context.CancelFunc) {
	defer s.finishTaskRun(taskID)
	defer s.unregisterRun(payload.SessionID)
	defer cancelRun()
	tasks := task.NewStore(s.services.DB)
	_ = tasks.SetStatus(taskID, task.StatusRunning)
	s.hub.PublishChannel("task:"+taskID, "task.status", map[string]any{"task_id": taskID, "status": task.StatusRunning})
	result, err := s.executePrompt(runCtx, payload.SessionID, payload.Options)
	status := task.StatusDone
	errText := ""
	if err != nil {
		errText = err.Error()
		status = task.StatusError
		if errors.Is(err, context.Canceled) {
			status = task.StatusCancelled
		}
	}
	_ = tasks.Finish(taskID, status, result, errText)
	s.hub.PublishChannel("task:"+taskID, "task.status", map[string]any{"task_id": taskID, "status": status, "error": errText})
}

func (s *Server) handleSessionAbort(w http.ResponseWriter, r *http.Request) {
	sess := s.getSessionOr404(w, r.PathValue("id"))
	if sess == nil {
		return
	}
	cancelled := s.cancelSessionRun(sess.ID)
	writeJSON(w, http.StatusOK, map[string]any{"aborted": cancelled, "status": sess.Status})
}
