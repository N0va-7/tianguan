package runtime

import (
	"context"
	"path/filepath"
	"testing"

	"tianguan/internal/host"
	"tianguan/internal/hosttest"
	"tianguan/internal/kase"
	"tianguan/internal/tool"
)

func TestCaseAndSSHToolsRegistered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	services, err := OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
	for _, name := range []string{"case_create", "case_update", "case_search", "case_comment", "case_link", "host_list", "host_get", "ssh_exec", "ssh_run_script", "skill_list", "skill_load"} {
		if _, ok := services.Tools.Get(name); !ok {
			t.Fatalf("tool %s not registered", name)
		}
	}
	sshTool, _ := services.Tools.Get("ssh_exec")
	if sshTool.Info().Permission != "execute" {
		t.Fatalf("ssh_exec permission = %q", sshTool.Info().Permission)
	}
}

func TestCaseToolsLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	services, err := OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
	ctx := context.Background()
	create, _ := services.Tools.Get("case_create")
	res, err := create.Execute(ctx, &tool.Context{AgentName: "triage-analyst"}, map[string]any{"title": "tool case", "severity": "high"})
	if err != nil || !res.Success {
		t.Fatalf("case_create: %v %+v", err, res)
	}
	obj, _ := res.Obj.(map[string]any)
	caseObj, _ := obj["case"].(map[string]any)
	caseID, _ := caseObj["id"].(string)
	if caseID == "" {
		t.Fatalf("missing case id: %+v", res.Obj)
	}
	comment, _ := services.Tools.Get("case_comment")
	res, err = comment.Execute(ctx, &tool.Context{AgentName: "triage-analyst", CaseID: &caseID}, map[string]any{"markdown": "done"})
	if err != nil || !res.Success {
		t.Fatalf("case_comment: %v %+v", err, res)
	}
	search, _ := services.Tools.Get("case_search")
	res, err = search.Execute(ctx, &tool.Context{}, map[string]any{"q": "tool case"})
	if err != nil || !res.Success {
		t.Fatalf("case_search: %v %+v", err, res)
	}
	obj, _ = res.Obj.(map[string]any)
	if obj["total"] != float64(1) {
		t.Fatalf("unexpected search result: %+v", res.Obj)
	}
}

func TestSSHExecToolAutoLinksCase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	services, err := OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
	sshServer, err := hosttest.Start("secret-password", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sshServer.Close()
	if err := services.Secrets.Set("ssh.test.password", "secret-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := services.Hosts.Create(host.Host{Name: "lab", Host: sshServer.Host(), Port: sshServer.Port(), User: "test", Auth: host.Auth{Kind: "password", SecretRef: "secret://ssh.test.password"}, HostKey: sshServer.HostKey()}); err != nil {
		t.Fatal(err)
	}
	details, err := services.Cases.Create(context.Background(), kase.Input{Title: "ssh runtime case"}, "user:test")
	if err != nil {
		t.Fatal(err)
	}
	caseID := details.Case.ID
	sshTool, _ := services.Tools.Get("ssh_exec")
	res, err := sshTool.Execute(context.Background(), &tool.Context{AgentName: "incident-responder", SessionID: "session-1", CaseID: &caseID}, map[string]any{"host": "lab", "command": "printf tianguan-ssh-ok"})
	if err != nil || !res.Success {
		t.Fatalf("ssh_exec tool: %v %+v", err, res)
	}
	obj, _ := res.Obj.(map[string]any)
	auditID, _ := obj["audit_id"].(string)
	if auditID == "" {
		t.Fatalf("missing audit id: %+v", res.Obj)
	}
	timeline, err := services.Cases.Timeline(context.Background(), caseID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range timeline.Items {
		if item.Link != nil && item.Link.Kind == "ssh_audit" && item.Link.RefID == auditID {
			found = true
		}
	}
	if !found {
		t.Fatalf("ssh audit not linked to case: %+v", timeline.Items)
	}
	audits, err := services.SSHAudit.List(context.Background(), 10)
	if err != nil || len(audits) == 0 || audits[0].CallerKind != "agent" {
		t.Fatalf("bad audit entries: %v %+v", err, audits)
	}
}

func TestSkillToolsLoadAdapterAndReference(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	services, err := OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
	listTool, _ := services.Tools.Get("skill_list")
	res, err := listTool.Execute(context.Background(), &tool.Context{}, map[string]any{})
	if err != nil || !res.Success {
		t.Fatalf("skill_list: %v %+v", err, res)
	}
	obj, _ := res.Obj.(map[string]any)
	if obj["total"].(float64) < 3 {
		t.Fatalf("adapter skills missing: %+v", res.Obj)
	}
	loadTool, _ := services.Tools.Get("skill_load")
	res, err = loadTool.Execute(context.Background(), &tool.Context{}, map[string]any{"name": "tianguan-cli"})
	if err != nil || !res.Success {
		t.Fatalf("skill_load: %v %+v", err, res)
	}
	obj, _ = res.Obj.(map[string]any)
	body, _ := obj["body"].(string)
	if body == "" || obj["name"] != "tianguan-cli" {
		t.Fatalf("bad skill_load body: %+v", res.Obj)
	}
	res, err = loadTool.Execute(context.Background(), &tool.Context{}, map[string]any{"name": "tianguan-cli", "reference": "references/json-protocol.md"})
	if err != nil || !res.Success {
		t.Fatalf("skill_load reference: %v %+v", err, res)
	}
	obj, _ = res.Obj.(map[string]any)
	content, _ := obj["content"].(string)
	if content == "" || obj["reference"] != "references/json-protocol.md" {
		t.Fatalf("bad skill reference: %+v", res.Obj)
	}
}
