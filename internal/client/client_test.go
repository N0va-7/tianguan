package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewValidatesURL(t *testing.T) {
	if _, err := New("", ""); err == nil {
		t.Fatal("empty URL accepted")
	}
	if _, err := New("not a url", ""); err == nil {
		t.Fatal("invalid URL accepted")
	}
	c, err := New("http://127.0.0.1:7717/", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL != "http://127.0.0.1:7717" {
		t.Fatalf("trailing slash not trimmed: %q", c.BaseURL)
	}
}

func TestDoJSONSendsAuthAndDecodes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/thing" {
			t.Errorf("bad path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("bad auth header: %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["key"] != "value" {
			t.Errorf("bad request body: %v %v", body, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"n":3}`))
	}))
	defer server.Close()
	c, err := New(server.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		OK bool `json:"ok"`
		N  int  `json:"n"`
	}
	if err := c.PostJSON(context.Background(), "/thing", map[string]any{"key": "value"}, &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.N != 3 {
		t.Fatalf("bad decode: %+v", out)
	}
}

func TestDoJSONAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"bad token","detail":{"reason":"expired"}}}`))
	}))
	defer server.Close()
	c, err := New(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	err = c.GetJSON(context.Background(), "/session", nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("not an APIError: %v", err)
	}
	if apiErr.Status != 401 || apiErr.Code != "unauthorized" || apiErr.Message != "bad token" {
		t.Fatalf("bad APIError: %+v", apiErr)
	}
	if apiErr.Detail["reason"] != "expired" {
		t.Fatalf("detail missing: %+v", apiErr.Detail)
	}
}

func TestSSEReadLoop(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(": heartbeat\n\nevent: session.delta\ndata: {\"delta\":\"he\"}\ndata: {\"x\":1}\n\nevent: session.status\ndata: {\"status\":\"idle\"}\n\n"))
	}))
	defer server.Close()
	c, err := New(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.ConnectEvents(ctx, []string{"session:abc"}, false)
	if err != nil {
		t.Fatal(err)
	}
	stream := NewSSEStream(resp)
	type frame struct {
		typ  string
		data string
	}
	frames := []frame{}
	err = stream.ReadLoop(ctx, func(eventType string, data []byte) {
		frames = append(frames, frame{eventType, string(data)})
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 {
		t.Fatalf("frames: %+v", frames)
	}
	if frames[0].typ != "session.delta" || !strings.Contains(frames[0].data, "\n") {
		t.Fatalf("multi-line data frame wrong: %+v", frames[0])
	}
	if frames[1].typ != "session.status" {
		t.Fatalf("second frame wrong: %+v", frames[1])
	}
}
