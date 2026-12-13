package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tianguan/internal/agent"
	"tianguan/internal/provider"
	"tianguan/internal/storage"
	"tianguan/internal/tool"
	"tianguan/internal/tool/builtin"
)

type scriptedProvider struct {
	calls int
	seen  [][]provider.Message
}

func (p *scriptedProvider) ID() string { return "fake" }
func (p *scriptedProvider) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "fake-model"}}, nil
}
func (p *scriptedProvider) Chat(ctx context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
	return p.respond(req)
}
func (p *scriptedProvider) ChatStream(ctx context.Context, req *provider.ChatRequest, emit func(provider.StreamChunk)) (*provider.ChatResponse, error) {
	return p.respond(req)
}
func (p *scriptedProvider) respond(req *provider.ChatRequest) (*provider.ChatResponse, error) {
	p.calls++
	p.seen = append(p.seen, append([]provider.Message(nil), req.Messages...))
	if p.calls == 1 {
		return &provider.ChatResponse{
			Message: provider.Message{Role: "assistant", Parts: []provider.Part{
				{Type: "text", Text: "writing file"},
				{Type: "tool_call", ToolCall: &provider.ToolCall{ID: "call-1", Name: "file_write", Args: map[string]any{"path": "out.txt", "content": "agent wrote this"}}},
			}},
			StopReason: "tool_use",
			Usage:      provider.TokenUsage{InputTokens: 10, OutputTokens: 4, CostUSD: 0.001},
		}, nil
	}
	return &provider.ChatResponse{
		Message:    provider.Message{Role: "assistant", Parts: []provider.Part{{Type: "text", Text: "final answer"}}},
		StopReason: "end_turn",
		Usage:      provider.TokenUsage{InputTokens: 20, OutputTokens: 5, CostUSD: 0.002},
	}, nil
}

type runnerFixture struct {
	store   *Store
	runner  *Runner
	fake    *scriptedProvider
	workdir string
}

func newRunnerFixture(t *testing.T) runnerFixture {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	agents, err := agent.Load(filepath.Join(dir, "agents"), dir)
	if err != nil {
		t.Fatal(err)
	}
	tools := tool.NewRegistry()
	builtin.RegisterAll(tools)
	fake := &scriptedProvider{}
	store := NewStore(db)
	runner := NewRunner(store, agents, tools, func(def *agent.Definition, override *agent.ModelRef) (provider.Provider, string, error) {
		return fake, "fake-model", nil
	})
	return runnerFixture{store: store, runner: runner, fake: fake, workdir: dir}
}

