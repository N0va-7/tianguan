package workflow

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tianguan/internal/storage"
	"tianguan/internal/tool"
)

func openTestStore(t *testing.T) (*Store, func()) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return NewStore(db), func() { db.Close() }
}

func loadSample(t *testing.T) *Workflow {
	t.Helper()
	reg, err := Load(filepath.Join(t.TempDir(), "workflows"), "")
	if err != nil {
		t.Fatalf("load workflows: %v", err)
	}
	wf, ok := reg.Get("sample-playbook")
	if !ok {
		t.Fatalf("embedded sample-playbook not found")
	}
	return wf
}

func TestSamplePlaybookRunsHighAndDefaultBranches(t *testing.T) {
	store, closeDB := openTestStore(t)
	defer closeDB()
	wf := loadSample(t)
	engine := &Engine{Store: store, Tools: tool.NewRegistry(), WorkDir: t.TempDir()}

	for _, tc := range []struct {
		message  string
		severity string
	}{
		{"critical malware alert", "high"},
		{"ordinary noise", "info"},
	} {
		ex, err := store.CreateRun("sample-playbook", "manual", map[string]any{"message": tc.message})
		if err != nil {
			t.Fatalf("create run: %v", err)
		}
		result, err := engine.Run(context.Background(), wf, ex.ID, ex.Inputs)
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		if err := store.FinishRun(ex.ID, RunSuccess, result, ""); err != nil {
			t.Fatalf("finish: %v", err)
		}
		report, ok := result["report"].(map[string]any)
		if !ok {
			t.Fatalf("result report missing/not object: %#v", result)
		}
		if report["severity"] != tc.severity || report["handled"] != true {
			t.Fatalf("unexpected report: %#v", report)
		}
		persisted, err := store.GetRun(ex.ID)
		if err != nil {
			t.Fatalf("get run: %v", err)
		}
		if len(persisted.Nodes) != 3 {
			t.Fatalf("want 3 node runs, got %d: %#v", len(persisted.Nodes), persisted.Nodes)
		}
		for _, nr := range persisted.Nodes {
			if nr.Status != "success" {
				t.Fatalf("node %s status %s error %s", nr.NodeID, nr.Status, nr.Error)
			}
		}
	}
}

func TestStarlarkRuntimeInputsOutputsPrintJSONTimeAndSafeTool(t *testing.T) {
	res, err := ExecuteStarlark(context.Background(), `
print('hello')
obj = json.decode('{"a":1}')
outputs['a'] = obj['a'] + inputs['n']
outputs['encoded'] = json.encode({'x': inputs['name']})
outputs['year'] = time.now().year
outputs['time_alias'] = time.format(time.parse('2024-01-02T03:04:05Z'), '2006')
safe = tool.run_safe('missing-tool')
outputs['safe_success'] = safe['success']
outputs['safe_error'] = safe['error']
`, map[string]any{"n": int64(2), "name": "wf"}, func(ctx context.Context, name string, args map[string]any) (*tool.Result, error) {
		return nil, errors.New("missing tool")
	}, nil)
	if err != nil {
		t.Fatalf("execute starlark: %v", err)
	}
	if res.Stdout != "hello" {
		t.Fatalf("stdout %q", res.Stdout)
	}
	if res.Outputs["a"] != int64(3) || res.Outputs["encoded"] != `{"x":"wf"}` || res.Outputs["safe_success"] != false || res.Outputs["time_alias"] != "2024" {
		t.Fatalf("outputs: %#v", res.Outputs)
	}
	if res.Outputs["safe_error"] == "" {
		t.Fatalf("run_safe did not expose error: %#v", res.Outputs)
	}
}

func TestStarlarkTimeoutCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := ExecuteStarlark(ctx, `while True:
	pass
`, nil, nil, nil)
	if err == nil {
		t.Fatalf("expected cancellation error")
	}
}

type echoTool struct{}

func (echoTool) Info() tool.Info {
	return tool.Info{Name: "echo_tool", Description: "echo", Category: "test", Permission: "safe"}
}
func (echoTool) Schema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}}
}
func (echoTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	return tool.ObjectResult(args["value"].(string), map[string]any{"echo": args["value"]}), nil
}

