package orchestrator

import (
	"context"
	"fmt"

	"glpi-mcp-agent/internal/brain"
	"glpi-mcp-agent/internal/mcp"
	"glpi-mcp-agent/internal/problem"
)

// ExecuteProblem executa a FUNÇÃO 2 (Agente Solucionador / Executor):
//  1. Recebe o Problem ID (ex: PROB-20261123-T0001-01) via API POST /api/v1/execute
//  2. Lê o arquivo Markdown gerado pelo Diagnosticador para esse Problem ID
//  3. Conecta ao MCP Server do AAP (:8448) e lista os Job Templates disponíveis (job_templates_list)
//  4. Escolhe o Job Template ideal para solucionar o problema descrito no Markdown
//  5. Lança o Job Template via MCP (job_templates_launch_create), monitora (jobs_retrieve) e lê o stdout
//  6. Atualiza o Markdown do Problem ID e registra a solução (ITILSolution) no GLPI
func (o *Orchestrator) ExecuteProblem(ctx context.Context, problemID string) (*problem.Record, error) {
	rec, ok := o.store.Get(problemID)
	if !ok {
		return nil, fmt.Errorf("Problem ID '%s' não encontrado no repositório de diagnósticos Markdown", problemID)
	}

	o.hub.Publish("system", "EXECUTOR:START",
		fmt.Sprintf("[Executor MCP] Recebido Problem ID %s → Lendo Markdown e consultando AAP MCP (:8448)", rec.ProblemID),
		fmt.Sprintf("Host alvo no Markdown: %s | Arquivo: %s", rec.TargetHost, rec.MarkdownPath),
		rec.TicketID, map[string]any{"problem_id": rec.ProblemID, "markdown_path": rec.MarkdownPath},
	)

	rec.Status = problem.StatusExecuting
	_ = o.store.Save(rec)

	// 1. Autenticar / obter token OAuth2 para o MCP do AAP
	token := o.getOrRefreshAAPToken()

	// 2. Consultar catálogo no MCP Server do AAP (:8448)
	invMCP := mcp.NewClient(o.cfg.AAPMCPURL, token, "inventory_management", o.cfg.AAPVerifySSL, o.hub, rec.TicketID)
	defer invMCP.Close(ctx)
	if err := invMCP.Connect(ctx); err != nil {
		rec.Status = problem.StatusFailed
		_ = o.store.Save(rec)
		return rec, fmt.Errorf("Agente Executor não conseguiu conectar ao MCP inventory_management (%s): %w", o.cfg.AAPMCPURL, err)
	}
	hosts, _ := o.fetchHosts(ctx, invMCP)

	jobMCP := mcp.NewClient(o.cfg.AAPMCPURL, token, "job_management", o.cfg.AAPVerifySSL, o.hub, rec.TicketID)
	defer jobMCP.Close(ctx)
	if err := jobMCP.Connect(ctx); err != nil {
		rec.Status = problem.StatusFailed
		_ = o.store.Save(rec)
		return rec, fmt.Errorf("Agente Executor não conseguiu conectar ao MCP job_management (%s): %w", o.cfg.AAPMCPURL, err)
	}
	_, _ = jobMCP.ListTools(ctx)
	templates, err := o.fetchJobTemplates(ctx, jobMCP)
	if err != nil {
		rec.Status = problem.StatusFailed
		_ = o.store.Save(rec)
		return rec, fmt.Errorf("falha ao listar Job Templates via MCP: %w", err)
	}

	// 3. Agente Executor cruza o Markdown do Problem ID com os Job Templates do MCP
	selection := o.analyzer.SelectTemplateFromMarkdown(ctx, rec.Markdown, hosts, templates)
	if selection.RemediateTemplateID == 0 {
		rec.Status = problem.StatusFailed
		_ = o.store.Save(rec)
		return rec, fmt.Errorf("nenhum Job Template de remediação compatível com o Problem ID %s foi encontrado no AAP MCP", rec.ProblemID)
	}

	targetHost := rec.TargetHost
	if targetHost == "" {
		targetHost = selection.TargetHost
	}

	o.hub.Publish("llm", "EXECUTOR:SELECT",
		fmt.Sprintf("[Executor MCP] Job Template selecionado para %s: #%d (%s)", rec.ProblemID, selection.RemediateTemplateID, selection.RemediateTemplate),
		fmt.Sprintf("Motor: %s | Host (limit): %s", selection.EngineUsed, targetHost),
		rec.TicketID, selection,
	)

	// 4. Lançar Job Template de solução via MCP (job_templates_launch_create)
	remJobID, err := o.launchAndPollJob(ctx, jobMCP, selection.RemediateTemplateID, targetHost, "EXECUTOR:MCP", rec.TicketID)
	if err != nil {
		rec.Status = problem.StatusFailed
		_ = o.store.Save(rec)
		return rec, fmt.Errorf("falha na execução do Job Template #%d via MCP: %w", selection.RemediateTemplateID, err)
	}

	remStdout, err := o.fetchJobStdout(ctx, jobMCP, remJobID)
	if err != nil {
		remStdout = "Stdout indisponível via MCP: " + err.Error()
	}
	remReport, _ := brain.ExtractReportBlock(remStdout, "=== AIOPS_REMEDIATE_REPORT_START ===", "=== AIOPS_REMEDIATE_REPORT_END ===")

	// 5. Atualizar o documento Markdown do Problem ID com a seção de resolução
	rec.Status = problem.StatusResolved
	rec.ExecutorEngine = selection.EngineUsed
	rec.SelectedTemplateID = selection.RemediateTemplateID
	rec.SelectedTemplate = selection.RemediateTemplate
	rec.RemediationJobID = remJobID
	rec.RemediationOutput = remReport
	_ = o.store.Save(rec)

	// 6. Fechar/solucionar o chamado no GLPI anexando o Markdown completo atualizado
	if rec.TicketID > 0 {
		solutionText := fmt.Sprintf(
			"✅ [Agente 2 — Executor AIOps via AAP MCP Server]\n"+
				"Problema `%s` solucionado com sucesso!\n\n"+
				"• Job Template Executado via MCP: %s (ID #%d)\n"+
				"• AAP Job ID: #%d | Host (limit): %s\n\n"+
				"Laudo Markdown Completo Atualizado:\n%s",
			rec.ProblemID, rec.SelectedTemplate, rec.SelectedTemplateID,
			rec.RemediationJobID, rec.TargetHost, rec.Markdown,
		)
		if err := o.glpiClient.AddSolution(ctx, rec.TicketID, solutionText); err != nil {
			o.hub.Publish("error", "GLPI:SOLUTION", "Erro ao registrar solução no GLPI", err.Error(), rec.TicketID, nil)
		}
	}

	o.hub.Publish("glpi", "EXECUTOR:DONE",
		fmt.Sprintf("[Executor MCP] Problem ID %s SOLUCIONADO via AAP Job #%d (%s)", rec.ProblemID, remJobID, selection.RemediateTemplate),
		remReport,
		rec.TicketID, rec,
	)

	return rec, nil
}
