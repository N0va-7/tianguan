package server

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"tianguan/internal/auth"
	"tianguan/internal/kase"
)

func actorFromIdentity(ident *auth.Identity) string {
	if ident == nil {
		return "user:unknown"
	}
	if ident.Kind == auth.KindToken {
		return "ext:" + ident.Username
	}
	return "user:" + ident.Username
}

func writeCaseError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, kase.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "case not found", nil)
	case strings.Contains(err.Error(), "not found"):
		writeError(w, http.StatusNotFound, "not_found", err.Error(), nil)
	case strings.Contains(err.Error(), "required"), strings.Contains(err.Error(), "must be"), strings.Contains(err.Error(), "non-empty") || strings.Contains(err.Error(), "ambiguous"):
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
	default:
		writeInternalError(w, err)
	}
}

func (s *Server) handleListCases(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	items, total, err := s.services.Cases.List(r.Context(), kase.Filter{
		Status: q.Get("status"), Severity: q.Get("severity"), Query: q.Get("q"),
		Limit: queryInt(r, "limit", 50, 500), Offset: queryInt(r, "offset", 0, 0),
	})
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": queryInt(r, "limit", 50, 500), "offset": queryInt(r, "offset", 0, 0)})
}

func (s *Server) handleCreateCase(w http.ResponseWriter, r *http.Request) {
	var input kase.Input
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	details, err := s.services.Cases.Create(r.Context(), input, actorFromIdentity(identityFrom(r.Context())))
	if err != nil {
		writeCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, details)
}

func (s *Server) handleGetCase(w http.ResponseWriter, r *http.Request) {
	details, err := s.services.Cases.Details(r.Context(), r.PathValue("id"))
	if err != nil {
		writeCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, details)
}

func (s *Server) handleUpdateCase(w http.ResponseWriter, r *http.Request) {
	var patch kase.Patch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	updated, err := s.services.Cases.Update(r.Context(), r.PathValue("id"), patch, actorFromIdentity(identityFrom(r.Context())))
	if err != nil {
		writeCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteCase(w http.ResponseWriter, r *http.Request) {
	if err := s.services.Cases.Delete(r.Context(), r.PathValue("id"), actorFromIdentity(identityFrom(r.Context()))); err != nil {
		writeCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

type caseCommentRequest struct {
	Markdown string `json:"markdown"`
}

func commentMarkdownFromRequest(r *http.Request) (string, error) {
	contentType := r.Header.Get("Content-Type")
	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			return "", err
		}
		if markdown := r.FormValue("markdown"); strings.TrimSpace(markdown) != "" {
			return markdown, nil
		}
		for _, key := range []string{"file", "report"} {
			file, _, err := r.FormFile(key)
			if err == nil {
				defer file.Close()
				data, err := io.ReadAll(io.LimitReader(file, 16<<20))
				if err != nil {
					return "", err
				}
				return string(data), nil
			}
		}
		return "", nil
	}
	var req caseCommentRequest
	if err := decodeJSON(r, &req); err != nil {
		return "", err
	}
	return req.Markdown, nil
}

func (s *Server) handleCommentCase(w http.ResponseWriter, r *http.Request) {
	markdown, err := commentMarkdownFromRequest(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	event, err := s.services.Cases.Comment(r.Context(), r.PathValue("id"), markdown, actorFromIdentity(identityFrom(r.Context())))
	if err != nil {
		writeCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, event)
}

type caseLinkRequest struct {
	Kind  string `json:"kind"`
	RefID string `json:"ref_id"`
}

func (s *Server) handleLinkCase(w http.ResponseWriter, r *http.Request) {
	var req caseLinkRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	link, created, err := s.services.Cases.Link(r.Context(), r.PathValue("id"), req.Kind, req.RefID, actorFromIdentity(identityFrom(r.Context())))
	if err != nil {
		writeCaseError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"linked": true, "created": created, "link": link})
}

func (s *Server) handleCaseTimeline(w http.ResponseWriter, r *http.Request) {
	timeline, err := s.services.Cases.Timeline(r.Context(), r.PathValue("id"))
	if err != nil {
		writeCaseError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, timeline)
}
