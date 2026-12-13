package runtime

import (
	"path/filepath"
	"testing"

	"tianguan/internal/agent"
	"tianguan/internal/config"
)

func TestProviderResolutionPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(paths.Config); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]any{
		"providers.anthropic.type":    "anthropic",
		"providers.anthropic.api_key": "test-key",
		"providers.magpie.type":       "anthropic",
		"providers.magpie.base_url":   "http://127.0.0.1:3425",
		"providers.magpie.api_key":    "test-key",
		"default_model.provider":      "anthropic",
		"default_model.model":         "claude-sonnet-4-5",
	} {
		if err := config.Set(paths.Config, key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}

	services, err := OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()

	def := &agent.Definition{Name: "sentinel"}
	prov, model, err := services.ProviderFor(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if prov.ID() != "anthropic" || model != "claude-sonnet-4-5" {
		t.Fatalf("default resolution: %s %s", prov.ID(), model)
	}

	def.Model = &agent.ModelRef{Provider: "magpie", Model: "deepseek/deepseek-flash"}
	prov, model, err = services.ProviderFor(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if prov.ID() != "magpie" || model != "deepseek/deepseek-flash" {
		t.Fatalf("agent resolution: %s %s", prov.ID(), model)
	}

	prov, model, err = services.ProviderFor(def, &agent.ModelRef{Provider: "anthropic", Model: "claude-haiku-4-5"})
	if err != nil {
		t.Fatal(err)
	}
	if prov.ID() != "anthropic" || model != "claude-haiku-4-5" {
		t.Fatalf("override resolution: %s %s", prov.ID(), model)
	}
}
