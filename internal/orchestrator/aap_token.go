package orchestrator

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (o *Orchestrator) getOrRefreshAAPToken() string {
	if o.cfg.AAPMCPToken != "" {
		return o.cfg.AAPMCPToken
	}
	if o.cfg.AAPPassword == "" {
		return ""
	}
	tok, err := ensureAAPToken(o.cfg.AAPURL, o.cfg.AAPUser, o.cfg.AAPPassword, o.cfg.AAPVerifySSL)
	if err != nil {
		o.hub.Publish("error", "AAP:AUTH", "AAP ainda inacessível para gerar token OAuth2 ("+o.cfg.AAPURL+")", err.Error(), 0, nil)
		return ""
	}
	o.cfg.AAPMCPToken = tok
	o.hub.Publish("system", "AAP:AUTH", "Token OAuth2 gerado automaticamente via /api/gateway/v1/tokens/", o.cfg.AAPURL, 0, nil)
	return tok
}

func ensureAAPToken(aapURL, user, password string, verifySSL bool) (string, error) {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: !verifySSL}, //nolint:gosec
	}
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	body, _ := json.Marshal(map[string]string{
		"description": "glpi-aiops-go-mcp-agent",
		"scope":       "write",
	})
	req, err := http.NewRequest(http.MethodPost, aapURL+"/api/gateway/v1/tokens/", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(user, password)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Token == "" {
		return "", fmt.Errorf("resposta sem token válido")
	}
	return out.Token, nil
}
