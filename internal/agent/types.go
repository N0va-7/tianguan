// Package agent loads YAML-defined agents from embedded defaults, the tianguan
// home and the current project, with later sources overriding earlier ones.
package agent

import (
	"fmt"
	"regexp"
	"sort"
)

type Definition struct {
	Name        string         `yaml:"name" json:"name"`
	DisplayName string         `yaml:"display_name" json:"display_name,omitempty"`
	Description string         `yaml:"description" json:"description,omitempty"`
	Mode        string         `yaml:"mode" json:"mode"` // primary|subagent
	Delegatable bool           `yaml:"delegatable" json:"delegatable"`
	Tools       []string       `yaml:"tools" json:"tools"`
	Model       *ModelRef      `yaml:"model" json:"model,omitempty"`
	Prompt      string         `yaml:"prompt" json:"prompt,omitempty"`
	PromptFile  string         `yaml:"prompt_file" json:"prompt_file,omitempty"`
	Metadata    map[string]any `yaml:"metadata" json:"metadata,omitempty"`
	Source      string         `yaml:"-" json:"source"`
	PromptText  string         `yaml:"-" json:"prompt_text,omitempty"`
}

type ModelRef struct {
	Provider string `yaml:"provider" json:"provider"`
	Model    string `yaml:"model" json:"model"`
}

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func (d *Definition) Validate() error {
	if !nameRE.MatchString(d.Name) {
		return fmt.Errorf("agent name %q must match ^[a-z][a-z0-9-]*$", d.Name)
	}
	if d.Mode == "" {
		d.Mode = "primary"
	}
	if d.Mode != "primary" && d.Mode != "subagent" {
		return fmt.Errorf("agent %s mode must be primary or subagent", d.Name)
	}
	if d.Prompt == "" && d.PromptFile == "" {
		return fmt.Errorf("agent %s needs prompt or prompt_file", d.Name)
	}
	return nil
}

type Info struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	Mode        string   `json:"mode"`
	Delegatable bool     `json:"delegatable"`
	Tools       []string `json:"tools"`
	Source      string   `json:"source"`
}

func (d Definition) SourceKind() string {
	if len(d.Source) >= 7 && d.Source[:7] == "project" {
		return "project"
	}
	if len(d.Source) >= 4 && d.Source[:4] == "home" {
		return "home"
	}
	return "embedded"
}

func (d *Definition) Info() Info {
	return Info{
		Name: d.Name, DisplayName: d.DisplayName, Description: d.Description,
		Mode: d.Mode, Delegatable: d.Delegatable, Tools: append([]string(nil), d.Tools...), Source: d.Source,
	}
}

func SortInfos(infos []Info) {
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
}
