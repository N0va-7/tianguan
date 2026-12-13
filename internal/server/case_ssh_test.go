package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"sync"
	"testing"
	"time"

	"tianguan/internal/client"
	"tianguan/internal/host"
	"tianguan/internal/hosttest"
	"tianguan/internal/kase"
)

func TestCaseAPILifecycleAndSessionLink(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	ctx := context.Background()
	var created struct {
		Case kase.Case `json:"case"`
	}
	if err := c.PostJSON(ctx, "/case", map[string]any{"title": "API case", "severity": "high", "tags": []string{"api"}}, &created); err != nil {
		t.Fatalf("create case: %v", err)
	}
	caseID := created.Case.ID
	displayID := created.Case.DisplayID
	if caseID == "" || displayID == "" || created.Case.Status != "open" {
		t.Fatalf("bad case: %+v", created)
	}
	var autoAlert map[string]any
	if err := c.PostJSON(ctx, "/alert", map[string]any{"raw": "auto linked alert", "title": "auto linked", "case_id": displayID}, &autoAlert); err != nil {
		t.Fatalf("create auto-linked alert: %v", err)
	}
	var alert map[string]any
	if err := c.PostJSON(ctx, "/alert", map[string]any{"raw": "case api alert 7.7.7.7", "title": "case api alert"}, &alert); err != nil {
		t.Fatalf("create alert: %v", err)
	}
	alertID, _ := alert["id"].(string)
	var linked map[string]any
	if err := c.PostJSON(ctx, "/case/"+caseID+"/link", map[string]any{"kind": "alert", "ref_id": alertID}, &linked); err != nil {
		t.Fatalf("link alert: %v", err)
	}
	if linked["created"] != true {
		t.Fatalf("first link should be created: %+v", linked)
	}
	linked = map[string]any{}
	if err := c.PostJSON(ctx, "/case/"+caseID+"/link", map[string]any{"kind": "alert", "ref_id": alertID}, &linked); err != nil {
		t.Fatalf("duplicate link: %v", err)
	}
	if linked["created"] != false {
		t.Fatalf("duplicate link should be idempotent: %+v", linked)
	}
	if err := c.PostJSON(ctx, "/case/"+caseID+"/comment", map[string]any{"markdown": "# note\nbody"}, &map[string]any{}); err != nil {
		t.Fatalf("comment: %v", err)
	}
	var updated kase.Case
	if err := c.DoJSON(ctx, http.MethodPatch, "/case/"+caseID, map[string]any{"status": "investigating"}, &updated); err != nil {
		t.Fatalf("patch: %v", err)
	}
	if updated.Status != "investigating" {
		t.Fatalf("bad patch: %+v", updated)
	}
	var sess map[string]any
	if err := c.PostJSON(ctx, "/session", map[string]any{"agent": "sentinel", "case_id": displayID}, &sess); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if sess["case_id"] != caseID {
		t.Fatalf("display case id was not normalized on session: %+v", sess)
	}
	var workflowRun map[string]any
	if err := c.PostJSON(ctx, "/workflow/sample-playbook/run", map[string]any{"inputs": map[string]any{"message": "case linked", "case_id": displayID}}, &workflowRun); err != nil {
		t.Fatalf("create case-linked workflow run: %v", err)
	}
	var timeline kase.Timeline
	if err := c.GetJSON(ctx, "/case/"+caseID+"/timeline", &timeline); err != nil {
		t.Fatalf("timeline: %v", err)
	}
	sawAlert := false
	sawAutoAlert := false
	sawSession := false
	sawWorkflowRun := false
	actions := map[string]int{}
	for _, item := range timeline.Items {
		if item.Event != nil {
			actions[item.Event.Action]++
		}
		if item.Link != nil && item.Link.Kind == "alert" && item.Link.RefID == alertID {
			sawAlert = true
		}
		if item.Link != nil && item.Link.Kind == "alert" && item.Link.RefID == autoAlert["id"] {
			sawAutoAlert = true
		}
		if item.Link != nil && item.Link.Kind == "session" && item.Link.RefID == sess["id"] {
			sawSession = true
		}
		if item.Link != nil && item.Link.Kind == "workflow_run" && item.Link.RefID == workflowRun["run_id"] {
			sawWorkflowRun = true
		}
	}
	if !sawAlert || !sawAutoAlert || !sawSession || !sawWorkflowRun || actions["create"] != 1 || actions["comment"] != 1 || actions["update"] != 1 {
		t.Fatalf("bad timeline actions=%v alert=%v auto=%v session=%v workflow=%v items=%+v", actions, sawAlert, sawAutoAlert, sawSession, sawWorkflowRun, timeline.Items)
	}
	var list struct {
		Items []kase.Case `json:"items"`
		Total int         `json:"total"`
	}
	if err := c.GetJSON(ctx, "/case?status=investigating&q=API", &list); err != nil || list.Total != 1 {
		t.Fatalf("list cases: %v %+v", err, list)
	}
}

