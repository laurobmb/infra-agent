# Base de Conhecimento Operacional — Runbooks AIOps (SOPs)

> Este arquivo em Markdown serve como **Manual de Operações (Standard Operating Procedures)** consultado dinamicamente pelo Agente de IA antes de tomar decisões de diagnóstico, remediação ou escalonamento via **AAP MCP Server (`:8448`)**.
>
> **Regra de Ouro (Governança):** O Agente **só** pode acionar Job Templates homologados existentes no catálogo vivo do AAP MCP. Para ensinar um novo caso de uso ao agente no futuro, basta documentar o novo Runbook aqui e provisionar o respectivo Job Template via Configuration as Code (`haproxy-http-cac`) — sem recompilar o código Go.

---

## Runbook 01 — Esgotamento de Espaço na Partição `/var/log`

- **ID do Caso:** `varlog_disk_full`
- **Sintomas / Palavras-chave:** `/var/log` cheio, `No space left on device`, ocupação de disco acima de 85–90%, falha de escrita do `rsyslog`.
- **Etapa 1 — Diagnóstico Obrigatório (via AAP MCP):**
  - Selecionar o Job Template de diagnóstico de disco `/var/log` (ex.: `AIOps - Diagnose Disk /var/log`).
  - Coletar evidência real no host (`df -h /var/log`, maiores arquivos, uso do `systemd-journald` e estado dos serviços de log).
- **Critério de Decisão Pós-Diagnóstico:**
  - Se o uso real estiver **saudável (`< 80%` / `STATUS: HEALTHY`)**: trata-se de falso positivo ou alarme já normalizado. **NÃO executar remediação**; fechar o chamado no GLPI anexando a evidência do diagnóstico.
  - Se o uso real estiver **crítico (`>= 80%` / `STATUS: CRITICAL`)**: prosseguir para a Etapa 2.
- **Etapa 2 — Remediação Homologada (via AAP MCP):**
  - Selecionar o Job Template de limpeza de `/var/log` (ex.: `AIOps - Remediate Clean /var/log`) com `limit` restrito ao host afetado.
  - Validar que o uso caiu abaixo de `80%` e registrar o comparativo Antes/Depois na solução do GLPI.

---

## Runbook 02 — Política de Guardrail para Incidentes Não Mapeados

- **ID do Caso:** `unmapped_incident`
- **Exemplos:** serviço `chronyd` (NTP) parado, falha em banco de dados (`postgresql`/`mariadb`), erro de certificado ou rede sem playbook homologado para o host alvo.
- **Regra de Segurança em Produção:**
  1. Consultar o catálogo vivo do AAP MCP (`job_templates_list`).
  2. **NUNCA** reaproveitar um Job Template de outro domínio (ex.: limpeza de `/var/log`, `httpd` ou playbooks de `Break`/`Setup`) para tentar corrigir um problema diferente.
  3. **NUNCA** executar comandos ad-hoc arbitrários gerados pela LLM.
  4. Classificar o laudo como `NEEDS_HUMAN_REVIEW`, bloquear a execução autônoma e adicionar um acompanhamento (`ITILFollowup`) no GLPI solicitando atuação de um analista N2/SRE (ou criação de novo playbook via Git + CaC).
