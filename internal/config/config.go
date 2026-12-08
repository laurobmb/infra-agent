package config

import (
	"bufio"
	"os"
	"strings"
	"time"
)

type Config struct {
	AgentRole         string // all | diagnoser | executor
	ProblemsDir       string
	RunbooksFile      string
	ExecutorAPIURL    string
	AutoExecute       bool
	GLPIURL           string
	GLPIAppToken      string
	GLPIUserToken     string
	AAPURL            string
	AAPMCPURL         string
	AAPMCPToken       string
	AAPUser           string
	AAPPassword       string
	AAPVerifySSL      bool
	DefaultTargetHost string
	PollInterval      time.Duration
	DashboardAddr     string
	LLMBaseURL        string
	LLMAPIKey         string
	LLMModel          string
	GeminiAPIKey      string
	GeminiModel       string
}

// Load carrega variáveis a partir de arquivo .env (se presente) e do ambiente do processo.
// Variáveis já definidas no ambiente (ex.: --env-file do Podman) têm prioridade sobre o .env.
func Load() Config {
	loadDotEnv()

	poll, err := time.ParseDuration(envOr("POLL_INTERVAL", "8s"))
	if err != nil || poll < 3*time.Second {
		poll = 8 * time.Second
	}

	aapURL := strings.TrimRight(envOr("AAP_URL", ""), "/")
	mcpURL := strings.TrimRight(envOr("AAP_MCP_URL", ""), "/")
	if mcpURL == "" && aapURL != "" {
		mcpURL = aapURL + ":8448"
	}

	llmBase := envOr("LLM_BASE_URL", os.Getenv("lightspeed_chatbot_model_url"))
	llmKey := envOr("LLM_API_KEY", envOr("lightspeed_chatbot_model_api_key", os.Getenv("OPENAI_API_KEY")))
	llmModel := envOr("LLM_MODEL", os.Getenv("OPENAI_MODEL"))

	autoExec := true
	if v := strings.TrimSpace(os.Getenv("AUTO_EXECUTE")); v != "" {
		autoExec = !strings.EqualFold(v, "false") && v != "0"
	}

	return Config{
		AgentRole:         strings.ToLower(envOr("AGENT_ROLE", "all")),
		ProblemsDir:       envOr("PROBLEMS_DIR", "/var/lib/aiops-agent/problems"),
		RunbooksFile:      envOr("RUNBOOKS_FILE", "knowledge/RUNBOOKS.md"),
		ExecutorAPIURL:    strings.TrimRight(os.Getenv("EXECUTOR_API_URL"), "/"),
		AutoExecute:       autoExec,
		GLPIURL:           strings.TrimRight(os.Getenv("GLPI_URL"), "/"),
		GLPIAppToken:      strings.TrimSpace(os.Getenv("GLPI_APP_TOKEN")),
		GLPIUserToken:     strings.TrimSpace(os.Getenv("GLPI_USER_TOKEN")),
		AAPURL:            aapURL,
		AAPMCPURL:         mcpURL,
		AAPMCPToken:       envOr("AAP_MCP_TOKEN", os.Getenv("AAP_TOKEN")),
		AAPUser:           strings.TrimSpace(os.Getenv("AAP_USER")),
		AAPPassword:       os.Getenv("AAP_PASSWORD"),
		AAPVerifySSL:      strings.EqualFold(os.Getenv("AAP_VERIFY_SSL"), "true"),
		DefaultTargetHost: strings.TrimSpace(os.Getenv("DEFAULT_TARGET_HOST")),
		PollInterval:      poll,
		DashboardAddr:     envOr("DASHBOARD_ADDR", ":8090"),
		LLMBaseURL:        strings.TrimRight(llmBase, "/"),
		LLMAPIKey:         strings.TrimSpace(llmKey),
		LLMModel:          strings.TrimSpace(llmModel),
		GeminiAPIKey:      strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		GeminiModel:       strings.TrimSpace(os.Getenv("GEMINI_MODEL")),
	}
}

func loadDotEnv() {
	candidates := []string{}
	if custom := strings.TrimSpace(os.Getenv("ENV_FILE")); custom != "" {
		candidates = append(candidates, custom)
	}
	candidates = append(candidates, ".env", "/app/.env")

	for _, path := range candidates {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			idx := strings.IndexByte(line, '=')
			if idx <= 0 {
				continue
			}
			key := strings.TrimSpace(line[:idx])
			val := strings.TrimSpace(line[idx+1:])
			if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
				val = val[1 : len(val)-1]
			}
			if _, exists := os.LookupEnv(key); !exists {
				_ = os.Setenv(key, val)
			}
		}
		_ = f.Close()
		return
	}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}
