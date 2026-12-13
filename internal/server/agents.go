package server

import (
	"net/http"

	"tianguan/internal/agent"
)

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	items := s.services.AgentsSnapshot().List()
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limit": len(items), "offset": 0})
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	def, ok := s.services.AgentsSnapshot().Get(r.PathValue("name"))
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "agent not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) handleReloadAgents(w http.ResponseWriter, r *http.Request) {
	registry, err := agent.Load(s.services.Paths.Agents, s.services.Workdir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	s.services.ReplaceAgents(registry)
	writeJSON(w, http.StatusOK, map[string]any{"reloaded": true, "total": len(registry.List())})
}
