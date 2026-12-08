# Agente AIOps em Go — GLPI Service Desk ↔ Red Hat AAP MCP Server (`:8448`)

Agente AIOps escrito em **Go (100% biblioteca padrão, zero dependências externas)** que integra o **GLPI Service Desk** ao **MCP Server oficial do Red Hat Ansible Automation Platform (AAP)** na porta `:8448` usando o protocolo **Model Context Protocol (Streamable HTTP / JSON-RPC 2.0)**.

O agente monitora chamados abertos no GLPI, consulta o catálogo vivo de inventários e Job Templates via MCP, aplica governança baseada em **Runbooks em Markdown** (`knowledge/RUNBOOKS.md`), coleta evidências reais antes de agir, evita remediações em falsos positivos e bloqueia ações arbitrárias quando não existe playbook homologado.

---

## Arquitetura e Fluxo Operacional

O agente pode rodar unificado (`AGENT_ROLE=all`) ou desacoplado em dois papéis via API REST (`diagnoser` e `executor`):

```text
GLPI (Ticket Novo/Em Atendimento) ou POST /api/v1/diagnose
        │
        ▼
┌──────────────────────────────────────────────────────────┐
│ 1. Agente Diagnosticador                                 │
│  • Consulta hosts e Job Templates no AAP MCP (:8448)     │
│  • Lê Runbooks homologados (knowledge/RUNBOOKS.md)       │
│  • Analisa com LLM (OpenAI / Gemini) ou fallback local   │
│  • Executa JT de Diagnóstico via MCP e avalia evidência  │
│  • Gera Laudo Markdown com Problem ID (PROB-...)         │
└───────────────┬──────────────────────┬───────────────────┘
                │                      │
    Sem playbook homologado      Host já saudável (HEALTHY)
                │                      │
                ▼                      ▼
       Guardrail Ativado         Falso Positivo
     (NEEDS_HUMAN_REVIEW)    (Fecha GLPI sem alterar)
   Followup N2/SRE no GLPI
                │
    Falha crítica confirmada
                ▼
┌──────────────────────────────────────────────────────────┐
│ 2. Agente Executor MCP (POST /api/v1/execute)            │
│  • Lê o Laudo Markdown do Problem ID                     │
│  • Seleciona o JT de remediação no catálogo vivo MCP     │
│  • Lança o Job com limit restrito ao host afetado        │
│  • Acompanha execução, coleta stdout e atualiza o Laudo  │
│  • Registra ITILSolution e soluciona o chamado no GLPI   │
└──────────────────────────────────────────────────────────┘
```

### Principais Recursos

- **Protocolo MCP nativo (`:8448`)**: cliente próprio em `internal/mcp` com suporte a `initialize`, `notifications/initialized`, `tools/list`, `tools/call` (SSE e JSON) nos toolsets `inventory_management` e `job_management`.
- **Base de Conhecimento dinâmica**: lê `knowledge/RUNBOOKS.md` em tempo de execução para orientar a decisão da IA sem precisar recompilar o binário.
- **Guardrail de Produção**: nunca executa comandos ad-hoc gerados por LLM nem reaproveita Job Templates de outros domínios; incidentes não mapeados recebem status `NEEDS_HUMAN_REVIEW` e são escalados via `ITILFollowup` no GLPI.
- **Detecção de Falso Positivo**: avalia a evidência real retornada pelo Job de Diagnóstico antes de disparar a remediação.
- **Cadeia de Fallback de IA**: OpenAI / OpenAI-Compatible (ex.: Lightspeed) → Google Gemini → Motor Heurístico Local.
- **Autenticação flexível no AAP**: usa `AAP_MCP_TOKEN` diretamente ou gera token OAuth2 automaticamente via `/api/gateway/v1/tokens/` com `AAP_USER`/`AAP_PASSWORD`.
- **Dashboard Web & Inspector MCP Ao Vivo (`:8090`)**: interface embutida no binário (`go:embed`) com Server-Sent Events (SSE) mostrando timeline do agente e mensagens JSON-RPC 2.0 trocadas com o AAP MCP.

---

## Estrutura do Projeto

