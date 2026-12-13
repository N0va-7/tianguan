package cli

import (
	"os"
	"testing"

	"tianguan/internal/config"
)

func TestRemoteServerURLUsesPersistedClientConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	t.Setenv("TIANGUAN_SERVER", "")
	oldServer := gf.server
	gf.server = ""
	defer func() { gf.server = oldServer }()
	if got := remoteServerURL(); got != "http://127.0.0.1:7717" {
		t.Fatalf("default server: %q", got)
	}
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Config, []byte(`{"client":{"server":"http://127.0.0.1:9999"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := remoteServerURL(); got != "http://127.0.0.1:9999" {
		t.Fatalf("persisted server: %q", got)
	}
	t.Setenv("TIANGUAN_SERVER", "http://127.0.0.1:8888")
	if got := remoteServerURL(); got != "http://127.0.0.1:8888" {
		t.Fatalf("env override: %q", got)
	}
}
