package brain

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

var (
	reStripTags = regexp.MustCompile(`<[^>]*>`)
	reIPv4      = regexp.MustCompile(`\b(192\.168\.122\.\d{1,3}|\d{1,3}(?:\.\d{1,3}){3})\b`)
	reFQDN      = regexp.MustCompile(`\b([a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)+)\b`)
)

func CleanText(s string) string {
	unescaped := html.UnescapeString(s)
	cleaned := reStripTags.ReplaceAllString(unescaped, " ")
	return strings.Join(strings.Fields(cleaned), " ")
}

func (a *Analyzer) heuristicDecision(text string, hosts []HostInfo, templates []JobTemplateInfo) Decision {
	lower := strings.ToLower(text)

	keywords := []string{"/var/log", "var/log", "disco cheio", "particao cheia", "partição cheia", "no space left", "disk full", "filesystem"}
	isRelevant := false
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			isRelevant = true
			break
		}
	}

	targetHost := a.resolveTargetHost(text, hosts)

	if !isRelevant {
		return Decision{
			IsRelevant:          false,
			IncidentType:        "unmapped_incident",
			TargetHost:          targetHost,
			DiagnoseTemplateID:  0,
			DiagnoseTemplate:    "",
			RemediateTemplateID: 0,
			RemediateTemplate:   "",
			Reasoning: fmt.Sprintf(
				"Incidente no host '%s' não corresponde a nenhum playbook de remediação homologado no catálogo do AAP MCP. "+
					"Por governança (Guardrail AIOps), nenhuma automação será executada sem Job Template aprovado — necessário auxílio humano.",
				targetHost,
			),
			EngineUsed: "Motor Heurístico AIOps (Local)",
		}
	}

	var diagJT, remJT JobTemplateInfo
	bestDiagScore, bestRemScore := -1, -1

	for _, jt := range templates {
		blob := strings.ToLower(jt.Name + " " + jt.Description + " " + jt.Playbook)
		dScore := 0
		if strings.Contains(blob, "diagnose") || strings.Contains(blob, "diagnost") || strings.Contains(blob, "check") {
			dScore += 5
		}
		if strings.Contains(blob, "varlog") || strings.Contains(blob, "var/log") || strings.Contains(blob, "disk") {
			dScore += 6
		}
		if dScore > bestDiagScore {
			bestDiagScore = dScore
			diagJT = jt
		}

		rScore := 0
		if strings.Contains(blob, "remediate") || strings.Contains(blob, "clean") || strings.Contains(blob, "limp") || strings.Contains(blob, "fix") {
			rScore += 5
		}
		if strings.Contains(blob, "varlog") || strings.Contains(blob, "var/log") || strings.Contains(blob, "disk") {
			rScore += 6
		}
		if strings.Contains(blob, "break") {
			rScore = -10
		}
		if rScore > bestRemScore {
			bestRemScore = rScore
			remJT = jt
		}
	}

	reasoning := fmt.Sprintf(
		"Identificado incidente de esgotamento de espaço em /var/log no host '%s'. "+
			"Plano MCP em 2 etapas: (1) executar '%s' (ID #%d) via MCP para diagnosticar ocupação e maiores arquivos; "+
			"(2) confirmado uso crítico, executar '%s' (ID #%d) via MCP para limpar logs ofensores e rotacionar journald.",
		targetHost, diagJT.Name, diagJT.ID, remJT.Name, remJT.ID,
	)

	return Decision{
		IsRelevant:          isRelevant,
		IncidentType:        "varlog_disk_full",
		TargetHost:          targetHost,
		DiagnoseTemplateID:  diagJT.ID,
		DiagnoseTemplate:    diagJT.Name,
		RemediateTemplateID: remJT.ID,
		RemediateTemplate:   remJT.Name,
		Reasoning:           reasoning,
		EngineUsed:          "Motor Heurístico AIOps (Local)",
	}
}

func (a *Analyzer) resolveTargetHost(text string, hosts []HostInfo) string {
	lower := strings.ToLower(text)
	for _, h := range hosts {
		if h.Name != "" && strings.Contains(lower, strings.ToLower(h.Name)) {
			return h.Name
		}
		if h.AnsibleHost != "" && strings.Contains(lower, strings.ToLower(h.AnsibleHost)) {
			return h.Name
		}
	}

	if m := reFQDN.FindAllString(text, -1); len(m) > 0 {
		for _, candidate := range m {
			cl := strings.ToLower(candidate)
			if strings.HasSuffix(cl, ".local") || strings.HasSuffix(cl, ".com") {
				return candidate
			}
		}
	}

	if ip := reIPv4.FindString(text); ip != "" {
		return ip
	}

	return a.DefaultTargetHost
}

func (a *Analyzer) heuristicEvaluateEvidence(evidence string) EvidenceEvaluation {
	lower := strings.ToLower(evidence)
	isHealthy := strings.Contains(lower, "status: healthy") ||
		strings.Contains(lower, "remediation_needed: false") ||
		strings.Contains(lower, "\"status\": \"healthy\"")
	isCritical := strings.Contains(lower, "status: critical") ||
		strings.Contains(lower, "status: error") ||
		strings.Contains(lower, "remediation_needed: true")

	if isHealthy && !isCritical {
		return EvidenceEvaluation{
			RemediationNeeded: false,
			ObservedStatus:    "HEALTHY",
			Reasoning:         "Evidência coletada pelo Job de Diagnóstico indica estado saudável (HEALTHY); nenhuma remediação necessária.",
			EngineUsed:        "Avaliador Heurístico AIOps (Local)",
		}
	}
	return EvidenceEvaluation{
		RemediationNeeded: true,
		ObservedStatus:    "CRITICAL",
		Reasoning:         "Evidência diagnóstica confirma necessidade de remediação.",
		EngineUsed:        "Avaliador Heurístico AIOps (Local)",
	}
}
