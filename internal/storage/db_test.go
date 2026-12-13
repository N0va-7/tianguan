package storage

import (
	"path/filepath"
	"testing"
)

func TestOpenMigratesAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	db, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	var tables int
	err = db.QueryRow(`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name IN
		('users','sessions','messages','parts','alerts','alert_iocs','intel_cache',
		 'cases','case_events','case_links','workflow_executions','workflow_node_runs','tasks','ssh_audit')`).Scan(&tables)
	if err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 14 {
		t.Fatalf("want 14 tables, got %d", tables)
	}
	db.Close()

	// Second open must not fail or re-apply migrations.
	db, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if version != 1 {
		t.Fatalf("want schema v1, got v%d", version)
	}
}
