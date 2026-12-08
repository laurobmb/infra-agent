package problem

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreSaveGetListAndReload(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	pid := store.NextProblemID(12)
	if !strings.Contains(pid, "-T0012-") {
		t.Fatalf("unexpected ProblemID format: %s", pid)
	}

	rec := &Record{
		ProblemID:         pid,
		TicketID:          12,
		Title:             "Particao /var/log cheia",
		TargetHost:        "app01.example.local",
		IncidentType:      "varlog_disk_full",
		Severity:          "CRITICAL",
		Status:            StatusDiagnosed,
		DiagnoserEngine:   "Motor Heurístico AIOps (Local)",
		Symptoms:          "/var/log em 96%",
		DiagnosisSummary:  "Necessario limpar logs",
		RecommendedAction: "Executar JT de limpeza",
	}

	if err := store.Save(rec); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, pid+".md")); err != nil {
		t.Fatalf("expected markdown file to exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, pid+".json")); err != nil {
		t.Fatalf("expected json file to exist: %v", err)
	}

	got, ok := store.Get(pid)
	if !ok {
		t.Fatalf("expected record %s to be found", pid)
	}
	if !strings.Contains(got.Markdown, "# Laudo de Diagnóstico AIOps") {
		t.Fatalf("expected rendered markdown header, got: %s", got.Markdown)
	}

	// Recarrega o store do disco para validar persistência
	reloaded := NewStore(dir)
	list := reloaded.List()
	if len(list) != 1 || list[0].ProblemID != pid {
		t.Fatalf("expected 1 reloaded record with ID %s, got %#v", pid, list)
	}
}
