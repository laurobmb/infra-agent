package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"glpi-mcp-agent/internal/brain"
	"glpi-mcp-agent/internal/mcp"
	"glpi-mcp-agent/internal/problem"
)

type DiagnoseRequest struct {
	TicketID    int    `json:"ticket_id"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	TargetHost  string `json:"target_host,omitempty"`
	AutoExecute *bool  `json:"auto_execute,omitempty"`
}

// Diagnose executa a FUNÇÃO 1 (Agente Diagnosticador):
//  1. Recebe o incidente (via API POST /api/v1/diagnose ou via polling do GLPI)
//  2. Analisa a causa provável com IA (OpenAI / Gemini / Fallback)
//  3. Opcionalmente coleta evidência diagnóstica via MCP se o AAP estiver acessível
//  4. Gera um arquivo Markdown estruturado com um Problem ID único (ex: PROB-20261123-T0001-01)
//  5. Registra o Problem ID + Markdown no chamado do GLPI e aciona (ou disponibiliza para) o Executor
func (o *Orchestrator) Diagnose(ctx context.Context, req DiagnoseRequest) (*problem.Record, error) {
	problemID := o.store.NextProblemID(req.TicketID)
	cleanDesc := brain.CleanText(req.Content)

	o.hub.Publish("glpi", "DIAGNOSER:START",
		fmt.Sprintf("[Diagnosticador] Novo incidente recebido → Gerando %s", problemID),
		fmt.Sprintf("Ticket #%d | Título: %s", req.TicketID, req.Title),
		req.TicketID, req,
	)

	if req.TicketID > 0 {
		_ = o.glpiClient.AddFollowup(ctx, req.TicketID,
			fmt.Sprintf("🩺 [Agente 1 — Diagnosticador AIOps]\nIniciando análise do chamado e geração do Laudo Markdown.\n• Problem ID atribuído: %s", problemID))
	}

	// Tenta consultar hosts e JTs no MCP (se o AAP estiver ligado) para enriquecer o diagnóstico
	var hosts []brain.HostInfo
	var templates []brain.JobTemplateInfo
	var diagEvidence string
	var diagJobID int

	token := o.getOrRefreshAAPToken()
	if token != "" {
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		invMCP := mcp.NewClient(o.cfg.AAPMCPURL, token, "inventory_management", o.cfg.AAPVerifySSL, o.hub, req.TicketID)
		if err := invMCP.Connect(probeCtx); err == nil {
			hosts, _ = o.fetchHosts(probeCtx, invMCP)
			jobMCP := mcp.NewClient(o.cfg.AAPMCPURL, token, "job_management", o.cfg.AAPVerifySSL, o.hub, req.TicketID)
			if err := jobMCP.Connect(probeCtx); err == nil {
				templates, _ = o.fetchJobTemplates(probeCtx, jobMCP)
			}
			jobMCP.Close(probeCtx)
		}
		invMCP.Close(probeCtx)
		cancel()
	}

	// Motor de IA do Diagnosticador analisa o sintoma
	dec := o.analyzer.AnalyzeTicket(ctx, req.Title, req.Content, hosts, templates)
	if req.TargetHost != "" {
		dec.TargetHost = req.TargetHost
	}
	if dec.TargetHost == "" {
		dec.TargetHost = o.cfg.DefaultTargetHost
	}

	// Se o AAP MCP estiver online e houver JT de diagnóstico cadastrado, coleta evidência real no host
	if token != "" && dec.DiagnoseTemplateID > 0 {
		jobMCP := mcp.NewClient(o.cfg.AAPMCPURL, token, "job_management", o.cfg.AAPVerifySSL, o.hub, req.TicketID)
		if err := jobMCP.Connect(ctx); err == nil {
			o.hub.Publish("aap_job", "DIAGNOSER:MCP",
				fmt.Sprintf("[Diagnosticador] Executando JT de Diagnóstico #%d (%s) via MCP em %s", dec.DiagnoseTemplateID, dec.DiagnoseTemplate, dec.TargetHost),
				"Problem ID: "+problemID,
				req.TicketID, nil,
			)
			if jid, err := o.launchAndPollJob(ctx, jobMCP, dec.DiagnoseTemplateID, dec.TargetHost, "DIAGNOSER:MCP", req.TicketID); err == nil {
				diagJobID = jid
				if out, err := o.fetchJobStdout(ctx, jobMCP, jid); err == nil {
					diagEvidence, _ = brain.ExtractReportBlock(out, "=== AIOPS_DIAGNOSE_REPORT_START ===", "=== AIOPS_DIAGNOSE_REPORT_END ===")
					if strings.TrimSpace(diagEvidence) == "" {
						diagEvidence = out
					}
				}
			}
		}
		jobMCP.Close(ctx)
	}

	noPlaybook := !dec.IsRelevant || dec.RemediateTemplateID == 0
	noActionNeeded := false
	var eval brain.EvidenceEvaluation
	if !noPlaybook && diagJobID > 0 && strings.TrimSpace(diagEvidence) != "" {
		eval = o.analyzer.EvaluateDiagnosticEvidence(ctx, req.Title+"\n"+cleanDesc, diagEvidence)
		if !eval.RemediationNeeded {
			noActionNeeded = true
		}
	}

	status := problem.StatusDiagnosed
	recommendedAction := fmt.Sprintf(
		"O Agente Solucionador/Executor deve receber o Problem ID `%s`, "+
			"consultar o MCP Server do AAP (`%s/job_management/mcp` -> `job_templates_list`), "+
			"selecionar o Job Template de remediação adequado e executá-lo com `limit: %s`.",
		problemID, o.cfg.AAPMCPURL, dec.TargetHost,
	)
	if noPlaybook {
		status = problem.StatusNeedsHuman
		recommendedAction = fmt.Sprintf(
			"GUARDRAIL AIOps ATIVADO — Execução autônoma bloqueada para `%s`.\n"+
				"Motivo: Não existe nenhum Job Template de remediação homologado no catálogo do AAP MCP (`%s`) para resolver este incidente.\n"+
				"Ação necessária: Auxílio humano (Analista N2 / SRE) para investigar o problema no host `%s` ou criar e homologar um novo playbook via Git + Configuration as Code (CaC).",
			problemID, o.cfg.AAPMCPURL, dec.TargetHost,
		)
	} else if noActionNeeded {
		status = problem.StatusResolved
		recommendedAction = fmt.Sprintf(
			"Nenhuma remediação necessária — inspeção real no host `%s` (Job AAP #%d) confirmou estado saudável (%s): %s",
			dec.TargetHost, diagJobID, eval.ObservedStatus, eval.Reasoning,
		)
	}

	rec := &problem.Record{
		ProblemID:          problemID,
		TicketID:           req.TicketID,
		Title:              req.Title,
		TargetHost:         dec.TargetHost,
		IncidentType:       dec.IncidentType,
		Severity:           "CRITICAL",
		Status:             status,
		DiagnoserEngine:    dec.EngineUsed,
		Symptoms:           cleanDesc,
		DiagnosisSummary:   dec.Reasoning,
		DiagnosticEvidence: diagEvidence,
		DiagnoseJobID:      diagJobID,
		RecommendedAction:  recommendedAction,
	}

	if err := o.store.Save(rec); err != nil {
		return nil, fmt.Errorf("falha ao salvar Markdown do diagnóstico (%s): %w", problemID, err)
	}

	if noPlaybook {
		o.hub.Publish("error", "GUARDRAIL:NO_PLAYBOOK",
			fmt.Sprintf("[Guardrail AIOps] Sem Job Template de remediação para %s — Escalado para auxílio humano", rec.ProblemID),
			fmt.Sprintf("Host=%s | Motor=%s | %s", rec.TargetHost, rec.DiagnoserEngine, dec.Reasoning),
			req.TicketID, map[string]any{
				"problem_id":    rec.ProblemID,
				"status":        rec.Status,
				"incident_type": rec.IncidentType,
				"target_host":   rec.TargetHost,
				"action":        "BLOQUEADO POR GOVERNANÇA — REQUER AUXÍLIO HUMANO NO GLPI",
			},
		)

		if req.TicketID > 0 {
			msg := fmt.Sprintf(
				"⚠️ [Agente AIOps — Necessário Auxílio Humano | Problem ID: %s]\n\n"+
					"Não existe nenhum Job Template de remediação disponível/homologado no Ansible Automation Platform (AAP MCP :8448) para corrigir este incidente.\n\n"+
					"• Host afetado: %s\n"+
					"• Classificação: %s\n"+
					"• Análise do Diagnosticador (%s): %s\n\n"+
					"Por política de governança e segurança em produção, a LLM não executa comandos ad-hoc arbitrários sem playbook homologado. "+
					"O chamado permanece aberto aguardando atuação de um analista N2/SRE.",
				rec.ProblemID, rec.TargetHost, rec.IncidentType, rec.DiagnoserEngine, dec.Reasoning,
			)
			if err := o.glpiClient.AddFollowup(ctx, req.TicketID, msg); err != nil {
				o.hub.Publish("error", "GLPI:ERROR", "Falha ao registrar acompanhamento no GLPI", err.Error(), req.TicketID, nil)
			} else {
				o.hub.Publish("glpi", "GLPI:FOLLOWUP",
					fmt.Sprintf("Chamado #%d incrementado no GLPI solicitando auxílio humano (sem playbook homologado)", req.TicketID),
					fmt.Sprintf("Problem ID: %s | Status GLPI mantido aberto (Em Atendimento)", rec.ProblemID),
					req.TicketID, nil,
				)
			}
		}
		return rec, nil
	}

	if noActionNeeded {
		o.hub.Publish("llm", "DIAGNOSER:HEALTHY",
			fmt.Sprintf("[Diagnosticador] Host %s já está saudável (%s) — remediação dispensada (%s)", rec.TargetHost, eval.ObservedStatus, rec.ProblemID),
			fmt.Sprintf("Avaliador: %s | Job Diagnóstico #%d | %s", eval.EngineUsed, diagJobID, eval.Reasoning),
			req.TicketID, map[string]any{
				"problem_id":         rec.ProblemID,
				"observed_status":    eval.ObservedStatus,
				"remediation_needed": false,
				"diagnose_job_id":    diagJobID,
			},
		)
		if req.TicketID > 0 {
			sol := fmt.Sprintf(
				"✅ [Agente Diagnosticador AIOps — Nenhuma Ação Corretiva Necessária | Problem ID: %s]\n\n"+
					"O diagnóstico real executado no host `%s` (AAP Job #%d) constatou que o ambiente já está saudável (%s):\n"+
					"• Avaliador (%s): %s\n\n"+
					"Nenhuma alteração ou limpeza foi executada no servidor por segurança operacional.\n\n%s",
				rec.ProblemID, rec.TargetHost, diagJobID, eval.ObservedStatus, eval.EngineUsed, eval.Reasoning, rec.Markdown,
			)
			if err := o.glpiClient.AddSolution(ctx, req.TicketID, sol); err != nil {
				o.hub.Publish("error", "GLPI:SOLUTION", "Falha ao registrar solução preventiva no GLPI", err.Error(), req.TicketID, nil)
			} else {
				o.hub.Publish("glpi", "GLPI:SOLUTION",
					fmt.Sprintf("Chamado #%d fechado no GLPI sem remediação (host saudável)", req.TicketID),
					"Problem ID: "+rec.ProblemID, req.TicketID, nil)
			}
		}
		return rec, nil
	}

	o.hub.Publish("llm", "DIAGNOSER:DONE",
		fmt.Sprintf("[Diagnosticador] Laudo Markdown gerado: %s (Host=%s)", rec.ProblemID, rec.TargetHost),
		fmt.Sprintf("Arquivo salvo em: %s | Motor: %s", rec.MarkdownPath, rec.DiagnoserEngine),
		req.TicketID, map[string]any{
			"problem_id":    rec.ProblemID,
			"markdown_path": rec.MarkdownPath,
			"target_host":   rec.TargetHost,
			"markdown":      rec.Markdown,
		},
	)

	if req.TicketID > 0 {
		_ = o.glpiClient.AddFollowup(ctx, req.TicketID,
			fmt.Sprintf("📋 [Laudo do Agente Diagnosticador — Problem ID: %s]\n\n%s", rec.ProblemID, rec.Markdown))
	}

	// Decide se aciona automaticamente o Agente Executor (Função 2) passando o Problem ID
	shouldExec := o.cfg.AutoExecute
	if req.AutoExecute != nil {
		shouldExec = *req.AutoExecute
	}

	if shouldExec {
		if o.cfg.ExecutorAPIURL != "" {
			// Quando Diagnosticador e Executor rodam em containers separados, chama a API HTTP do Executor
			go o.triggerRemoteExecutor(rec.ProblemID, req.TicketID)
		} else if o.cfg.AgentRole == "all" || o.cfg.AgentRole == "executor" {
			go func(pid string) {
				_, _ = o.ExecuteProblem(context.Background(), pid)
			}(rec.ProblemID)
		}
	}

	return rec, nil
}

func (o *Orchestrator) triggerRemoteExecutor(problemID string, ticketID int) {
	body, _ := json.Marshal(map[string]string{"problem_id": problemID})
	url := o.cfg.ExecutorAPIURL + "/api/v1/execute"
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		o.hub.Publish("error", "EXECUTOR:HANDOFF", "Falha ao enviar Problem ID para API externa do Executor", err.Error(), ticketID, nil)
		return
	}
	defer resp.Body.Close()
	o.hub.Publish("system", "EXECUTOR:HANDOFF",
		fmt.Sprintf("Problem ID %s entregue via HTTP POST para o Agente Executor (%s)", problemID, url),
		fmt.Sprintf("HTTP %d", resp.StatusCode),
		ticketID, nil,
	)
}
