package skill

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	adapterskills "tianguan/skills"
)

var ErrNotFound = errors.New("skill not found")

type Registry struct {
	homeDir    string
	projectDir string
	mu         sync.RWMutex
}

func NewRegistry(homeDir, workdir string) *Registry {
	projectDir := ""
	if workdir != "" {
		projectDir = filepath.Join(workdir, ".tianguan", "skills")
	}
	return &Registry{homeDir: homeDir, projectDir: projectDir}
}

func InstallBuiltins(homeDir string) error {
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return err
	}
	return fs.WalkDir(adapterskills.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		target := filepath.Join(homeDir, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if _, err := os.Stat(target); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		data, err := adapterskills.FS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
}

type snapshot struct {
	skills map[string]*Skill
	infos  map[string]Info
	err    error
}

type candidate struct {
	skill *Skill
	info  Info
}

func (r *Registry) scan() snapshot {
	out := snapshot{skills: map[string]*Skill{}, infos: map[string]Info{}}
	merged := map[string]candidate{}
	for _, layer := range []struct {
		fsys   fs.FS
		dir    string
		source string
	}{
		{adapterskills.FS, "", "embedded"},
		{nil, r.homeDir, "home"},
		{nil, r.projectDir, "project"},
	} {
		candidates, err := scanLayer(layer.fsys, layer.dir, layer.source)
		if err != nil {
			out.err = err
			return out
		}
		for name, item := range candidates {
			merged[name] = item
		}
	}
	valid := map[string]bool{}
	for name, item := range merged {
		if item.skill != nil {
			valid[name] = true
		}
	}
	for name, item := range merged {
		if item.skill == nil {
			out.infos[name] = item.info
			continue
		}
		missing := []string{}
		for _, dep := range item.skill.Required {
			if !valid[dep] {
				missing = append(missing, dep)
			}
		}
		item.skill.MissingRequired = missing
		out.skills[name] = item.skill
		out.infos[name] = item.skill.Info()
	}
	return out
}

func scanLayer(fsys fs.FS, dir, source string) (map[string]candidate, error) {
	out := map[string]candidate{}
	if fsys == nil && dir == "" {
		return out, nil
	}
	names := []string{}
	if fsys != nil {
		entries, err := fs.ReadDir(fsys, ".")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
				names = append(names, entry.Name())
			}
		}
	} else {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
				names = append(names, entry.Name())
			}
		}
	}
	for _, name := range names {
		var data []byte
		var path string
		var err error
		if fsys != nil {
			path = name
			data, err = fs.ReadFile(fsys, name+"/SKILL.md")
		} else {
			path = filepath.Join(dir, name)
			data, err = os.ReadFile(filepath.Join(path, "SKILL.md"))
		}
		sourcePath := source + ":" + path
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			out[name] = candidate{info: Info{Name: name, Source: sourcePath, Path: path, Error: err.Error()}}
			continue
		}
		parsed, err := Parse(data, name)
		if err != nil {
			out[name] = candidate{info: Info{Name: name, Source: sourcePath, Path: path, Error: err.Error()}}
			continue
		}
		parsed.Source = sourcePath
		parsed.Path = path
		parsed.References, parsed.Scripts = listAuxiliaryFiles(fsys, path)
		parsed.fsys = fsys
		out[parsed.Name] = candidate{skill: parsed, info: parsed.Info()}
	}
	return out, nil
}

func listAuxiliaryFiles(fsys fs.FS, root string) ([]string, []string) {
	references := []string{}
	scripts := []string{}
	for _, group := range []struct {
		dir string
		out *[]string
	}{
		{"references", &references},
		{"scripts", &scripts},
	} {
		if fsys != nil {
			base := filepath.ToSlash(root + "/" + group.dir)
			_ = fs.WalkDir(fsys, base, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel := strings.TrimPrefix(filepath.ToSlash(path), filepath.ToSlash(root)+"/")
				*group.out = append(*group.out, rel)
				return nil
			})
			continue
		}
		base := filepath.Join(root, group.dir)
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			*group.out = append(*group.out, filepath.ToSlash(rel))
			return nil
		})
	}
	sort.Strings(references)
	sort.Strings(scripts)
	return references, scripts
}

func (r *Registry) List() ([]Info, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	snap := r.scan()
	if snap.err != nil {
		return nil, snap.err
	}
	infos := make([]Info, 0, len(snap.infos))
	for _, info := range snap.infos {
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos, nil
}

func (r *Registry) Status() (Status, error) {
	infos, err := r.List()
	if err != nil {
		return Status{}, err
	}
	status := Status{Items: infos, Total: len(infos)}
	for _, info := range infos {
		if info.Error != "" {
			status.Invalid++
		} else {
			status.Valid++
		}
		if len(info.MissingRequired) > 0 {
			status.Missing++
		}
	}
	return status, nil
}

func (r *Registry) Get(name string) (*Skill, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	snap := r.scan()
	if snap.err != nil {
		return nil, snap.err
	}
	if item, ok := snap.skills[name]; ok {
		return item, nil
	}
	if info, ok := snap.infos[name]; ok && info.Error != "" {
		return nil, fmt.Errorf("skill %q is invalid: %s", name, info.Error)
	}
	return nil, ErrNotFound
}

func (s *Skill) Reference(name string) (string, error) {
	if s == nil {
		return "", ErrNotFound
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(name))))
	if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("invalid reference path %q", name)
	}
	allowed := false
	for _, item := range append(append([]string{}, s.References...), s.Scripts...) {
		if item == clean {
			allowed = true
			break
		}
	}
	if !allowed {
		return "", fmt.Errorf("reference %q not found in skill %q", name, s.Name)
	}
	if s.fsys != nil {
		data, err := fs.ReadFile(s.fsys, filepath.ToSlash(filepath.Join(filepath.FromSlash(s.Path), filepath.FromSlash(clean))))
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	data, err := os.ReadFile(filepath.Join(s.Path, filepath.FromSlash(clean)))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (r *Registry) HomeDir() string { return r.homeDir }