```text
.
├── main.go                          # Entrypoint: configuração, polling GLPI e servidor HTTP
├── Containerfile                    # Build multi-stage (golang:1.22-alpine -> UBI 9 Minimal)
├── .env.example                     # Modelo de variáveis de ambiente
├── knowledge/
│   └── RUNBOOKS.md                  # SOPs / Runbooks consultados em tempo de execução
└── internal/
    ├── config/config.go             # Carregamento de .env e variáveis de ambiente
    ├── glpi/                        # Cliente REST do GLPI (initSession, Tickets, Followup, Solution)
    ├── mcp/                         # Cliente MCP Streamable HTTP (JSON-RPC 2.0 / SSE)
    ├── brain/                       # Integração LLM (OpenAI/Gemini), heurística local e parser de relatórios
    ├── orchestrator/                # Orquestração: polling, Diagnosticador, Executor, Jobs e Token AAP
    ├── problem/store.go             # Persistência dos Laudos Markdown e JSON por Problem ID
    ├── events/hub.go                # Event bus em memória para SSE e logs estruturados
    └── dashboard/                   # Servidor HTTP, API REST e UI embutida (index.html / sobre.html)
```

---

## Configuração

Copie o arquivo de exemplo e preencha com os dados do seu ambiente:

```bash
cp .env.example .env
```

### Variáveis de Ambiente

| Variável | Obrigatória | Padrão | Descrição |
|---|---|---|---|
| `GLPI_URL` | Sim | — | URL base do GLPI (ex.: `http://127.0.0.1:8080`) |
| `GLPI_APP_TOKEN` | Sim* | — | App-Token da API REST do GLPI (*quando habilitado no GLPI) |
| `GLPI_USER_TOKEN` | Sim | — | User-Token de autenticação no GLPI |
| `AAP_URL` | Sim* | — | URL do AAP Controller/Gateway (ex.: `https://aap.localnet.local`) |
| `AAP_MCP_URL` | Não | `${AAP_URL}:8448` | Endpoint do AAP MCP Server |
| `AAP_MCP_TOKEN` | Cond. | — | Token OAuth2 Bearer do AAP (ou `AAP_TOKEN`). Se omitido, usa `AAP_USER`/`AAP_PASSWORD` |
| `AAP_USER` / `AAP_PASSWORD` | Cond. | — | Credenciais usadas para gerar token OAuth2 caso `AAP_MCP_TOKEN` não seja informado |
| `AAP_VERIFY_SSL` | Não | `false` | Defina `true` para validar certificado TLS do AAP |
| `AGENT_ROLE` | Não | `all` | Papel do processo: `all`, `diagnoser` ou `executor` |
| `AUTO_EXECUTE` | Não | `true` | Aciona o Executor automaticamente após o diagnóstico |
| `EXECUTOR_API_URL` | Não | — | URL remota do Executor quando rodando em containers separados |
| `PROBLEMS_DIR` | Não | `/var/lib/aiops-agent/problems` | Diretório onde os laudos `.md` e `.json` são gravados |
| `RUNBOOKS_FILE` | Não | `knowledge/RUNBOOKS.md` | Caminho do arquivo Markdown de Runbooks |
| `DEFAULT_TARGET_HOST` | Não | — | Host padrão caso não seja possível extrair do chamado |
| `POLL_INTERVAL` | Não | `8s` | Intervalo de polling de chamados no GLPI (mínimo `3s`) |
| `DASHBOARD_ADDR` | Não | `:8090` | Endereço/porta do Dashboard Web e API REST |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | Não | — | Provedor 1 (OpenAI ou compatível; também aceita `lightspeed_chatbot_model_*` e `OPENAI_*`) |
| `GEMINI_API_KEY` / `GEMINI_MODEL` | Não | `gemini-2.5-flash` | Provedor 2 (fallback automático via endpoint OpenAI-compatible do Gemini) |

> **Nota:** Variáveis definidas no ambiente do processo (ex.: `--env-file` no Podman/Docker) têm prioridade sobre o arquivo `.env`.

---

## Como Executar

### 1. Localmente com Go (1.22+)

```bash
go run .
```

Para compilar o binário estático:

```bash
go build -o glpi-mcp-agent .
./glpi-mcp-agent
```

