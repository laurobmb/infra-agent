package events

import (
	"encoding/json"
	"log/slog"
	"sync"
	"time"
)

type Event struct {
	ID        int64     `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Category  string    `json:"category"` // glpi | mcp_req | mcp_res | llm | aap_job | system | error
	Step      string    `json:"step"`     // stage badge
	Title     string    `json:"title"`
	Detail    string    `json:"detail,omitempty"`
	Payload   any       `json:"payload,omitempty"`
	TicketID  int       `json:"ticket_id,omitempty"`
}

type Hub struct {
	mu      sync.RWMutex
	nextID  int64
	history []Event
	maxHist int
	subs    map[chan Event]struct{}
}

func NewHub(maxHistory int) *Hub {
	if maxHistory <= 0 {
		maxHistory = 200
	}
	return &Hub{
		maxHist: maxHistory,
		subs:    make(map[chan Event]struct{}),
	}
}

func (h *Hub) Publish(category, step, title, detail string, ticketID int, payload any) Event {
	h.mu.Lock()
	h.nextID++
	ev := Event{
		ID:        h.nextID,
		Timestamp: time.Now(),
		Category:  category,
		Step:      step,
		Title:     title,
		Detail:    detail,
		Payload:   payload,
		TicketID:  ticketID,
	}
	h.history = append(h.history, ev)
	if len(h.history) > h.maxHist {
		h.history = h.history[len(h.history)-h.maxHist:]
	}
	subs := make([]chan Event, 0, len(h.subs))
	for ch := range h.subs {
		subs = append(subs, ch)
	}
	h.mu.Unlock()

	slog.Info(title, "category", category, "step", step, "ticket_id", ticketID, "detail", detail)

	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
	return ev
}

func (h *Hub) History() []Event {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]Event, len(h.history))
	copy(out, h.history)
	return out
}

func (h *Hub) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 64)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	unsub := func() {
		h.mu.Lock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
		h.mu.Unlock()
	}
	return ch, unsub
}

func PrettyJSON(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return string(b)
}
