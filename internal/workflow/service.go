package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
)

var (
	ErrQueueFull = errors.New("workflow trigger queue is full")
	ErrClosed    = errors.New("workflow service is closed")
)

// Service owns asynchronous workflow execution. Manual, webhook and cron entry
// points all share the same bounded per-workflow admission queue.
type Service struct {
	Store    *Store
	Engine   *Engine
	Emit     func(workflowID, runID, typ string, data map[string]any)
	LinkCase func(runID, caseID string)

	mu        sync.Mutex
	queues    map[string]*queueState
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
	closed    bool
}

type queueState struct {
	sem         chan struct{}
	maxParallel int
	queueSize   int
	pending     int
	dropped     int64
}

func NewService(store *Store, engine *Engine, emit func(workflowID, runID, typ string, data map[string]any)) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{Store: store, Engine: engine, Emit: emit, queues: map[string]*queueState{}, ctx: ctx, cancel: cancel}
}

func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.cancel()
		done := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
}

func (s *Service) RunAsync(wf *Workflow, inputs map[string]any, trigger string) (*Execution, error) {
	if wf == nil {
		return nil, fmt.Errorf("workflow is nil")
	}
	id := EffectiveID(wf)
	qs := s.queueFor(wf)
	if err := s.admit(qs); err != nil {
		if errors.Is(err, ErrQueueFull) {
			s.emit(id, "", "workflow.run", map[string]any{"workflow_id": id, "status": "dropped", "trigger_type": trigger})
		}
		return nil, err
	}
	ex, err := s.Store.CreateRun(id, trigger, inputs)
	if err != nil {
		s.releasePending(qs)
		s.wg.Done()
		return nil, err
	}
	if s.LinkCase != nil {
		if caseID, ok := inputs["case_id"].(string); ok && strings.TrimSpace(caseID) != "" {
			s.LinkCase(ex.ID, caseID)
		}
	}
	s.emit(id, ex.ID, "workflow.run", map[string]any{"run_id": ex.ID, "workflow_id": id, "status": string(RunQueued), "trigger_type": trigger})
	go func() {
		defer s.wg.Done()
		defer s.releasePending(qs)
		select {
		case qs.sem <- struct{}{}:
			defer func() { <-qs.sem }()
		case <-s.ctx.Done():
			_ = s.Store.FinishRun(ex.ID, RunCancelled, nil, "server stopped before workflow start")
			return
		}
		if err := s.Store.SetRunStatus(ex.ID, RunRunning); err != nil {
			return
		}
		s.emit(id, ex.ID, "workflow.run", map[string]any{"run_id": ex.ID, "workflow_id": id, "status": string(RunRunning), "trigger_type": trigger})
		runCtx, cancel := context.WithCancel(s.ctx)
		defer cancel()
		result, runErr := s.Engine.Run(runCtx, wf, ex.ID, inputs)
		if runErr != nil {
			status := RunError
			if errors.Is(runCtx.Err(), context.Canceled) {
				status = RunCancelled
			}
			_ = s.Store.FinishRun(ex.ID, status, result, runErr.Error())
			s.emit(id, ex.ID, "workflow.run", map[string]any{"run_id": ex.ID, "workflow_id": id, "status": string(status), "error": runErr.Error(), "trigger_type": trigger})
			return
		}
		_ = s.Store.FinishRun(ex.ID, RunSuccess, result, "")
		s.emit(id, ex.ID, "workflow.run", map[string]any{"run_id": ex.ID, "workflow_id": id, "status": string(RunSuccess), "trigger_type": trigger})
	}()
	return ex, nil
}

func (s *Service) queueFor(wf *Workflow) *queueState {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := EffectiveID(wf)
	maxParallel, queueSize := concurrencyFor(wf)
	qs, ok := s.queues[id]
	if !ok || qs.maxParallel != maxParallel || qs.queueSize != queueSize {
		qs = &queueState{sem: make(chan struct{}, maxParallel), maxParallel: maxParallel, queueSize: queueSize}
		if old := s.queues[id]; old != nil {
			qs.dropped = old.dropped
		}
		s.queues[id] = qs
	}
	return qs
}

