package glpi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestClientSessionRefreshAndTickets(t *testing.T) {
	var initCount atomic.Int32
	var ticketCalls atomic.Int32
	var followupCalled, solutionCalled, statusUpdated atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/apirest.php/initSession":
			if r.Header.Get("App-Token") != "app-tok" || r.Header.Get("Authorization") != "user_token user-tok" {
				http.Error(w, "invalid creds", http.StatusUnauthorized)
				return
			}
			n := initCount.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"session_token": "sess-" + string(rune('0'+n)),
			})

		case r.URL.Path == "/apirest.php/Ticket" && r.Method == http.MethodGet:
			// Simula expiração de sessão na primeira tentativa para validar renovação automática
			if ticketCalls.Add(1) == 1 {
				http.Error(w, "session expired", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode([]Ticket{
				{ID: 1, Name: "Novo chamado", Status: 1},
				{ID: 2, Name: "Em atendimento", Status: 2},
				{ID: 3, Name: "Ja solucionado", Status: 5},
				{ID: 4, Name: "Fechado", Status: 6},
			})

		case r.URL.Path == "/apirest.php/ITILFollowup" && r.Method == http.MethodPost:
			followupCalled.Store(true)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":99}`))

		case r.URL.Path == "/apirest.php/ITILSolution" && r.Method == http.MethodPost:
			solutionCalled.Store(true)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":100}`))

		case r.URL.Path == "/apirest.php/Ticket/1" && r.Method == http.MethodPut:
			statusUpdated.Store(true)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"1":true}`))

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "app-tok", "user-tok")
	ctx := context.Background()

	tickets, err := client.ListOpenTickets(ctx)
	if err != nil {
		t.Fatalf("ListOpenTickets failed: %v", err)
	}
	if len(tickets) != 2 {
		t.Fatalf("expected 2 open tickets (status 1 and 2), got %d", len(tickets))
	}
	if initCount.Load() != 2 {
		t.Fatalf("expected 2 initSession calls (initial + 401 refresh), got %d", initCount.Load())
	}

	if err := client.AddFollowup(ctx, 1, "Diagnostico iniciado"); err != nil {
		t.Fatalf("AddFollowup failed: %v", err)
	}
	if !followupCalled.Load() {
		t.Fatalf("expected ITILFollowup endpoint to be called")
	}

	if err := client.AddSolution(ctx, 1, "Problema resolvido"); err != nil {
		t.Fatalf("AddSolution failed: %v", err)
	}
	if !solutionCalled.Load() || !statusUpdated.Load() {
		t.Fatalf("expected ITILSolution and Ticket status PUT to be called")
	}
}
