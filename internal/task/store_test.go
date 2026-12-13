package task

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"tianguan/internal/storage"
)

func TestTaskLifecycle(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db)
	item, err := store.Create("session_prompt", map[string]any{"session_id": "s1", "text": "hello"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := store.SetStatus(item.ID, StatusRunning); err != nil {
		t.Fatalf("set running: %v", err)
	}
	if err := store.Finish(item.ID, StatusError, nil, "failed"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	got, err := store.Get(item.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != StatusError || got.Error != "failed" {
		t.Fatalf("task: %+v", got)
	}
	var payload map[string]string
	if err := json.Unmarshal(got.Payload, &payload); err != nil || payload["session_id"] != "s1" {
		t.Fatalf("payload: %s %v", got.Payload, err)
	}
	items, err := store.List(10, 0)
	if err != nil || len(items) != 1 {
		t.Fatalf("list: %v %+v", err, items)
	}
}

func TestFailInterruptedMarksUnfinishedTasks(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db)
	queued, err := store.Create("session_prompt", map[string]any{"session_id": "s1"})
	if err != nil {
		t.Fatal(err)
	}
	running, err := store.Create("session_prompt", map[string]any{"session_id": "s2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetStatus(running.ID, StatusRunning); err != nil {
		t.Fatal(err)
	}
	done, err := store.Create("session_prompt", map[string]any{"session_id": "s3"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Finish(done.ID, StatusDone, map[string]any{"ok": true}, ""); err != nil {
		t.Fatal(err)
	}
	n, err := store.FailInterrupted("restart")
	if err != nil || n != 2 {
		t.Fatalf("fail interrupted n=%d err=%v", n, err)
	}
	for id, want := range map[string]Status{queued.ID: StatusError, running.ID: StatusError, done.ID: StatusDone} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != want {
			t.Fatalf("%s status=%s want %s", id, got.Status, want)
		}
	}
}
