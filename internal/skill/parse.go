package skill

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var skillNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Group       string `yaml:"group"`
	Required    any    `yaml:"required"`
}

func Parse(data []byte, dirName string) (*Skill, error) {
	front, body, ok := splitFrontmatter(data)
	if !ok {
		return nil, fmt.Errorf("SKILL.md must start with YAML frontmatter delimited by ---")
	}
	var fm frontmatter
	if err := yaml.Unmarshal(front, &fm); err != nil {
		return nil, fmt.Errorf("parse SKILL.md frontmatter: %w", err)
	}
	required, err := parseRequired(fm.Required)
	if err != nil {
		return nil, err
	}
	s := &Skill{
		Meta: Meta{
			Name: strings.TrimSpace(fm.Name), Description: strings.TrimSpace(fm.Description),
			Group: strings.TrimSpace(fm.Group), Required: cleanRequired(required),
		},
		Body: strings.TrimSpace(string(body)) + "\n",
	}
	if err := ValidateMetadata(s.Meta, dirName); err != nil {
		return nil, err
	}
	return s, nil
}

func ValidateMetadata(meta Meta, dirName string) error {
	if !skillNameRE.MatchString(meta.Name) {
		return fmt.Errorf("skill name %q must match ^[a-z][a-z0-9-]*$", meta.Name)
	}
	if dirName != "" && meta.Name != dirName {
		return fmt.Errorf("skill name %q must match directory name %q", meta.Name, dirName)
	}
	if meta.Description == "" {
		return fmt.Errorf("skill %q description is required", meta.Name)
	}
	for _, dep := range meta.Required {
		if !skillNameRE.MatchString(dep) {
			return fmt.Errorf("skill %q has invalid required dependency %q", meta.Name, dep)
		}
	}
	return nil
}

func splitFrontmatter(data []byte) ([]byte, []byte, bool) {
	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(normalized, []byte("---\n")) {
		return nil, nil, false
	}
	rest := normalized[len("---\n"):]
	end := bytes.Index(rest, []byte("\n---\n"))
	endLen := len("\n---\n")
	if end < 0 {
		end = bytes.Index(rest, []byte("\n---"))
		endLen = len("\n---")
		if end < 0 || len(rest[end+endLen:]) != 0 {
			return nil, nil, false
		}
	}
	return rest[:end], rest[end+endLen:], true
}

func parseRequired(raw any) ([]string, error) {
	switch value := raw.(type) {
	case nil:
		return nil, nil
	case string:
		return []string{value}, nil
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("required entries must be strings")
			}
			out = append(out, text)
		}
		return out, nil
	case []string:
		return value, nil
	default:
		return nil, fmt.Errorf("required must be a comma-separated string or list of strings")
	}
}
