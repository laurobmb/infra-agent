package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

func (a *Analyzer) AnalyzeTicket(ctx context.Context, title, content string, hosts []HostInfo, templates []JobTemplateInfo) Decision {
	fullText := CleanText(title + " " + content)

	// Sempre calcula a decisão heurística local como base / fallback garantido
	fallback := a.heuristicDecision(fullText, hosts, templates)

	if len(a.Providers) == 0 {
		return fallback
	}

	var errs []string
	for _, p := range a.Providers {
		llmDec, err := a.callProvider(ctx, p, fullText, hosts, templates)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", p.Name, err))
			continue
		}
		if llmDec.TargetHost == "" {
			llmDec.TargetHost = fallback.TargetHost
		}
		if llmDec.IsRelevant && llmDec.IncidentType != "unmapped_incident" {
			if llmDec.DiagnoseTemplateID == 0 {
				llmDec.DiagnoseTemplateID = fallback.DiagnoseTemplateID
				llmDec.DiagnoseTemplate = fallback.DiagnoseTemplate
			}
			if llmDec.RemediateTemplateID == 0 {
				llmDec.RemediateTemplateID = fallback.RemediateTemplateID
				llmDec.RemediateTemplate = fallback.RemediateTemplate
			}
		}
		llmDec.EngineUsed = fmt.Sprintf("%s (%s)", p.Name, p.Model)
		return llmDec
	}

	fallback.Reasoning = fmt.Sprintf("%s (Fallback local acionado; LLMs: %s)", fallback.Reasoning, strings.Join(errs, "; "))
	return fallback
}

