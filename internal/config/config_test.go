package config

import (
	"path/filepath"
	"testing"
)

func TestLoadCreatesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Server.Port != 7717 {
		t.Fatalf("default port: %d", cfg.Server.Port)
	}
	if cfg.Limits.MaxSteps != 40 {
		t.Fatalf("default max steps: %d", cfg.Limits.MaxSteps)
	}
}

func TestGetSetDottedKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if _, err := Load(path); err != nil {
		t.Fatalf("load: %v", err)
	}

	if err := Set(path, "server.port", 8080); err != nil {
		t.Fatalf("set: %v", err)
	}
	v, err := Get(path, "server.port")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if v.(float64) != 8080 {
		t.Fatalf("want 8080, got %v", v)
	}

	// Creating intermediate objects for a new provider.
	if err := Set(path, "providers.anthropic.type", "anthropic"); err != nil {
		t.Fatalf("set nested: %v", err)
	}
	v, err = Get(path, "providers.anthropic.type")
	if err != nil {
		t.Fatalf("get nested: %v", err)
	}
	if v.(string) != "anthropic" {
		t.Fatalf("want anthropic, got %v", v)
	}

	if _, err := Get(path, "no.such.key"); err == nil {
		t.Fatal("want error for missing key")
	}
}
