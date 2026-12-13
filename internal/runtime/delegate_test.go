package runtime

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"tianguan/internal/agent"
	"tianguan/internal/kase"
	"tianguan/internal/provider"
	"tianguan/internal/session"
	"tianguan/internal/tool"
)

type delegationProvider struct {
	parentCalls int
	childCalls  int
	childPrompt string
}

func (p *delegationProvider) ID() string { return "fake" }
func (p *delegationProvider) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "fake-model"}}, nil
}
func (p *delegationProvider) Chat(ctx context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
	return p.respond(req)
}
func (p *delegationProvider) ChatStream(ctx context.Context, req *provider.ChatRequest, emit func(provider.StreamChunk)) (*provider.ChatResponse, error) {
	return p.respond(req)
}
func (p *delegationProvider) respond(req *provider.ChatRequest) (*provider.ChatResponse, error) {
	if strings.HasPrefix(req.System, "你是 triage-analyst") {
		p.childCalls++
		if len(req.Messages) > 0 && len(req.Messages[0].Parts) > 0 {
			p.childPrompt = req.Messages[0].Parts[0].Text
		}
		return textResponse(`{"verdict":"suspicious","confidence":0.62,"severity":"medium","reasoning":"存在异常 PowerShell 下载行为,但缺少主机上下文","iocs":[{"type":"ip","value":"198.51.100.20","verdict":"suspicious"}],"recommended_actions":["补充主机进程树","核查目标 IP 情报"]}`), nil
	}
	p.parentCalls++
	if p.parentCalls == 1 {
		return &provider.ChatResponse{
			Message: provider.Message{Role: "assistant", Parts: []provider.Part{{Type: "tool_call", ToolCall: &provider.ToolCall{
				ID:   "delegate-1",
				Name: "delegate_task",
				Args: map[string]any{
					"agent":   "triage-analyst",
					"task":    "研判 EDR 告警并输出 verdict JSON",
					"context": "主机 web-01 上的 PowerShell 进程访问 198.51.100.20;必须区分事实和推断",
				},
			}}}},
			StopReason: "tool_use",
			Usage:      provider.TokenUsage{InputTokens: 10, OutputTokens: 5},
		}, nil
	}
	return textResponse("委派完成:告警 suspicious,建议补充主机进程树"), nil
}

func textResponse(text string) *provider.ChatResponse {
	return &provider.ChatResponse{
		Message:    provider.Message{Role: "assistant", Parts: []provider.Part{{Type: "text", Text: text}}},
		StopReason: "end_turn",
		Usage:      provider.TokenUsage{InputTokens: 3, OutputTokens: 7},
	}
}

func openDelegationTestServices(t *testing.T, fake *delegationProvider) *Services {
	t.Helper()
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	workdir := filepath.Join(home, "work")
	services, err := OpenLocal(workdir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { services.Close() })
	services.Runner.ProviderFor = func(def *agent.Definition, override *agent.ModelRef) (provider.Provider, string, error) {
		return fake, "fake-model", nil
	}
	return services
}

func TestDelegateTaskRunsIndependentChildSession(t *testing.T) {
	fake := &delegationProvider{}
	services := openDelegationTestServices(t, fake)
	caseDetails, err := services.Cases.Create(context.Background(), kase.Input{Title: "delegation case"}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	caseID := caseDetails.Case.ID
	parent, err := services.Session.Create("sentinel", "", t.TempDir(), &caseID)
	if err != nil {
		t.Fatal(err)
	}
	perm, err := tool.NewPermissionChecker(tool.ModeDefault, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	events := []session.Event{}
	result, err := services.Runner.Run(context.Background(), parent.ID, "请研判这条 EDR 告警", session.RunOptions{
		Permission: perm,
		Emit:       func(ev session.Event) { events = append(events, ev) },
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !result.Success || !strings.Contains(result.Result, "委派完成") {
		t.Fatalf("result: %+v", result)
	}
	if fake.parentCalls != 2 || fake.childCalls != 1 {
		t.Fatalf("provider calls parent/child: %d/%d", fake.parentCalls, fake.childCalls)
	}
	if !strings.Contains(fake.childPrompt, "TASK:\n研判 EDR 告警") || !strings.Contains(fake.childPrompt, "主机 web-01") {
		t.Fatalf("delegation prompt missing task/context: %q", fake.childPrompt)
	}

	sessions, err := services.Session.List(20, 0)
	if err != nil {
		t.Fatal(err)
	}
	var child *session.Session
	for i := range sessions {
		if sessions[i].Agent == "triage-analyst" {
			child = &sessions[i]
		}
	}
	if child == nil {
		t.Fatalf("child session not persisted: %+v", sessions)
	}
	if child.CaseID == nil || *child.CaseID != caseID {
		t.Fatalf("child did not inherit case: %+v", child)
	}
	links, err := services.Cases.Links(context.Background(), caseID)
	if err != nil {
		t.Fatal(err)
	}
	linkedChild := false
	for _, link := range links {
		if link.Kind == "session" && link.RefID == child.ID {
			linkedChild = true
		}
	}
	if !linkedChild {
		t.Fatalf("delegated child session missing case link: %+v", links)
	}
	childMessages, err := services.Session.Messages(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(childMessages) != 2 || childMessages[0].Role != "user" || childMessages[1].Role != "assistant" {
		t.Fatalf("child messages: %+v", childMessages)
	}

	parentMessages, err := services.Session.Messages(parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	var toolOutput string
	for _, msg := range parentMessages {
		for _, part := range msg.Parts {
			if part.Type == "tool_result" && part.ToolResult != nil {
				toolOutput, _ = part.ToolResult.Output.(string)
			}
		}
	}
	if !strings.Contains(toolOutput, child.ID) || !strings.Contains(toolOutput, `"verdict":"suspicious"`) {
		t.Fatalf("delegation tool output missing child id/verdict: %q", toolOutput)
	}

	var started, completed bool
	for _, ev := range events {
		if ev.Type != "agent.delegation" {
			continue
		}
		if ev.Data["status"] == "started" && ev.Data["child_session_id"] == child.ID {
			started = true
		}
		if ev.Data["status"] == "completed" && ev.Data["child_session_id"] == child.ID {
			completed = true
		}
	}
	if !started || !completed {
		t.Fatalf("missing delegation lifecycle events: %+v", events)
	}
}

func TestDelegateRejectsNonDelegatableAndDepthOverflow(t *testing.T) {
	fake := &delegationProvider{}
	services := openDelegationTestServices(t, fake)
	res, err := services.Delegate(context.Background(), &tool.Context{AgentName: "sentinel"}, tool.DelegateRequest{Agent: "sentinel", Task: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Success || !strings.Contains(res.Error, "not delegatable") {
		t.Fatalf("self/primary target should be rejected first: %+v", res)
	}

	res, err = services.Delegate(context.Background(), &tool.Context{AgentName: "sentinel", Depth: maxDelegationDepth}, tool.DelegateRequest{Agent: "triage-analyst", Task: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Success || !strings.Contains(res.Error, "maximum delegation depth") {
		t.Fatalf("depth overflow should be rejected: %+v", res)
	}
}
