package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"tianguan/internal/host"
)

func writeHostError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, host.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "host not found", nil)
	case errors.Is(err, host.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "host already exists", nil)
	case strings.Contains(err.Error(), "required") || strings.Contains(err.Error(), "must") || strings.Contains(err.Error(), "never put"):
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
	default:
		writeInternalError(w, err)
	}
}

func (s *Server) handleListHosts(w http.ResponseWriter, r *http.Request) {
	items, err := s.services.Hosts.List()
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limit": len(items), "offset": 0})
}

func (s *Server) handleCreateHost(w http.ResponseWriter, r *http.Request) {
	var input host.Host
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	created, err := s.services.Hosts.Create(input)
	if err != nil {
		writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetHost(w http.ResponseWriter, r *http.Request) {
	item, err := s.services.Hosts.Get(r.PathValue("name"))
	if err != nil {
		writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteHost(w http.ResponseWriter, r *http.Request) {
	if err := s.services.Hosts.Delete(r.PathValue("name")); err != nil {
		writeHostError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

type sshExecAPIRequest struct {
	Command     string `json:"command"`
	Script      string `json:"script"`
	Interpreter string `json:"interpreter,omitempty"`
	TimeoutS    int    `json:"timeout_s,omitempty"`
	CaseID      string `json:"case_id,omitempty"`
}

func sshAPICaller(r *http.Request) host.Caller {
	ident := identityFrom(r.Context())
	if ident == nil {
		return host.Caller{Kind: "cli", ID: "unknown"}
	}
	return host.Caller{Kind: "cli", ID: ident.Username}
}

func (s *Server) executeSSHAPI(w http.ResponseWriter, r *http.Request, script bool) {
	var req sshExecAPIRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	timeout := time.Duration(req.TimeoutS) * time.Second
	execReq := host.ExecRequest{Host: r.PathValue("name"), Timeout: timeout, Caller: sshAPICaller(r)}
	if script {
		execReq.Script = req.Script
		execReq.Interpreter = req.Interpreter
	} else {
		execReq.Command = req.Command
	}
	if req.CaseID != "" {
		if _, err := s.services.Cases.Get(r.Context(), req.CaseID); err != nil {
			writeCaseError(w, err)
			return
		}
	}
	res, err := s.services.SSH.Execute(r.Context(), execReq)
	if err != nil {
		writeHostError(w, err)
		return
	}
	if req.CaseID != "" && res.AuditID != "" {
		_, _, _ = s.services.Cases.Link(r.Context(), req.CaseID, "ssh_audit", res.AuditID, actorFromIdentity(identityFrom(r.Context())))
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSSHExec(w http.ResponseWriter, r *http.Request) {
	s.executeSSHAPI(w, r, false)
}

func (s *Server) handleSSHRunScript(w http.ResponseWriter, r *http.Request) {
	s.executeSSHAPI(w, r, true)
}

func (s *Server) handleSSHAudit(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100, 1000)
	items, err := s.services.SSHAudit.List(r.Context(), limit)
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limit": limit, "offset": 0})
}
