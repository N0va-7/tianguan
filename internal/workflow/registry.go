package workflow

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"tianguan/playbooks"
)

type Registry struct {
	defs map[string]*Workflow
}

// InstallBuiltins releases embedded workflows into home when absent. Released
// files become user-editable authoritative definitions.
func InstallBuiltins(homeWorkflows string) error {
	return fs.WalkDir(playbooks.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := filepath.FromSlash(path)
		target := filepath.Join(homeWorkflows, rel)
		if _, err := os.Stat(target); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		data, err := playbooks.FS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}

func Load(homeWorkflows, cwd string) (*Registry, error) {
	r := &Registry{defs: map[string]*Workflow{}}
	if err := r.loadFS(playbooks.FS, "embedded"); err != nil {
		return nil, err
	}
	if err := r.loadDir(homeWorkflows, "home"); err != nil {
		return nil, err
	}
	if cwd != "" {
		if err := r.loadDir(filepath.Join(cwd, ".tianguan", "workflows"), "project"); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *Registry) loadFS(fsys fs.FS, source string) error {
	return fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(path) != "workflow.json" {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		wf, err := Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		wf.Source = source
		wf.Markdown = ""
		if md, err := fs.ReadFile(fsys, filepath.Join(filepath.Dir(path), "workflow.md")); err == nil {
			wf.Markdown = string(md)
		}
		r.defs[EffectiveID(wf)] = wf
		return nil
	})
}

func (r *Registry) loadDir(root, source string) error {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name(), "workflow.json")
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		wf, err := Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		wf.Source = source + ":" + path
		wf.Markdown = ""
		if md, err := os.ReadFile(filepath.Join(root, entry.Name(), "workflow.md")); err == nil {
			wf.Markdown = string(md)
		}
		r.defs[EffectiveID(wf)] = wf
	}
	return nil
}

func Parse(data []byte) (*Workflow, error) {
	var wf Workflow
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wf); err != nil {
		return nil, err
	}
	if errs := Validate(&wf); len(errs) > 0 {
		return nil, fmt.Errorf("invalid workflow: %s", strings.Join(errs, "; "))
	}
	return &wf, nil
}

func (r *Registry) Get(id string) (*Workflow, bool) {
	wf, ok := r.defs[id]
	return wf, ok
}

func (r *Registry) List() []Info {
	out := make([]Info, 0, len(r.defs))
	for id, wf := range r.defs {
		out = append(out, Info{ID: id, Name: wf.Name, Description: wf.Description, Source: wf.Source, Nodes: len(wf.Nodes), Triggers: append([]Trigger(nil), wf.Triggers...), Valid: len(Validate(wf)) == 0})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (r *Registry) SnapshotMap() map[string]*Workflow {
	out := make(map[string]*Workflow, len(r.defs))
	for id, wf := range r.defs {
		out[id] = wf
	}
	return out
}

func Save(homeWorkflows, id string, wf *Workflow, markdown string) (string, error) {
	if !workflowNameRE.MatchString(id) {
		return "", fmt.Errorf("invalid workflow id %q", id)
	}
	copyWF := *wf
	copyWF.ID = id
	copyWF.Source = ""
	copyWF.Markdown = ""
	if copyWF.Name == "" {
		copyWF.Name = id
	}
	if errs := Validate(&copyWF); len(errs) > 0 {
		return "", fmt.Errorf("invalid workflow: %s", strings.Join(errs, "; "))
	}
	dir := filepath.Join(homeWorkflows, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(&copyWF, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	path := filepath.Join(dir, "workflow.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	if markdown != "" {
		if err := os.WriteFile(filepath.Join(dir, "workflow.md"), []byte(markdown), 0o600); err != nil {
			return "", err
		}
	}
	return path, nil
}

func DeleteFile(homeWorkflows, id string) error {
	if !workflowNameRE.MatchString(id) {
		return fmt.Errorf("invalid workflow id %q", id)
	}
	dir := filepath.Join(homeWorkflows, id)
	if _, err := os.Stat(filepath.Join(dir, "workflow.json")); os.IsNotExist(err) {
		return os.ErrNotExist
	}
	return os.RemoveAll(dir)
}
