package server

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"tianguan/internal/client"
	"tianguan/internal/workflow"
)

func bootstrapAPIClient(t *testing.T, fx *serverFixture) *client.Client {
	t.Helper()
	var boot map[string]any
	if apiErr := postJSON(t, fx.http.URL, "/auth/bootstrap", "", map[string]any{"username": "admin", "password": "password123"}, &boot); apiErr != nil {
		t.Fatalf("bootstrap: %v", apiErr)
	}
	var login struct {
		Token string `json:"token"`
	}
	if apiErr := postJSON(t, fx.http.URL, "/auth/login", "", map[string]any{"username": "admin", "password": "password123"}, &login); apiErr != nil {
		t.Fatalf("login: %v", apiErr)
	}
	var tok struct {
		Token string `json:"token"`
	}
	if apiErr := postJSON(t, fx.http.URL, "/admin/api-token", login.Token, map[string]any{"name": "test"}, &tok); apiErr != nil {
		t.Fatalf("api token: %v", apiErr)
	}
	c, err := client.New(fx.http.URL, tok.Token)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func waitForWorkflowExecution(t *testing.T, c *client.Client, runID string) workflow.Execution {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var ex workflow.Execution
		if err := c.GetJSON(context.Background(), "/workflow/run/"+runID, &ex); err != nil {
			t.Fatalf("get run: %v", err)
		}
		if ex.Status == workflow.RunSuccess || ex.Status == workflow.RunError || ex.Status == workflow.RunCancelled {
			return ex
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for workflow run %s", runID)
	return workflow.Execution{}
}

func TestWorkflowAPIRunsSampleAndWebhook(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)

	var list struct {
		Items []workflow.Info `json:"items"`
	}
	if err := c.GetJSON(context.Background(), "/workflow", &list); err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	found := false
	for _, item := range list.Items {
		if item.ID == "sample-playbook" {
			found = true
		}
	}
	if !found {
		t.Fatalf("sample-playbook not listed: %+v", list.Items)
	}

	var detail map[string]any
	if err := c.GetJSON(context.Background(), "/workflow/sample-playbook", &detail); err != nil {
		t.Fatalf("get workflow: %v", err)
	}
	if detail["workflow"] == nil || detail["runtime"] == nil {
		t.Fatalf("bad detail: %+v", detail)
	}

	var testOut workflow.TestNodeResult
	if err := c.PostJSON(context.Background(), "/workflow/test-node", map[string]any{
		"workflow_id": "sample-playbook", "node_id": "normalize", "inputs": map[string]any{"message": "critical malware"},
	}, &testOut); err != nil {
		t.Fatalf("test-node: %v", err)
	}
	if testOut.Error != "" || testOut.Outputs["severity"] != "high" {
		t.Fatalf("test-node output: %+v", testOut)
	}

	sseCtx, cancelSSE := context.WithCancel(context.Background())
	defer cancelSSE()
	resp, err := c.ConnectEvents(sseCtx, []string{"workflow:sample-playbook"}, false)
	if err != nil {
		t.Fatalf("connect workflow events: %v", err)
	}
	stream := client.NewSSEStream(resp)
	var mu sync.Mutex
	seen := map[string]int{}
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		_ = stream.ReadLoop(sseCtx, func(eventType string, data []byte) {
			var env struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &env) == nil {
				mu.Lock()
				seen[env.Type]++
				mu.Unlock()
			}
		})
	}()

	start := func(triggerPath string, body any) workflow.Execution {
		var started struct {
			RunID string `json:"run_id"`
		}
		if err := c.PostJSON(context.Background(), triggerPath, body, &started); err != nil {
			t.Fatalf("start %s: %v", triggerPath, err)
		}
		if started.RunID == "" {
			t.Fatalf("missing run id")
		}
		return waitForWorkflowExecution(t, c, started.RunID)
	}
	manual := start("/workflow/sample-playbook/run", map[string]any{"inputs": map[string]any{"message": "critical malware alert"}})
	if manual.Status != workflow.RunSuccess || manual.Trigger != "manual" {
		t.Fatalf("manual run: %+v", manual)
	}
	if len(manual.Nodes) != 3 {
		t.Fatalf("manual node count: %+v", manual.Nodes)
	}
	report, _ := manual.Result["report"].(map[string]any)
	if report["severity"] != "high" {
		t.Fatalf("manual result: %+v", manual.Result)
	}

	webhook := start("/workflow/sample-playbook/trigger", map[string]any{"message": "ordinary noise"})
	if webhook.Status != workflow.RunSuccess || webhook.Trigger != "webhook" {
		t.Fatalf("webhook run: %+v", webhook)
	}
	report, _ = webhook.Result["report"].(map[string]any)
	if report["severity"] != "info" {
		t.Fatalf("webhook result: %+v", webhook.Result)
	}

	var runs struct {
		Items []workflow.Execution `json:"items"`
	}
	if err := c.GetJSON(context.Background(), "/workflow/sample-playbook/runs", &runs); err != nil {
		t.Fatalf("runs: %v", err)
	}
	if len(runs.Items) < 2 {
		t.Fatalf("expected at least two runs: %+v", runs.Items)
	}

	cancelSSE()
	<-streamDone
	mu.Lock()
	defer mu.Unlock()
	if seen["workflow.run"] == 0 || seen["workflow.node"] == 0 {
		t.Fatalf("missing workflow SSE events: %+v", seen)
	}
}

func TestWorkflowValidateAndSaveAPI(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	wf := map[string]any{
		"name": "api-created", "start": "one",
		"nodes": []any{map[string]any{"id": "one", "type": "starlark", "code": "outputs['ok'] = True"}},
		"edges": []any{},
	}
	var validation struct {
		Valid  bool     `json:"valid"`
		Errors []string `json:"errors"`
	}
	if err := c.PostJSON(context.Background(), "/workflow/validate", map[string]any{"workflow": wf}, &validation); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if !validation.Valid {
		t.Fatalf("validation: %+v", validation)
	}
	var saved map[string]any
	if err := c.PutJSON(context.Background(), "/workflow/api-created", map[string]any{"workflow": wf}, &saved); err != nil {
		t.Fatalf("put workflow: %v", err)
	}
	if saved["saved"] != true {
		t.Fatalf("saved: %+v", saved)
	}
	var detail map[string]any
	if err := c.GetJSON(context.Background(), "/workflow/api-created", &detail); err != nil {
		t.Fatalf("get saved workflow: %v", err)
	}
	if detail["workflow"] == nil {
		t.Fatalf("saved detail: %+v", detail)
	}
	var deleted map[string]any
	if err := c.DeleteJSON(context.Background(), "/workflow/api-created", &deleted); err != nil {
		t.Fatalf("delete workflow: %v", err)
	}
	if deleted["deleted"] != true {
		t.Fatalf("delete: %+v", deleted)
	}
}
