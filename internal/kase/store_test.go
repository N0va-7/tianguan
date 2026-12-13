package kase

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"tianguan/internal/storage"
)

func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewStore(db), db
}

func TestCaseLifecycleTimelineAndIdempotentLink(t *testing.T) {
	store, db := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO alerts(id,source,received_at,title,raw,created_at) VALUES ('alert-1','manual',?,'a','raw 1.2.3.4',?)`, now, now); err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(ctx, Input{Title: "Investigate bad ip", Severity: "high", Tags: []string{"soc", "soc", " edge "}}, "user:admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Case.Status != "open" || len(created.Case.Tags) != 2 {
		t.Fatalf("bad created case: %+v", created.Case)
	}
	byDisplay, err := store.Get(ctx, created.Case.DisplayID)
	if err != nil || byDisplay.ID != created.Case.ID {
		t.Fatalf("display id lookup: %v %+v", err, byDisplay)
	}
	link, isNew, err := store.Link(ctx, created.Case.ID, "alert", "alert-1", "agent:sentinel")
	if err != nil || !isNew || link.Summary["title"] != "a" {
		t.Fatalf("link: %v new=%v link=%+v", err, isNew, link)
	}
	link2, isNew, err := store.Link(ctx, created.Case.ID, "alert", "alert-1", "agent:sentinel")
	if err != nil || isNew || link2 == nil {
		t.Fatalf("link should be idempotent: %v new=%v link=%+v", err, isNew, link2)
	}
	var alertCase string
	if err := db.QueryRow(`SELECT case_id FROM alerts WHERE id='alert-1'`).Scan(&alertCase); err != nil || alertCase != created.Case.ID {
		t.Fatalf("alert case_id not maintained: %v %q", err, alertCase)
	}
	if _, err := store.Comment(ctx, created.Case.DisplayID, "# report\ndone", "user:admin"); err != nil {
		t.Fatalf("comment: %v", err)
	}
	status := "resolved"
	updated, err := store.Update(ctx, created.Case.DisplayID, Patch{Status: &status}, "user:admin")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.ClosedAt == nil {
		t.Fatalf("resolved case lacks closed_at: %+v", updated)
	}
	timeline, err := store.Timeline(ctx, created.Case.DisplayID)
	if err != nil {
		t.Fatalf("timeline: %v", err)
	}
	var actions []string
	var sawLink bool
	for _, item := range timeline.Items {
		if item.Event != nil {
			actions = append(actions, item.Event.Action)
		}
		if item.Link != nil && item.Link.Kind == "alert" {
			sawLink = true
		}
	}
	for _, want := range []string{"create", "link", "comment", "update"} {
		found := false
		for _, action := range actions {
			if action == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing action %s in %+v", want, actions)
		}
	}
	if !sawLink {
		t.Fatalf("timeline lacks link summary: %+v", timeline.Items)
	}
}

func TestCaseValidationAndDelete(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	if _, err := store.Create(ctx, Input{Title: "x", Severity: "fatal"}, "user:admin"); err == nil {
		t.Fatal("invalid severity accepted")
	}
	created, err := store.Create(ctx, Input{Title: "x"}, "user:admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Link(ctx, created.Case.ID, "alert", "missing", "user:admin"); err == nil {
		t.Fatal("dangling link accepted")
	}
	if err := store.Delete(ctx, created.Case.ID, "user:admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := store.Get(ctx, created.Case.ID); err != ErrNotFound {
		t.Fatalf("deleted case still present: %v", err)
	}
}
