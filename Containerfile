# Multi-stage Containerfile para o Agente AIOps (GLPI <-> AAP MCP Server :8448)
FROM docker.io/library/golang:1.22-alpine AS builder

WORKDIR /src
COPY go.mod ./
COPY main.go ./
COPY internal/ ./internal/

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /out/glpi-mcp-agent .

FROM registry.access.redhat.com/ubi9/ubi-minimal:latest
WORKDIR /app
COPY --from=builder /out/glpi-mcp-agent /app/glpi-mcp-agent
COPY knowledge/ /app/knowledge/
RUN chmod +x /app/glpi-mcp-agent

EXPOSE 8090
ENTRYPOINT ["/app/glpi-mcp-agent"]
