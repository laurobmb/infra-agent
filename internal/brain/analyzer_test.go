package brain

import (
	"context"
	"testing"
)

func TestAnalyzeTicketHeuristic(t *testing.T) {
	a := NewAnalyzer("", "", "", "", "", "rhel-logtarget.localnet.local")
	hosts := []HostInfo{
		{ID: 1, Name: "glpi-aiops.localnet.local", AnsibleHost: "192.168.122.239"},
		{ID: 2, Name: "rhel-logtarget.localnet.local", AnsibleHost: "192.168.122.99"},
	}
	jts := []JobTemplateInfo{
		{ID: 101, Name: "AIOps - Break Lab - Fill /var/log", Playbook: "main-aiops-varlog-break.yaml"},
		{ID: 102, Name: "AIOps - Diagnose Disk /var/log", Playbook: "main-aiops-varlog-diagnose.yaml"},
		{ID: 103, Name: "AIOps - Remediate Clean /var/log", Playbook: "main-aiops-varlog-remediate.yaml"},
	}

	dec := a.AnalyzeTicket(
		context.Background(),
		"[INCIDENTE] Particao /var/log cheia no servidor rhel-logtarget.localnet.local (192.168.122.99)",
		"<p>Alerta crítico: /var/log atingiu 96% de ocupação.</p>",
		hosts,
		jts,
	)

	if !dec.IsRelevant {
		t.Fatalf("esperava IsRelevant=true")
	}
	if dec.TargetHost != "rhel-logtarget.localnet.local" {
		t.Fatalf("esperava TargetHost=rhel-logtarget.localnet.local, obteve %s", dec.TargetHost)
	}
	if dec.DiagnoseTemplateID != 102 {
		t.Fatalf("esperava DiagnoseTemplateID=102, obteve %d (%s)", dec.DiagnoseTemplateID, dec.DiagnoseTemplate)
	}
	if dec.RemediateTemplateID != 103 {
		t.Fatalf("esperava RemediateTemplateID=103, obteve %d (%s)", dec.RemediateTemplateID, dec.RemediateTemplate)
	}
}

func TestAnalyzeTicketHeuristicUnknownService(t *testing.T) {
	a := NewAnalyzer("", "", "", "", "", "rhel-logtarget.localnet.local")
	hosts := []HostInfo{
		{ID: 1, Name: "glpi-aiops.localnet.local", AnsibleHost: "192.168.122.239"},
		{ID: 2, Name: "rhel-logtarget.localnet.local", AnsibleHost: "192.168.122.99"},
	}
	jts := []JobTemplateInfo{
		{ID: 102, Name: "AIOps - Diagnose Disk /var/log", Playbook: "main-aiops-varlog-diagnose.yaml"},
		{ID: 103, Name: "AIOps - Remediate Clean /var/log", Playbook: "main-aiops-varlog-remediate.yaml"},
	}

	dec := a.AnalyzeTicket(
		context.Background(),
		"[INCIDENTE] Serviço chronyd parado (falha de sincronização NTP) em rhel-logtarget.localnet.local (192.168.122.99)",
		"A sincronização de relógio está falhando, podendo impactar autenticação Kerberos e logs distribuídos.",
		hosts,
		jts,
	)

	if dec.IsRelevant {
		t.Fatalf("esperava IsRelevant=false para chronyd, mas obteve true (%s)", dec.IncidentType)
	}
	if dec.DiagnoseTemplateID != 0 || dec.RemediateTemplateID != 0 {
		t.Fatalf("esperava template IDs 0 para incidente não mapeado, obteve diag=%d rem=%d", dec.DiagnoseTemplateID, dec.RemediateTemplateID)
	}
}