func TestHostAPIValidationAndNotFound(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	ctx := context.Background()
	var created map[string]any
	err := c.PostJSON(ctx, "/host", map[string]any{"name": "bad", "host": "x", "user": "u", "auth": map[string]any{"kind": "password", "secret_ref": "plain"}}, &created)
	if err == nil {
		t.Fatal("plaintext credential accepted")
	}
	if err := c.PostJSON(ctx, "/host", map[string]any{"name": "h1", "host": "192.0.2.1", "user": "u", "auth": map[string]any{"kind": "agent"}, "tags": []string{"prod"}}, &created); err != nil {
		t.Fatalf("create host: %v", err)
	}
	if created["port"].(float64) != 22 {
		t.Fatalf("default port missing: %+v", created)
	}
	var list struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := c.GetJSON(ctx, "/host", &list); err != nil || list.Total != 1 {
		t.Fatalf("host list: %v %+v", err, list)
	}
	var execOut map[string]any
	err = c.PostJSON(ctx, "/host/missing/exec", map[string]any{"command": "id"}, &execOut)
	if err == nil {
		t.Fatal("missing host exec unexpectedly succeeded")
	}
	if err := c.DeleteJSON(ctx, "/host/h1", &map[string]any{}); err != nil {
		t.Fatalf("delete host: %v", err)
	}
}

func TestCaseAndSSHEventsArePublished(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := c.ConnectEvents(ctx, []string{"case", "ssh"}, false)
	if err != nil {
		t.Fatalf("connect events: %v", err)
	}
	stream := client.NewSSEStream(resp)
	var mu sync.Mutex
	seen := map[string]int{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = stream.ReadLoop(ctx, func(eventType string, data []byte) {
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
	var created map[string]any
	if err := c.PostJSON(context.Background(), "/case", map[string]any{"title": "event case"}, &created); err != nil {
		t.Fatalf("create case: %v", err)
	}
	exit := 0
	if _, err := fx.services.SSHAudit.Record(context.Background(), host.AuditEntry{Host: "h", CommandDigest: "digest", CallerKind: "test", CallerID: "unit", ExitCode: &exit, DurationMS: 1}); err != nil {
		t.Fatalf("record audit: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := seen["case.event"] > 0 && seen["ssh.exec"] > 0
		mu.Unlock()
		if ok {
			cancel()
			<-done
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("missing case/ssh events: %+v", seen)
}

func TestCaseCommentMultipartFile(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	ctx := context.Background()
	var created struct {
		Case kase.Case `json:"case"`
	}
	if err := c.PostJSON(ctx, "/case", map[string]any{"title": "multipart case"}, &created); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "report.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("# report\n"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fx.http.URL+"/api/case/"+created.Case.ID+"/comment", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("multipart status=%d", resp.StatusCode)
	}
	var timeline kase.Timeline
	if err := c.GetJSON(ctx, "/case/"+created.Case.ID+"/timeline", &timeline); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range timeline.Items {
		if item.Event != nil && item.Event.Action == "comment" && item.Event.Detail["markdown"] == "# report\n" {
			found = true
		}
	}
	if !found {
		t.Fatalf("multipart comment missing: %+v", timeline.Items)
	}
}

func TestSSHAPIExecutionAuditAndCaseLink(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	ctx := context.Background()
	sshServer, err := hosttest.Start("secret-password", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sshServer.Close()
	if err := fx.services.Secrets.Set("ssh.test.password", "secret-password"); err != nil {
		t.Fatal(err)
	}
	var createdHost map[string]any
	if err := c.PostJSON(ctx, "/host", map[string]any{
		"name": "lab", "host": sshServer.Host(), "port": sshServer.Port(), "user": "test",
		"auth": map[string]any{"kind": "password", "secret_ref": "secret://ssh.test.password"}, "host_key": sshServer.HostKey(),
	}, &createdHost); err != nil {
		t.Fatalf("create host: %v", err)
	}
	var execOut host.ExecResult
	if err := c.PostJSON(ctx, "/host/lab/exec", map[string]any{"command": "printf tianguan-ssh-ok"}, &execOut); err != nil {
		t.Fatalf("ssh exec api: %v", err)
	}
	if !execOut.Success || execOut.Stdout != "tianguan-ssh-ok" || execOut.AuditID == "" {
		t.Fatalf("bad ssh exec result: %+v", execOut)
	}
	var audit struct {
		Items []host.AuditEntry `json:"items"`
		Total int               `json:"total"`
	}
	if err := c.GetJSON(ctx, "/admin/audit/ssh?limit=10", &audit); err != nil {
		t.Fatalf("audit api: %v", err)
	}
	if audit.Total == 0 || audit.Items[0].CommandDigest == "printf tianguan-ssh-ok" || len(audit.Items[0].CommandDigest) != 64 {
		t.Fatalf("audit missing or leaked raw command: %+v", audit)
	}
	var createdCase struct {
		Case kase.Case `json:"case"`
	}
	if err := c.PostJSON(ctx, "/case", map[string]any{"title": "ssh case"}, &createdCase); err != nil {
		t.Fatal(err)
	}
	var scriptOut host.ExecResult
	if err := c.PostJSON(ctx, "/host/lab/script", map[string]any{"script": "echo script-ok\n", "case_id": createdCase.Case.ID}, &scriptOut); err != nil {
		t.Fatalf("ssh script api: %v", err)
	}
	if !scriptOut.Success || scriptOut.Stdout != "script-ok\n" {
		t.Fatalf("bad script result: %+v", scriptOut)
	}
	var timeline kase.Timeline
	if err := c.GetJSON(ctx, "/case/"+createdCase.Case.ID+"/timeline", &timeline); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range timeline.Items {
		if item.Link != nil && item.Link.Kind == "ssh_audit" && item.Link.RefID == scriptOut.AuditID {
			found = true
		}
	}
	if !found {
		t.Fatalf("ssh audit link missing from timeline: %+v", timeline.Items)
	}
}
