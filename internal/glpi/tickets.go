package glpi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type Ticket struct {
	ID           int    `json:"id"`
	Name         string `json:"name"`
	Content      string `json:"content"`
	Status       int    `json:"status"` // 1=Novo, 2=Em atendimento, 5=Solucionado, 6=Fechado
	DateCreation string `json:"date_creation"`
}

func (c *Client) ListOpenTickets(ctx context.Context) ([]Ticket, error) {
	body, code, err := c.doAuthed(ctx, http.MethodGet, "Ticket?range=0-30&sort=id&order=DESC", nil)
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("GLPI ListOpenTickets HTTP %d: %s", code, strings.TrimSpace(string(body)))
	}

	var all []Ticket
	if err := json.Unmarshal(body, &all); err != nil {
		return nil, err
	}

	var open []Ticket
	for _, t := range all {
		if t.Status == 1 || t.Status == 2 {
			open = append(open, t)
		}
	}
	return open, nil
}

func (c *Client) AddFollowup(ctx context.Context, ticketID int, content string) error {
	payload := map[string]any{
		"input": map[string]any{
			"itemtype":   "Ticket",
			"items_id":   ticketID,
			"content":    content,
			"is_private": 0,
		},
	}
	body, code, err := c.doAuthed(ctx, http.MethodPost, "ITILFollowup", payload)
	if err != nil {
		return err
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("GLPI AddFollowup HTTP %d: %s", code, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *Client) AddSolution(ctx context.Context, ticketID int, content string) error {
	payload := map[string]any{
		"input": map[string]any{
			"itemtype": "Ticket",
			"items_id": ticketID,
			"content":  content,
			"status":   3,
		},
	}
	body, code, err := c.doAuthed(ctx, http.MethodPost, "ITILSolution", payload)
	if err != nil {
		return err
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("GLPI AddSolution HTTP %d: %s", code, strings.TrimSpace(string(body)))
	}

	_, _, _ = c.doAuthed(ctx, http.MethodPut, fmt.Sprintf("Ticket/%d", ticketID), map[string]any{
		"input": map[string]any{
			"id":     ticketID,
			"status": 5,
		},
	})
	return nil
}
