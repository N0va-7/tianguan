package skill

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSkillMD = `---
name: test-skill
description: test skill
required: tianguan-cli, other-helper
---

# Test

Body text.
`

func writeSkill(t *testing.T, root, name, body string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, "references"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "references", "extra.md"), []byte("extra"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestParseSkill(t *testing.T) {
	item, err := Parse([]byte(testSkillMD), "test-skill")
	if err != nil {
		t.Fatal(err)
	}
	if item.Name != "test-skill" || len(item.Required) != 2 || !strings.Contains(item.Body, "Body text") {
		t.Fatalf("bad parse: %+v", item)
	}
	if _, err := Parse([]byte(testSkillMD), "other-name"); err == nil {
		t.Fatal("directory/name mismatch accepted")
	}
	if _, err := Parse([]byte("# no frontmatter"), "x"); err == nil {
		t.Fatal("missing frontmatter accepted")
	}
}

func TestRegistryEmbeddedAndOverrides(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	reg := NewRegistry(home, work)
	infos, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, info := range infos {
		seen[info.Name] = true
	}
	for _, name := range []string{"tianguan-cli", "tianguan-investigate", "tianguan-playbook-dev"} {
		if !seen[name] {
			t.Fatalf("embedded skill %s missing: %+v", name, infos)
		}
	}
	cli, err := reg.Get("tianguan-cli")
	if err != nil {
		t.Fatal(err)
	}
	if len(cli.References) != 2 || cli.MissingRequired == nil && len(cli.MissingRequired) != 0 {
		t.Fatalf("bad embedded references/deps: %+v", cli)
	}
	content, err := cli.Reference("references/commands.md")
	if err != nil || !strings.Contains(content, "intel lookup") {
		t.Fatalf("reference content: %v %q", err, content)
	}

	writeSkill(t, home, "tianguan-cli", "---\nname: tianguan-cli\ndescription: home override\n---\n\nhome\n")
	item, err := reg.Get("tianguan-cli")
	if err != nil || !strings.Contains(item.Body, "home") || !strings.HasPrefix(item.Source, "home:") {
		t.Fatalf("home override failed: %v %+v", err, item)
	}
	writeSkill(t, filepath.Join(work, ".tianguan", "skills"), "tianguan-cli", "---\nname: tianguan-cli\ndescription: project override\n---\n\nproject\n")
	item, err = reg.Get("tianguan-cli")
	if err != nil || !strings.Contains(item.Body, "project") || !strings.HasPrefix(item.Source, "project:") {
		t.Fatalf("project override failed: %v %+v", err, item)
	}
}

func TestInstallLocalDirectoryAndRemove(t *testing.T) {
	home := t.TempDir()
	sourceRoot := t.TempDir()
	writeSkill(t, sourceRoot, "test-skill", testSkillMD)
	reg := NewRegistry(home, "")
	result, err := reg.Install(sourceRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Installed) != 1 || result.Installed[0] != "test-skill" {
		t.Fatalf("bad install result: %+v", result)
	}
	if len(result.Warnings) == 0 {
		t.Fatalf("missing dependency warning expected: %+v", result)
	}
	item, err := reg.Get("test-skill")
	if err != nil {
		t.Fatal(err)
	}
	if len(item.References) != 1 || item.References[0] != "references/extra.md" {
		t.Fatalf("references not copied/scanned: %+v", item.References)
	}
	content, err := item.Reference("references/extra.md")
	if err != nil || content != "extra" {
		t.Fatalf("reference content: %v %q", err, content)
	}
	if err := reg.Remove("test-skill"); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Get("test-skill"); err != ErrNotFound {
		t.Fatalf("removed skill still visible: %v", err)
	}
}

func TestInstallZip(t *testing.T) {
	home := t.TempDir()
	reg := NewRegistry(home, "")
	zipPath := filepath.Join(t.TempDir(), "skills.zip")
	file, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	w, err := zw.Create("zip-skill/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("---\nname: zip-skill\ndescription: zip test\n---\n\nzip\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	result, err := reg.Install(zipPath)
	if err != nil || len(result.Installed) != 1 {
		t.Fatalf("zip install: %v %+v", err, result)
	}
	if _, err := reg.Get("zip-skill"); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidSkillStatus(t *testing.T) {
	home := t.TempDir()
	writeSkill(t, home, "broken", "---\nname: other\ndescription: mismatch\n---\n\nbroken\n")
	reg := NewRegistry(home, "")
	status, err := reg.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.Invalid != 1 {
		t.Fatalf("invalid skill not reported: %+v", status)
	}
	if _, err := reg.Get("broken"); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("invalid get error: %v", err)
	}
}

func TestExportAdapters(t *testing.T) {
	dir := t.TempDir()
	exported, err := ExportAdapters(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(exported) != 3 {
		t.Fatalf("exported: %v", exported)
	}
	data, err := os.ReadFile(filepath.Join(dir, "tianguan-investigate", "SKILL.md"))
	if err != nil || !strings.Contains(string(data), "investigation SOP") {
		t.Fatalf("exported content: %v %q", err, data)
	}
}

func TestInstallZipRejectsTraversal(t *testing.T) {
	home := t.TempDir()
	reg := NewRegistry(home, "")
	zipPath := filepath.Join(t.TempDir(), "evil.zip")
	file, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	w, err := zw.Create("../evil/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("---\nname: evil\ndescription: evil\n---\n\nevil\n"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Install(zipPath); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("zip traversal accepted: %v", err)
	}
}
