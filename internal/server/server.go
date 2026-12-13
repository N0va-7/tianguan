// Package server exposes the local runtime over HTTP/JSON and SSE.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"tianguan/internal/auth"
	runtime "tianguan/internal/runtime"
	"tianguan/internal/task"
)

type Server struct {
	services *runtime.Services
	auth     *auth.Store
	hub      *Hub

	runMu       sync.Mutex
	runCancels  map[string]context.CancelFunc
	closing     bool
	tasksWG     sync.WaitGroup
	taskMu      sync.Mutex
	taskCancels map[string]context.CancelFunc
	slots       chan struct{}
	closeCh     chan struct{}
	closeOnce   sync.Once
}

func New(services *runtime.Services) *Server {
	_, _ = task.NewStore(services.DB).FailInterrupted("server restarted before task completion")
	_, _ = services.WorkflowStore.FailInterrupted("server restarted before workflow completion")
	concurrency := services.Config.Limits.SessionConcurrency
	if concurrency <= 0 {
		concurrency = 8
	}
	srv := &Server{
		services:    services,
		auth:        auth.NewStore(services.DB),
		hub:         NewHub(),
		runCancels:  map[string]context.CancelFunc{},
		taskCancels: map[string]context.CancelFunc{},
		slots:       make(chan struct{}, concurrency),
		closeCh:     make(chan struct{}),
	}
	emit := srv.hub.PublishWorkflow
	services.WorkflowEngine.Emit = emit
	services.WorkflowService.Emit = emit
	srv.installSecurityEventHooks()
	srv.installCaseSSHHooks()
	services.WorkflowScheduler.Reload(services.WorkflowsSnapshot().SnapshotMap())
	if services.SyslogManager != nil {
		services.SyslogManager.Reload(services.WorkflowsSnapshot().SnapshotMap())
	}
	services.WorkflowScheduler.Start()
	return srv
}

