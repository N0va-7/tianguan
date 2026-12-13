package workflow

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"tianguan/internal/storage"
	"tianguan/internal/tool"
)

func newServiceFixture(t *testing.T, ask LLMCaller) (*Service, *Store, func()) {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	store := NewStore(db)
	engine := &Engine{Store: store, Tools: tool.NewRegistry(), WorkDir: t.TempDir(), AskLLM: ask}
	svc := NewService(store, engine, nil)
	cleanup := func() { svc.Close(); db.Close() }
	return svc, store, cleanup
}

func TestCronTriggerStartsRun(t *testing.T) {
	svc, store, cleanup := newServiceFixture(t, nil)
	defer cleanup()
	wf := &Workflow{
		Name: "cron-test", Start: "one",
		Nodes:    []Node{{ID: "one", Type: "starlark", Code: "outputs['ok'] = True"}},
		Triggers: []Trigger{{Type: "cron", Schedule: "@every 1s", Inputs: map[string]any{"source": "cron"}}},
	}
	scheduler := NewScheduler(svc)
	defer scheduler.Close()
	scheduler.Reload(map[string]*Workflow{"cron-test": wf})
	scheduler.Start()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, err := store.ListRuns("cron-test", 10, 0)
		if err != nil {
			t.Fatalf("list runs: %v", err)
		}
		for _, run := range runs {
			if run.Trigger == "cron" && run.Status == RunSuccess {
				if run.Inputs["source"] != "cron" {
					t.Fatalf("cron inputs not propagated: %+v", run.Inputs)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("cron trigger did not produce a successful run")
}

func TestWorkflowQueueOverflowDropsAdmission(t *testing.T) {
	entered := make(chan struct{})
	var enteredOnce sync.Once
	release := make(chan struct{})
	ask := func(ctx context.Context, prompt, provider, model string) (string, error) {
		enteredOnce.Do(func() { close(entered) })
		select {
		case <-release:
			return "ok", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	svc, _, cleanup := newServiceFixture(t, ask)
	defer close(release)
	defer cleanup()
	wf := &Workflow{
		Name: "bounded", Start: "llm",
		Nodes:    []Node{{ID: "llm", Type: "llm", Prompt: "wait"}},
		Triggers: []Trigger{{Type: "manual", MaxParallel: 1, QueueSize: 1}},
	}
	if _, err := svc.RunAsync(wf, nil, "manual"); err != nil {
		t.Fatalf("first run: %v", err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatalf("first run did not enter llm")
	}
	if _, err := svc.RunAsync(wf, nil, "manual"); err != nil {
		t.Fatalf("second run should fit queue: %v", err)
	}
	if _, err := svc.RunAsync(wf, nil, "manual"); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("third run should overflow, got %v", err)
	}
}
