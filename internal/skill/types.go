package skill

import (
	"io/fs"
	"strings"
)

type Meta struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Group       string   `json:"group,omitempty"`
	Required    []string `json:"required,omitempty"`
}

type Skill struct {
	Meta
	Body            string   `json:"body"`
	Source          string   `json:"source"`
	Path            string   `json:"path,omitempty"`
	References      []string `json:"references,omitempty"`
	Scripts         []string `json:"scripts,omitempty"`
	MissingRequired []string `json:"missing_required,omitempty"`

	fsys fs.FS
}

type Info struct {
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	Group           string   `json:"group,omitempty"`
	Required        []string `json:"required,omitempty"`
	MissingRequired []string `json:"missing_required,omitempty"`
	Source          string   `json:"source"`
	Path            string   `json:"path,omitempty"`
	Error           string   `json:"error,omitempty"`
}

type Status struct {
	Items   []Info `json:"items"`
	Total   int    `json:"total"`
	Valid   int    `json:"valid"`
	Invalid int    `json:"invalid"`
	Missing int    `json:"missing_dependencies"`
}

func (s *Skill) Info() Info {
	if s == nil {
		return Info{}
	}
	return Info{
		Name: s.Name, Description: s.Description, Group: s.Group,
		Required: append([]string(nil), s.Required...), MissingRequired: append([]string(nil), s.MissingRequired...),
		Source: s.Source, Path: s.Path,
	}
}

func cleanRequired(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part != "" && !seen[part] {
				seen[part] = true
				out = append(out, part)
			}
		}
	}
	return out
}
