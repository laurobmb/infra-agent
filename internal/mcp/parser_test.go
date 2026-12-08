package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseSSEOrJSON(t *testing.T) {
	sse := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\n\n"
	got, err := ParseSSEOrJSON(sse)
	if err != nil {
		t.Fatalf("unexpected error parsing SSE: %v", err)
	}
	res, _ := got["result"].(map[string]any)
	if res["ok"] != true {
		t.Fatalf("expected result.ok=true, got %#v", got)
	}

	pureJSON := `{"jsonrpc":"2.0","id":2,"result":{"count":3}}`
	got2, err := ParseSSEOrJSON(pureJSON)
	if err != nil {
		t.Fatalf("unexpected error parsing JSON: %v", err)
	}
	res2, _ := got2["result"].(map[string]any)
	if res2["count"] != float64(3) {
		t.Fatalf("expected count=3, got %#v", got2)
	}

	if _, err := ParseSSEOrJSON("not valid json"); err == nil {
		t.Fatalf("expected error for invalid payload")
	}
}

func TestExtractStructured(t *testing.T) {
	in := map[string]any{
		"content": []any{
			map[string]any{
				"type": "text",
				"text": `{"results":[{"id":10,"name":"AIOps - Diagnose"}]}`,
			},
		},
	}
	out := ExtractStructured(in)
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T", out)
	}
	rows, _ := m["results"].([]any)
	if len(rows) != 1 {
		t.Fatalf("expected 1 result, got %d", len(rows))
	}

	sc := ExtractStructured(map[string]any{
		"structuredContent": map[string]any{"status": "successful"},
	})
	scm, ok := sc.(map[string]any)
	if !ok || scm["status"] != "successful" {
		t.Fatalf("expected structuredContent map, got %#v", sc)
	}
}

func TestClientConnectListAndCallTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}

		method, _ := req["method"].(string)
		w.Header().Set("Content-Type", "text/event-stream")
		switch method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-1234567890")
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"serverInfo\":{\"name\":\"aap-mcp\"}}}\n\n"))
		case "notifications/initialized":
			if r.Header.Get("Mcp-Session-Id") != "sess-1234567890" {
				http.Error(w, "missing session header", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = w.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"tools\":[{\"name\":\"job_templates_list\",\"description\":\"List JTs\"}]}}\n\n"))
		case "tools/call":
			_, _ = w.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"{\\\"results\\\":[{\\\"id\\\":7,\\\"name\\\":\\\"JT Test\\\"}]}\"}]}}\n\n"))
		default:
			http.Error(w, "unknown method", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "test-token", "job_management", false, nil, 42)
	defer c.Close(context.Background())

	tools, err := c.ListTools(context.Background())
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "job_templates_list" {
		t.Fatalf("unexpected tools: %#v", tools)
	}

	res, err := c.CallTool(context.Background(), "job_templates_list", map[string]any{"page_size": 10})
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("expected map result, got %T", res)
	}
	if results, _ := m["results"].([]any); len(results) != 1 {
		t.Fatalf("expected 1 template in results, got %#v", m)
	}
}
