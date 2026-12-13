package secrets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.json")

	s, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.Set("api_token", "tg_test_123"); err != nil {
		t.Fatalf("set: %v", err)
	}

	// File permissions must be 0600.
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("want 0600, got %o", perm)
	}

	// Reopen and verify persistence + resolution.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	v, ok := s2.Get("api_token")
	if !ok || v != "tg_test_123" {
		t.Fatalf("roundtrip failed: %q %v", v, ok)
	}

	resolved, wasRef := s2.Resolve("secret://api_token")
	if !wasRef || resolved != "tg_test_123" {
		t.Fatalf("resolve failed: %q %v", resolved, wasRef)
	}
	plain, wasRef := s2.Resolve("not-a-ref")
	if wasRef || plain != "not-a-ref" {
		t.Fatalf("plain passthrough failed: %q %v", plain, wasRef)
	}

	if keys := s2.Keys(); len(keys) != 1 || keys[0] != "api_token" {
		t.Fatalf("keys: %v", keys)
	}
}

func TestStoreSeesExternalUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.json")
	first, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Set("dynamic", "value"); err != nil {
		t.Fatal(err)
	}
	if value, ok := first.Get("dynamic"); !ok || value != "value" {
		t.Fatalf("first store did not hot-reload external update: %q %v", value, ok)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("secret file mode = %o", st.Mode().Perm())
	}
}
