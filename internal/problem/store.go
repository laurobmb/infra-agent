package problem

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Status string

const (
	StatusDiagnosed  Status = "DIAGNOSED"
	StatusExecuting  Status = "EXECUTING_MCP"
	StatusResolved   Status = "RESOLVED"
	StatusFailed     Status = "FAILED"
	StatusNeedsHuman Status = "NEEDS_HUMAN_REVIEW"
)

type Record struct {
	ProblemID          string    `json:"problem_id"`
	TicketID           int       `json:"ticket_id"`
	Title              string    `json:"title"`
	TargetHost         string    `json:"target_host"`
	IncidentType       string    `json:"incident_type"`
	Severity           string    `json:"severity"`
	Status             Status    `json:"status"`
	DiagnoserEngine    string    `json:"diagnoser_engine"`
	Symptoms           string    `json:"symptoms"`
	DiagnosisSummary   string    `json:"diagnosis_summary"`
	DiagnosticEvidence string    `json:"diagnostic_evidence,omitempty"`
	DiagnoseJobID      int       `json:"diagnose_job_id,omitempty"`
	RecommendedAction  string    `json:"recommended_action"`
	ExecutorEngine     string    `json:"executor_engine,omitempty"`
	SelectedTemplateID int       `json:"selected_template_id,omitempty"`
	SelectedTemplate   string    `json:"selected_template,omitempty"`
	RemediationJobID   int       `json:"remediation_job_id,omitempty"`
	RemediationOutput  string    `json:"remediation_output,omitempty"`
	MarkdownPath       string    `json:"markdown_path"`
	Markdown           string    `json:"markdown"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type Store struct {
	mu      sync.RWMutex
	dir     string
	seq     int
	records map[string]*Record
}

func NewStore(dir string) *Store {
	if strings.TrimSpace(dir) == "" {
		dir = "/tmp/aiops-problems"
	}
	_ = os.MkdirAll(dir, 0o755)
	s := &Store{
		dir:     dir,
		records: make(map[string]*Record),
	}
	s.loadExisting()
	return s
}

func (s *Store) loadExisting() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, e.Name()))
		if err != nil {
			continue
		}
		var rec Record
		if err := json.Unmarshal(b, &rec); err == nil && rec.ProblemID != "" {
			s.records[rec.ProblemID] = &rec
			s.seq++
		}
	}
}

func (s *Store) NextProblemID(ticketID int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	datePart := time.Now().Format("20060102")
	if ticketID > 0 {
		return fmt.Sprintf("PROB-%s-T%04d-%02d", datePart, ticketID, s.seq)
	}
	return fmt.Sprintf("PROB-%s-API-%03d", datePart, s.seq)
}

func (s *Store) Save(rec *Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now()
	}
	rec.UpdatedAt = time.Now()
	rec.MarkdownPath = filepath.Join(s.dir, rec.ProblemID+".md")
	rec.Markdown = RenderMarkdown(rec)

	if err := os.WriteFile(rec.MarkdownPath, []byte(rec.Markdown), 0o644); err != nil {
		return err
	}
	jsonPath := filepath.Join(s.dir, rec.ProblemID+".json")
	if jb, err := json.MarshalIndent(rec, "", "  "); err == nil {
		_ = os.WriteFile(jsonPath, jb, 0o644)
	}

	copied := *rec
	s.records[rec.ProblemID] = &copied
	return nil
}

func (s *Store) Get(problemID string) (*Record, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.records[strings.TrimSpace(problemID)]
	if !ok {
		return nil, false
	}
	copied := *rec
	return &copied, true
}

func (s *Store) List() []*Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Record, 0, len(s.records))
	for _, r := range s.records {
		copied := *r
		out = append(out, &copied)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func RenderMarkdown(r *Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Laudo de Diagnóstico AIOps — `%s`\n\n", r.ProblemID)
	fmt.Fprintf(&b, "| Campo | Valor |\n|---|---|\n")
	fmt.Fprintf(&b, "| **Problem ID** | `%s` |\n", r.ProblemID)
	fmt.Fprintf(&b, "| **GLPI Ticket ID** | `#%d` |\n", r.TicketID)
	fmt.Fprintf(&b, "| **Status** | `%s` |\n", r.Status)
	fmt.Fprintf(&b, "| **Host Afetado** | `%s` |\n", r.TargetHost)
	fmt.Fprintf(&b, "| **Tipo de Incidente** | `%s` |\n", r.IncidentType)
	fmt.Fprintf(&b, "| **Severidade** | `%s` |\n", r.Severity)
	fmt.Fprintf(&b, "| **Motor Diagnosticador** | `%s` |\n", r.DiagnoserEngine)
	fmt.Fprintf(&b, "| **Data/Hora** | `%s` |\n\n", r.CreatedAt.Format(time.RFC3339))

	fmt.Fprintf(&b, "## 1. Sintoma Reportado\n\n")
	fmt.Fprintf(&b, "**Título:** %s\n\n", r.Title)
	fmt.Fprintf(&b, "%s\n\n", r.Symptoms)

	fmt.Fprintf(&b, "## 2. Análise e Diagnóstico do Problema\n\n")
	fmt.Fprintf(&b, "%s\n\n", r.DiagnosisSummary)

	if r.DiagnosticEvidence != "" {
		fmt.Fprintf(&b, "### Evidência Coletada no Servidor (Job AAP #%d)\n\n", r.DiagnoseJobID)
		fmt.Fprintf(&b, "```text\n%s\n```\n\n", strings.TrimSpace(r.DiagnosticEvidence))
	}

	fmt.Fprintf(&b, "## 3. Instrução para o Agente Solucionador / Executor (AAP MCP)\n\n")
	fmt.Fprintf(&b, "%s\n", r.RecommendedAction)

	if r.SelectedTemplate != "" || r.RemediationOutput != "" {
		fmt.Fprintf(&b, "\n---\n\n## 4. Execução da Solução (Agente Executor via AAP MCP :8448)\n\n")
		fmt.Fprintf(&b, "- **Motor Executor:** `%s`\n", r.ExecutorEngine)
		fmt.Fprintf(&b, "- **Job Template Selecionado via MCP:** `%s` (ID `#%d`)\n", r.SelectedTemplate, r.SelectedTemplateID)
		fmt.Fprintf(&b, "- **AAP Job ID Executado:** `#%d`\n\n", r.RemediationJobID)
		if r.RemediationOutput != "" {
			fmt.Fprintf(&b, "### Resultado da Correção (Stdout Ansible via MCP)\n\n")
			fmt.Fprintf(&b, "```text\n%s\n```\n", strings.TrimSpace(r.RemediationOutput))
		}
	}

	return b.String()
}
