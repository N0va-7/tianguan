package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"tianguan/internal/agent"
	"tianguan/internal/client"
	"tianguan/internal/provider"
	runtime "tianguan/internal/runtime"
	"tianguan/internal/session"
)

type serverTestProvider struct {
	mu      sync.Mutex
	started chan struct{}
	block   bool
}

func (p *serverTestProvider) ID() string { return "fake" }
func (p *serverTestProvider) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "fake-model"}}, nil
}
func (p *serverTestProvider) Chat(ctx context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
	return p.stream(ctx, req, nil)
}
func (p *serverTestProvider) ChatStream(ctx context.Context, req *provider.ChatRequest, emit func(provider.StreamChunk)) (*provider.ChatResponse, error) {
	return p.stream(ctx, req, emit)
}
func (p *serverTestProvider) stream(ctx context.Context, req *provider.ChatRequest, emit func(provider.StreamChunk)) (*provider.ChatResponse, error) {
	p.mu.Lock()
	if p.started != nil {
		select {
		case <-p.started:
		default:
			close(p.started)
		}
	}
	block := p.block
	p.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if emit != nil {
		emit(provider.StreamChunk{Type: "text_delta", Delta: "server "})
		emit(provider.StreamChunk{Type: "text_delta", Delta: "ok"})
	}
	return &provider.ChatResponse{
		Message:    provider.Message{Role: "assistant", Parts: []provider.Part{{Type: "text", Text: "server ok"}}},
		StopReason: "end_turn",
		Usage:      provider.TokenUsage{InputTokens: 2, OutputTokens: 3},
	}, nil
}

type serverFixture struct {
	services *runtime.Services
	provider *serverTestProvider
	http     *httptest.Server
}

func newServerFixture(t *testing.T) *serverFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	services, err := runtime.OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { services.Close() })
	fake := &serverTestProvider{}
	services.Runner.ProviderFor = func(def *agent.Definition, override *agent.ModelRef) (provider.Provider, string, error) {
		return fake, "fake-model", nil
	}
	httpServer := httptest.NewServer(New(services).Handler())
	t.Cleanup(httpServer.Close)
	return &serverFixture{services: services, provider: fake, http: httpServer}
}

func postJSON(t *testing.T, base, path, token string, body any, out any) *client.APIError {
	t.Helper()
	c, err := client.New(base, token)
	if err != nil {
		t.Fatal(err)
	}
	err = c.PostJSON(context.Background(), path, body, out)
	if err == nil {
		return nil
	}
	if apiErr, ok := err.(*client.APIError); ok {
		return apiErr
	}
	t.Fatalf("non-api error: %v", err)
	return nil
}

