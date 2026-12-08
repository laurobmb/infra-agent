package orchestrator

import (
	"context"
	"fmt"
	"sync"

	"glpi-mcp-agent/internal/brain"
	"glpi-mcp-agent/internal/config"
	"glpi-mcp-agent/internal/events"
	"glpi-mcp-agent/internal/glpi"
	"glpi-mcp-agent/internal/mcp"
	"glpi-mcp-agent/internal/problem"
)

type Orchestrator struct {
	cfg        config.Config
	hub        *events.Hub
	glpiClient *glpi.Client
	analyzer   *brain.Analyzer
	store      *problem.Store
	mu         sync.Mutex
	processed  map[int]bool
}

func New(cfg config.Config, hub *events.Hub, glpiClient *glpi.Client, analyzer *brain.Analyzer, store *problem.Store) *Orchestrator {
	o := &Orchestrator{
		cfg:        cfg,
		hub:        hub,
		glpiClient: glpiClient,
		analyzer:   analyzer,
		store:      store,
		processed:  make(map[int]bool),
	}
	if o.cfg.AAPMCPToken == "" && o.cfg.AAPPassword != "" {
		go func() {
			_ = o.getOrRefreshAAPToken()
		}()
	}
	return o
}

func (o *Orchestrator) Store() *problem.Store {
	return o.store
}

func (o *Orchestrator) TestMCPDiscovery(ctx context.Context) (any, error) {
	token := o.getOrRefreshAAPToken()
	invClient := mcp.NewClient(o.cfg.AAPMCPURL, token, "inventory_management", o.cfg.AAPVerifySSL, o.hub, 0)
	defer invClient.Close(ctx)
	invTools, err := invClient.ListTools(ctx)
	if err != nil {
		o.hub.Publish("error", "MCP:DISCOVERY", "Falha ao conectar no MCP inventory_management", err.Error(), 0, nil)
		return nil, err
	}
	hosts, _ := o.fetchHosts(ctx, invClient)

	jobClient := mcp.NewClient(o.cfg.AAPMCPURL, token, "job_management", o.cfg.AAPVerifySSL, o.hub, 0)
	defer jobClient.Close(ctx)
	jobTools, err := jobClient.ListTools(ctx)
	if err != nil {
		o.hub.Publish("error", "MCP:DISCOVERY", "Falha ao conectar no MCP job_management", err.Error(), 0, nil)
		return nil, err
	}
	jts, _ := o.fetchJobTemplates(ctx, jobClient)

	summary := map[string]any{
		"inventory_tools_count": len(invTools),
		"job_tools_count":       len(jobTools),
		"hosts_discovered":      hosts,
		"job_templates":         jts,
	}
	o.hub.Publish("system", "MCP:DISCOVERY",
		fmt.Sprintf("Teste MCP (:8448) OK — %d hosts e %d Job Templates descobertos", len(hosts), len(jts)),
		o.cfg.AAPMCPURL,
		0, summary,
	)
	return summary, nil
}

// ScanOnce faz polling silencioso dos chamados abertos no GLPI (para o ticker em background).
func (o *Orchestrator) ScanOnce(ctx context.Context) error {
	return o.scan(ctx, false)
}

// ManualScan faz a varredura manual dos chamados no GLPI (acionada pelo botão do dashboard ou /api/trigger)
// e publica eventos detalhados na timeline para visualização ao vivo.
func (o *Orchestrator) ManualScan(ctx context.Context) error {
	return o.scan(ctx, true)
}

func (o *Orchestrator) scan(ctx context.Context, verbose bool) error {
	if o.cfg.AgentRole == "executor" {
		if verbose {
			o.hub.Publish("system", "GLPI:SCAN",
				"Agente em modo executor — polling GLPI desabilitado neste nó",
				"Use AGENT_ROLE=all ou diagnoser para consultar chamados no GLPI", 0, nil)
		}
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()

	if verbose {
		o.hub.Publish("glpi", "GLPI:SCAN",
			"Consultando GLPI Service Desk para verificar novos chamados abertos...",
			fmt.Sprintf("GET %s/apirest.php/Ticket (status=Novo/Em Atendimento)", o.cfg.GLPIURL),
			0, nil,
		)
	}

	tickets, err := o.glpiClient.ListOpenTickets(ctx)
	if err != nil {
		if verbose {
			o.hub.Publish("error", "GLPI:ERROR",
				"Falha ao consultar chamados no GLPI",
				err.Error(), 0, nil,
			)
		}
		return err
	}

	newTickets := make([]glpi.Ticket, 0)
	for _, t := range tickets {
		if !o.processed[t.ID] {
			newTickets = append(newTickets, t)
		}
	}

	if verbose {
		title := fmt.Sprintf("Varredura GLPI concluída — %d chamado(s) pendente(s) para diagnóstico", len(newTickets))
		if len(newTickets) == 0 {
			title = "Varredura GLPI concluída — nenhum novo chamado pendente no momento"
		}
		o.hub.Publish("glpi", "GLPI:SCAN_DONE",
			title,
			fmt.Sprintf("Chamados abertos no GLPI: %d | Novos para processar: %d", len(tickets), len(newTickets)),
			0,
			map[string]any{
				"glpi_url":          o.cfg.GLPIURL,
				"open_tickets":      len(tickets),
				"new_to_process":    len(newTickets),
				"already_processed": len(tickets) - len(newTickets),
			},
		)
	}

	for _, t := range newTickets {
		o.processed[t.ID] = true
		if _, err := o.Diagnose(ctx, DiagnoseRequest{
			TicketID: t.ID,
			Title:    t.Name,
			Content:  t.Content,
		}); err != nil {
			o.hub.Publish("error", "ERROR", fmt.Sprintf("Erro no Diagnosticador para chamado #%d", t.ID), err.Error(), t.ID, nil)
			delete(o.processed, t.ID)
		}
	}
	return nil
}