### 2. Via Container (Podman ou Docker)

```bash
podman build -t glpi-mcp-agent -f Containerfile .

podman run -d --name glpi-mcp-agent \
  --env-file .env \
  -p 8090:8090 \
  -v ./problems:/var/lib/aiops-agent/problems:Z \
  glpi-mcp-agent
```

Acesse o dashboard em `http://localhost:8090` (e `/sobre` para a visão geral do projeto).

### 3. Testes Automatizados

```bash
go test ./...
```

---

## API REST e Endpoints

| Método | Endpoint | Descrição |
|---|---|---|
| `GET` | `/` | Dashboard ao vivo + Inspector MCP |
| `GET` | `/sobre` | Página sobre o projeto e arquitetura |
| `GET` | `/api/status` | Configuração ativa do agente (URLs, role, motor de IA) |
| `GET` | `/api/history` | Histórico recente de eventos em memória |
| `GET` | `/api/events` | Stream SSE (Server-Sent Events) em tempo real |
| `POST` | `/api/trigger` | Dispara varredura manual de chamados abertos no GLPI |
| `POST` | `/api/test-mcp` | Testa conexão e descoberta de hosts/JTs no AAP MCP (`:8448`) |
| `POST` | `/api/v1/diagnose` | Executa o **Agente Diagnosticador** e retorna o `problem_id` + laudo |
| `POST` | `/api/v1/execute` | Executa o **Agente Executor MCP** para um `problem_id` |
| `GET` | `/api/v1/problems` | Lista todos os laudos gerados |
| `GET` | `/api/v1/problems/{id}` | Retorna o registro JSON de um `Problem ID` |
| `GET` | `/api/v1/problems/{id}/markdown` | Retorna o Laudo Markdown bruto de um `Problem ID` |

Exemplo de chamada manual ao Diagnosticador:

```bash
curl -X POST http://localhost:8090/api/v1/diagnose \
  -H "Content-Type: application/json" \
  -d '{
    "ticket_id": 101,
    "title": "[INCIDENTE] Particao /var/log cheia no host app01.example.local",
    "content": "Alerta critico: /var/log atingiu 95% de ocupacao.",
    "auto_execute": false
  }'
```

---

## Como Adicionar Novos Casos de Uso

1. Crie o playbook de diagnóstico/remediação no Git e provisione o respectivo **Job Template** no AAP (preferencialmente via Configuration as Code). Ele será exposto automaticamente pelo AAP MCP Server em `job_templates_list`.
2. Documente os sintomas, critérios de decisão e regras de guardrail em [`knowledge/RUNBOOKS.md`](knowledge/RUNBOOKS.md). O agente carrega esse arquivo em tempo de execução sem necessidade de recompilação.

---

## Aviso de Segurança (Lab / PoC)

Este projeto foi construído como laboratório de referência para AIOps com GLPI e AAP MCP. Antes de utilizá-lo em produção, considere:

- Os endpoints HTTP do dashboard e da API REST (`:8090`) **não possuem autenticação** nativa — proteja-os atrás de um reverse proxy com autenticação/mTLS ou restrinja o acesso na rede.
- Os clientes HTTP do GLPI e dos provedores LLM atualmente utilizam `InsecureSkipVerify: true` para facilitar o uso com certificados autoassinados de laboratório.
- Nunca faça commit do arquivo `.env` com tokens ou senhas reais.

---

## Licença

Copyright (C) 2026 **Lauro de Paula Gomes** ([@laurobmb](https://github.com/laurobmb))

Este projeto está licenciado sob a **GNU General Public License v3.0 (GPL-3.0)** — veja o arquivo [LICENSE](LICENSE) para mais detalhes.

- O uso, estudo, modificação e distribuição (inclusive comercial) são permitidos, desde que:
  1. **Crédito e copyright**: seja mantida a atribuição ao criador original (**Lauro de Paula Gomes** / `https://github.com/laurobmb`) e o arquivo `LICENSE`.
  2. **Copyleft (GPLv3)**: qualquer obra derivada ou distribuição comercial baseada neste código também seja distribuída sob a licença **GPL-3.0** com o respectivo código-fonte disponível.
