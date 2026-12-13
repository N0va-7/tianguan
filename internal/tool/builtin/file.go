package builtin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"tianguan/internal/tool"
)

type fileRead struct{}

func (fileRead) Info() tool.Info {
	return tool.Info{Name: "file_read", Description: "Read a UTF-8 text file, relative to the session workdir unless absolute.", Category: "file", Permission: "safe"}
}
func (fileRead) Schema() map[string]any {
	return schema(map[string]any{
		"path":      stringProp("file path to read"),
		"max_bytes": intProp("maximum bytes to read; defaults to the global tool output limit"),
	}, []string{"path"})
}
func (fileRead) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	p, err := stringArg(args, "path", true)
	if err != nil {
		return nil, err
	}
	maxBytes, err := intArg(args, "max_bytes", 51200)
	if err != nil {
		return nil, err
	}
	full, err := resolvePath(tc.WorkDir, p)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	text := tool.Truncate(string(data), maxBytes)
	return tool.ObjectResult(text, map[string]any{"path": full, "bytes": len(data), "truncated": len(data) > maxBytes}), nil
}

type fileWrite struct{}

func (fileWrite) Info() tool.Info {
	return tool.Info{Name: "file_write", Description: "Write a text file, creating parent directories. Requires approval by default.", Category: "file", Permission: "edit"}
}
func (fileWrite) Schema() map[string]any {
	return schema(map[string]any{
		"path":    stringProp("file path to write"),
		"content": stringProp("complete file content"),
	}, []string{"path", "content"})
}
func (fileWrite) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	p, err := stringArg(args, "path", true)
	if err != nil {
		return nil, err
	}
	content, err := stringArg(args, "content", true)
	if err != nil {
		return nil, err
	}
	full, err := resolvePath(tc.WorkDir, p)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return tool.ErrorResult(err), nil
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(full); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.WriteFile(full, []byte(content), mode); err != nil {
		return tool.ErrorResult(err), nil
	}
	msg := fmt.Sprintf("wrote %d bytes to %s", len(content), full)
	return tool.ObjectResult(msg, map[string]any{"path": full, "bytes": len(content)}), nil
}

type fileEdit struct{}

func (fileEdit) Info() tool.Info {
	return tool.Info{Name: "file_edit", Description: "Replace an exact string in a text file. Requires approval by default.", Category: "file", Permission: "edit"}
}
func (fileEdit) Schema() map[string]any {
	return schema(map[string]any{
		"path":        stringProp("file path to edit"),
		"old_string":  stringProp("exact text to replace"),
		"new_string":  stringProp("replacement text"),
		"replace_all": boolProp("replace every occurrence; default false requires exactly one occurrence"),
	}, []string{"path", "old_string", "new_string"})
}
func (fileEdit) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	p, err := stringArg(args, "path", true)
	if err != nil {
		return nil, err
	}
	oldText, err := stringArg(args, "old_string", true)
	if err != nil {
		return nil, err
	}
	newText, err := stringArg(args, "new_string", true)
	if err != nil {
		return nil, err
	}
	all, err := boolArg(args, "replace_all", false)
	if err != nil {
		return nil, err
	}
	full, err := resolvePath(tc.WorkDir, p)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	text := string(data)
	count := strings.Count(text, oldText)
	if count == 0 {
		return tool.ErrorResult(fmt.Errorf("old_string not found")), nil
	}
	if count != 1 && !all {
		return tool.ErrorResult(fmt.Errorf("old_string occurs %d times; pass replace_all=true or make it unique", count)), nil
	}
	if all {
		text = strings.ReplaceAll(text, oldText, newText)
	} else {
		text = strings.Replace(text, oldText, newText, 1)
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(full); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.WriteFile(full, []byte(text), mode); err != nil {
		return tool.ErrorResult(err), nil
	}
	msg := fmt.Sprintf("edited %s (%d replacements)", full, count)
	return tool.ObjectResult(msg, map[string]any{"path": full, "replacements": count}), nil
}

type mkdir struct{}

func (mkdir) Info() tool.Info {
	return tool.Info{Name: "mkdir", Description: "Create a directory and missing parents. Requires approval by default.", Category: "file", Permission: "edit"}
}
func (mkdir) Schema() map[string]any {
	return schema(map[string]any{"path": stringProp("directory path to create")}, []string{"path"})
}
func (mkdir) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	p, err := stringArg(args, "path", true)
	if err != nil {
		return nil, err
	}
	full, err := resolvePath(tc.WorkDir, p)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		return tool.ErrorResult(err), nil
	}
	return tool.ObjectResult("created "+full, map[string]any{"path": full}), nil
}

type globTool struct{}

func (globTool) Info() tool.Info {
	return tool.Info{Name: "glob", Description: "List files matching a glob pattern, relative to the session workdir unless absolute.", Category: "file", Permission: "safe"}
}
func (globTool) Schema() map[string]any {
	return schema(map[string]any{
		"pattern": stringProp("glob pattern such as *.go or docs/*.md"),
		"path":    stringProp("optional base directory; defaults to workdir"),
	}, []string{"pattern"})
}
func (globTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	pattern, err := stringArg(args, "pattern", true)
	if err != nil {
		return nil, err
	}
	base, err := stringArg(args, "path", false)
	if err != nil {
		return nil, err
	}
	if base == "" {
		base = tc.WorkDir
	} else {
		base, err = resolvePath(tc.WorkDir, base)
		if err != nil {
			return nil, err
		}
	}
	matches, err := filepath.Glob(filepath.Join(base, pattern))
	if err != nil {
		return nil, err
	}
	if len(matches) > 500 {
		matches = matches[:500]
	}
	text := strings.Join(matches, "\n")
	if text == "" {
		text = "no matches"
	}
	return tool.ObjectResult(text, map[string]any{"matches": matches, "count": len(matches)}), nil
}
