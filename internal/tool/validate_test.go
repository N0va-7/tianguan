package tool

import "testing"

func TestValidateArgs(t *testing.T) {
	schema := map[string]any{
		"type":                 "object",
		"required":             []string{"path"},
		"additionalProperties": false,
		"properties": map[string]any{
			"path":    map[string]any{"type": "string"},
			"timeout": map[string]any{"type": "integer"},
			"force":   map[string]any{"type": "boolean"},
		},
	}
	if err := ValidateArgs(schema, map[string]any{"path": "a", "timeout": float64(3), "force": true}); err != nil {
		t.Fatalf("valid args: %v", err)
	}
	for name, args := range map[string]map[string]any{
		"missing required": {},
		"wrong string":     {"path": 1.0},
		"wrong integer":    {"path": "a", "timeout": 1.5},
		"unknown":          {"path": "a", "extra": true},
	} {
		if err := ValidateArgs(schema, args); err == nil {
			t.Fatalf("%s should fail", name)
		}
	}
}
