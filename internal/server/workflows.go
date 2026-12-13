package server

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"tianguan/internal/workflow"
)

func (s *Server) reloadWorkflows() (*workflow.Registry, error) {
	registry, err := workflow.Load(s.services.Paths.Workflows, s.services.Workdir)
	if err != nil {
		return nil, err
	}
	s.services.ReplaceWorkflows(registry)
	return registry, nil
}

func writeWorkflowError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeError(w, http.StatusNotFound, "not_found", "workflow run not found", nil)
	case errors.Is(err, workflow.ErrQueueFull):
		writeError(w, http.StatusTooManyRequests, "queue_full", err.Error(), nil)
	case strings.Contains(err.Error(), "not found"):
		writeError(w, http.StatusNotFound, "not_found", err.Error(), nil)
	case strings.Contains(err.Error(), "invalid workflow") || strings.Contains(err.Error(), "invalid workflow id"):
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
	default:
		writeInternalError(w, err)
	}
}

func (s *Server) workflowOr404(w http.ResponseWriter, id string) *workflow.Workflow {
	wf, ok := s.services.WorkflowsSnapshot().Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("workflow %q not found", id), nil)
		return nil
	}
	return wf
}

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	items := s.services.WorkflowsSnapshot().List()
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limit": len(items), "offset": 0})
}

func (s *Server) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wf := s.workflowOr404(w, id)
	if wf == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workflow": wf,
		"runtime": map[string]any{
			"queue":     s.services.WorkflowService.QueueState(id),
			"scheduler": s.services.WorkflowScheduler.State(id),
			// Syslog listeners are intentionally empty until M5.
			"listeners": []any{},
		},
	})
}

type putWorkflowRequest struct {
	Workflow workflow.Workflow `json:"workflow"`
	Markdown string            `json:"markdown,omitempty"`
}

func (s *Server) handlePutWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req putWorkflowRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	path, err := workflow.Save(s.services.Paths.Workflows, id, &req.Workflow, req.Markdown)
	if err != nil {
		writeWorkflowError(w, err)
		return
	}
	registry, err := s.reloadWorkflows()
	if err != nil {
		writeInternalError(w, err)
		return
	}
	wf, _ := registry.Get(id)
	writeJSON(w, http.StatusOK, map[string]any{"saved": true, "path": path, "workflow": wf})
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.services.WorkflowStore.DeleteRuns(id); err != nil {
		writeInternalError(w, err)
		return
	}
	if err := workflow.DeleteFile(s.services.Paths.Workflows, id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "not_found", "workflow file not found in user workflows directory", nil)
			return
		}
		writeInternalError(w, err)
		return
	}
	registry, err := s.reloadWorkflows()
	if err != nil {
		writeInternalError(w, err)
		return
	}
	_, stillPresent := registry.Get(id)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "embedded_still_present": stillPresent})
}

type validateWorkflowRequest struct {
	Workflow workflow.Workflow `json:"workflow"`
}

func (s *Server) handleValidateWorkflow(w http.ResponseWriter, r *http.Request) {
	var req validateWorkflowRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	errs := workflow.Validate(&req.Workflow)
	writeJSON(w, http.StatusOK, map[string]any{"valid": len(errs) == 0, "errors": errs})
}

type runWorkflowRequest struct {
	Inputs map[string]any `json:"inputs"`
}

func (s *Server) startWorkflowRun(w http.ResponseWriter, wf *workflow.Workflow, inputs map[string]any, trigger string) {
	ex, err := s.services.WorkflowService.RunAsync(wf, inputs, trigger)
	if err != nil {
		writeWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": ex.ID, "workflow_id": ex.WorkflowID, "status": ex.Status})
}

func (s *Server) handleRunWorkflow(w http.ResponseWriter, r *http.Request) {
	wf := s.workflowOr404(w, r.PathValue("id"))
	if wf == nil {
		return
	}
	var req runWorkflowRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	s.startWorkflowRun(w, wf, req.Inputs, "manual")
}

func (s *Server) handleTriggerWorkflow(w http.ResponseWriter, r *http.Request) {
	wf := s.workflowOr404(w, r.PathValue("id"))
	if wf == nil {
		return
	}
	hasWebhook := false
	for _, trig := range wf.Triggers {
		if trig.Type == "webhook" {
			hasWebhook = true
			break
		}
	}
	if !hasWebhook {
		writeError(w, http.StatusConflict, "conflict", "workflow does not declare a webhook trigger", nil)
		return
	}
	var inputs map[string]any
	if err := decodeJSON(r, &inputs); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	s.startWorkflowRun(w, wf, inputs, "webhook")
}

func (s *Server) handleGetWorkflowRun(w http.ResponseWriter, r *http.Request) {
	ex, err := s.services.WorkflowStore.GetRun(r.PathValue("run_id"))
	if err != nil {
		writeWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ex)
}

func (s *Server) handleListWorkflowRuns(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if wf := s.workflowOr404(w, id); wf == nil {
		return
	}
	limit := queryInt(r, "limit", 50, 200)
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		offset = queryInt(r, "offset", 0, 0)
	}
	items, err := s.services.WorkflowStore.ListRuns(id, limit, offset)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limit": limit, "offset": offset})
}

