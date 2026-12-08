package brain

import (
	"context"
	"strings"
	"testing"
)

func TestCleanText(t *testing.T) {
	in := "<p>Alerta &amp; disco <b>/var/log</b>   cheio!</p>"
	got := CleanText(in)
	want := "Alerta & disco /var/log cheio!"
	if got != want {
		t.Fatalf("CleanText() = %q, want %q", got, want)
	}
}

func TestExtractReportBlock(t *testing.T) {
	stdout := `
TASK [debug] *************************************
ok: [app01.example.local] => {
    "msg": "=== AIOPS_DIAGNOSE_REPORT_START ==="
}
"HOST: app01.example.local",
"USE_PERCENT: 94%",
"STATUS: CRITICAL",
"=== AIOPS_DIAGNOSE_REPORT_END ==="
PLAY RECAP ***************************************
`
	block, pct := ExtractReportBlock(stdout, "=== AIOPS_DIAGNOSE_REPORT_START ===", "=== AIOPS_DIAGNOSE_REPORT_END ===")
	if pct != 94 {
		t.Fatalf("expected pct=94, got %d", pct)
	}
	if !strings.Contains(block, "STATUS: CRITICAL") {
		t.Fatalf("expected block to contain STATUS: CRITICAL, got: %q", block)
	}
	if strings.Contains(block, "PLAY RECAP") {
		t.Fatalf("expected block to stop at end marker, got: %q", block)
	}
}

func TestEvaluateDiagnosticEvidenceHeuristic(t *testing.T) {
	a := NewAnalyzer("", "", "", "", "", "app01.example.local")

	healthy := a.EvaluateDiagnosticEvidence(
		context.Background(),
		"Particao /var/log cheia",
		"HOST: app01.example.local\nUSE_PERCENT: 35%\nSTATUS: HEALTHY\nREMEDIATION_NEEDED: false",
	)
	if healthy.RemediationNeeded {
		t.Fatalf("expected RemediationNeeded=false for HEALTHY evidence")
	}
	if healthy.ObservedStatus != "HEALTHY" {
		t.Fatalf("expected ObservedStatus=HEALTHY, got %s", healthy.ObservedStatus)
	}

	critical := a.EvaluateDiagnosticEvidence(
		context.Background(),
		"Particao /var/log cheia",
		"HOST: app01.example.local\nUSE_PERCENT: 95%\nSTATUS: CRITICAL\nREMEDIATION_NEEDED: true",
	)
	if !critical.RemediationNeeded {
		t.Fatalf("expected RemediationNeeded=true for CRITICAL evidence")
	}
	if critical.ObservedStatus != "CRITICAL" {
		t.Fatalf("expected ObservedStatus=CRITICAL, got %s", critical.ObservedStatus)
	}
}
