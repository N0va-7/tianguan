package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func parseChannels(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		out = []string{"*"}
	}
	return out
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	patterns := parseChannels(r.URL.Query().Get("channels"))
	replay := r.URL.Query().Get("replay") != "0" && r.URL.Query().Get("replay") != "false"
	s.serveSSE(w, r, patterns, replay)
}

func (s *Server) handleSessionEvents(w http.ResponseWriter, r *http.Request) {
	sess := s.getSessionOr404(w, r.PathValue("id"))
	if sess == nil {
		return
	}
	replay := r.URL.Query().Get("replay") != "0" && r.URL.Query().Get("replay") != "false"
	s.serveSSE(w, r, []string{"session:" + sess.ID}, replay)
}

func writeSSEEvent(w http.ResponseWriter, env EventEnvelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	if env.Seq != 0 {
		fmt.Fprintf(w, "id: %d\n", env.Seq)
	}
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", env.Type, data)
	return nil
}

func (s *Server) serveSSE(w http.ResponseWriter, r *http.Request, patterns []string, replay bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal", "response writer does not support streaming", nil)
		return
	}
	replayEvents, events, closeSub := s.hub.Subscribe(patterns, replay)
	defer closeSub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": subscribed\n\n")
	flusher.Flush()

	if replay {
		for _, env := range replayEvents {
			if err := writeSSEEvent(w, env); err != nil {
				return
			}
		}
		flusher.Flush()
	}

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.closeCh:
			return
		case env, ok := <-events:
			if !ok {
				return
			}
			if err := writeSSEEvent(w, env); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			env := EventEnvelope{Type: "heartbeat", TS: time.Now().UTC().Format(time.RFC3339), Channel: "*", Data: map[string]any{}}
			if err := writeSSEEvent(w, env); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
