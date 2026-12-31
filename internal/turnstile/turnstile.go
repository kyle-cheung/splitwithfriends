// Package turnstile checks Cloudflare Turnstile tokens.
package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	verifyTimeout  = 10 * time.Second
	maxTokenLength = 2048
)

// ErrRejected means the visitor's token is missing, invalid, expired, already used, or was
// issued for a different action. Any other error means the check itself couldn't be done.
var ErrRejected = errors.New("turnstile token rejected")

// visitorErrors are the siteverify codes caused by the token rather than by our setup.
var visitorErrors = []string{"missing-input-response", "invalid-input-response", "timeout-or-duplicate"}

// Verifier checks tokens against one widget's secret key.
type Verifier struct {
	secret  string
	baseURL string
	client  *http.Client
}

// NewVerifier creates a Verifier. baseURL is normally https://challenges.cloudflare.com.
func NewVerifier(secret, baseURL string) *Verifier {
	return &Verifier{secret: secret, baseURL: baseURL, client: &http.Client{Timeout: verifyTimeout}}
}

// Verify redeems token, which must have been issued for action. Tokens work only once.
func (v *Verifier) Verify(ctx context.Context, token, action string) error {
	if token == "" || len(token) > maxTokenLength {
		return ErrRejected
	}
	form := url.Values{"secret": {v.secret}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.baseURL+"/turnstile/v0/siteverify", strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build siteverify request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("call siteverify: %w", err)
	}
	defer res.Body.Close()

	var result struct {
		Success    bool     `json:"success"`
		Action     string   `json:"action"`
		ErrorCodes []string `json:"error-codes"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&result); err != nil {
		return fmt.Errorf("decode siteverify response (status %d): %w", res.StatusCode, err)
	}
	if result.Success {
		if result.Action != action {
			return ErrRejected
		}
		return nil
	}
	for _, code := range result.ErrorCodes {
		if slices.Contains(visitorErrors, code) {
			return ErrRejected
		}
	}
	return fmt.Errorf("siteverify failed (status %d): %s", res.StatusCode, strings.Join(result.ErrorCodes, ", "))
}
