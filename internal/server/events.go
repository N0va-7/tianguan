package server

import (
	"sort"
	"strings"
	"sync"
	"time"

	"tianguan/internal/session"
)

const eventHistoryLimit = 1000

type EventEnvelope struct {
	Type    string         `json:"type"`
	TS      string         `json:"ts"`
	Channel string         `json:"channel"`
	Data    map[string]any `json:"data"`
	Seq     uint64         `json:"seq"`
}

type Subscription struct {
	C     <-chan EventEnvelope
	Close func()
}

// Hub is the process-local event bus behind SSE. It keeps a bounded per-channel
// replay buffer so a client connecting just after a short run can still inspect
// what happened; long-running consumers receive live events on subscriber channels.
type Hub struct {
	mu      sync.Mutex
	seq     uint64
	subs    map[string]map[chan EventEnvelope]struct{}
	history map[string][]EventEnvelope
}

func NewHub() *Hub {
	return &Hub{subs: map[string]map[chan EventEnvelope]struct{}{}, history: map[string][]EventEnvelope{}}
}

func (h *Hub) PublishSession(rootSessionID string, ev session.Event) {
	targets := map[string]bool{}
	origin := rootSessionID
	if sid, ok := ev.Data["session_id"].(string); ok && sid != "" {
		origin = sid
	}
	if origin != "" {
		targets["session:"+origin] = true
	}
	if rootSessionID != "" {
		// Child delegation events are forwarded through the root runner. Publishing
		// them to both origin and root keeps /event?channels=session:<root> useful.
		targets["session:"+rootSessionID] = true
	}
	if parent, ok := ev.Data["parent_session_id"].(string); ok && parent != "" {
		targets["session:"+parent] = true
	}
	if child, ok := ev.Data["child_session_id"].(string); ok && child != "" {
		targets["session:"+child] = true
	}
	if len(targets) == 0 {
		targets["session:"+rootSessionID] = true
	}
	channel := "session:" + origin
	if origin == "" {
		channel = "session:" + rootSessionID
	}
	h.publish(targets, ev.Type, channel, ev.Data)
}

// PublishWorkflow mirrors workflow events to the workflow definition channel
// and the individual run channel. Subscribers can therefore follow either an
// entire playbook or one execution.
func (h *Hub) PublishWorkflow(workflowID, runID, typ string, data map[string]any) {
	targets := map[string]bool{}
	channel := "workflow:" + workflowID
	if workflowID != "" {
		targets[channel] = true
	}
	if runID != "" {
		targets["workflow-run:"+runID] = true
	}
	if len(targets) == 0 {
		targets["workflow:*"] = true
	}
	h.publish(targets, typ, channel, data)
}

func (h *Hub) PublishChannel(channel, typ string, data map[string]any) {
	h.publish(map[string]bool{channel: true}, typ, channel, data)
}

func (h *Hub) publish(targets map[string]bool, typ, channel string, data map[string]any) {
	h.mu.Lock()
	h.seq++
	env := EventEnvelope{Type: typ, TS: time.Now().UTC().Format(time.RFC3339), Channel: channel, Data: data, Seq: h.seq}
	deliveries := map[chan EventEnvelope]struct{}{}
	for target := range targets {
		history := append(h.history[target], env)
		if len(history) > eventHistoryLimit {
			copy(history, history[len(history)-eventHistoryLimit:])
			history = history[:eventHistoryLimit]
		}
		h.history[target] = history
		for pattern, subscribers := range h.subs {
			if !channelMatches(pattern, target) && !channelMatches(pattern, channel) {
				continue
			}
			for ch := range subscribers {
				deliveries[ch] = struct{}{}
			}
		}
	}
	// One event is delivered at most once per subscriber, even when several
	// target channels match (notably delegation events mirrored to parent/child).
	for ch := range deliveries {
		select {
		case ch <- env:
		default:
			// Slow consumers lose the oldest queued event rather than blocking a run.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- env:
			default:
			}
		}
	}
	h.mu.Unlock()
}

func (h *Hub) Subscribe(patterns []string, replay bool) ([]EventEnvelope, <-chan EventEnvelope, func()) {
	if len(patterns) == 0 {
		patterns = []string{"*"}
	}
	ch := make(chan EventEnvelope, 256)
	h.mu.Lock()
	for _, pattern := range patterns {
		if h.subs[pattern] == nil {
			h.subs[pattern] = map[chan EventEnvelope]struct{}{}
		}
		h.subs[pattern][ch] = struct{}{}
	}
	seen := map[uint64]bool{}
	var replayEvents []EventEnvelope
	if replay {
		for pattern, events := range h.history {
			matched := false
			for _, want := range patterns {
				if channelMatches(want, pattern) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
			for _, ev := range events {
				if !seen[ev.Seq] {
					seen[ev.Seq] = true
					replayEvents = append(replayEvents, ev)
				}
			}
		}
		sort.Slice(replayEvents, func(i, j int) bool { return replayEvents[i].Seq < replayEvents[j].Seq })
	}
	h.mu.Unlock()

	closeOnce := sync.Once{}
	closeFn := func() {
		closeOnce.Do(func() {
			h.mu.Lock()
			for _, pattern := range patterns {
				if subscribers, ok := h.subs[pattern]; ok {
					delete(subscribers, ch)
					if len(subscribers) == 0 {
						delete(h.subs, pattern)
					}
				}
			}
			h.mu.Unlock()
			close(ch)
		})
	}
	return replayEvents, ch, closeFn
}

func channelMatches(pattern, channel string) bool {
	if pattern == "*" || pattern == channel {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(channel, strings.TrimSuffix(pattern, "*"))
	}
	// Topic shorthand: "session" matches session:<id>; same for future
	// workflow/case/task topics.
	return strings.HasPrefix(channel, pattern+":")
}