func concurrencyFor(wf *Workflow) (int, int) {
	maxParallel := 0
	queueSize := 0
	for _, trig := range wf.Triggers {
		if trig.MaxParallel > 0 && (maxParallel == 0 || trig.MaxParallel < maxParallel) {
			maxParallel = trig.MaxParallel
		}
		if trig.QueueSize > 0 && (queueSize == 0 || trig.QueueSize < queueSize) {
			queueSize = trig.QueueSize
		}
	}
	if maxParallel <= 0 {
		maxParallel = 5
	}
	if queueSize <= 0 {
		queueSize = 500
	}
	return maxParallel, queueSize
}

func (s *Service) admit(qs *queueState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	limit := qs.maxParallel + qs.queueSize
	if qs.pending >= limit {
		qs.dropped++
		return ErrQueueFull
	}
	qs.pending++
	// Add while still holding mu. Close cannot pass the closed flag and
	// enter Wait until this Add is visible, avoiding a WaitGroup reuse race.
	s.wg.Add(1)
	return nil
}

func (s *Service) releasePending(qs *queueState) {
	s.mu.Lock()
	qs.pending--
	s.mu.Unlock()
}

func (s *Service) QueueState(workflowID string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	qs := s.queues[workflowID]
	if qs == nil {
		return map[string]any{"pending": 0, "dropped": 0, "max_parallel": 5, "queue_size": 500}
	}
	return map[string]any{"pending": qs.pending, "dropped": qs.dropped, "max_parallel": qs.maxParallel, "queue_size": qs.queueSize}
}

func (s *Service) emit(workflowID, runID, typ string, data map[string]any) {
	if s.Emit != nil {
		s.Emit(workflowID, runID, typ, data)
	}
}

// Scheduler owns cron triggers. Webhook and manual triggers are API entry
// points and need no background object.
type Scheduler struct {
	service   *Service
	cron      *cron.Cron
	mu        sync.Mutex
	entries   map[string][]cron.EntryID
	errors    map[string]string
	closeOnce sync.Once
}

func NewScheduler(service *Service) *Scheduler {
	return &Scheduler{service: service, cron: cron.New(), entries: map[string][]cron.EntryID{}, errors: map[string]string{}}
}

func (s *Scheduler) Start() { s.cron.Start() }

func (s *Scheduler) Close() {
	s.closeOnce.Do(func() {
		ctx := s.cron.Stop()
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	})
}

func (s *Scheduler) Reload(defs map[string]*Workflow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entries := range s.entries {
		for _, entry := range entries {
			s.cron.Remove(entry)
		}
		delete(s.entries, id)
	}
	s.errors = map[string]string{}
	for id, wf := range defs {
		for _, trig := range wf.Triggers {
			if trig.Type != "cron" {
				continue
			}
			inputs := deepCopyMap(trig.Inputs)
			wfCopy := wf
			entry, err := s.cron.AddFunc(trig.Schedule, func() {
				_, _ = s.service.RunAsync(wfCopy, inputs, "cron")
			})
			if err != nil {
				s.errors[id] = fmt.Sprintf("cron schedule %q: %v", trig.Schedule, err)
				continue
			}
			s.entries[id] = append(s.entries[id], entry)
		}
	}
}

func (s *Scheduler) State(workflowID string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]any{"cron_entries": []map[string]any{}}
	entries := []map[string]any{}
	for _, entryID := range s.entries[workflowID] {
		entry := s.cron.Entry(entryID)
		item := map[string]any{"entry_id": int(entryID)}
		if !entry.Next.IsZero() {
			item["next_run"] = entry.Next.UTC().Format(time.RFC3339)
		}
		if !entry.Prev.IsZero() {
			item["prev_run"] = entry.Prev.UTC().Format(time.RFC3339)
		}
		entries = append(entries, item)
	}
	out["cron_entries"] = entries
	if errText := s.errors[workflowID]; errText != "" {
		out["error"] = errText
	}
	return out
}
