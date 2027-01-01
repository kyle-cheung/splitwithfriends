package api

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func TestGoogleOAuth_ProvidersAndEndToEndFlow(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 1. When unconfigured, /providers reports google: false and /google/start returns 503.
	unconfiguredRouter := NewRouter(st, config.Config{AppEnv: "test", BaseURL: "https://app.example.com"}, nil)
	provRec := doJSONReq(t, unconfiguredRouter, http.MethodGet, "/api/v1/auth/providers", nil, nil)
	if provRec.Code != http.StatusOK {
		t.Fatalf("GET /auth/providers expected 200, got %d", provRec.Code)
	}
	var prov authProvidersResponse
	if err := json.Unmarshal(provRec.Body.Bytes(), &prov); err != nil {
		t.Fatalf("decode providers: %v", err)
	}
	if prov.Google || !prov.Password {
		t.Fatalf("expected google=false password=true, got %+v", prov)
	}

	startDisabled := doJSONReq(t, unconfiguredRouter, http.MethodGet, "/api/v1/auth/google/start", nil, nil)
	if startDisabled.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when Google OAuth unconfigured, got %d", startDisabled.Code)
	}

	// 2. Full end-to-end flow with local mock token + JWKS servers.
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		eBytes := big.NewInt(int64(privKey.PublicKey.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{
				{
					"kty": "RSA",
					"kid": "k1",
					"use": "sig",
					"alg": "RS256",
					"n":   base64.RawURLEncoding.EncodeToString(privKey.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				},
			},
		})
	}))
	t.Cleanup(jwksSrv.Close)

	var expectedNonce string
	var expectedChallenge string
	var emailVerified any = true
	mockSub := "google-user-42"
	mockEmail := "kyle@example.com"
	mockName := "Kyle Cheung"

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if auth.PKCEChallengeS256(r.FormValue("code_verifier")) != expectedChallenge {
			t.Errorf("PKCE code_verifier did not match code_challenge")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hb, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"})
		cb, _ := json.Marshal(map[string]any{
			"iss":            "https://accounts.google.com",
			"sub":            mockSub,
			"aud":            "test-google-client-id",
			"nonce":          expectedNonce,
			"exp":            time.Now().UTC().Add(10 * time.Minute).Unix(),
			"iat":            time.Now().UTC().Unix(),
			"email":          mockEmail,
			"email_verified": emailVerified,
			"name":           mockName,
		})
		input := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb)
		sum := sha256.Sum256([]byte(input))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, privKey, crypto.SHA256, sum[:])
		idToken := input + "." + base64.RawURLEncoding.EncodeToString(sig)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id_token": idToken})
	}))
	t.Cleanup(tokenSrv.Close)

	cfg := config.Config{
		AppEnv:             "test",
		BaseURL:            "https://app.example.com",
		GoogleClientID:     "test-google-client-id",
		GoogleClientSecret: "test-google-client-secret",
	}
	googleClient := auth.NewGoogleOIDCClient(cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.BaseURL+"/api/v1/auth/google/callback")
	googleClient.TokenURL = tokenSrv.URL
	googleClient.JWKSURL = jwksSrv.URL

	authSvc := auth.NewService(st)
	mux := http.NewServeMux()
	NewAuthHandlersWithGoogle(authSvc, cfg, googleClient).RegisterRoutes(mux, RequireAuth)
	handler := Authenticate(authSvc, mux)

	// Confirm /providers now reports google: true.
	provRec2 := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/providers", nil, nil)
	if err := json.Unmarshal(provRec2.Body.Bytes(), &prov); err != nil {
		t.Fatalf("decode providers2: %v", err)
	}
	if !prov.Google || !prov.Password {
		t.Fatalf("expected google=true password=true, got %+v", prov)
	}

	// Step A: Start OAuth preserving /join/<token> and carrying the detected signup currency.
	startRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/start?next=/join/secret_invite_tok&currency=gbp", nil, nil)
	if startRec.Code != http.StatusFound {
		t.Fatalf("expected 302 from /google/start, got %d: %s", startRec.Code, startRec.Body.String())
	}
	if cc := startRec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	stateCookie := findCookie(startRec.Result().Cookies(), OAuthStateCookieName)
	if stateCookie == nil || !stateCookie.HttpOnly || stateCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected HttpOnly SameSite=Lax %s cookie, got %+v", OAuthStateCookieName, stateCookie)
	}
	loc, err := url.Parse(startRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect Location: %v", err)
	}
	q := loc.Query()
	stateVal := q.Get("state")
	expectedNonce = q.Get("nonce")
	expectedChallenge = q.Get("code_challenge")
	if stateVal == "" || expectedNonce == "" || expectedChallenge == "" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("missing OIDC/PKCE params in redirect: %s", loc.String())
	}

	// Step B: Callback for brand-new account redirects to /join/secret_invite_tok?welcome=1 with swf_session cookie.
	cbRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/callback?code=valid-code&state="+url.QueryEscape(stateVal), nil, nil, stateCookie)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("expected 302 from callback, got %d: %s", cbRec.Code, cbRec.Body.String())
	}
	if gotLoc := cbRec.Header().Get("Location"); gotLoc != "/join/secret_invite_tok?welcome=1" {
		t.Fatalf("expected redirect to /join/secret_invite_tok?welcome=1, got %q", gotLoc)
	}
	sessionCookie := findCookie(cbRec.Result().Cookies(), SessionCookieName)
	if sessionCookie == nil || sessionCookie.Value == "" || !sessionCookie.HttpOnly {
		t.Fatalf("expected valid HttpOnly swf_session cookie, got %+v", sessionCookie)
	}
	clearedState := findCookie(cbRec.Result().Cookies(), OAuthStateCookieName)
	if clearedState == nil || clearedState.MaxAge != -1 {
		t.Fatalf("expected %s cookie to be cleared on callback, got %+v", OAuthStateCookieName, clearedState)
	}

	// Step C: Verify minted session works on GET /api/v1/auth/me.
	meRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/me", nil, nil, sessionCookie)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /auth/me with OAuth session failed (%d): %s", meRec.Code, meRec.Body.String())
	}
	var meResp authSessionResponse
	if err := json.Unmarshal(meRec.Body.Bytes(), &meResp); err != nil {
		t.Fatalf("decode /auth/me: %v", err)
	}
	if meResp.User == nil || meResp.User.Email != "kyle@example.com" || meResp.CSRFToken == "" {
		t.Fatalf("unexpected /auth/me response: %+v", meResp)
	}
	if meResp.User.DefaultCurrency != "GBP" {
		t.Fatalf("expected new Google user default_currency GBP from start ?currency=, got %q", meResp.User.DefaultCurrency)
	}

	// Step D: Returning Google sign-in does NOT append ?welcome=1.
	startRec2 := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/start?next=/e/share_abc", nil, nil)
	stateCookie2 := findCookie(startRec2.Result().Cookies(), OAuthStateCookieName)
	loc2, _ := url.Parse(startRec2.Header().Get("Location"))
	stateVal2 := loc2.Query().Get("state")
	expectedNonce = loc2.Query().Get("nonce")
	expectedChallenge = loc2.Query().Get("code_challenge")

	cbRec2 := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/callback?code=valid-code-2&state="+url.QueryEscape(stateVal2), nil, nil, stateCookie2)
	if gotLoc := cbRec2.Header().Get("Location"); gotLoc != "/e/share_abc" {
		t.Fatalf("expected returning sign-in redirect to /e/share_abc (without welcome=1), got %q", gotLoc)
	}

	// Step E: User cancels Google consent -> redirects cleanly with auth_error=google_cancelled.
	startRec3 := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/start?next=/join/abc", nil, nil)
	stateCookie3 := findCookie(startRec3.Result().Cookies(), OAuthStateCookieName)
	cancelRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/callback?error=access_denied", nil, nil, stateCookie3)
	if gotLoc := cancelRec.Header().Get("Location"); gotLoc != "/join/abc?auth_error=google_cancelled" {
		t.Fatalf("expected cancel redirect to /join/abc?auth_error=google_cancelled, got %q", gotLoc)
	}

	// Step F: Tampered state cookie or mismatched state param -> redirects with auth_error=google_state_expired.
	tampered := &http.Cookie{Name: OAuthStateCookieName, Value: stateCookie3.Value + "tampered"}
	tamperedRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/callback?code=x&state=y", nil, nil, tampered)
	if gotLoc := tamperedRec.Header().Get("Location"); gotLoc != "/?auth_error=google_state_expired" {
		t.Fatalf("expected tampered state redirect to /?auth_error=google_state_expired, got %q", gotLoc)
	}

	// Step G: Unverified email rejected cleanly with auth_error=google_email_unverified.
	emailVerified = false
	startRec4 := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/start?next=/", nil, nil)
	stateCookie4 := findCookie(startRec4.Result().Cookies(), OAuthStateCookieName)
	loc4, _ := url.Parse(startRec4.Header().Get("Location"))
	expectedNonce = loc4.Query().Get("nonce")
	expectedChallenge = loc4.Query().Get("code_challenge")
	unverifiedRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/callback?code=c&state="+url.QueryEscape(loc4.Query().Get("state")), nil, nil, stateCookie4)
	if gotLoc := unverifiedRec.Header().Get("Location"); gotLoc != "/?auth_error=google_email_unverified" {
		t.Fatalf("expected unverified email redirect, got %q", gotLoc)
	}

	// Step H: First-time Google link to an existing password account redirects with ?linked=1.
	emailVerified = true
	if _, err := authSvc.CreateUser(context.Background(), "Pre Existing", "pre@example.com", "secret123", "venmo", "@pre", ""); err != nil {
		t.Fatalf("create pre-existing password user: %v", err)
	}
	mockSub = "google-user-pre-99"
	mockEmail = "pre@example.com"
	mockName = "Pre Real Owner"
	startRec5 := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/start?next=/", nil, nil)
	stateCookie5 := findCookie(startRec5.Result().Cookies(), OAuthStateCookieName)
	loc5, _ := url.Parse(startRec5.Header().Get("Location"))
	expectedNonce = loc5.Query().Get("nonce")
	expectedChallenge = loc5.Query().Get("code_challenge")
	linkedRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/callback?code=c5&state="+url.QueryEscape(loc5.Query().Get("state")), nil, nil, stateCookie5)
	if gotLoc := linkedRec.Header().Get("Location"); gotLoc != "/?linked=1" {
		t.Fatalf("expected first-link redirect to /?linked=1, got %q", gotLoc)
	}

	// Step I: Conflicting Google subject for an already-linked email redirects with ?auth_error=google_account_conflict.
	mockSub = "google-user-attacker-999"
	startRec6 := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/start?next=/", nil, nil)
	stateCookie6 := findCookie(startRec6.Result().Cookies(), OAuthStateCookieName)
	loc6, _ := url.Parse(startRec6.Header().Get("Location"))
	expectedNonce = loc6.Query().Get("nonce")
	expectedChallenge = loc6.Query().Get("code_challenge")
	conflictRec := doJSONReq(t, handler, http.MethodGet, "/api/v1/auth/google/callback?code=c6&state="+url.QueryEscape(loc6.Query().Get("state")), nil, nil, stateCookie6)
	if gotLoc := conflictRec.Header().Get("Location"); gotLoc != "/?auth_error=google_account_conflict" {
		t.Fatalf("expected conflict redirect to /?auth_error=google_account_conflict, got %q", gotLoc)
	}
}

