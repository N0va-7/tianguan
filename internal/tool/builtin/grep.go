package builtin

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"tianguan/internal/tool"
)

type grepTool struct{}

func (grepTool) Info() tool.Info {
	return tool.Info{Name: "grep", Description: "Search file contents with a regular expression under a directory.", Category: "code", Permission: "safe"}
}
func (grepTool) Schema() map[string]any {
	return schema(map[string]any{
		"pattern": stringProp("regular expression to search for"),
		"path":    stringProp("file or directory to search; defaults to workdir"),
		"glob":    stringProp("optional basename glob such as *.go"),
	}, []string{"pattern"})
}
func (grepTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	pattern, err := stringArg(args, "pattern", true)
	if err != nil {
		return nil, err
	}
	root, err := stringArg(args, "path", false)
	if err != nil {
		return nil, err
	}
	glob, err := stringArg(args, "glob", false)
	if err != nil {
		return nil, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	if root == "" {
		root = tc.WorkDir
	} else {
		root, err = resolvePath(tc.WorkDir, root)
		if err != nil {
			return nil, err
		}
	}
	matches := []string{}
	const maxMatches = 200
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if len(matches) >= maxMatches || ctx.Err() != nil {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if glob != "" {
			ok, err := filepath.Match(glob, filepath.Base(path))
			if err != nil || !ok {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil || info.Size() > 2<<20 {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		scanner := bufio.NewScanner(f)
		lineNo := 0
		for scanner.Scan() {
			lineNo++
			line := scanner.Text()
			if re.MatchString(line) {
				matches = append(matches, fmt.Sprintf("%s:%d:%s", path, lineNo, line))
				if len(matches) >= maxMatches {
					break
				}
			}
		}
		_ = f.Close()
		return nil
	})
	if walkErr != nil {
		return tool.ErrorResult(walkErr), nil
	}
	text := strings.Join(matches, "\n")
	if text == "" {
		text = "no matches"
	}
	return tool.ObjectResult(text, map[string]any{"matches": matches, "count": len(matches), "truncated": len(matches) >= maxMatches}), nil
}
