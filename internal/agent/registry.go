package agent

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"tianguan/agents"
)

type Registry struct {
	defs map[string]*Definition
}

// InstallBuiltins releases embedded agent files into home when absent. After
// release the files are authoritative, so users can edit them without losing
// changes on the next start.
func InstallBuiltins(homeAgents string) error {
	if err := os.MkdirAll(homeAgents, 0o700); err != nil {
		return err
	}
	return fs.WalkDir(agents.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		target := filepath.Join(homeAgents, filepath.Base(path))
		if _, err := os.Stat(target); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		data, err := agents.FS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}

func Load(homeAgents, cwd string) (*Registry, error) {
	r := &Registry{defs: map[string]*Definition{}}

	// Embedded defaults are the base layer. They are normally identical to the
	// released files, but keep the binary useful even if the home directory is
	// partially deleted.
	if err := r.loadFS(agents.FS, "embedded"); err != nil {
		return nil, err
	}
	if err := r.loadDir(homeAgents, "home"); err != nil {
		return nil, err
	}
	if cwd != "" {
		if err := r.loadDir(filepath.Join(cwd, ".tianguan", "agents"), "project"); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func (r *Registry) loadFS(fsys fs.FS, source string) error {
	return fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isYAML(path) {
			return err
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		def, err := parse(data, source)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if def.PromptFile != "" {
			prompt, err := fs.ReadFile(fsys, def.PromptFile)
			if err != nil {
				return fmt.Errorf("%s prompt_file: %w", path, err)
			}
			def.PromptText = string(prompt)
		} else {
			def.PromptText = def.Prompt
		}
		r.defs[def.Name] = def
		return nil
	})
}

func (r *Registry) loadDir(dir, source string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !isYAML(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		def, err := parse(data, source)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if def.PromptFile != "" {
			prompt, err := os.ReadFile(filepath.Join(dir, def.PromptFile))
			if err != nil {
				return fmt.Errorf("%s prompt_file: %w", path, err)
			}
			def.PromptText = string(prompt)
		} else {
			def.PromptText = def.Prompt
		}
		def.Source = source + ":" + path
		r.defs[def.Name] = def
	}
	return nil
}

func parse(data []byte, source string) (*Definition, error) {
	var def Definition
	if err := yaml.Unmarshal(data, &def); err != nil {
		return nil, err
	}
	if err := def.Validate(); err != nil {
		return nil, err
	}
	def.Source = source
	return &def, nil
}

func isYAML(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml")
}

func (r *Registry) Get(name string) (*Definition, bool) {
	def, ok := r.defs[name]
	return def, ok
}

func (r *Registry) List() []Info {
	infos := make([]Info, 0, len(r.defs))
	for _, def := range r.defs {
		infos = append(infos, def.Info())
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos
}
