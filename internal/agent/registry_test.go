package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadLayeredRegistry(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(t.TempDir(), ".tianguan", "agents")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAgent := func(dir, description string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "custom.yaml"), []byte("name: custom\nmode: primary\ntools: [file_read]\ndescription: "+description+"\nprompt: test prompt\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeAgent(home, "home version")
	writeAgent(project, "project version")

	r, err := Load(home, filepath.Dir(filepath.Dir(project)))
	if err != nil {
		t.Fatal(err)
	}
	custom, ok := r.Get("custom")
	if !ok {
		t.Fatal("custom agent missing")
	}
	if custom.Description != "project version" {
		t.Fatalf("project should override home, got %q", custom.Description)
	}
	if _, ok := r.Get("sentinel"); !ok {
		t.Fatal("embedded sentinel missing")
	}
	if sentinel, _ := r.Get("sentinel"); sentinel.PromptText == "" {
		t.Fatal("sentinel prompt_file was not loaded")
	}
}

func TestBuildSystemPromptInjectsDelegationTable(t *testing.T) {
	r, err := Load(filepath.Join(t.TempDir(), "agents"), "")
	if err != nil {
		t.Fatal(err)
	}
	sentinel, ok := r.Get("sentinel")
	if !ok {
		t.Fatal("sentinel missing")
	}
	prompt := BuildSystemPrompt(sentinel, r)
	for _, want := range []string{"## 委派能力 Delegation", "`triage-analyst`", "告警研判", "delegate_task"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	triage, ok := r.Get("triage-analyst")
	if !ok {
		t.Fatal("triage-analyst missing")
	}
	if triage.Mode != "subagent" || !triage.Delegatable {
		t.Fatalf("triage mode/delegatable: %+v", triage)
	}
	if !strings.Contains(triage.PromptText, `"verdict"`) || !strings.Contains(triage.PromptText, "recommended_actions") {
		t.Fatal("triage prompt missing verdict contract")
	}
	if got := BuildSystemPrompt(triage, r); strings.Contains(got, "## 委派能力 Delegation") {
		t.Fatal("subagent prompt must not receive orchestrator delegation table")
	}
}
