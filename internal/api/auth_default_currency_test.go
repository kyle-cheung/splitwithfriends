package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

type authUserResp struct {
	User      domain.User `json:"user"`
	CSRFToken string      `json:"csrf_token"`
}

func decodeAuthUser(t *testing.T, body []byte) authUserResp {
	t.Helper()
	var resp authUserResp
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal auth response: %v", err)
	}
	return resp
}

func TestSignupDefaultCurrency(t *testing.T) {
	tests := []struct {
		name           string
		currency       any
		acceptLanguage string
		wantStatus     int
		wantCurrency   string
	}{
		{"explicit wins over header", "inr", "en-CA", http.StatusCreated, "INR"},
		{"inferred from Accept-Language", nil, "fr-CA,fr;q=0.9", http.StatusCreated, "CAD"},
		{"no region falls back to USD", "", "en", http.StatusCreated, "USD"},
		{"no header falls back to USD", nil, "", http.StatusCreated, "USD"},
		{"unsupported code rejected", "XYZ", "en-CA", http.StatusBadRequest, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, config.Config{})
			body := map[string]any{"name": "Alice", "email": "alice@example.com", "password": "password123"}
			if tc.currency != nil {
				body["default_currency"] = tc.currency
			}
			headers := map[string]string{}
			if tc.acceptLanguage != "" {
				headers["Accept-Language"] = tc.acceptLanguage
			}
			rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", body, headers)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusCreated {
				if code := decodeErrorEnvelope(t, rec).Error.Code; code != "UNSUPPORTED_CURRENCY" {
					t.Fatalf("error code = %q, want UNSUPPORTED_CURRENCY", code)
				}
				return
			}
			if got := decodeAuthUser(t, rec.Body.Bytes()).User.DefaultCurrency; got != tc.wantCurrency {
				t.Fatalf("default_currency = %q, want %q", got, tc.wantCurrency)
			}
		})
	}
}

func TestUpdateMeDefaultCurrency(t *testing.T) {
	env := newTestEnv(t, config.Config{})
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name": "Alice", "email": "alice@example.com", "password": "password123", "default_currency": "USD",
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("signup: %d %s", rec.Code, rec.Body.String())
	}
	signup := decodeAuthUser(t, rec.Body.Bytes())
	cookie := findCookie(rec.Result().Cookies(), SessionCookieName)
	csrf := map[string]string{CSRFHeaderName: signup.CSRFToken}

	patch := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{"default_currency": "jpy"}, csrf, cookie)
	if patch.Code != http.StatusOK {
		t.Fatalf("PATCH /me: %d %s", patch.Code, patch.Body.String())
	}
	if got := decodeAuthUser(t, patch.Body.Bytes()).User.DefaultCurrency; got != "JPY" {
		t.Fatalf("patched default_currency = %q, want JPY", got)
	}

	// Omitting the field keeps it; unsupported or empty codes are rejected.
	rename := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{"name": "Alicia"}, csrf, cookie)
	if got := decodeAuthUser(t, rename.Body.Bytes()).User.DefaultCurrency; got != "JPY" {
		t.Fatalf("default_currency after rename = %q, want JPY", got)
	}
	for _, bad := range []string{"XYZ", ""} {
		badRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{"default_currency": bad}, csrf, cookie)
		if badRec.Code != http.StatusBadRequest || decodeErrorEnvelope(t, badRec).Error.Code != "UNSUPPORTED_CURRENCY" {
			t.Fatalf("PATCH default_currency=%q: %d %s", bad, badRec.Code, badRec.Body.String())
		}
	}

	me := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/auth/me", nil, nil, cookie)
	if got := decodeAuthUser(t, me.Body.Bytes()).User.DefaultCurrency; got != "JPY" {
		t.Fatalf("GET /me default_currency = %q, want JPY", got)
	}
}
