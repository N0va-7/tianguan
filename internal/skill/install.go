package skill

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type InstallResult struct {
	Installed []string `json:"installed"`
	Warnings  []string `json:"warnings,omitempty"`
	Source    string   `json:"source"`
}

func (r *Registry) Install(source string) (*InstallResult, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, fmt.Errorf("source is required")
	}
	workspace, err := os.MkdirTemp("", "tianguan-skill-install-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(workspace)

	root := ""
	displaySource := source
	localPath, statErr := os.Stat(expandHome(source))
	if statErr == nil {
		path := expandHome(source)
		if localPath.IsDir() {
			root = path
		} else if strings.EqualFold(filepath.Ext(path), ".zip") {
			root = filepath.Join(workspace, "zip")
			if err := extractZip(path, root); err != nil {
				return nil, err
			}
		} else {
			return nil, fmt.Errorf("source %q is neither a skill directory nor a zip file", source)
		}
	} else {
		if !looksLikeGitSource(source) {
			return nil, fmt.Errorf("source %q is not an existing directory/zip or git URL", source)
		}
		root = filepath.Join(workspace, "repo")
		if err := gitClone(source, root); err != nil {
			return nil, err
		}
	}

	skillDirs, err := discoverSkillDirs(root)
	if err != nil {
		return nil, err
	}
	if len(skillDirs) == 0 {
		return nil, fmt.Errorf("source %q contains no SKILL.md directory", displaySource)
	}
	parsed := []*Skill{}
	for _, dir := range skillDirs {
		data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		if err != nil {
			return nil, err
		}
		item, err := Parse(data, filepath.Base(dir))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		parsed = append(parsed, item)
	}

	homeDir := r.HomeDir()
	if homeDir == "" {
		return nil, fmt.Errorf("home skill directory is unavailable")
	}
	r.mu.Lock()
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		r.mu.Unlock()
		return nil, err
	}
	stage, err := os.MkdirTemp(homeDir, ".install-*")
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	defer os.RemoveAll(stage)
	for i, item := range parsed {
		if err := copyDir(skillDirs[i], filepath.Join(stage, item.Name)); err != nil {
			r.mu.Unlock()
			return nil, fmt.Errorf("copy %s: %w", item.Name, err)
		}
	}
	installed := []string{}
	var installErr error
	for _, item := range parsed {
		target := filepath.Join(homeDir, item.Name)
		backup := ""
		if _, err := os.Stat(target); err == nil {
			backup = filepath.Join(homeDir, ".backup-"+item.Name+"-"+fmt.Sprintf("%d", time.Now().UnixNano()))
			if err := os.Rename(target, backup); err != nil {
				installErr = err
				break
			}
		} else if !os.IsNotExist(err) {
			installErr = err
			break
		}
		if err := os.Rename(filepath.Join(stage, item.Name), target); err != nil {
			if backup != "" {
				_ = os.Rename(backup, target)
			}
			installErr = err
			break
		}
		if backup != "" {
			_ = os.RemoveAll(backup)
		}
		installed = append(installed, item.Name)
	}
	r.mu.Unlock()
	if installErr != nil {
		return nil, installErr
	}

	result := &InstallResult{Installed: installed, Source: displaySource}
	for _, name := range installed {
		item, err := r.Get(name)
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		for _, dep := range item.MissingRequired {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s requires missing skill %s", name, dep))
		}
	}
	return result, nil
}

func (r *Registry) Remove(name string) error {
	if !skillNameRE.MatchString(name) {
		return fmt.Errorf("invalid skill name %q", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	target := filepath.Join(r.HomeDir(), name)
	if _, err := os.Stat(target); err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	return os.RemoveAll(target)
}

func expandHome(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func looksLikeGitSource(source string) bool {
	return strings.HasPrefix(source, "https://") || strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "ssh://") || strings.HasPrefix(source, "git@") || strings.HasSuffix(source, ".git")
}

func gitClone(source, target string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "clone", "--depth", "1", "--quiet", source, target)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git clone %q failed: %v: %s", source, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func discoverSkillDirs(root string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(root, "SKILL.md")); err == nil {
		return []string{root}, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	for _, container := range []string{root, filepath.Join(root, "skills"), filepath.Join(root, ".tianguan", "skills")} {
		out, err := immediateSkillDirs(container)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, nil
}

func immediateSkillDirs(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err == nil {
			out = append(out, dir)
		} else if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return out, nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o700)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink %s is not allowed in skill packages", path)
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		for _, part := range parts {
			if part == ".git" {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("non-regular file %s is not allowed in skill packages", path)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o600)
		if info.Mode().Perm()&0o111 != 0 {
			mode = 0o700
		}
		return copyFile(path, target, mode)
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func extractZip(path, dst string) error {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("open zip %s: %w", path, err)
	}
	defer reader.Close()
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	for _, file := range reader.File {
		name := filepath.Clean(filepath.FromSlash(file.Name))
		if name == "." || filepath.IsAbs(name) || strings.HasPrefix(name, ".."+string(filepath.Separator)) || name == ".." {
			return fmt.Errorf("zip entry %q escapes the extraction directory", file.Name)
		}
		target := filepath.Join(dst, name)
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			continue
		}
		mode := fs.FileMode(0o600)
		if file.Mode().Perm()&0o111 != 0 {
			mode = 0o700
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		rc, err := file.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