type testWorkflowNodeRequest struct {
	Workflow   *workflow.Workflow `json:"workflow,omitempty"`
	WorkflowID string             `json:"workflow_id,omitempty"`
	NodeID     string             `json:"node_id"`
	Inputs     map[string]any     `json:"inputs"`
}

func (s *Server) handleTestWorkflowNode(w http.ResponseWriter, r *http.Request) {
	var req testWorkflowNodeRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	if req.NodeID == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "node_id is required", map[string]any{"field": "node_id"})
		return
	}
	var wf *workflow.Workflow
	if req.Workflow != nil {
		wf = req.Workflow
		if errs := workflow.Validate(wf); len(errs) > 0 {
			writeError(w, http.StatusBadRequest, "invalid_argument", "invalid workflow: "+strings.Join(errs, "; "), nil)
			return
		}
	} else {
		var ok bool
		wf, ok = s.services.WorkflowsSnapshot().Get(req.WorkflowID)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", fmt.Sprintf("workflow %q not found", req.WorkflowID), nil)
			return
		}
	}
	res, err := s.services.WorkflowEngine.TestNode(r.Context(), wf, req.NodeID, req.Inputs)
	if err != nil {
		writeWorkflowError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleWorkflowListeners(w http.ResponseWriter, r *http.Request) {
	// Syslog listeners are M5. Returning a successful empty list keeps the API
	// shape stable for CLI/external agents.
	writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "total": 0})
}

// handleWorkflowSubroutes dispatches the workflow subtree manually. The SPEC
// route table contains /workflow/run/{run_id} and /workflow/{id}/runs, which
// intentionally overlap in net/http's wildcard lattice; this dispatcher keeps
// the public API exactly as specified.
func (s *Server) handleWorkflowSubroutes(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/workflow/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
		return
	}
	if len(parts) == 1 {
		switch parts[0] {
		case "validate":
			if r.Method == http.MethodPost {
				s.handleValidateWorkflow(w, r)
				return
			}
		case "test-node":
			if r.Method == http.MethodPost {
				s.handleTestWorkflowNode(w, r)
				return
			}
		case "listeners":
			if r.Method == http.MethodGet {
				s.handleWorkflowListeners(w, r)
				return
			}
		default:
			if r.Method == http.MethodGet || r.Method == http.MethodPut || r.Method == http.MethodDelete {
				r.SetPathValue("id", parts[0])
				switch r.Method {
				case http.MethodGet:
					s.handleGetWorkflow(w, r)
				case http.MethodPut:
					s.handlePutWorkflow(w, r)
				case http.MethodDelete:
					s.handleDeleteWorkflow(w, r)
				}
				return
			}
		}
	}
	if len(parts) == 2 {
		if parts[0] == "run" && r.Method == http.MethodGet {
			r.SetPathValue("run_id", parts[1])
			s.handleGetWorkflowRun(w, r)
			return
		}
		r.SetPathValue("id", parts[0])
		switch parts[1] {
		case "run":
			if r.Method == http.MethodPost {
				s.handleRunWorkflow(w, r)
				return
			}
		case "trigger":
			if r.Method == http.MethodPost {
				s.handleTriggerWorkflow(w, r)
				return
			}
		case "runs":
			if r.Method == http.MethodGet {
				s.handleListWorkflowRuns(w, r)
				return
			}
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
}
