package mcp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"glpi-mcp-agent/internal/events"
)

// Client implementa o protocolo MCP Streamable HTTP (2024-11-05) do AAP na porta 8448.
type Client struct {
	BaseURL    string
	Token      string
	Toolset    string
	Endpoint   string
	SessionID  string
	ServerInfo map[string]any
	HTTPClient *http.Client
	Hub        *events.Hub
	TicketID   int
	reqID      atomic.Int64
}

type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

func NewClient(baseURL, token, toolset string, verifySSL bool, hub *events.Hub, ticketID int) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	ts := strings.TrimSpace(toolset)
	if ts == "" {
		ts = "job_management"
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: !verifySSL}, //nolint:gosec
	}
	return &Client{
		BaseURL:    base,
		Token:      strings.TrimSpace(token),
		Toolset:    ts,
		Endpoint:   fmt.Sprintf("%s/%s/mcp", base, ts),
		HTTPClient: &http.Client{Transport: tr, Timeout: 60 * time.Second},
		Hub:        hub,
		TicketID:   ticketID,
	}
}

func (c *Client) emit(category, step, title, detail string, payload any) {
	if c.Hub != nil {
		c.Hub.Publish(category, step, title, detail, c.TicketID, payload)
	}
}

func (c *Client) post(ctx context.Context, payload map[string]any, withSession bool) (map[string]any, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	method, _ := payload["method"].(string)
	c.emit("mcp_req", fmt.Sprintf("MCP:%s", c.Toolset),
		fmt.Sprintf("POST /%s/mcp → %s", c.Toolset, method),
		c.Endpoint,
		payload,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if withSession && c.SessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.SessionID)
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("erro HTTP MCP (%s): %w", c.Endpoint, err)
	}
	defer resp.Body.Close()

	if c.SessionID == "" {
		sid := resp.Header.Get("Mcp-Session-Id")
		if sid == "" {
			sid = resp.Header.Get("mcp-session-id")
		}
		if sid != "" {
			c.SessionID = sid
		}
	}

	rawBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	rawText := strings.TrimSpace(string(rawBytes))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if len(rawText) > 600 {
			rawText = rawText[:600]
		}
		return nil, fmt.Errorf("MCP HTTP %d em %s: %s", resp.StatusCode, c.Endpoint, rawText)
	}

	if rawText == "" {
		return map[string]any{}, nil
	}

	parsed, err := ParseSSEOrJSON(rawText)
	if err != nil {
		return nil, err
	}

	if errObj, ok := parsed["error"].(map[string]any); ok {
		return nil, fmt.Errorf("MCP JSON-RPC error %v: %v (%v)", errObj["code"], errObj["message"], errObj["data"])
	}

	c.emit("mcp_res", fmt.Sprintf("MCP:%s", c.Toolset),
		fmt.Sprintf("200 OK ← /%s/mcp (%s) [Session=%s]", c.Toolset, method, shortSession(c.SessionID)),
		fmt.Sprintf("HTTP %d", resp.StatusCode),
		parsed,
	)

	return parsed, nil
}

func (c *Client) Connect(ctx context.Context) error {
	id := c.reqID.Add(1)
	initResp, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo": map[string]any{
				"name":    "glpi-aiops-mcp-agent-go",
				"version": "1.0.0",
			},
		},
	}, false)
	if err != nil {
		return err
	}

	if res, ok := initResp["result"].(map[string]any); ok {
		if si, ok := res["serverInfo"].(map[string]any); ok {
			c.ServerInfo = si
		}
	}

	_, err = c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	}, true)
	return err
}

func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	if c.SessionID == "" {
		if err := c.Connect(ctx); err != nil {
			return nil, err
		}
	}
	id := c.reqID.Add(1)
	resp, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/list",
		"params":  map[string]any{},
	}, true)
	if err != nil {
		return nil, err
	}

	res, _ := resp["result"].(map[string]any)
	rawTools, _ := res["tools"].([]any)
	tools := make([]Tool, 0, len(rawTools))
	for _, item := range rawTools {
		b, err := json.Marshal(item)
		if err != nil {
			continue
		}
		var t Tool
		if err := json.Unmarshal(b, &t); err == nil {
			tools = append(tools, t)
		}
	}
	return tools, nil
}

func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any) (any, error) {
	if c.SessionID == "" {
		if err := c.Connect(ctx); err != nil {
			return nil, err
		}
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	id := c.reqID.Add(1)
	resp, err := c.post(ctx, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": arguments,
		},
	}, true)
	if err != nil {
		return nil, err
	}

	res, _ := resp["result"].(map[string]any)
	return ExtractStructured(res), nil
}

func (c *Client) Close(ctx context.Context) {
	if c.SessionID == "" {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.Endpoint, nil)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Mcp-Session-Id", c.SessionID)
		resp, err := c.HTTPClient.Do(req)
		if err == nil && resp != nil {
			resp.Body.Close()
		}
	}
	c.SessionID = ""
}
