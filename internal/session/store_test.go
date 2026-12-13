package session

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"tianguan/internal/storage"
)

func openStoreTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestStoreListFilteredCountAndDelete(t *testing.T) {
	db := openStoreTestDB(t)
	store := NewStore(db)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO cases(id,title,created_at,updated_at) VALUES ('case-a','A',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	caseA := "case-a"
	inCase, err := store.Create("sentinel", "", t.TempDir(), &caseA)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.Create("sentinel", "", t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	items, err := store.ListFiltered(10, 0, &caseA)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != inCase.ID {
		t.Fatalf("filtered items: %+v", items)
	}
	count, err := store.Count(&caseA)
	if err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if err := store.Delete(other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(other.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted session get err=%v", err)
	}
}
