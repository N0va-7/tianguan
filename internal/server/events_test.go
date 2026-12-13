package server

import (
	"testing"
	"time"

	"tianguan/internal/session"
)

func TestHubMirroredDelegationEventDeliveredOncePerSubscriber(t *testing.T) {
	hub := NewHub()
	_, ch, closeSub := hub.Subscribe([]string{"session:root"}, false)
	defer closeSub()
	hub.PublishSession("root", session.Event{Type: "agent.delegation", Data: map[string]any{
		"status": "started", "parent_session_id": "root", "child_session_id": "child",
	}})
	var first EventEnvelope
	select {
	case first = <-ch:
	case <-time.After(time.Second):
		t.Fatal("missing delegation event")
	}
	if first.Type != "agent.delegation" {
		t.Fatalf("event: %+v", first)
	}
	select {
	case duplicate := <-ch:
		t.Fatalf("duplicate live delivery: %+v", duplicate)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestHubReplayMirroredChannelsDeduplicatesSequence(t *testing.T) {
	hub := NewHub()
	hub.PublishSession("root", session.Event{Type: "agent.delegation", Data: map[string]any{
		"status": "started", "parent_session_id": "root", "child_session_id": "child",
	}})
	replay, _, closeSub := hub.Subscribe([]string{"session:*"}, true)
	defer closeSub()
	count := 0
	for _, ev := range replay {
		if ev.Type == "agent.delegation" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("replay count=%d events=%+v", count, replay)
	}
}
