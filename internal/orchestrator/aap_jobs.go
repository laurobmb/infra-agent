package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"glpi-mcp-agent/internal/brain"
	"glpi-mcp-agent/internal/mcp"
)

func (o *Orchestrator) fetchHosts(ctx context.Context, invMCP *mcp.Client) ([]brain.HostInfo, error) {
	raw, err := invMCP.CallTool(ctx, "hosts_list", map[string]any{"page_size": 50})
	if err != nil {
		return nil, err
	}
	rows := extractResultsList(raw)
	hosts := make([]brain.HostInfo, 0, len(rows))
	for _, r := range rows {
		id := toInt(r["id"])
		name, _ := r["name"].(string)
		hosts = append(hosts, brain.HostInfo{
			ID:   id,
			Name: name,
		})
	}
	return hosts, nil
}

func (o *Orchestrator) fetchJobTemplates(ctx context.Context, jobMCP *mcp.Client) ([]brain.JobTemplateInfo, error) {
	raw, err := jobMCP.CallTool(ctx, "job_templates_list", map[string]any{
		"page_size": 100,
		"order_by":  "name",
	})
	if err != nil {
		return nil, err
	}
	rows := extractResultsList(raw)
	out := make([]brain.JobTemplateInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, brain.JobTemplateInfo{
			ID:          toInt(r["id"]),
			Name:        asString(r["name"]),
			Description: asString(r["description"]),
			Playbook:    asString(r["playbook"]),
		})
	}
	return out, nil
}

func (o *Orchestrator) launchAndPollJob(ctx context.Context, jobMCP *mcp.Client, jtID int, limit, stage string, ticketID int) (int, error) {
	args := map[string]any{
		"id": strconv.Itoa(jtID),
	}
	if limit != "" {
		args["requestBody"] = map[string]any{
			"limit": limit,
		}
	}

	launchRes, err := jobMCP.CallTool(ctx, "job_templates_launch_create", args)
	if err != nil {
		return 0, err
	}

	jobID := extractJobID(launchRes)
	if jobID == 0 {
		return 0, fmt.Errorf("não foi possível extrair job id do retorno de job_templates_launch_create: %v", launchRes)
	}

	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(4 * time.Second)
		pollRes, err := jobMCP.CallTool(ctx, "jobs_retrieve", map[string]any{
			"id": strconv.Itoa(jobID),
		})
		if err != nil {
			continue
		}
		status := extractJobStatus(pollRes)
		o.hub.Publish("aap_job", stage,
			fmt.Sprintf("Monitorando AAP Job #%d via MCP (jobs_retrieve): status=%s", jobID, status),
			fmt.Sprintf("Job Template #%d | Host=%s", jtID, limit),
			ticketID, nil,
		)
		switch status {
		case "successful":
			return jobID, nil
		case "failed", "error", "canceled", "cancelled":
			return jobID, fmt.Errorf("AAP Job #%d terminou com status '%s'", jobID, status)
		}
	}
	return jobID, fmt.Errorf("timeout aguardando AAP Job #%d via MCP", jobID)
}

func (o *Orchestrator) fetchJobStdout(ctx context.Context, jobMCP *mcp.Client, jobID int) (string, error) {
	raw, err := jobMCP.CallTool(ctx, "jobs_stdout_retrieve", map[string]any{
		"id":     strconv.Itoa(jobID),
		"format": "json",
	})
	if err != nil {
		return "", err
	}
	switch v := raw.(type) {
	case string:
		return v, nil
	case map[string]any:
		for _, k := range []string{"content", "stdout", "result"} {
			if s, ok := v[k].(string); ok && s != "" {
				return s, nil
			}
		}
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b), nil
	default:
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b), nil
	}
}

func extractResultsList(data any) []map[string]any {
	m, ok := data.(map[string]any)
	if !ok {
		return nil
	}
	rows, ok := m["results"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(rows))
	for _, item := range rows {
		if rm, ok := item.(map[string]any); ok {
			out = append(out, rm)
		}
	}
	return out
}

func extractJobID(data any) int {
	m, ok := data.(map[string]any)
	if !ok {
		return 0
	}
	for _, k := range []string{"id", "job"} {
		if id := toInt(m[k]); id > 0 {
			return id
		}
	}
	return 0
}

func extractJobStatus(data any) string {
	m, ok := data.(map[string]any)
	if !ok {
		return ""
	}
	return asString(m["status"])
}

func toInt(v any) int {
	switch val := v.(type) {
	case float64:
		return int(val)
	case int:
		return val
	case string:
		i, _ := strconv.Atoi(val)
		return i
	default:
		return 0
	}
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
