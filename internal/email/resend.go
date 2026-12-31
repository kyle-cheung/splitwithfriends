// Package email sends transactional email through Resend's HTTP API.
package email

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const sendTimeout = 10 * time.Second

// Message is a single email to one recipient.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

// Resend sends email from a fixed address.
type Resend struct {
	apiKey  string
	from    string
	baseURL string
	client  *http.Client
}

// NewResend creates a client. baseURL is normally https://api.resend.com.
func NewResend(apiKey, from, baseURL string) *Resend {
	return &Resend{apiKey: apiKey, from: from, baseURL: baseURL, client: &http.Client{Timeout: sendTimeout}}
}

// Send delivers msg to Resend, returning an error unless Resend accepted it.
func (c *Resend) Send(ctx context.Context, msg Message) error {
	payload, err := json.Marshal(map[string]any{
		"from":    c.from,
		"to":      []string{msg.To},
		"subject": msg.Subject,
		"text":    msg.Text,
		"html":    msg.HTML,
	})
	if err != nil {
		return fmt.Errorf("encode email: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/emails", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build resend request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	res, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("call resend: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}

	var failure struct {
		Name    string `json:"name"`
		Message string `json:"message"`
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	_ = json.Unmarshal(body, &failure)
	return fmt.Errorf("resend returned %d %s: %s", res.StatusCode, failure.Name, failure.Message)
}
