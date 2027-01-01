package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

type testEnv struct {
	st      *store.Store
	authSvc *auth.Service
	mux     *http.ServeMux
	handler http.Handler
}

func newTestEnv(t *testing.T, cfg config.Config) *testEnv {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	authSvc := auth.NewService(st)
	mux := http.NewServeMux()
	h := NewAuthHandlers(authSvc, cfg)
	h.RegisterRoutes(mux, RequireAuth)

	return &testEnv{
		st:      st,
		authSvc: authSvc,
		mux:     mux,
		handler: Authenticate(authSvc, mux),
	}
}

func doJSONReq(t *testing.T, h http.Handler, method, target string, body any, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		switch v := body.(type) {
		case string:
			buf.WriteString(v)
		default:
			if err := json.NewEncoder(&buf).Encode(v); err != nil {
				t.Fatalf("encode request body: %v", err)
			}
		}
	}

	req := httptest.NewRequest(method, target, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func decodeErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder) ErrorEnvelope {
	t.Helper()
	var env ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal error envelope %q: %v", rec.Body.String(), err)
	}
	return env
}

func TestDecodeJSONAndErrorHelpers(t *testing.T) {
	// Body > 1 MB fails with ErrBodyTooLarge.
	huge := `{"data":"` + strings.Repeat("a", int(MaxJSONBodyBytes)+10) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(huge))
	var dst map[string]any
	if err := DecodeJSON(req, &dst); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("expected ErrBodyTooLarge, got %v", err)
	}

	// Trailing garbage rejected.
	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1}{"b":2}`))
	if err := DecodeJSON(req, &dst); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("expected ErrInvalidJSON on trailing data, got %v", err)
	}

	// Empty body rejected.
	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader("   "))
	if err := DecodeJSON(req, &dst); !errors.Is(err, ErrEmptyBody) {
		t.Fatalf("expected ErrEmptyBody, got %v", err)
	}
}

func TestAuthSignupLoginMeUpdateLogoutFlow(t *testing.T) {
	env := newTestEnv(t, config.Config{SecureCookies: false})

	// 1. Signup sets HttpOnly cookie (non-secure on plain HTTP) and returns user + csrf_token.
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name":           "Alice",
		"email":          "Alice@Example.com",
		"password":       "password123",
		"payment_method": "venmo",
		"payment_handle": "@alice",
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on signup, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "password_hash") {
		t.Fatalf("response must never leak password_hash: %s", rec.Body.String())
	}

	var signupResp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &signupResp); err != nil {
		t.Fatalf("unmarshal signup response: %v", err)
	}
	if signupResp.User.Email != "alice@example.com" || signupResp.CSRFToken == "" || signupResp.User.DefaultCurrency != "USD" {
		t.Fatalf("unexpected signup response: %+v", signupResp)
	}

	// Signup default_currency HTTP wiring: explicit wins over Accept-Language, Accept-Language inference, and unsupported code rejection.
	for _, tc := range []struct {
		name, email, acceptLang string
		currency                any
		wantStatus              int
		wantCurrency            string
	}{
		{"explicit wins over header", "bob@example.com", "en-CA", "inr", http.StatusCreated, "INR"},
		{"inferred from Accept-Language", "carol@example.com", "fr-CA,fr;q=0.9", nil, http.StatusCreated, "CAD"},
		{"unsupported code rejected", "bad@example.com", "en-CA", "XYZ", http.StatusBadRequest, ""},
	} {
		body := map[string]any{"name": tc.name, "email": tc.email, "password": "password123"}
		if tc.currency != nil {
			body["default_currency"] = tc.currency
		}
		headers := map[string]string{}
		if tc.acceptLang != "" {
			headers["Accept-Language"] = tc.acceptLang
		}
		curRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", body, headers)
		if curRec.Code != tc.wantStatus {
			t.Fatalf("%s: status = %d, want %d: %s", tc.name, curRec.Code, tc.wantStatus, curRec.Body.String())
		}
		if tc.wantStatus != http.StatusCreated {
			if code := decodeErrorEnvelope(t, curRec).Error.Code; code != "UNSUPPORTED_CURRENCY" {
				t.Fatalf("%s: error code = %q, want UNSUPPORTED_CURRENCY", tc.name, code)
			}
			continue
		}
		var resp struct {
			User domain.User `json:"user"`
		}
		if err := json.Unmarshal(curRec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		if resp.User.DefaultCurrency != tc.wantCurrency {
			t.Fatalf("%s: default_currency = %q, want %q", tc.name, resp.User.DefaultCurrency, tc.wantCurrency)
		}
	}

	cookie := findCookie(rec.Result().Cookies(), SessionCookieName)
	if cookie == nil || !cookie.HttpOnly || cookie.Secure {
		t.Fatalf("unexpected session cookie on plain HTTP: %+v", cookie)
	}

	// Duplicate email returns 409 EMAIL_TAKEN.
	dupRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name":     "Alice 2",
		"email":    "alice@example.com",
		"password": "password123",
	}, nil)
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate signup, got %d", dupRec.Code)
	}
	if errEnv := decodeErrorEnvelope(t, dupRec); errEnv.Error.Code != "EMAIL_TAKEN" {
		t.Fatalf("expected EMAIL_TAKEN, got %+v", errEnv)
	}

	// Secure cookie flag turns on when X-Forwarded-Proto: https.
	httpsRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    "alice@example.com",
		"password": "password123",
	}, map[string]string{"X-Forwarded-Proto": "https"})
	if httpsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on login, got %d: %s", httpsRec.Code, httpsRec.Body.String())
	}
	secureCookie := findCookie(httpsRec.Result().Cookies(), SessionCookieName)
	if secureCookie == nil || !secureCookie.HttpOnly || !secureCookie.Secure {
		t.Fatalf("expected Secure+HttpOnly cookie under X-Forwarded-Proto=https, got %+v", secureCookie)
	}

	var loginResp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	if err := json.Unmarshal(httpsRec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("unmarshal login resp: %v", err)
	}

	// Bad login returns 401 INVALID_CREDENTIALS.
	badLogin := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"email":    "alice@example.com",
		"password": "wrongpassword",
	}, nil)
	if badLogin.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on bad login, got %d", badLogin.Code)
	}
	if errEnv := decodeErrorEnvelope(t, badLogin); errEnv.Error.Code != "INVALID_CREDENTIALS" {
		t.Fatalf("expected INVALID_CREDENTIALS, got %+v", errEnv)
	}

	// GET /api/v1/auth/me unauthenticated returns 401.
	unauthMe := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/auth/me", nil, nil)
	if unauthMe.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /me, got %d", unauthMe.Code)
	}

	// GET /api/v1/auth/me with session cookie succeeds.
	meRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/auth/me", nil, nil, secureCookie)
	if meRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /me, got %d: %s", meRec.Code, meRec.Body.String())
	}

	// PATCH /api/v1/auth/me without CSRF header -> 403 CSRF_INVALID.
	noCSRFRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"name": "Alice New",
	}, nil, secureCookie)
	if noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", noCSRFRec.Code)
	}
	if errEnv := decodeErrorEnvelope(t, noCSRFRec); errEnv.Error.Code != "CSRF_INVALID" {
		t.Fatalf("expected CSRF_INVALID, got %+v", errEnv)
	}

	// PATCH /api/v1/auth/me with wrong CSRF header -> 403 CSRF_INVALID.
	badCSRFRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"name": "Alice New",
	}, map[string]string{CSRFHeaderName: "csrf_wrong"}, secureCookie)
	if badCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 with wrong CSRF token, got %d", badCSRFRec.Code)
	}

	// PATCH /api/v1/auth/me updates default_currency, preserves omitted fields, and rejects unsupported codes.
	curPatch := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"default_currency": "jpy",
	}, map[string]string{CSRFHeaderName: loginResp.CSRFToken}, secureCookie)
	if curPatch.Code != http.StatusOK {
		t.Fatalf("expected 200 patching default_currency, got %d: %s", curPatch.Code, curPatch.Body.String())
	}
	var patchResp struct {
		User domain.User `json:"user"`
	}
	if err := json.Unmarshal(curPatch.Body.Bytes(), &patchResp); err != nil {
		t.Fatalf("unmarshal PATCH /me currency: %v", err)
	}
	if patchResp.User.DefaultCurrency != "JPY" {
		t.Fatalf("patched default_currency = %q, want JPY", patchResp.User.DefaultCurrency)
	}

	// PATCH /api/v1/auth/me with valid CSRF header updates partial fields while preserving omitted ones.
	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"payment_method": "etransfer",
		"payment_handle": "alice@interac.ca",
	}, map[string]string{CSRFHeaderName: loginResp.CSRFToken}, secureCookie)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PATCH /me, got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patchResp); err != nil {
		t.Fatalf("unmarshal PATCH /me: %v", err)
	}
	if patchResp.User.Name != "Alice" || patchResp.User.PaymentMethod != "etransfer" || patchResp.User.PaymentHandle != "alice@interac.ca" || patchResp.User.DefaultCurrency != "JPY" {
		t.Fatalf("unexpected patched user: %+v", patchResp.User)
	}
	for _, bad := range []string{"XYZ", ""} {
		badRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{"default_currency": bad}, map[string]string{CSRFHeaderName: loginResp.CSRFToken}, secureCookie)
		if badRec.Code != http.StatusBadRequest || decodeErrorEnvelope(t, badRec).Error.Code != "UNSUPPORTED_CURRENCY" {
			t.Fatalf("PATCH default_currency=%q: %d %s", bad, badRec.Code, badRec.Body.String())
		}
	}

	// POST /api/v1/auth/logout deletes session and clears cookie.
	logoutRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/logout", nil, map[string]string{
		CSRFHeaderName: loginResp.CSRFToken,
	}, secureCookie)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d: %s", logoutRec.Code, logoutRec.Body.String())
	}
	cleared := findCookie(logoutRec.Result().Cookies(), SessionCookieName)
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("expected cleared session cookie on logout, got %+v", cleared)
	}

	// Subsequent /me with old cookie returns 401.
	afterLogout := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/auth/me", nil, nil, secureCookie)
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", afterLogout.Code)
	}
}

func TestSecureCookiesFromConfig(t *testing.T) {
	h := NewAuthHandlers(nil, config.Config{SecureCookies: true})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	h.setSessionCookie(rec, req, "ses_test_token", time.Now().Add(time.Hour))
	cookie := findCookie(rec.Result().Cookies(), SessionCookieName)
	if cookie == nil || !cookie.Secure || !cookie.HttpOnly {
		t.Fatalf("expected Secure+HttpOnly cookie when cfg.SecureCookies=true, got %+v", cookie)
	}
}

func TestDisablePasswordAuth(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	router := NewRouter(st, config.Config{
		AppEnv:              "test",
		DisablePasswordAuth: true,
		GoogleClientID:      "cid",
		GoogleClientSecret:  "csec",
	}, nil)

	signupRec := doJSONReq(t, router, http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name":     "Bot",
		"email":    "bot@example.com",
		"password": "password123",
	}, nil)
	if signupRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when password auth disabled, got %d: %s", signupRec.Code, signupRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, signupRec); errEnv.Error.Code != "PASSWORD_AUTH_DISABLED" {
		t.Fatalf("expected PASSWORD_AUTH_DISABLED, got %+v", errEnv)
	}
}

func TestPublicRouteIgnoresStaleSessionCookie(t *testing.T) {
	env := newTestEnv(t, config.Config{})
	env.mux.HandleFunc("GET /api/v1/join/{token}", func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFromContext(r.Context())
		WriteJSON(w, http.StatusOK, map[string]any{
			"token":         r.PathValue("token"),
			"authenticated": p != nil,
		})
	})

	staleCookie := &http.Cookie{Name: SessionCookieName, Value: "ses_stale_invalid_token"}
	rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/inv_abc", nil, nil, staleCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected public route to succeed with stale session cookie, got %d: %s", rec.Code, rec.Body.String())
	}

	// However, an invalid Bearer token must fail immediately with 401.
	badBearer := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/inv_abc", nil, map[string]string{
		"Authorization": "Bearer swf_not_valid",
	})
	if badBearer.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on invalid Bearer token, got %d", badBearer.Code)
	}
}

func TestAPITokensAndScopeEnforcement(t *testing.T) {
	env := newTestEnv(t, config.Config{})

	// Register a protected test route requiring write:expenses scope.
	env.mux.HandleFunc("POST /api/v1/test-expenses", RequireAuth(auth.ScopeWriteExpenses, func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFromContext(r.Context())
		WriteJSON(w, http.StatusCreated, map[string]any{"user_id": p.User.ID, "auth_method": p.AuthMethod})
	}))

	// Signup as Alice.
	signupRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name":     "Alice",
		"email":    "alice@example.com",
		"password": "password123",
	}, nil)
	if signupRec.Code != http.StatusCreated {
		t.Fatalf("signup failed: %d %s", signupRec.Code, signupRec.Body.String())
	}
	var signupResp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	_ = json.Unmarshal(signupRec.Body.Bytes(), &signupResp)
	cookie := findCookie(signupRec.Result().Cookies(), SessionCookieName)

	// Create a read-only API token via session + CSRF.
	createReadRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   "Read Bot",
		"scopes": []string{auth.ScopeReadGroups, auth.ScopeReadBalances},
	}, map[string]string{CSRFHeaderName: signupResp.CSRFToken}, cookie)
	if createReadRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating token, got %d: %s", createReadRec.Code, createReadRec.Body.String())
	}
	var readTokResp struct {
		Token          domain.APIToken `json:"token"`
		Plaintext      string          `json:"plaintext"`
		PlaintextToken string          `json:"plaintext_token"`
	}
	if err := json.Unmarshal(createReadRec.Body.Bytes(), &readTokResp); err != nil {
		t.Fatalf("unmarshal create token: %v", err)
	}
	if !strings.HasPrefix(readTokResp.Plaintext, "swf_") || readTokResp.Plaintext != readTokResp.PlaintextToken {
		t.Fatalf("unexpected token plaintext response: %+v", readTokResp)
	}

	// Create a write-expenses API token.
	createWriteRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   "Expense Bot",
		"scopes": []string{auth.ScopeWriteExpenses},
	}, map[string]string{CSRFHeaderName: signupResp.CSRFToken}, cookie)
	if createWriteRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating write token, got %d: %s", createWriteRec.Code, createWriteRec.Body.String())
	}
	var writeTokResp struct {
		Token     domain.APIToken `json:"token"`
		Plaintext string          `json:"plaintext"`
	}
	_ = json.Unmarshal(createWriteRec.Body.Bytes(), &writeTokResp)

	// List tokens never exposes plaintext or token_hash.
	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/tokens", nil, nil, cookie)
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing tokens, got %d", listRec.Code)
	}
	listBody := listRec.Body.String()
	if strings.Contains(listBody, readTokResp.Plaintext) || strings.Contains(listBody, writeTokResp.Plaintext) || strings.Contains(listBody, "token_hash") {
		t.Fatalf("token list leaked secret/hash: %s", listBody)
	}

	// Bearer token cannot access /api/v1/tokens management routes (session-only).
	bearerTokens := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/tokens", nil, map[string]string{
		"Authorization": "Bearer " + writeTokResp.Plaintext,
	})
	if bearerTokens.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bearer on /api/v1/tokens, got %d", bearerTokens.Code)
	}
	if errEnv := decodeErrorEnvelope(t, bearerTokens); errEnv.Error.Code != "SESSION_REQUIRED" {
		t.Fatalf("expected SESSION_REQUIRED, got %+v", errEnv)
	}

	// Read-only Bearer token lacks write:expenses scope -> 403 INSUFFICIENT_SCOPE with required_scope details.
	insufficientRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/test-expenses", nil, map[string]string{
		"Authorization": "Bearer " + readTokResp.Plaintext,
	})
	if insufficientRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on insufficient scope, got %d: %s", insufficientRec.Code, insufficientRec.Body.String())
	}
	errEnv := decodeErrorEnvelope(t, insufficientRec)
	if errEnv.Error.Code != "INSUFFICIENT_SCOPE" || errEnv.Error.Details["required_scope"] != auth.ScopeWriteExpenses {
		t.Fatalf("unexpected scope error envelope: %+v", errEnv)
	}

	// Write Bearer token succeeds without needing a CSRF token.
	allowedRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/test-expenses", nil, map[string]string{
		"Authorization": "Bearer " + writeTokResp.Plaintext,
	})
	if allowedRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 with write:expenses bearer token, got %d: %s", allowedRec.Code, allowedRec.Body.String())
	}

	// Revoke write token via session + CSRF.
	revokeRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/tokens/"+writeTokResp.Token.ID, nil, map[string]string{
		CSRFHeaderName: signupResp.CSRFToken,
	}, cookie)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("expected 200 revoking token, got %d: %s", revokeRec.Code, revokeRec.Body.String())
	}

	// Revoked Bearer token is rejected with 401 UNAUTHORIZED.
	revokedUse := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/test-expenses", nil, map[string]string{
		"Authorization": "Bearer " + writeTokResp.Plaintext,
	})
	if revokedUse.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for revoked token, got %d", revokedUse.Code)
	}

	// Revoking unknown token returns 404 NOT_FOUND.
	missingRevoke := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/tokens/tok_nonexistent", nil, map[string]string{
		CSRFHeaderName: signupResp.CSRFToken,
	}, cookie)
	if missingRevoke.Code != http.StatusNotFound {
		t.Fatalf("expected 404 revoking unknown token, got %d", missingRevoke.Code)
	}
}

func TestIdempotencyMiddleware(t *testing.T) {
	env := newTestEnv(t, config.Config{})

	var calls atomic.Int32
	var failNext atomic.Bool

	env.mux.HandleFunc("POST /api/v1/items", RequireAuth("", WithIdempotency(env.st, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if failNext.Swap(false) {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "transient failure", nil)
			return
		}
		WriteJSON(w, http.StatusCreated, map[string]any{"call": n})
	})))

	env.mux.HandleFunc("POST /api/v1/other-items", RequireAuth("", WithIdempotency(env.st, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		WriteJSON(w, http.StatusCreated, map[string]any{"other_call": n})
	})))

	// Create two users and their API tokens.
	alice, err := env.authSvc.CreateUser(t.Context(), "Alice", "alice@example.com", "password123", "", "", "")
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	aliceToken, _, err := env.authSvc.CreateAPIToken(t.Context(), alice.ID, "Alice", []string{auth.ScopeWriteExpenses})
	if err != nil {
		t.Fatalf("create alice token: %v", err)
	}

	bob, err := env.authSvc.CreateUser(t.Context(), "Bob", "bob@example.com", "password123", "", "", "")
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	bobToken, _, err := env.authSvc.CreateAPIToken(t.Context(), bob.ID, "Bob", []string{auth.ScopeWriteExpenses})
	if err != nil {
		t.Fatalf("create bob token: %v", err)
	}

	// 1. First POST executes handler and caches response.
	r1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/items", nil, map[string]string{
		"Authorization":      "Bearer " + aliceToken,
		IdempotencyKeyHeader: "key-1",
	})
	if r1.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", r1.Code)
	}
	if r1.Header().Get(IdempotentReplayHeader) != "" {
		t.Fatalf("first request must not set %s", IdempotentReplayHeader)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 call, got %d", calls.Load())
	}

	// 2. Retry with same key & path replays cached response without re-running handler.
	r2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/items", nil, map[string]string{
		"Authorization":      "Bearer " + aliceToken,
		IdempotencyKeyHeader: "key-1",
	})
	if r2.Code != http.StatusCreated {
		t.Fatalf("expected replayed 201, got %d", r2.Code)
	}
	if r2.Header().Get(IdempotentReplayHeader) != "true" {
		t.Fatalf("expected %s=true on replay, got %q", IdempotentReplayHeader, r2.Header().Get(IdempotentReplayHeader))
	}
	if r2.Body.String() != r1.Body.String() {
		t.Fatalf("replayed body mismatch: %q vs %q", r2.Body.String(), r1.Body.String())
	}
	if calls.Load() != 1 {
		t.Fatalf("handler must not execute on replay, calls=%d", calls.Load())
	}

	// 3. Same key on a different path returns 409 IDEMPOTENCY_CONFLICT.
	rConflict := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/other-items", nil, map[string]string{
		"Authorization":      "Bearer " + aliceToken,
		IdempotencyKeyHeader: "key-1",
	})
	if rConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict, got %d: %s", rConflict.Code, rConflict.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, rConflict); errEnv.Error.Code != "IDEMPOTENCY_CONFLICT" {
		t.Fatalf("expected IDEMPOTENCY_CONFLICT, got %+v", errEnv)
	}
	if calls.Load() != 1 {
		t.Fatalf("handler must not execute on conflict, calls=%d", calls.Load())
	}

	// 4. Different user with the same key executes independently.
	rBob := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/items", nil, map[string]string{
		"Authorization":      "Bearer " + bobToken,
		IdempotencyKeyHeader: "key-1",
	})
	if rBob.Code != http.StatusCreated || rBob.Header().Get(IdempotentReplayHeader) != "" {
		t.Fatalf("expected fresh 201 for Bob, got %d replay=%q", rBob.Code, rBob.Header().Get(IdempotentReplayHeader))
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls after Bob's request, got %d", calls.Load())
	}

	// 5. 5xx responses are NOT cached; subsequent retry succeeds.
	failNext.Store(true)
	rFail := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/items", nil, map[string]string{
		"Authorization":      "Bearer " + aliceToken,
		IdempotencyKeyHeader: "key-retry-500",
	})
	if rFail.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rFail.Code)
	}
	rRetry := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/items", nil, map[string]string{
		"Authorization":      "Bearer " + aliceToken,
		IdempotencyKeyHeader: "key-retry-500",
	})
	if rRetry.Code != http.StatusCreated || rRetry.Header().Get(IdempotentReplayHeader) != "" {
		t.Fatalf("expected retry after 500 to run freshly and return 201, got %d replay=%q", rRetry.Code, rRetry.Header().Get(IdempotentReplayHeader))
	}
	if calls.Load() != 4 {
		t.Fatalf("expected 4 total calls, got %d", calls.Load())
	}

	// 6. Request without Idempotency-Key runs handler every time.
	rNoKey1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/items", nil, map[string]string{
		"Authorization": "Bearer " + aliceToken,
	})
	rNoKey2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/items", nil, map[string]string{
		"Authorization": "Bearer " + aliceToken,
	})
	if rNoKey1.Code != http.StatusCreated || rNoKey2.Code != http.StatusCreated || calls.Load() != 6 {
		t.Fatalf("expected unkeyed POSTs to execute every time, calls=%d", calls.Load())
	}
}
