package brain

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

type JobTemplateInfo struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Playbook    string `json:"playbook"`
}

type HostInfo struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	AnsibleHost string `json:"ansible_host,omitempty"`
}

type Decision struct {
	IsRelevant          bool   `json:"is_relevant"`
	IncidentType        string `json:"incident_type"`
	TargetHost          string `json:"target_host"`
	DiagnoseTemplateID  int    `json:"diagnose_template_id"`
	DiagnoseTemplate    string `json:"diagnose_template"`
	RemediateTemplateID int    `json:"remediate_template_id"`
	RemediateTemplate   string `json:"remediate_template"`
	Reasoning           string `json:"reasoning"`
	EngineUsed          string `json:"engine_used"`
}

type EvidenceEvaluation struct {
	RemediationNeeded bool   `json:"remediation_needed"`
	ObservedStatus    string `json:"observed_status"`
	Reasoning         string `json:"reasoning"`
	EngineUsed        string `json:"engine_used"`
}

type Provider struct {
	Name    string
	BaseURL string
	APIKey  string
	Model   string
}

type Analyzer struct {
	Providers         []Provider
	DefaultTargetHost string
	RunbooksFile      string
	HTTPClient        *http.Client
}

// LoadRunbooks lê o arquivo Markdown de Runbooks/SOPs (se configurado e existente)
// para injetar como base de conhecimento operacional no contexto da LLM.
func (a *Analyzer) LoadRunbooks() string {
	candidates := []string{}
	if strings.TrimSpace(a.RunbooksFile) != "" {
		candidates = append(candidates, strings.TrimSpace(a.RunbooksFile))
	}
	candidates = append(candidates, "knowledge/RUNBOOKS.md", "/app/knowledge/RUNBOOKS.md")
	for _, p := range candidates {
		if b, err := os.ReadFile(p); err == nil {
			if content := strings.TrimSpace(string(b)); content != "" {
				return content
			}
		}
	}
	return ""
}

func NewAnalyzer(baseURL, apiKey, model, geminiKey, geminiModel, defaultHost string) *Analyzer {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
	}
	defaultHost = strings.TrimSpace(defaultHost)

	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	apiKey = strings.TrimSpace(apiKey)
	model = strings.TrimSpace(model)
	geminiKey = strings.TrimSpace(geminiKey)
	geminiModel = strings.TrimSpace(geminiModel)
	if geminiModel == "" {
		geminiModel = "gemini-2.5-flash"
	}

	var providers []Provider
	if baseURL != "" && apiKey != "" {
		m := model
		if m == "" {
			m = "gpt-4o-mini"
		}
		pName := "OpenAI"
		if !strings.Contains(baseURL, "api.openai.com") {
			pName = "OpenAI-Compatible"
		}
		providers = append(providers, Provider{
			Name:    pName,
			BaseURL: baseURL,
			APIKey:  apiKey,
			Model:   m,
		})
	}

	if geminiKey != "" {
		providers = append(providers, Provider{
			Name:    "Google Gemini",
			BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai",
			APIKey:  geminiKey,
			Model:   geminiModel,
		})
	}

	return &Analyzer{
		Providers:         providers,
		DefaultTargetHost: defaultHost,
		HTTPClient:        &http.Client{Transport: tr, Timeout: 25 * time.Second},
	}
}

func (a *Analyzer) ActiveEnginesSummary() string {
	if len(a.Providers) == 0 {
		return "Heurístico Local"
	}
	parts := make([]string, 0, len(a.Providers)+1)
	for _, p := range a.Providers {
		parts = append(parts, fmt.Sprintf("%s (%s)", p.Name, p.Model))
	}
	parts = append(parts, "Fallback Local")
	return strings.Join(parts, " → ")
}
