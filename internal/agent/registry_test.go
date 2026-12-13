package agent

import (
	"os"
	"path/filepath"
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
