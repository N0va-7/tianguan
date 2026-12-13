package alert

import (
	"context"
	"path/filepath"
	"testing"

	"tianguan/internal/storage"
)

func testDB(t *testing.T) *Store {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewStore(db)
}

func TestExtractIOCs(t *testing.T) {
	hash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	iocs := ExtractIOCs("alert src=1.2.3.4 domain evil.example url=https://bad.example/path x="+hash, map[string]any{
		"nested": map[string]any{"ip": "2001:db8::1"},
	})
	want := map[IOC]bool{}
	for _, ioc := range iocs {
		want[ioc] = true
	}
	for _, ioc := range []IOC{{"ip", "1.2.3.4"}, {"domain", "evil.example"}, {"url", "https://bad.example/path"}, {"hash", hash}, {"ip", "2001:db8::1"}} {
		if !want[ioc] {
			t.Fatalf("missing ioc %+v in %+v", ioc, iocs)
		}
	}
}

func TestWriteListGetStats(t *testing.T) {
	store := testDB(t)
	ctx := context.Background()
	written, err := store.Write(ctx, []Input{{
		Source: "syslog", Severity: "high", Title: "bad ip", Raw: "deny src 1.2.3.4",
		Fields: map[string]any{"device": "fw1"}, WorkflowRunID: "run1",
	}})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(written) != 1 || len(written[0].IOCs) == 0 {
		t.Fatalf("unexpected write: %+v", written)
	}
	got, err := store.Get(ctx, written[0].ID)
	if err != nil || len(got.IOCs) != 1 || got.IOCs[0].Value != "1.2.3.4" {
		t.Fatalf("get: %v %+v", err, got)
	}
	items, total, err := store.List(ctx, Filter{IOC: "1.2.3.4", Unhandled: true})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("list: %v total=%d items=%+v", err, total, items)
	}
	stats, err := store.Stats(ctx)
	if err != nil || stats.Total != 1 || stats.Unhandled != 1 || stats.BySeverity["high"] != 1 {
		t.Fatalf("stats: %v %+v", err, stats)
	}
}

func TestWriteRejectsInvalidInput(t *testing.T) {
	store := testDB(t)
	if _, err := store.Write(context.Background(), []Input{{Raw: "x", Severity: "fatal"}}); err == nil {
		t.Fatal("expected invalid severity error")
	}
	if _, err := store.Write(context.Background(), []Input{{}}); err == nil {
		t.Fatal("expected missing raw error")
	}
}

func TestNormalizeDomainRequiresFullMatch(t *testing.T) {
	if _, err := NormalizeIOC("domain", "x!evil.example"); err == nil {
		t.Fatal("expected embedded domain substring to be rejected")
	}
	if _, err := NormalizeIOC("domain", "evil.example"); err != nil {
		t.Fatalf("valid domain rejected: %v", err)
	}
}

func TestListQueryEscapesLikeWildcards(t *testing.T) {
	store := testDB(t)
	ctx := context.Background()
	if _, err := store.Write(ctx, []Input{{Raw: "literal 100% match", Title: "literal 100% match"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Write(ctx, []Input{{Raw: "literal 100x match", Title: "literal 100x match"}}); err != nil {
		t.Fatal(err)
	}
	_, total, err := store.List(ctx, Filter{Query: "100%"})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Fatalf("LIKE wildcard was not escaped, total=%d", total)
	}
}
