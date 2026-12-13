package server

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"tianguan/internal/alert"
)

func parseIntQuery(r *http.Request, key string, def int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil || v < 0 {
		return def
	}
	return v
}

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	items, total, err := s.services.Alerts.List(r.Context(), alert.Filter{
		Severity: q.Get("severity"), Verdict: q.Get("verdict"), IOC: q.Get("ioc"), CaseID: q.Get("case_id"),
		Unhandled: q.Get("unhandled") == "1" || q.Get("unhandled") == "true", Query: q.Get("q"),
		Limit: parseIntQuery(r, "limit", 50), Offset: parseIntQuery(r, "offset", 0),
	})
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": parseIntQuery(r, "limit", 50), "offset": parseIntQuery(r, "offset", 0)})
}

func (s *Server) handleCreateAlert(w http.ResponseWriter, r *http.Request) {
	var input alert.Input
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	if input.CaseID != "" {
		resolvedCase, caseErr := s.services.Cases.Get(r.Context(), input.CaseID)
		if caseErr != nil {
			writeCaseError(w, caseErr)
			return
		}
		input.CaseID = resolvedCase.ID
	}
	written, err := s.services.Alerts.Write(r.Context(), []alert.Input{input})
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	if input.CaseID != "" {
		_, _, _ = s.services.Cases.Link(r.Context(), input.CaseID, "alert", written[0].ID, actorFromIdentity(identityFrom(r.Context())))
	}
	writeJSON(w, http.StatusCreated, written[0])
}

func (s *Server) handleGetAlert(w http.ResponseWriter, r *http.Request) {
	item, err := s.services.Alerts.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, alert.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "alert not found", nil)
		return
	}
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleAlertStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.services.Alerts.Stats(r.Context())
	if err != nil {
		writeInternalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// encodedSubpath splits the escaped request path. Unlike URL.Path, this keeps
// %2F inside one segment, which is essential for url IOC values containing '/'.
func encodedSubpath(escapedPath, prefix string) ([]string, bool) {
	if !strings.HasPrefix(escapedPath, prefix) {
		return nil, false
	}
	rest := strings.Trim(strings.TrimPrefix(escapedPath, prefix), "/")
	if rest == "" {
		return []string{}, true
	}
	parts := strings.Split(rest, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		decoded, err := url.PathUnescape(part)
		if err != nil {
			return nil, false
		}
		out = append(out, decoded)
	}
	return out, true
}

func (s *Server) handleIntelSubroutes(w http.ResponseWriter, r *http.Request) {
	parts, ok := encodedSubpath(r.URL.EscapedPath(), "/api/intel/")
	if !ok || len(parts) != 2 {
		writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
		return
	}
	q := r.URL.Query()
	refresh := q.Get("refresh") == "1" || q.Get("refresh") == "true"
	res, err := s.services.LookupIntel(r.Context(), parts[0], parts[1], refresh, q.Get("provider"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleIOCSubroutes(w http.ResponseWriter, r *http.Request) {
	parts, ok := encodedSubpath(r.URL.EscapedPath(), "/api/ioc/")
	if !ok || len(parts) != 2 || parts[1] != "correlate" {
		writeError(w, http.StatusNotFound, "not_found", "route not found", nil)
		return
	}
	res, err := s.services.CorrelateIOC(r.Context(), parts[0])
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