func (a *Analyzer) callProvider(ctx context.Context, p Provider, ticketText string, hosts []HostInfo, templates []JobTemplateInfo) (Decision, error) {
	url := p.BaseURL
	if !strings.HasSuffix(url, "/chat/completions") {
		url = strings.TrimRight(url, "/") + "/chat/completions"
	}

	hostsJSON, _ := json.Marshal(hosts)
	jtsJSON, _ := json.Marshal(templates)
	runbooksBlock := ""
	if rb := a.LoadRunbooks(); rb != "" {
		runbooksBlock = "\nBASE DE CONHECIMENTO / RUNBOOKS HOMOLOGADOS (Markdown):\n" + rb + "\n"
	}

	prompt := fmt.Sprintf(`Você é um Agente AIOps com Governança Corporativa integrado ao GLPI e ao MCP Server do Ansible Automation Platform (AAP).
Analise o chamado abaixo, consulte a Base de Conhecimento (Runbooks) e verifique no catálogo vivo do AAP MCP se EXISTE um Job Template de diagnóstico e/ou remediação homologado especificamente para o problema reportado.
%s
REGRAS DE GOVERNANÇA (GUARDRAIL DE PRODUÇÃO):
1. Só selecione um Job Template (diagnose_template_id / remediate_template_id > 0) se o playbook realmente tratar o problema descrito (analise nome, descrição, playbook e Runbooks).
2. NUNCA selecione um Job Template de um domínio diferente (ex.: usar limpeza de disco para corrigir um serviço parado, ou usar playbook de Break/Setup) para corrigir um problema não mapeado.
3. Se NÃO existir Job Template homologado no catálogo do AAP para corrigir este problema específico, retorne EXATAMENTE:
   "is_relevant": false, "incident_type": "unmapped_incident", "diagnose_template_id": 0, "diagnose_template": "", "remediate_template_id": 0, "remediate_template": ""
   e explique no campo "reasoning" que não há playbook disponível e que é necessário auxílio humano (SRE/N2).

CHAMADO GLPI:
%s

HOSTS NO INVENTÁRIO AAP (via MCP):
%s

JOB TEMPLATES NO AAP (via MCP):
%s

Responda APENAS um JSON válido com as chaves:
{"is_relevant": true, "incident_type": "disk_full", "target_host": "...", "diagnose_template_id": 0, "diagnose_template": "...", "remediate_template_id": 0, "remediate_template": "...", "reasoning": "..."}`,
		runbooksBlock, ticketText, string(hostsJSON), string(jtsJSON))

	reqBody := map[string]any{
		"model": p.Model,
		"messages": []map[string]string{
			{"role": "system", "content": "Responda exclusivamente em JSON válido."},
			{"role": "user", "content": prompt},
		},
		"temperature": 0.1,
	}
	b, _ := json.Marshal(reqBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return Decision{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}

	resp, err := a.HTTPClient.Do(req)
	if err != nil {
		return Decision{}, err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Decision{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var chatResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &chatResp); err != nil || len(chatResp.Choices) == 0 {
		return Decision{}, fmt.Errorf("resposta inválida")
	}

	raw := chatResp.Choices[0].Message.Content
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start == -1 || end == -1 || end <= start {
		return Decision{}, fmt.Errorf("JSON ausente na resposta")
	}

	var dec Decision
	if err := json.Unmarshal([]byte(raw[start:end+1]), &dec); err != nil {
		return Decision{}, err
	}
	for _, jt := range templates {
		if jt.ID == dec.DiagnoseTemplateID && dec.DiagnoseTemplate == "" {
			dec.DiagnoseTemplate = jt.Name
		}
		if jt.ID == dec.RemediateTemplateID && dec.RemediateTemplate == "" {
			dec.RemediateTemplate = jt.Name
		}
	}
	return dec, nil
}

// SelectTemplateFromMarkdown é usada especificamente pelo Agente Executor (Função 2):
// lê o Markdown gerado pelo Diagnosticador (com o Problem ID) e o catálogo de Job Templates
// retornado pelo MCP do AAP (:8448), escolhendo qual Job Template executar.
func (a *Analyzer) SelectTemplateFromMarkdown(ctx context.Context, markdown string, hosts []HostInfo, templates []JobTemplateInfo) Decision {
	return a.AnalyzeTicket(ctx, "Laudo Markdown do Diagnosticador", markdown, hosts, templates)
}

// EvaluateDiagnosticEvidence analisa a saída real coletada pelo Job de Diagnóstico no servidor
// e decide se o problema realmente existe (remediation_needed=true) ou se o sistema já está
// saudável / foi um falso positivo (remediation_needed=false).
func (a *Analyzer) EvaluateDiagnosticEvidence(ctx context.Context, ticketText, evidence string) EvidenceEvaluation {
	fallback := a.heuristicEvaluateEvidence(evidence)
	if len(a.Providers) == 0 || strings.TrimSpace(evidence) == "" {
		return fallback
	}

	prompt := fmt.Sprintf(`Você é um Agente AIOps avaliando a evidência REAL coletada diretamente no servidor alvo pelo Job de Diagnóstico do AAP.
Compare o chamado de alerta reportado com o estado atual medido no servidor:
- Se o servidor já estiver saudável / dentro dos limites normais (ex.: STATUS: HEALTHY, disco abaixo do limiar crítico, serviço ativo, falso positivo), retorne "remediation_needed": false e "observed_status": "HEALTHY".
- Se o problema realmente estiver ativo no servidor e exigir ação corretiva, retorne "remediation_needed": true e "observed_status": "CRITICAL".

CHAMADO REPORTADO:
%s

EVIDÊNCIA REAL COLETADA NO SERVIDOR:
%s

Responda APENAS um JSON válido:
{"remediation_needed": false, "observed_status": "HEALTHY", "reasoning": "..."}`, ticketText, evidence)

	for _, p := range a.Providers {
		url := p.BaseURL
		if !strings.HasSuffix(url, "/chat/completions") {
			url = strings.TrimRight(url, "/") + "/chat/completions"
		}
		reqBody := map[string]any{
			"model": p.Model,
			"messages": []map[string]string{
				{"role": "system", "content": "Responda exclusivamente em JSON válido."},
				{"role": "user", "content": prompt},
			},
			"temperature": 0.0,
		}
		b, _ := json.Marshal(reqBody)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		if p.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+p.APIKey)
		}
		resp, err := a.HTTPClient.Do(req)
		if err != nil {
			continue
		}
		respBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}
		var chatResp struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBytes, &chatResp); err != nil || len(chatResp.Choices) == 0 {
			continue
		}
		raw := chatResp.Choices[0].Message.Content
		start := strings.Index(raw, "{")
		end := strings.LastIndex(raw, "}")
		if start == -1 || end == -1 || end <= start {
			continue
		}
		var ev EvidenceEvaluation
		if err := json.Unmarshal([]byte(raw[start:end+1]), &ev); err != nil {
			continue
		}
		ev.EngineUsed = fmt.Sprintf("%s (%s)", p.Name, p.Model)
		return ev
	}
	return fallback
}