func TestHTTPAuthSessionPromptAndSSE(t *testing.T) {
	fx := newServerFixture(t)
	c, err := client.New(fx.http.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	var health map[string]any
	if err := c.GetJSON(context.Background(), "/health", &health); err != nil || health["ok"] != true {
		t.Fatalf("health: %v %+v", err, health)
	}
	var unauthorized map[string]any
	if err := c.PostJSON(context.Background(), "/session", map[string]any{"agent": "sentinel"}, &unauthorized); err == nil {
		t.Fatal("unauthenticated session creation must fail")
	} else if apiErr, ok := err.(*client.APIError); !ok || apiErr.Status != http.StatusUnauthorized {
		t.Fatalf("want 401, got %v", err)
	}

	var boot map[string]any
	if apiErr := postJSON(t, fx.http.URL, "/auth/bootstrap", "", map[string]any{"username": "admin", "password": "correct horse battery"}, &boot); apiErr != nil {
		t.Fatalf("bootstrap: %v", apiErr)
	}
	var login struct {
		Token string `json:"token"`
	}
	if apiErr := postJSON(t, fx.http.URL, "/auth/login", "", map[string]any{"username": "admin", "password": "correct horse battery"}, &login); apiErr != nil {
		t.Fatalf("login: %v", apiErr)
	}
	var tokenResponse struct {
		Token string `json:"token"`
	}
	if apiErr := postJSON(t, fx.http.URL, "/admin/api-token", login.Token, map[string]any{"name": "cli"}, &tokenResponse); apiErr != nil {
		t.Fatalf("create api token: %v", apiErr)
	}
	apiToken := tokenResponse.Token
	var me struct {
		Username string `json:"username"`
		Kind     string `json:"auth_kind"`
	}
	authed, _ := client.New(fx.http.URL, apiToken)
	if err := authed.GetJSON(context.Background(), "/auth/me", &me); err != nil {
		t.Fatalf("me: %v", err)
	}
	if me.Kind != "token" || me.Username != "cli" {
		t.Fatalf("me: %+v", me)
	}

	var sess session.Session
	if err := authed.PostJSON(context.Background(), "/session", map[string]any{"agent": "sentinel", "workdir": fx.services.Workdir}, &sess); err != nil {
		t.Fatalf("create session: %v", err)
	}

	sseCtx, cancelSSE := context.WithCancel(context.Background())
	defer cancelSSE()
	resp, err := authed.ConnectEvents(sseCtx, []string{"session:" + sess.ID}, false)
	if err != nil {
		t.Fatalf("connect events: %v", err)
	}
	stream := client.NewSSEStream(resp)
	type seenEvent struct {
		Type string `json:"type"`
	}
	var mu sync.Mutex
	seenTypes := map[string]int{}
	idle := make(chan struct{})
	var idleOnce sync.Once
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		_ = stream.ReadLoop(sseCtx, func(eventType string, data []byte) {
			var env seenEvent
			if json.Unmarshal(data, &env) == nil {
				mu.Lock()
				seenTypes[env.Type]++
				mu.Unlock()
				if env.Type == "session.status" {
					var full struct {
						Data struct {
							SessionID string `json:"session_id"`
							Status    string `json:"status"`
						} `json:"data"`
					}
					if json.Unmarshal(data, &full) == nil && full.Data.SessionID == sess.ID && full.Data.Status == string(session.StatusIdle) {
						idleOnce.Do(func() { close(idle) })
					}
				}
			}
		})
	}()

	var result session.RunResult
	if err := authed.PostJSON(context.Background(), "/session/"+sess.ID+"/prompt", map[string]any{"text": "say ok"}, &result); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if !result.Success || result.Result != "server ok" || result.SessionID != sess.ID {
		t.Fatalf("result: %+v", result)
	}
	select {
	case <-idle:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle SSE event")
	}
	cancelSSE()
	<-streamDone
	mu.Lock()
	defer mu.Unlock()
	for _, typ := range []string{"session.status", "session.delta", "session.part"} {
		if seenTypes[typ] == 0 {
			t.Fatalf("missing SSE event type %s; seen %v", typ, seenTypes)
		}
	}

	var messages struct {
		Messages []session.StoredMessage `json:"messages"`
	}
	if err := authed.GetJSON(context.Background(), "/session/"+sess.ID+"/messages", &messages); err != nil {
		t.Fatalf("messages: %v", err)
	}
	if len(messages.Messages) != 2 {
		t.Fatalf("want user+assistant, got %+v", messages.Messages)
	}
}