func TestToolLLMTemplatesAndHTTPNodes(t *testing.T) {
	tools := tool.NewRegistry()
	tools.MustRegister(echoTool{})
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer httpServer.Close()
	engine := &Engine{
		Tools: tools, WorkDir: t.TempDir(), HTTPClient: httpServer.Client(),
		AskLLM: func(ctx context.Context, prompt, provider, model string) (string, error) {
			return "llm:" + prompt, nil
		},
	}
	wf := &Workflow{
		Name: "node-types", Start: "tool",
		Nodes: []Node{
			{ID: "tool", Type: "tool", ToolName: "echo_tool", ToolArgs: map[string]any{"value": "${msg}"}, OutputKey: "echo"},
			{ID: "llm", Type: "llm", Prompt: "say {{msg}}", OutputKey: "answer"},
			{ID: "http", Type: "http_request", Method: "GET", URL: httpServer.URL, ResponseKey: "resp"},
		},
		Edges: []Edge{
			{From: "tool", To: "llm", Mapping: map[string]string{"msg": "msg"}},
			{From: "llm", To: "http", Mapping: map[string]string{"msg": "msg", "answer": "answer"}},
		},
	}
	if errs := Validate(wf); len(errs) > 0 {
		t.Fatalf("validate: %v", errs)
	}
	result, err := engine.Run(context.Background(), wf, "run-test", map[string]any{"msg": "abc"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result["answer"] != "llm:say abc" {
		t.Fatalf("answer: %#v", result)
	}
	resp, _ := result["resp"].(map[string]any)
	if resp["status_code"] != float64(200) && resp["status_code"] != int64(200) && resp["status_code"] != 200 {
		t.Fatalf("response: %#v", resp)
	}
}

func TestLoopFanoutAndJoin(t *testing.T) {
	wf := &Workflow{
		Name: "loop-test", Start: "start",
		Nodes: []Node{
			{ID: "start", Type: "starlark", Code: "outputs['items'] = ['a','b']"},
			{ID: "loop", Type: "loop", SelectKey: "items"},
			{ID: "item", Type: "starlark", Code: "outputs['seen'] = inputs['item']"},
			{ID: "join", Type: "starlark", Join: true, Code: "outputs['done'] = True"},
		},
		Edges: []Edge{
			{From: "start", To: "loop", Mapping: map[string]string{"items": "items"}},
			{From: "loop", To: "item", Mapping: map[string]string{"_item": "item"}},
			{From: "item", To: "join", Mapping: map[string]string{"seen": "seen"}},
		},
	}
	// Two parallel item activations converge in join. Validation should accept
	// because join=true; engine should execute join once.
	if errs := Validate(wf); len(errs) > 0 {
		t.Fatalf("validate: %v", errs)
	}
	engine := &Engine{Tools: tool.NewRegistry(), WorkDir: t.TempDir()}
	result, err := engine.Run(context.Background(), wf, "run-loop", map[string]any{})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result["done"] != true {
		t.Fatalf("result: %#v", result)
	}
}

func TestSubworkflowNode(t *testing.T) {
	child := &Workflow{
		Name: "child", Start: "one",
		Nodes: []Node{{ID: "one", Type: "starlark", Code: "outputs['child_value'] = inputs['value'] + 1"}},
	}
	parent := &Workflow{
		Name: "parent", Start: "sub",
		Nodes: []Node{{ID: "sub", Type: "subworkflow", WorkflowID: "child", InputsMapping: map[string]string{"value": "value"}, OutputKey: "child"}},
	}
	engine := &Engine{Tools: tool.NewRegistry(), WorkDir: t.TempDir(), Resolve: func(id string) (*Workflow, error) {
		if id == "child" {
			return child, nil
		}
		return nil, errors.New("not found")
	}}
	result, err := engine.Run(context.Background(), parent, "run-sub", map[string]any{"value": int64(2)})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	childResult, _ := result["child"].(map[string]any)
	if childResult["child_value"] != float64(3) && childResult["child_value"] != int64(3) {
		t.Fatalf("subworkflow result: %#v", result)
	}
}

func TestValidateRejectsJoinMissingAndBadStarlark(t *testing.T) {
	wf := &Workflow{
		Name: "bad", Start: "a",
		Nodes: []Node{{ID: "a", Type: "starlark", Code: "outputs['x']="}, {ID: "b", Type: "starlark", Code: "pass"}, {ID: "c", Type: "starlark", Code: "pass"}},
		Edges: []Edge{{From: "a", To: "c", Mapping: map[string]string{"x": "x"}}, {From: "b", To: "c", Mapping: map[string]string{"x": "x"}}},
	}
	errs := Validate(wf)
	joined := ""
	for _, err := range errs {
		joined += err + "\n"
	}
	if joined == "" || !containsAll(joined, []string{"starlark compile", "join=true"}) {
		t.Fatalf("unexpected validation errors: %v", errs)
	}
}

func TestValidateTemplateReferenceBestEffort(t *testing.T) {
	wf := &Workflow{
		Name: "bad-template", Start: "a",
		Nodes: []Node{
			{ID: "a", Type: "starlark", Code: "outputs['x'] = 1"},
			{ID: "b", Type: "llm", Prompt: "value {{missing}}"},
		},
		Edges: []Edge{{From: "a", To: "b", Mapping: map[string]string{"x": "x"}}},
	}
	errs := Validate(wf)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "missing input") {
		t.Fatalf("expected missing input validation error, got %v", errs)
	}
}

func containsAll(s string, parts []string) bool {
	for _, part := range parts {
		if !strings.Contains(s, part) {
			return false
		}
	}
	return true
}

type caseProbeTool struct{ seen *string }

func (caseProbeTool) Info() tool.Info {
	return tool.Info{Name: "case_probe_tool", Description: "probe case context", Category: "test", Permission: "safe"}
}
func (caseProbeTool) Schema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t caseProbeTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	if tc.CaseID != nil {
		*t.seen = *tc.CaseID
	}
	return tool.ObjectResult("ok", map[string]any{"ok": true}), nil
}

func TestWorkflowToolContextCarriesInitialCaseID(t *testing.T) {
	seen := ""
	tools := tool.NewRegistry()
	tools.MustRegister(caseProbeTool{seen: &seen})
	engine := &Engine{Tools: tools, WorkDir: t.TempDir()}
	wf := &Workflow{
		Name: "case-context", Start: "probe",
		Nodes: []Node{{ID: "probe", Type: "tool", ToolName: "case_probe_tool", OutputKey: "probe"}},
	}
	if errs := Validate(wf); len(errs) > 0 {
		t.Fatalf("validate: %v", errs)
	}
	if _, err := engine.Run(context.Background(), wf, "run-case", map[string]any{"case_id": "case-1"}); err != nil {
		t.Fatal(err)
	}
	if seen != "case-1" {
		t.Fatalf("case id not propagated: %q", seen)
	}
}