func TestRunnerExecutesToolAndPersistsConversation(t *testing.T) {
	fx := newRunnerFixture(t)
	sess, err := fx.store.Create("sentinel", "", fx.workdir, nil)
	if err != nil {
		t.Fatal(err)
	}
	perm, err := tool.NewPermissionChecker(tool.ModeDefault, []string{"file_write"}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var events []Event
	result, err := fx.runner.Run(context.Background(), sess.ID, "write a file", RunOptions{Permission: perm, AllowedTools: []string{"file_write"}, Emit: func(ev Event) {
		events = append(events, ev)
	}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !result.Success || result.Result != "final answer" || result.Steps != 2 {
		t.Fatalf("result: %+v", result)
	}
	if result.Usage.InputTokens != 30 || result.Usage.OutputTokens != 9 {
		t.Fatalf("usage delta: %+v", result.Usage)
	}
	data, err := os.ReadFile(filepath.Join(fx.workdir, "out.txt"))
	if err != nil || string(data) != "agent wrote this" {
		t.Fatalf("written file: %q %v", data, err)
	}

	messages, err := fx.store.Messages(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 4 {
		t.Fatalf("want 4 messages, got %d", len(messages))
	}
	wantRoles := []string{"user", "assistant", "tool", "assistant"}
	for i, role := range wantRoles {
		if messages[i].Role != role {
			t.Fatalf("message %d role %q want %q", i, messages[i].Role, role)
		}
	}
	found := false
	for _, p := range messages[1].Parts {
		if p.Type == "tool_call" && p.ToolCall != nil && p.ToolCall.Name == "file_write" {
			found = true
		}
	}
	if !found {
		t.Fatalf("assistant tool_call not persisted: %+v", messages[1].Parts)
	}
	var sawCall, sawResult bool
	for _, ev := range events {
		if ev.Type == "tool.call" && ev.Data["args_digest"] != "" {
			sawCall = true
		}
		if ev.Type == "tool.result" {
			if _, ok := ev.Data["duration_ms"]; ok {
				sawResult = true
			}
		}
	}
	if !sawCall || !sawResult {
		t.Fatalf("tool events missing digest/duration: %+v", events)
	}
	if len(fx.fake.seen) != 2 {
		t.Fatalf("provider calls: %d", len(fx.fake.seen))
	}
	last := fx.fake.seen[1][len(fx.fake.seen[1])-1]
	if last.Role != "tool" {
		t.Fatalf("last provider input should be tool result, got %s", last.Role)
	}
}

func TestRunnerInjectsPermissionDenialAsToolResult(t *testing.T) {
	fx := newRunnerFixture(t)
	sess, err := fx.store.Create("sentinel", "", fx.workdir, nil)
	if err != nil {
		t.Fatal(err)
	}
	perm, err := tool.NewPermissionChecker(tool.ModeDefault, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	result, err := fx.runner.Run(context.Background(), sess.ID, "write a file", RunOptions{Permission: perm})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !result.Success {
		t.Fatalf("permission denial should be fed back, not fail the run: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(fx.workdir, "out.txt")); !os.IsNotExist(err) {
		t.Fatalf("file must not be written without approval: %v", err)
	}
	messages, err := fx.store.Messages(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	var denial string
	for _, msg := range messages {
		for _, p := range msg.Parts {
			if p.Type == "tool_result" && p.ToolResult != nil {
				denial = p.ToolResult.Error
			}
		}
	}
	if !strings.Contains(denial, "requires approval") {
		t.Fatalf("denial: %q", denial)
	}
}

func TestRunnerHonorsMaxSteps(t *testing.T) {
	fx := newRunnerFixture(t)
	sess, err := fx.store.Create("sentinel", "", fx.workdir, nil)
	if err != nil {
		t.Fatal(err)
	}
	perm, _ := tool.NewPermissionChecker(tool.ModeBypassPermissions, nil, nil, true)
	_, err = fx.runner.Run(context.Background(), sess.ID, "write a file", RunOptions{Permission: perm, MaxSteps: 1})
	if err == nil || !strings.Contains(err.Error(), "max steps") {
		t.Fatalf("want max steps error, got %v", err)
	}
}

func TestExecuteCallDoesNotBypassAgentToolSelection(t *testing.T) {
	fx := newRunnerFixture(t)
	sess, err := fx.store.Create("sentinel", "", fx.workdir, nil)
	if err != nil {
		t.Fatal(err)
	}
	perm, _ := tool.NewPermissionChecker(tool.ModeBypassPermissions, nil, nil, true)
	res := fx.runner.executeCall(context.Background(), sess, &agent.Definition{Name: "sentinel"}, map[string]tool.Tool{}, provider.ToolCall{ID: "x", Name: "bash", Args: map[string]any{"command": "echo no"}}, perm)
	if res.Success || !strings.Contains(res.Error, "not available") {
		t.Fatalf("unavailable tool must be rejected even in bypass mode: %+v", res)
	}
}

func TestExecuteCallValidatesArguments(t *testing.T) {
	fx := newRunnerFixture(t)
	sess, err := fx.store.Create("sentinel", "", fx.workdir, nil)
	if err != nil {
		t.Fatal(err)
	}
	read, _ := fx.runner.Tools.Get("file_read")
	perm, _ := tool.NewPermissionChecker(tool.ModeDefault, nil, nil, true)
	res := fx.runner.executeCall(context.Background(), sess, &agent.Definition{Name: "sentinel"}, map[string]tool.Tool{"file_read": read}, provider.ToolCall{ID: "x", Name: "file_read", Args: map[string]any{}}, perm)
	if res.Success || !strings.Contains(res.Error, "missing required") {
		t.Fatalf("schema validation should reject missing path: %+v", res)
	}
}

func TestDelegatedSubagentToolWhitelistIsNarrowed(t *testing.T) {
	fx := newRunnerFixture(t)
	triage, ok := fx.runner.Agents.Get("triage-analyst")
	if !ok {
		t.Fatal("triage-analyst missing")
	}
	_, available := fx.runner.schemasFor(triage, RunOptions{})
	if _, ok := available["websearch"]; !ok {
		t.Fatal("expected narrowed active tool websearch")
	}
	for _, name := range []string{"file_read", "grep", "bash", "delegate_task"} {
		if _, ok := available[name]; ok {
			t.Fatalf("%s must not be exposed to triage-analyst", name)
		}
	}
}