func TestGoogleOAuth_SanitizeNextPathPreventsOpenRedirects(t *testing.T) {
	cases := map[string]string{
		"":                           "/",
		"/":                          "/",
		"/join/abc123":               "/join/abc123",
		"/join/tok_123?tab=1":        "/join/tok_123?tab=1",
		"/e/share_xyz":               "/e/share_xyz",
		"/claim/share_xyz":           "/claim/share_xyz",
		"https://evil.com/phish":     "/",
		"http://evil.com":            "/",
		"//evil.com/phish":           "/",
		"/\\evil.com":                "/",
		"/%5cevil.com":               "/",
		"/%5C/evil.com":              "/",
		"/%2f/evil.com":              "/",
		"/join/tok\\evil":            "/",
		"/api/v1/auth/logout":        "/",
		"/API/v1/auth/google":        "/",
		"javascript:alert(1)":        "/",
		"/join/tok\r\nSet-Cookie":    "/",
		"/join/abc%0aSet-Cookie:x=1": "/",
	}
	for input, want := range cases {
		if got := sanitizeNextPath(input); got != want {
			t.Errorf("sanitizeNextPath(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestGoogleOAuth_AccessLogsNeverLeakQuerySecrets(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	router := NewRouter(st, config.Config{
		AppEnv:             "test",
		BaseURL:            "https://app.example.com",
		GoogleClientID:     "cid",
		GoogleClientSecret: "csecret",
	}, nil)

	_ = doJSONReq(t, router, http.MethodGet, "/api/v1/auth/google/start?next=/join/SUPER_SECRET_INVITE", nil, map[string]string{
		"X-Forwarded-For": "198.51.100.80",
	})
	_ = doJSONReq(t, router, http.MethodGet, "/api/v1/auth/google/callback?code=SUPER_SECRET_CODE&state=SUPER_SECRET_STATE", nil, map[string]string{
		"X-Forwarded-For": "198.51.100.80",
	})

	logged := logBuf.String()
	for _, secret := range []string{"SUPER_SECRET_INVITE", "SUPER_SECRET_CODE", "SUPER_SECRET_STATE"} {
		if strings.Contains(logged, secret) {
			t.Fatalf("access logs leaked secret %q: %s", secret, logged)
		}
	}
}
