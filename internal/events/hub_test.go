package events

import (
	"testing"
	"time"
)

func TestHubPublishHistoryAndSubscribe(t *testing.T) {
	hub := NewHub(2)
	ch, unsub := hub.Subscribe()
	defer unsub()

	hub.Publish("system", "STEP1", "Evento 1", "", 1, nil)
	hub.Publish("glpi", "STEP2", "Evento 2", "", 2, nil)
	hub.Publish("mcp_req", "STEP3", "Evento 3", "", 3, nil)

	hist := hub.History()
	if len(hist) != 2 {
		t.Fatalf("expected history capped at 2, got %d", len(hist))
	}
	if hist[0].Title != "Evento 2" || hist[1].Title != "Evento 3" {
		t.Fatalf("unexpected history items: %#v", hist)
	}

	for i := 1; i <= 3; i++ {
		select {
		case ev := <-ch:
			if ev.TicketID != i {
				t.Fatalf("expected TicketID=%d, got %d", i, ev.TicketID)
			}
		case <-time.After(time.Second):
			t.Fatalf("timeout waiting for subscriber event %d", i)
		}
	}
}