func TestPromptWaitFalseTaskCancelAndSessionAbort(t *testing.T) {
	fx := newServerFixture(t)
	fx.provider.block = true
	fx.provider.started = make(chan struct{})
	var boot map[string]any
	if apiErr := postJSON(t, fx.http.URL, "/auth/bootstrap", "", map[string]any{"username": "admin", "password": "correct horse battery"}, &boot); apiErr != nil {
		t.Fatalf("bootstrap: %v", apiErr)
	}
	var login struct {
		Token string `json:"token"`
	}
	if apiErr := postJSON(t, fx.http.URL, "/auth/login", "", map[string]any{"username": "admin", "password": "correct horse battery"}, &login); apiErr != nil {
		t.Fatalf("login: %v", apiErr)
	}
	authed, _ := client.New(fx.http.URL, login.Token)
	var sess session.Session
	if err := authed.PostJSON(context.Background(), "/session", map[string]any{"agent": "sentinel"}, &sess); err != nil {
		t.Fatalf("create session: %v", err)
	}
	var accepted struct {
		TaskID string `json:"task_id"`
		Status string `json:"status"`
	}
	if err := authed.PostJSON(context.Background(), "/session/"+sess.ID+"/prompt?wait=false", map[string]any{"text": "block"}, &accepted); err != nil {
		t.Fatalf("async prompt: %v", err)
	}
	if accepted.TaskID == "" {
		t.Fatalf("missing task id: %+v", accepted)
	}
	select {
	case <-fx.provider.started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider did not start")
	}
	var cancelResponse struct {
		Cancelled bool `json:"cancelled"`
	}
	if err := authed.PostJSON(context.Background(), "/task/"+accepted.TaskID+"/cancel", map[string]any{}, &cancelResponse); err != nil {
		t.Fatalf("cancel task: %v", err)
	}
	if !cancelResponse.Cancelled {
		t.Fatalf("task cancel did not find active run: %+v", cancelResponse)
	}
	waitTaskStatus := func(taskID, want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			var item struct {
				Status string `json:"status"`
			}
			if err := authed.GetJSON(context.Background(), "/task/"+taskID, &item); err == nil {
				if item.Status == want {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("task %s did not become %s; last %+v", taskID, want, item)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitTaskStatus(accepted.TaskID, "cancelled")

	// Aborting by session uses the same cooperative cancellation path. Use a
	// fresh session because the first cancelled task may still be unwinding.
	fx.provider.mu.Lock()
	fx.provider.started = make(chan struct{})
	fx.provider.mu.Unlock()
	var sess2 session.Session
	if err := authed.PostJSON(context.Background(), "/session", map[string]any{"agent": "sentinel"}, &sess2); err != nil {
		t.Fatalf("create second session: %v", err)
	}
	if err := authed.PostJSON(context.Background(), "/session/"+sess2.ID+"/prompt?wait=false", map[string]any{"text": "block"}, &accepted); err != nil {
		t.Fatalf("second async prompt: %v", err)
	}
	select {
	case <-fx.provider.started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider did not start second run")
	}
	var abort struct {
		Aborted bool `json:"aborted"`
	}
	if err := authed.PostJSON(context.Background(), "/session/"+sess2.ID+"/abort", map[string]any{}, &abort); err != nil {
		t.Fatalf("abort: %v", err)
	}
	if !abort.Aborted {
		t.Fatalf("abort did not find active run: %+v", abort)
	}
	waitTaskStatus(accepted.TaskID, "cancelled")
}

func TestSessionDeleteLifecycle(t *testing.T) {
	fx := newServerFixture(t)
	var boot map[string]any
	if apiErr := postJSON(t, fx.http.URL, "/auth/bootstrap", "", map[string]any{"username": "admin", "password": "correct horse battery"}, &boot); apiErr != nil {
		t.Fatalf("bootstrap: %v", apiErr)
	}
	var login struct {
		Token string `json:"token"`
	}
	if apiErr := postJSON(t, fx.http.URL, "/auth/login", "", map[string]any{"username": "admin", "password": "correct horse battery"}, &login); apiErr != nil {
		t.Fatalf("login: %v", apiErr)
	}
	authed, _ := client.New(fx.http.URL, login.Token)
	var sess session.Session
	if err := authed.PostJSON(context.Background(), "/session", map[string]any{"agent": "sentinel"}, &sess); err != nil {
		t.Fatalf("create session: %v", err)
	}
	var deleted map[string]any
	if err := authed.DeleteJSON(context.Background(), "/session/"+sess.ID, &deleted); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var out map[string]any
	err := authed.GetJSON(context.Background(), "/session/"+sess.ID, &out)
	if apiErr, ok := err.(*client.APIError); !ok || apiErr.Status != http.StatusNotFound {
		t.Fatalf("deleted session should be 404, got %v", err)
	}
}
