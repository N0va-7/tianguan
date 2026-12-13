package auth

import (
	"errors"
	"path/filepath"
	"testing"

	"tianguan/internal/storage"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewStore(db)
}

func TestBootstrapLoginAndCookieAuthentication(t *testing.T) {
	store := openTestStore(t)
	if err := store.Bootstrap("admin", "correct horse battery"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if err := store.Bootstrap("other", "correct horse battery"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second bootstrap should conflict: %v", err)
	}
	if _, _, err := store.Login("admin", "wrong"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("wrong password should be unauthorized: %v", err)
	}
	token, expires, err := store.Login("admin", "correct horse battery")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if token == "" || expires.IsZero() {
		t.Fatalf("bad token/expiry: %q %v", token, expires)
	}
	ident, err := store.AuthenticateCookie(token)
	if err != nil {
		t.Fatalf("authenticate cookie: %v", err)
	}
	if ident.Username != "admin" || ident.Kind != KindLogin {
		t.Fatalf("identity: %+v", ident)
	}
	if err := store.Logout(token); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AuthenticateCookie(token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("logout should revoke token: %v", err)
	}
}

func TestAPITokenLifecycle(t *testing.T) {
	store := openTestStore(t)
	token, info, err := store.CreateAPIToken("automation")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if token == "" || info.Name != "automation" {
		t.Fatalf("token/info: %q %+v", token, info)
	}
	ident, err := store.AuthenticateBearer(token)
	if err != nil {
		t.Fatalf("authenticate bearer: %v", err)
	}
	if ident.Kind != KindToken || ident.Username != "automation" {
		t.Fatalf("identity: %+v", ident)
	}
	items, err := store.ListAPITokens()
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v %+v", err, items)
	}
	if items[0].LastUsedAt == nil {
		t.Fatal("last_used_at should be updated after authentication")
	}
	if err := store.DeleteAPIToken("automation"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := store.AuthenticateBearer(token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("deleted token should fail: %v", err)
	}
}
