package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tianguan/internal/skill"
)

func TestSkillAPIListInstallReferenceAndDelete(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	ctx := context.Background()

	var listed struct {
		Items []skill.Info `json:"items"`
		Total int          `json:"total"`
	}
	if err := c.GetJSON(ctx, "/skill", &listed); err != nil {
		t.Fatalf("list skills: %v", err)
	}
	seen := map[string]bool{}
	for _, item := range listed.Items {
		seen[item.Name] = true
		if item.Name == "tianguan-investigate" && len(item.MissingRequired) != 0 {
			t.Fatalf("adapter dependency missing: %+v", item)
		}
	}
	for _, name := range []string{"tianguan-cli", "tianguan-investigate", "tianguan-playbook-dev"} {
		if !seen[name] {
			t.Fatalf("embedded skill %s missing: %+v", name, listed.Items)
		}
	}

	var detail skill.Skill
	if err := c.GetJSON(ctx, "/skill/tianguan-cli", &detail); err != nil {
		t.Fatalf("get skill: %v", err)
	}
	if !strings.Contains(detail.Body, "output discipline") || len(detail.References) == 0 {
		t.Fatalf("bad skill detail: %+v", detail)
	}
	var reference struct {
		Content string `json:"content"`
	}
	if err := c.GetJSON(ctx, "/skill/tianguan-cli?reference=references/commands.md", &reference); err != nil {
		t.Fatalf("get reference: %v", err)
	}
	if !strings.Contains(reference.Content, "workflow test-node") {
		t.Fatalf("bad reference content: %q", reference.Content)
	}

	sourceRoot := t.TempDir()
	source := filepath.Join(sourceRoot, "server-skill")
	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: server-skill\ndescription: server install test\nrequired: missing-helper\n---\n\n# Server skill\n"
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var install skill.InstallResult
	if err := c.PostJSON(ctx, "/skill/install", map[string]any{"source": sourceRoot}, &install); err != nil {
		t.Fatalf("install skill: %v", err)
	}
	if len(install.Installed) != 1 || install.Installed[0] != "server-skill" || len(install.Warnings) == 0 {
		t.Fatalf("bad install result: %+v", install)
	}
	var installed skill.Skill
	if err := c.GetJSON(ctx, "/skill/server-skill", &installed); err != nil {
		t.Fatalf("installed skill not visible: %v", err)
	}
	if len(installed.MissingRequired) != 1 || installed.MissingRequired[0] != "missing-helper" {
		t.Fatalf("missing dependency not surfaced: %+v", installed)
	}
	var deleted map[string]any
	if err := c.DeleteJSON(ctx, "/skill/server-skill", &deleted); err != nil {
		t.Fatalf("delete skill: %v", err)
	}
	if err := c.GetJSON(ctx, "/skill/server-skill", &installed); err == nil {
		t.Fatal("deleted skill still visible")
	}
}
