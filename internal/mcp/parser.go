package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

func shortSession(s string) string {
	if len(s) <= 12 {
		return s
	}
	return s[:12] + "…"
}

// ParseSSEOrJSON extrai o objeto JSON de uma resposta SSE (linhas "data: {...}") ou JSON puro.
func ParseSSEOrJSON(text string) (map[string]any, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return map[string]any{}, nil
	}

	var lastData string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			candidate := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if strings.HasPrefix(candidate, "{") {
				lastData = candidate
			}
		}
	}
	if lastData != "" {
		var out map[string]any
		if err := json.Unmarshal([]byte(lastData), &out); err != nil {
			return nil, fmt.Errorf("falha ao decodificar JSON de SSE MCP: %w", err)
		}
		return out, nil
	}

	if strings.HasPrefix(text, "{") {
		var out map[string]any
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			return nil, fmt.Errorf("falha ao decodificar JSON MCP: %w", err)
		}
		return out, nil
	}

	if len(text) > 300 {
		text = text[:300]
	}
	return nil, fmt.Errorf("resposta MCP não reconhecida: %s", text)
}

// ExtractStructured normaliza o retorno de tools/call do AAP MCP (content[].text JSON ou structuredContent).
func ExtractStructured(result map[string]any) any {
	if len(result) == 0 {
		return result
	}
	if content, ok := result["content"].([]any); ok {
		var texts []string
		for _, item := range content {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if j, exists := m["json"]; exists {
				return j
			}
			if m["type"] == "text" {
				if t, ok := m["text"].(string); ok {
					texts = append(texts, t)
				}
			}
		}
		if len(texts) == 1 {
			var parsed any
			if err := json.Unmarshal([]byte(texts[0]), &parsed); err == nil {
				return parsed
			}
			return texts[0]
		}
		if len(texts) > 1 {
			return strings.Join(texts, "\n")
		}
	}
	if sc, exists := result["structuredContent"]; exists {
		return sc
	}
	return result
}
