package dashboard

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"glpi-mcp-agent/internal/events"
	"glpi-mcp-agent/internal/orchestrator"
	"glpi-mcp-agent/internal/problem"
)

//go:embed ui/index.html
var indexHTML []byte

//go:embed ui/sobre.html
var sobreHTML []byte

type StatusSnapshot struct {
	AgentRole     string `json:"agent_role"`
	ProblemsDir   string `json:"problems_dir"`
	GLPIURL       string `json:"glpi_url"`
	AAPMCPURL     string `json:"aap_mcp_url"`
	LLMModel      string `json:"llm_model"`
	TargetDefault string `json:"target_default"`
	PollInterval  string `json:"poll_interval"`
}

type Server struct {
	Addr       string
	Hub        *events.Hub
	Store      *problem.Store
	Status     StatusSnapshot
	OnTrigger  func(ctx context.Context) error
	OnTestMCP  func(ctx context.Context) (any, error)
	OnDiagnose func(ctx context.Context, req orchestrator.DiagnoseRequest) (*problem.Record, error)
	OnExecute  func(ctx context.Context, problemID string) (*problem.Record, error)
}

func (s *Server) Start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/sobre", s.handleSobre)
	mux.HandleFunc("/about", s.handleSobre)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/history", s.handleHistory)
	mux.HandleFunc("/api/events", s.handleSSE)
	mux.HandleFunc("/api/trigger", s.handleTrigger)
	mux.HandleFunc("/api/test-mcp", s.handleTestMCP)

	// API REST dos 2 Agentes: Diagnosticador (/api/v1/diagnose) e Executor (/api/v1/execute)
	mux.HandleFunc("/api/v1/diagnose", s.handleDiagnoseAPI)
	mux.HandleFunc("/api/v1/execute", s.handleExecuteAPI)
	mux.HandleFunc("/api/v1/problems", s.handleProblemsListAPI)
	mux.HandleFunc("/api/v1/problems/", s.handleProblemGetAPI)

	srv := &http.Server{
		Addr:              s.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return srv.ListenAndServe()
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.Status)
}

func (s *Server) handleHistory(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.Hub.History())
}

func (s *Server) handleTrigger(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if s.OnTrigger != nil {
		go func() {
			_ = s.OnTrigger(context.Background())
		}()
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "message": "Varredura de chamados GLPI acionada"})
}

func (s *Server) handleTestMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if s.OnTestMCP == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "handler não configurado"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.OnTestMCP(ctx)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": res})
}

// POST /api/v1/diagnose — Função 1 (Agente Diagnosticador)
func (s *Server) handleDiagnoseAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST /api/v1/diagnose", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	var req orchestrator.DiagnoseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "JSON inválido: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Title) == "" && strings.TrimSpace(req.Content) == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "informe ao menos title ou content no payload"})
		return
	}
	rec, err := s.OnDiagnose(r.Context(), req)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":            true,
		"problem_id":    rec.ProblemID,
		"markdown_path": rec.MarkdownPath,
		"record":        rec,
	})
}

// POST /api/v1/execute — Função 2 (Agente Solucionador / Executor via MCP)
func (s *Server) handleExecuteAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST /api/v1/execute", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		ProblemID string `json:"problem_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.ProblemID) == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "informe {\"problem_id\": \"PROB-...\"}"})
		return
	}
	rec, err := s.OnExecute(r.Context(), req.ProblemID)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "problem_id": req.ProblemID, "error": err.Error(), "record": rec})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":         true,
		"problem_id": rec.ProblemID,
		"status":     rec.Status,
		"record":     rec,
	})
}

func (s *Server) handleProblemsListAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.Store == nil {
		_ = json.NewEncoder(w).Encode([]any{})
		return
	}
	_ = json.NewEncoder(w).Encode(s.Store.List())
}

func (s *Server) handleProblemGetAPI(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/problems/")
	rawMD := false
	if strings.HasSuffix(id, "/markdown") {
		id = strings.TrimSuffix(id, "/markdown")
		rawMD = true
	}
	rec, ok := s.Store.Get(id)
	if !ok {
		http.Error(w, "Problem ID não encontrado", http.StatusNotFound)
		return
	}
	if rawMD {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte(rec.Markdown))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rec)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.Hub.Subscribe()
	defer unsub()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", string(b))
			flusher.Flush()
		}
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexHTML)
}

func (s *Server) handleSobre(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(sobreHTML)
}
