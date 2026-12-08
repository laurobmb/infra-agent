package glpi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	BaseURL      string
	AppToken     string
	UserToken    string
	SessionToken string
	HTTPClient   *http.Client
}

func NewClient(baseURL, appToken, userToken string) *Client {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
	}
	return &Client{
		BaseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		AppToken:   strings.TrimSpace(appToken),
		UserToken:  strings.TrimSpace(userToken),
		HTTPClient: &http.Client{Transport: tr, Timeout: 20 * time.Second},
	}
}

func (c *Client) apiURL(path string) string {
	path = strings.TrimLeft(path, "/")
	if strings.HasSuffix(c.BaseURL, "/apirest.php") {
		return fmt.Sprintf("%s/%s", c.BaseURL, path)
	}
	return fmt.Sprintf("%s/apirest.php/%s", c.BaseURL, path)
}

func (c *Client) InitSession(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL("initSession"), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.AppToken != "" {
		req.Header.Set("App-Token", c.AppToken)
	}
	req.Header.Set("Authorization", "user_token "+c.UserToken)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("GLPI initSession falhou: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GLPI initSession HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var data struct {
		SessionToken string `json:"session_token"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return err
	}
	if data.SessionToken == "" {
		return fmt.Errorf("GLPI initSession retornou session_token vazio")
	}
	c.SessionToken = data.SessionToken
	return nil
}

func (c *Client) ensureSession(ctx context.Context) error {
	if c.SessionToken != "" {
		return nil
	}
	return c.InitSession(ctx)
}

func (c *Client) doAuthed(ctx context.Context, method, path string, payload any) ([]byte, int, error) {
	if err := c.ensureSession(ctx); err != nil {
		return nil, 0, err
	}

	execReq := func() ([]byte, int, error) {
		var r io.Reader
		if payload != nil {
			b, err := json.Marshal(payload)
			if err != nil {
				return nil, 0, err
			}
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.apiURL(path), r)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		if c.AppToken != "" {
			req.Header.Set("App-Token", c.AppToken)
		}
		req.Header.Set("Session-Token", c.SessionToken)

		resp, err := c.HTTPClient.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return b, resp.StatusCode, err
	}

	body, code, err := execReq()
	if err != nil {
		return nil, code, err
	}
	if code == http.StatusUnauthorized {
		c.SessionToken = ""
		if err := c.InitSession(ctx); err != nil {
			return body, code, err
		}
		return execReq()
	}
	return body, code, nil
}
