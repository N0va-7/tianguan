package server

import (
	"errors"
	"net/http"

	"tianguan/internal/skill"
)

func writeSkillError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, skill.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "skill not found", nil)
	default:
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
	}
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	items, err := s.services.Skills.List()
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "limit": len(items), "offset": 0})
}

func (s *Server) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	item, err := s.services.Skills.Get(r.PathValue("name"))
	if err != nil {
		writeSkillError(w, err)
		return
	}
	if ref := r.URL.Query().Get("reference"); ref != "" {
		content, err := item.Reference(ref)
		if err != nil {
			writeSkillError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": item.Name, "reference": ref, "content": content})
		return
	}
	writeJSON(w, http.StatusOK, item)
}

type installSkillRequest struct {
	Source string `json:"source"`
}

func (s *Server) handleInstallSkill(w http.ResponseWriter, r *http.Request) {
	var req installSkillRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	result, err := s.services.Skills.Install(req.Source)
	if err != nil {
		writeSkillError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := s.services.Skills.Remove(name); err != nil {
		writeSkillError(w, err)
		return
	}
	_, stillVisible := s.services.Skills.Get(name)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "still_visible_from_embedded_or_project": stillVisible == nil})
}
