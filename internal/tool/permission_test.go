package tool

import (
	"context"
	"testing"
)

func TestPermissionDecisions(t *testing.T) {
	read := Info{Name: "file_read", Permission: "safe"}
	write := Info{Name: "file_write", Permission: "edit"}
	bash := Info{Name: "bash", Permission: "execute"}

	p, err := NewPermissionChecker(ModeDefault, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := p.Permitted(read); !ok {
		t.Fatal("read should be allowed")
	}
	if ok, reason := p.Permitted(write); ok || reason == "" {
		t.Fatalf("write should be denied as unanswered ask, got %v %q", ok, reason)
	}
	if ok, _ := p.Permitted(bash); ok {
		t.Fatal("bash should be denied in headless default mode")
	}

	p, _ = NewPermissionChecker(ModeAcceptEdits, nil, nil, true)
	if ok, _ := p.Permitted(write); !ok {
		t.Fatal("acceptEdits should allow edit tools")
	}
	if ok, _ := p.Permitted(bash); ok {
		t.Fatal("acceptEdits should not allow execute tools")
	}

	p, _ = NewPermissionChecker(ModeDefault, []string{"file_*"}, nil, true)
	if ok, _ := p.Permitted(write); !ok {
		t.Fatal("explicit allow glob should pre-authorize write")
	}

	p, _ = NewPermissionChecker(ModeBypassPermissions, nil, []string{"bash"}, true)
	if ok, _ := p.Permitted(bash); ok {
		t.Fatal("disallowed glob must beat bypassPermissions")
	}
	if ok, _ := p.Permitted(write); !ok {
		t.Fatal("bypassPermissions should allow ordinary writes")
	}
}

func TestRegistrySelection(t *testing.T) {
	r := NewRegistry()
	r.MustRegister(fakeTool{name: "file_read"})
	r.MustRegister(fakeTool{name: "file_write"})
	r.MustRegister(fakeTool{name: "bash"})

	selected := r.Select([]string{"file_*"}, nil)
	if len(selected) != 2 {
		t.Fatalf("want 2 file tools, got %d", len(selected))
	}
	selected = r.Select(nil, []string{"bash"})
	if len(selected) != 2 {
		t.Fatalf("exclude bash want 2, got %d", len(selected))
	}
	if globs := SplitGlobs([]string{"file_*,bash", " grep "}); len(globs) != 3 {
		t.Fatalf("split globs: %v", globs)
	}
}

type fakeTool struct{ name string }

func (f fakeTool) Info() Info {
	return Info{Name: f.name, Description: f.name, Permission: "safe"}
}
func (f fakeTool) Schema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (f fakeTool) Execute(context.Context, *Context, map[string]any) (*Result, error) {
	return TextResult("ok"), nil
}
