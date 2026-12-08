# Multi-stage Containerfile para o Agente AIOps (GLPI <-> AAP MCP Server :8448)
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.22-alpine AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64

WORKDIR /src
COPY go.mod ./
COPY main.go ./
COPY internal/ ./internal/

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/glpi-mcp-agent .

FROM registry.access.redhat.com/ubi9/ubi-minimal:latest

LABEL org.opencontainers.image.source="https://github.com/laurobmb/infra-agent" \
      org.opencontainers.image.description="Agente AIOps em Go integrando GLPI Service Desk ao Red Hat AAP MCP Server (:8448)" \
      org.opencontainers.image.licenses="GPL-3.0-or-later"

WORKDIR /app
COPY --from=builder /out/glpi-mcp-agent /app/glpi-mcp-agent
COPY knowledge/ /app/knowledge/
RUN chmod +x /app/glpi-mcp-agent

EXPOSE 8090
ENTRYPOINT ["/app/glpi-mcp-agent"]