// Close cooperatively stops SSE listeners and active prompt runs. It does not
// close the SQLite/runtime services, which remain owned by the caller.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		close(s.closeCh)
		s.runMu.Lock()
		s.closing = true
		cancels := make([]context.CancelFunc, 0, len(s.runCancels))
		for _, cancel := range s.runCancels {
			cancels = append(cancels, cancel)
		}
		s.runMu.Unlock()
		s.taskMu.Lock()
		for _, cancel := range s.taskCancels {
			cancels = append(cancels, cancel)
		}
		s.taskMu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
		if s.services.SyslogManager != nil {
			s.services.SyslogManager.Close()
		}
		if s.services.WorkflowScheduler != nil {
			s.services.WorkflowScheduler.Close()
		}
		if s.services.WorkflowService != nil {
			s.services.WorkflowService.Close()
		}
		done := make(chan struct{})
		go func() {
			s.tasksWG.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Unauthenticated endpoints.
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/auth/bootstrap", s.handleBootstrap)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)

	// Authenticated endpoints.
	mux.HandleFunc("POST /api/auth/logout", s.requireAuth(s.handleLogout))
	mux.HandleFunc("GET /api/auth/me", s.requireAuth(s.handleMe))
	mux.HandleFunc("POST /api/admin/api-token", s.requireAuth(s.handleCreateAPIToken))
	mux.HandleFunc("GET /api/admin/api-token", s.requireAuth(s.handleListAPITokens))
	mux.HandleFunc("DELETE /api/admin/api-token/{name}", s.requireAuth(s.handleDeleteAPIToken))

	mux.HandleFunc("GET /api/session", s.requireAuth(s.handleListSessions))
	mux.HandleFunc("POST /api/session", s.requireAuth(s.handleCreateSession))
	mux.HandleFunc("GET /api/session/{id}", s.requireAuth(s.handleGetSession))
	mux.HandleFunc("DELETE /api/session/{id}", s.requireAuth(s.handleDeleteSession))
	mux.HandleFunc("GET /api/session/{id}/messages", s.requireAuth(s.handleSessionMessages))
	mux.HandleFunc("GET /api/session/{id}/status", s.requireAuth(s.handleSessionStatus))
	mux.HandleFunc("POST /api/session/{id}/prompt", s.requireAuth(s.handleSessionPrompt))
	mux.HandleFunc("POST /api/session/{id}/abort", s.requireAuth(s.handleSessionAbort))
	mux.HandleFunc("GET /api/session/{id}/events", s.requireAuth(s.handleSessionEvents))

	mux.HandleFunc("GET /api/event", s.requireAuth(s.handleEvents))

	mux.HandleFunc("GET /api/agent", s.requireAuth(s.handleListAgents))
	mux.HandleFunc("GET /api/agent/{name}", s.requireAuth(s.handleGetAgent))
	mux.HandleFunc("POST /api/agent/reload", s.requireAuth(s.handleReloadAgents))

	mux.HandleFunc("GET /api/workflow", s.requireAuth(s.handleListWorkflows))
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		mux.HandleFunc(method+" /api/workflow/", s.requireAuth(s.handleWorkflowSubroutes))
	}

	mux.HandleFunc("GET /api/alert", s.requireAuth(s.handleListAlerts))
	mux.HandleFunc("POST /api/alert", s.requireAuth(s.handleCreateAlert))
	mux.HandleFunc("GET /api/alert/stats", s.requireAuth(s.handleAlertStats))
	mux.HandleFunc("GET /api/alert/{id}", s.requireAuth(s.handleGetAlert))
	mux.HandleFunc("GET /api/intel/", s.requireAuth(s.handleIntelSubroutes))
	mux.HandleFunc("GET /api/ioc/", s.requireAuth(s.handleIOCSubroutes))

	mux.HandleFunc("GET /api/case", s.requireAuth(s.handleListCases))
	mux.HandleFunc("POST /api/case", s.requireAuth(s.handleCreateCase))
	mux.HandleFunc("GET /api/case/{id}", s.requireAuth(s.handleGetCase))
	mux.HandleFunc("PATCH /api/case/{id}", s.requireAuth(s.handleUpdateCase))
	mux.HandleFunc("DELETE /api/case/{id}", s.requireAuth(s.handleDeleteCase))
	mux.HandleFunc("POST /api/case/{id}/comment", s.requireAuth(s.handleCommentCase))
	mux.HandleFunc("POST /api/case/{id}/link", s.requireAuth(s.handleLinkCase))
	mux.HandleFunc("GET /api/case/{id}/timeline", s.requireAuth(s.handleCaseTimeline))

	mux.HandleFunc("GET /api/host", s.requireAuth(s.handleListHosts))
	mux.HandleFunc("POST /api/host", s.requireAuth(s.handleCreateHost))
	mux.HandleFunc("GET /api/host/{name}", s.requireAuth(s.handleGetHost))
	mux.HandleFunc("DELETE /api/host/{name}", s.requireAuth(s.handleDeleteHost))
	mux.HandleFunc("POST /api/host/{name}/exec", s.requireAuth(s.handleSSHExec))
	mux.HandleFunc("POST /api/host/{name}/script", s.requireAuth(s.handleSSHRunScript))
	mux.HandleFunc("GET /api/admin/audit/ssh", s.requireAuth(s.handleSSHAudit))

	mux.HandleFunc("GET /api/skill", s.requireAuth(s.handleListSkills))
	mux.HandleFunc("POST /api/skill/install", s.requireAuth(s.handleInstallSkill))
	mux.HandleFunc("GET /api/skill/{name}", s.requireAuth(s.handleGetSkill))
	mux.HandleFunc("DELETE /api/skill/{name}", s.requireAuth(s.handleDeleteSkill))

	mux.HandleFunc("GET /api/task", s.requireAuth(s.handleListTasks))
	mux.HandleFunc("GET /api/task/{id}", s.requireAuth(s.handleGetTask))
	mux.HandleFunc("POST /api/task/{id}/cancel", s.requireAuth(s.handleCancelTask))

	mux.HandleFunc("GET /", s.handleIndex)
	return s.recoverMiddleware(mux)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": "tianguan", "api": "/api", "health": "/api/health"})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": "dev"})
}

type identityContextKey struct{}

func identityFrom(ctx context.Context) *auth.Identity {
	v, _ := ctx.Value(identityContextKey{}).(*auth.Identity)
	return v
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var ident *auth.Identity
		var err error
		if header := r.Header.Get("Authorization"); header != "" {
			parts := strings.Fields(header)
			if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
				writeError(w, http.StatusUnauthorized, "unauthorized", "invalid Authorization header", nil)
				return
			}
			ident, err = s.auth.AuthenticateBearer(parts[1])
		} else if cookie, cookieErr := r.Cookie(auth.LoginCookieName); cookieErr == nil {
			ident, err = s.auth.AuthenticateCookie(cookie.Value)
		} else {
			err = auth.ErrUnauthorized
		}
		if err != nil || ident == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required or token invalid", nil)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), identityContextKey{}, ident)))
	}
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				writeError(w, http.StatusInternalServerError, "internal", fmt.Sprintf("panic: %v", recovered), nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		_, _ = w.Write([]byte(`{"error":{"code":"internal","message":"marshal response failed"}}` + "\n"))
		return
	}
	_, _ = w.Write(append(data, '\n'))
}

func writeError(w http.ResponseWriter, status int, code, message string, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message, "detail": detail}})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func errorStatus(err error) (int, string) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		return http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, auth.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, auth.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, auth.ErrInvalidArgument):
		return http.StatusBadRequest, "invalid_argument"
	default:
		return http.StatusInternalServerError, "internal"
	}
}
