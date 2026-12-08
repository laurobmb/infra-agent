// Copyright (C) 2026 Lauro de Paula Gomes (https://github.com/laurobmb/infra-agent)
// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"glpi-mcp-agent/internal/brain"
	"glpi-mcp-agent/internal/config"
	"glpi-mcp-agent/internal/dashboard"
	"glpi-mcp-agent/internal/events"
	"glpi-mcp-agent/internal/glpi"
	"glpi-mcp-agent/internal/orchestrator"
	"glpi-mcp-agent/internal/problem"
)

func main() {
	cfg := config.Load()
	hub := events.NewHub(250)
	store := problem.NewStore(cfg.ProblemsDir)

	glpiClient := glpi.NewClient(cfg.GLPIURL, cfg.GLPIAppToken, cfg.GLPIUserToken)
	analyzer := brain.NewAnalyzer(
		cfg.LLMBaseURL,
		cfg.LLMAPIKey,
		cfg.LLMModel,
		cfg.GeminiAPIKey,
		cfg.GeminiModel,
		cfg.DefaultTargetHost,
	)
	analyzer.RunbooksFile = cfg.RunbooksFile
	orch := orchestrator.New(cfg, hub, glpiClient, analyzer, store)

	dash := &dashboard.Server{
		Addr:  cfg.DashboardAddr,
		Hub:   hub,
		Store: store,
		Status: dashboard.StatusSnapshot{
			AgentRole:     cfg.AgentRole,
			ProblemsDir:   cfg.ProblemsDir,
			GLPIURL:       cfg.GLPIURL,
			AAPMCPURL:     cfg.AAPMCPURL,
			LLMModel:      analyzer.ActiveEnginesSummary(),
			TargetDefault: cfg.DefaultTargetHost,
			PollInterval:  cfg.PollInterval.String(),
		},
		OnTrigger:  orch.ManualScan,
		OnTestMCP:  orch.TestMCPDiscovery,
		OnDiagnose: orch.Diagnose,
		OnExecute:  orch.ExecuteProblem,
	}

	hub.Publish("system", "INIT",
		fmt.Sprintf("Agente AIOps iniciado (Role=%s | Repositório Markdown=%s)", cfg.AgentRole, cfg.ProblemsDir),
		fmt.Sprintf("APIs: POST /api/v1/diagnose (Diagnosticador) | POST /api/v1/execute (Executor MCP)"),
		0, nil,
	)

	go func() {
		ticker := time.NewTicker(cfg.PollInterval)
		defer ticker.Stop()
		for {
			_ = orch.ScanOnce(context.Background())
			<-ticker.C
		}
	}()

	slog.Info("Dashboard & API REST do Agente AIOps ouvindo", "addr", cfg.DashboardAddr, "role", cfg.AgentRole)
	if err := dash.Start(); err != nil {
		slog.Error("Erro fatal no servidor HTTP", "err", err)
		os.Exit(1)
	}
}
