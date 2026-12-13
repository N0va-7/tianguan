package builtin

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tianguan/internal/tool"
)

func testContext(dir string) *tool.Context {
	return &tool.Context{SessionID: "s", AgentName: "a", WorkDir: dir}
}

func TestFileWriteReadEditAndGlob(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	wr, err := fileWrite{}.Execute(ctx, testContext(dir), map[string]any{"path": "sub/a.txt", "content": "hello world"})
	if err != nil || !wr.Success {
		t.Fatalf("write: %+v %v", wr, err)
	}
	rd, err := fileRead{}.Execute(ctx, testContext(dir), map[string]any{"path": "sub/a.txt"})
	if err != nil || !rd.Success || rd.Output != "hello world" {
		t.Fatalf("read: %+v %v", rd, err)
	}
	ed, err := fileEdit{}.Execute(ctx, testContext(dir), map[string]any{"path": "sub/a.txt", "old_string": "world", "new_string": "tianguan"})
	if err != nil || !ed.Success {
		t.Fatalf("edit: %+v %v", ed, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "sub/a.txt"))
	if string(data) != "hello tianguan" {
		t.Fatalf("content: %q", data)
	}
	gl, err := globTool{}.Execute(ctx, testContext(dir), map[string]any{"pattern": "sub/*.txt"})
	if err != nil || !gl.Success || !strings.Contains(gl.Output.(string), "a.txt") {
		t.Fatalf("glob: %+v %v", gl, err)
	}
}

func TestGrepAndBash(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package x\nfunc sentinel() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gr, err := grepTool{}.Execute(context.Background(), testContext(dir), map[string]any{"pattern": "sentinel", "path": ".", "glob": "*.go"})
	if err != nil || !gr.Success || !strings.Contains(gr.Output.(string), "a.go:2") {
		t.Fatalf("grep: %+v %v", gr, err)
	}

	br, err := bashTool{}.Execute(context.Background(), testContext(dir), map[string]any{"command": "printf ok"})
	if err != nil || !br.Success || !strings.Contains(br.Output.(string), "ok") {
		t.Fatalf("bash: %+v %v", br, err)
	}
}
