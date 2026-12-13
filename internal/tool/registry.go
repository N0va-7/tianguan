package tool

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

type Registry struct {
	tools map[string]Tool
}

func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}}
}

func (r *Registry) Register(t Tool) error {
	info := t.Info()
	if info.Name == "" {
		return fmt.Errorf("tool has empty name")
	}
	if _, exists := r.tools[info.Name]; exists {
		return fmt.Errorf("tool %q registered twice", info.Name)
	}
	r.tools[info.Name] = t
	return nil
}

func (r *Registry) MustRegister(t Tool) {
	if err := r.Register(t); err != nil {
		panic(err)
	}
}

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

func (r *Registry) List() []Info {
	infos := make([]Info, 0, len(r.tools))
	for _, t := range r.tools {
		infos = append(infos, t.Info())
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos
}

// Select returns tools matching every include glob. A nil/empty include list
// means all tools; exclusion globs always win.
func (r *Registry) Select(includes, excludes []string) []Tool {
	if len(includes) == 0 {
		includes = []string{"*"}
	}
	out := make([]Tool, 0, len(r.tools))
	for name, t := range r.tools {
		if !MatchesAny(includes, name) || MatchesAny(excludes, name) {
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Info().Name < out[j].Info().Name })
	return out
}

func Schemas(tools []Tool) []SchemaMap {
	out := make([]SchemaMap, 0, len(tools))
	for _, t := range tools {
		out = append(out, SchemaMap{
			Name:        t.Info().Name,
			Description: t.Info().Description,
			InputSchema: t.Schema(),
		})
	}
	return out
}

type SchemaMap struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

func SplitGlobs(values []string) []string {
	out := []string{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// MatchesAny reports whether name matches any glob in patterns.
func MatchesAny(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if pattern == name || pattern == "*" {
			return true
		}
		if ok, err := path.Match(pattern, name); err == nil && ok {
			return true
		}
	}
	return false
}
