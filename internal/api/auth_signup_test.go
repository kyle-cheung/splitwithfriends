package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
)

var sixDigits = regexp.MustCompile(`\b\d{6}\b`)

// signupProviders stands in for Resend and Turnstile, recording what the server sends them.
type signupProviders struct {
	mu            sync.Mutex
	emails        []map[string]any
	usedTokens    map[string]bool
	emailStatus   int
	turnstileDown bool
	turnstileErr  string
	action        string
	onEmail       func()
}

func (p *signupProviders) set(f func(p *signupProviders)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(p)
}

func (p *signupProviders) emailCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.emails)
}

func (p *signupProviders) lastCode(t *testing.T) string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.emails) == 0 {
		t.Fatal("no email was sent")
	}
	codes := sixDigits.FindAllString(p.emails[len(p.emails)-1]["text"].(string), -1)
	if len(codes) != 1 {
		t.Fatalf("expected exactly one 6-digit code in the email, got %v", codes)
	}
	return codes[0]
}

func (p *signupProviders) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch r.URL.Path {
	case "/emails":
		if r.Header.Get("Authorization") != "Bearer re_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if p.emailStatus != 0 {
			w.WriteHeader(p.emailStatus)
			_, _ = w.Write([]byte(`{"name":"daily_quota_exceeded","message":"quota"}`))
			return
		}
		var msg map[string]any
		_ = json.NewDecoder(r.Body).Decode(&msg)
		p.emails = append(p.emails, msg)
		if p.onEmail != nil {
			p.onEmail()
			time.Sleep(50 * time.Millisecond) // Let the hang-up reach the client before answering.
		}
		_, _ = w.Write([]byte(`{"id":"email_1"}`))
	case "/turnstile/v0/siteverify":
		if p.turnstileDown {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		token := r.FormValue("response")
		code := p.turnstileErr
		switch {
		case code != "":
		case r.FormValue("secret") != "ts_secret":
			code = "invalid-input-secret"
		case !strings.HasPrefix(token, "good"):
			code = "invalid-input-response"
		case p.usedTokens[token]:
			code = "timeout-or-duplicate"
		}
		if code != "" {
			_, _ = fmt.Fprintf(w, `{"success":false,"error-codes":[%q]}`, code)
			return
		}
		p.usedTokens[token] = true
		_, _ = fmt.Fprintf(w, `{"success":true,"action":%q}`, cmp.Or(p.action, "signup"))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type signupEnv struct {
	*testEnv
	t         *testing.T
	providers *signupProviders
	tokens    int
}

func newSignupEnv(t *testing.T) *signupEnv {
	t.Helper()
	providers := &signupProviders{usedTokens: map[string]bool{}}
	srv := httptest.NewServer(providers)
	t.Cleanup(srv.Close)
	return &signupEnv{
		testEnv: newTestEnv(t, config.Config{
			ResendAPIKey:       "re_test",
			EmailFrom:          "Receipt Club <hello@example.com>",
			ResendBaseURL:      srv.URL,
			TurnstileSiteKey:   "ts_site",
			TurnstileSecretKey: "ts_secret",
			TurnstileBaseURL:   srv.URL,
		}),
		t:         t,
		providers: providers,
	}
}

type challenge struct {
	VerificationID string    `json:"verification_id"`
	Email          string    `json:"email"`
	ExpiresAt      time.Time `json:"expires_at"`
	ResendAt       time.Time `json:"resend_at"`
}

func (e *signupEnv) signup(overrides map[string]any) *httptest.ResponseRecorder {
	e.t.Helper()
	e.tokens++
	body := map[string]any{
		"name": "Alex", "email": "alex@example.com", "password": "password123",
		"turnstile_token": fmt.Sprintf("good-%d", e.tokens),
	}
	for k, v := range overrides {
		body[k] = v
	}
	return doJSONReq(e.t, e.handler, http.MethodPost, "/api/v1/auth/signup", body, nil)
}

func (e *signupEnv) mustSignup(overrides map[string]any) (challenge, string) {
	e.t.Helper()
	rec := e.signup(overrides)
	if rec.Code != http.StatusAccepted {
		e.t.Fatalf("signup: expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	return decodeChallenge(e.t, rec), e.providers.lastCode(e.t)
}

func (e *signupEnv) verify(id, code string) *httptest.ResponseRecorder {
	e.t.Helper()
	return doJSONReq(e.t, e.handler, http.MethodPost, "/api/v1/auth/signup/verify",
		map[string]any{"verification_id": id, "code": code}, nil)
}

func (e *signupEnv) resend(id string) *httptest.ResponseRecorder {
	e.t.Helper()
	return doJSONReq(e.t, e.handler, http.MethodPost, "/api/v1/auth/signup/resend",
		map[string]any{"verification_id": id}, nil)
}

func (e *signupEnv) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.st.DB().Exec(query, args...); err != nil {
		e.t.Fatalf("exec %q: %v", query, err)
	}
}

func (e *signupEnv) count(query string) int {
	e.t.Helper()
	var n int
	if err := e.st.DB().QueryRow(query).Scan(&n); err != nil {
		e.t.Fatalf("query %q: %v", query, err)
	}
	return n
}

func decodeChallenge(t *testing.T, rec *httptest.ResponseRecorder) challenge {
	t.Helper()
	var c challenge
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil {
		t.Fatalf("decode challenge: %v", err)
	}
	return c
}

func expectError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) ErrorEnvelope {
	t.Helper()
	env := decodeErrorEnvelope(t, rec)
	if rec.Code != status || env.Error.Code != code {
		t.Fatalf("expected %d %s, got %d: %s", status, code, rec.Code, rec.Body.String())
	}
	return env
}

func ago(d time.Duration) string {
	return time.Now().UTC().Add(-d).Format(time.RFC3339)
}

func wrongCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestSignupCodeCreatesAccountOnlyAfterVerification(t *testing.T) {
	e := newSignupEnv(t)
	rec := e.signup(map[string]any{
		"name": "Visit evil.example", "email": " Alex@Example.com ", "default_currency": "CAD",
		"payment_method": "venmo", "payment_handle": "@alex",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("signup must not start a session before the code is entered")
	}
	c := decodeChallenge(t, rec)
	if c.Email != "alex@example.com" || c.VerificationID == "" {
		t.Fatalf("unexpected challenge: %+v", c)
	}
	if d := time.Until(c.ExpiresAt); d < 9*time.Minute || d > 10*time.Minute {
		t.Fatalf("code should last 10 minutes, got %s", d)
	}
	if d := time.Until(c.ResendAt); d < 55*time.Second || d > time.Minute {
		t.Fatalf("resend should open after 60 seconds, got %s", d)
	}
	if n := e.count(`SELECT COUNT(*) FROM users`); n != 0 {
		t.Fatalf("expected no user before verification, got %d", n)
	}

	code := e.providers.lastCode(t)
	if strings.Contains(rec.Body.String(), code) {
		t.Fatal("response leaks the code")
	}
	raw, _ := json.Marshal(e.providers.emails[0])
	if strings.Contains(string(raw), "evil.example") {
		t.Fatal("email must not contain text the submitter chose")
	}
	if got := fmt.Sprint(e.providers.emails[0]["to"]); got != "[alex@example.com]" {
		t.Fatalf("unexpected recipient %s", got)
	}

	// Spaces and dashes from a paste are fine.
	rec = e.verify(c.VerificationID, " "+code[:3]+"-"+code[3:]+" ")
	if rec.Code != http.StatusCreated {
		t.Fatalf("verify: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	cookie := findCookie(rec.Result().Cookies(), SessionCookieName)
	if cookie == nil {
		t.Fatal("verify must start a session")
	}
	me := doJSONReq(t, e.handler, http.MethodGet, "/api/v1/auth/me", nil, nil, cookie)
	for _, want := range []string{`"default_currency":"CAD"`, `"payment_handle":"@alex"`, `"name":"Visit evil.example"`} {
		if !strings.Contains(me.Body.String(), want) {
			t.Fatalf("account lost signup details, missing %s in %s", want, me.Body.String())
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM users WHERE email_verified_at IS NOT NULL`); n != 1 {
		t.Fatal("email_verified_at was not recorded")
	}
	if n := e.count(`SELECT COUNT(*) FROM pending_signups`); n != 0 {
		t.Fatal("pending signup was not removed")
	}

	expectError(t, e.verify(c.VerificationID, code), http.StatusNotFound, "VERIFICATION_NOT_FOUND")
	login := doJSONReq(t, e.handler, http.MethodPost, "/api/v1/auth/login",
		map[string]any{"email": "alex@example.com", "password": "password123"}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("login after signup: %d", login.Code)
	}
}

func TestSignupCodeOnlyOpensItsOwnSignup(t *testing.T) {
	e := newSignupEnv(t)
	attacker, _ := e.mustSignup(map[string]any{"password": "attacker-password"})
	victim, victimCode := e.mustSignup(map[string]any{"password": "victim-password"})

	expectError(t, e.verify(attacker.VerificationID, victimCode), http.StatusBadRequest, "INVALID_CODE")
	if rec := e.verify(victim.VerificationID, victimCode); rec.Code != http.StatusCreated {
		t.Fatalf("victim verify: %d %s", rec.Code, rec.Body.String())
	}
	login := doJSONReq(t, e.handler, http.MethodPost, "/api/v1/auth/login",
		map[string]any{"email": "alex@example.com", "password": "attacker-password"}, nil)
	expectError(t, login, http.StatusUnauthorized, "INVALID_CREDENTIALS")
}

func TestSignupCodeAttemptsAndExpiry(t *testing.T) {
	e := newSignupEnv(t)
	c, code := e.mustSignup(nil)

	// Input that can't be a code doesn't use up a try.
	expectError(t, e.verify(c.VerificationID, "12345"), http.StatusBadRequest, "VALIDATION_ERROR")
	for remaining := 4; remaining >= 0; remaining-- {
		env := expectError(t, e.verify(c.VerificationID, wrongCode(code)), http.StatusBadRequest, "INVALID_CODE")
		if got := env.Error.Details["attempts_remaining"]; got != float64(remaining) {
			t.Fatalf("expected %d attempts remaining, got %v", remaining, got)
		}
	}
	expectError(t, e.verify(c.VerificationID, code), http.StatusGone, "CODE_EXPIRED")

	// A new code resets the tries and replaces the old one.
	e.exec(`UPDATE pending_signups SET resend_at = ?`, ago(time.Second))
	if rec := e.resend(c.VerificationID); rec.Code != http.StatusAccepted {
		t.Fatalf("resend: %d %s", rec.Code, rec.Body.String())
	}
	fresh := e.providers.lastCode(t)
	if fresh != code {
		expectError(t, e.verify(c.VerificationID, code), http.StatusBadRequest, "INVALID_CODE")
	}
	e.exec(`UPDATE pending_signups SET code_expires_at = ?`, ago(time.Second))
	expectError(t, e.verify(c.VerificationID, fresh), http.StatusGone, "CODE_EXPIRED")

	e.exec(`UPDATE pending_signups SET created_at = ?, resend_at = ?`, ago(61*time.Minute), ago(time.Minute))
	expectError(t, e.verify(c.VerificationID, fresh), http.StatusNotFound, "VERIFICATION_NOT_FOUND")
	expectError(t, e.resend(c.VerificationID), http.StatusNotFound, "VERIFICATION_NOT_FOUND")
	e.mustSignup(map[string]any{"email": "other@example.com"})
	if n := e.count(`SELECT COUNT(*) FROM pending_signups`); n != 1 {
		t.Fatalf("expired signup was not cleaned up, %d rows remain", n)
	}
}

func TestSignupCodeConcurrentRequests(t *testing.T) {
	e := newSignupEnv(t)
	run := func(id, code string, n int) map[int]int {
		var wg sync.WaitGroup
		statuses := make(chan int, n)
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				statuses <- e.verify(id, code).Code
			}()
		}
		wg.Wait()
		close(statuses)
		counts := map[int]int{}
		for s := range statuses {
			counts[s]++
		}
		return counts
	}

	c, code := e.mustSignup(nil)
	if got := run(c.VerificationID, wrongCode(code), 20); got[http.StatusBadRequest] != 5 || got[http.StatusGone] != 15 {
		t.Fatalf("expected 5 tries then expiry, got %v", got)
	}
	c, code = e.mustSignup(nil)
	if got := run(c.VerificationID, code, 10); got[http.StatusCreated] != 1 || got[http.StatusNotFound] != 9 {
		t.Fatalf("expected exactly one account, got %v", got)
	}
}

func TestSignupCodeSendLimits(t *testing.T) {
	e := newSignupEnv(t)
	c, _ := e.mustSignup(nil)

	rec := e.resend(c.VerificationID)
	expectError(t, rec, http.StatusTooManyRequests, "RESEND_TOO_SOON")
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}

	for range 4 {
		e.mustSignup(nil)
	}
	env := expectError(t, e.signup(nil), http.StatusTooManyRequests, "EMAIL_LIMIT_REACHED")
	if secs, _ := env.Error.Details["retry_after_seconds"].(float64); secs < 3500 || secs > 3600 {
		t.Fatalf("unexpected retry_after_seconds %v", env.Error.Details)
	}
	e.exec(`UPDATE pending_signups SET resend_at = ?`, ago(time.Second))
	expectError(t, e.resend(c.VerificationID), http.StatusTooManyRequests, "EMAIL_LIMIT_REACHED")
	if n := e.providers.emailCount(); n != 5 {
		t.Fatalf("expected 5 emails, sent %d", n)
	}

	// Display-name forms would reach the same inbox while dodging its limit.
	for _, email := range []string{"x<alex@example.com>", "x,alex@example.com", "\"x\"@example.com", "alex@example.com;"} {
		expectError(t, e.signup(map[string]any{"email": email}), http.StatusBadRequest, "VALIDATION_ERROR")
	}

	e.mustSignup(map[string]any{"email": "someone-else@example.com"})
	e.exec(`UPDATE signup_email_sends SET sent_at = ?`, ago(61*time.Minute))
	e.mustSignup(nil)
}

func TestSignupCodeBotCheck(t *testing.T) {
	e := newSignupEnv(t)
	expectError(t, e.signup(map[string]any{"turnstile_token": ""}), http.StatusBadRequest, "BOT_CHECK_FAILED")
	expectError(t, e.signup(map[string]any{"turnstile_token": "bad"}), http.StatusBadRequest, "BOT_CHECK_FAILED")

	// Field errors come first, so they don't burn the single-use token.
	expectError(t, e.signup(map[string]any{"turnstile_token": "good-a", "password": "x"}), http.StatusBadRequest, "VALIDATION_ERROR")
	e.mustSignup(map[string]any{"turnstile_token": "good-a"})
	expectError(t, e.signup(map[string]any{"turnstile_token": "good-a"}), http.StatusBadRequest, "BOT_CHECK_FAILED")

	// A token issued for some other form on the site doesn't count.
	e.providers.set(func(p *signupProviders) { p.action = "contact" })
	expectError(t, e.signup(nil), http.StatusBadRequest, "BOT_CHECK_FAILED")

	e.providers.set(func(p *signupProviders) { p.action, p.turnstileErr = "", "invalid-input-secret" })
	expectError(t, e.signup(nil), http.StatusServiceUnavailable, "BOT_CHECK_UNAVAILABLE")
	e.providers.set(func(p *signupProviders) { p.turnstileErr, p.turnstileDown = "", true })
	expectError(t, e.signup(nil), http.StatusServiceUnavailable, "BOT_CHECK_UNAVAILABLE")
	if n := e.providers.emailCount(); n != 1 {
		t.Fatalf("a failed bot check sent an email: %d total", n)
	}
}

func TestSignupCodeEmailFailureCanBeRetried(t *testing.T) {
	e := newSignupEnv(t)
	e.providers.set(func(p *signupProviders) { p.emailStatus = http.StatusTooManyRequests })
	for range 6 {
		expectError(t, e.signup(nil), http.StatusServiceUnavailable, "EMAIL_SEND_FAILED")
	}
	if n := e.count(`SELECT COUNT(*) FROM pending_signups`); n != 0 {
		t.Fatalf("failed signups left %d pending rows", n)
	}

	e.providers.set(func(p *signupProviders) { p.emailStatus = 0 })
	// Failed resend keeps attempt counter and leaves the old code working.
	c1, oldCode := e.mustSignup(nil)
	expectError(t, e.verify(c1.VerificationID, wrongCode(oldCode)), http.StatusBadRequest, "INVALID_CODE")
	e.exec(`UPDATE pending_signups SET resend_at = ?`, ago(time.Second))
	e.providers.set(func(p *signupProviders) { p.emailStatus = http.StatusInternalServerError })
	expectError(t, e.resend(c1.VerificationID), http.StatusServiceUnavailable, "EMAIL_SEND_FAILED")
	env := expectError(t, e.verify(c1.VerificationID, wrongCode(oldCode)), http.StatusBadRequest, "INVALID_CODE")
	if got := env.Error.Details["attempts_remaining"]; got != float64(3) {
		t.Fatalf("a failed resend must not hand back tries, got %v remaining", got)
	}
	if rec := e.verify(c1.VerificationID, oldCode); rec.Code != http.StatusCreated {
		t.Fatalf("old code stopped working: %d %s", rec.Code, rec.Body.String())
	}

	// Retrying resend once email recovers issues a working replacement code.
	e.providers.set(func(p *signupProviders) { p.emailStatus = 0 })
	c2, _ := e.mustSignup(map[string]any{"email": "retry@example.com"})
	e.exec(`UPDATE pending_signups SET resend_at = ?`, ago(time.Second))
	e.providers.set(func(p *signupProviders) { p.emailStatus = http.StatusInternalServerError })
	expectError(t, e.resend(c2.VerificationID), http.StatusServiceUnavailable, "EMAIL_SEND_FAILED")
	e.providers.set(func(p *signupProviders) { p.emailStatus = 0 })
	if rec := e.resend(c2.VerificationID); rec.Code != http.StatusAccepted {
		t.Fatalf("retry after a failed resend: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.verify(c2.VerificationID, e.providers.lastCode(t)); rec.Code != http.StatusCreated {
		t.Fatalf("verify: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSignupCodeEmailTaken(t *testing.T) {
	e := newSignupEnv(t)
	c, code := e.mustSignup(nil)
	if _, err := e.authSvc.FindOrCreateOAuthUser(t.Context(), "google", "sub-1", "alex@example.com", "Alex", ""); err != nil {
		t.Fatalf("google signup: %v", err)
	}
	expectError(t, e.verify(c.VerificationID, code), http.StatusConflict, "EMAIL_TAKEN")
	expectError(t, e.signup(nil), http.StatusConflict, "EMAIL_TAKEN")
	if n := e.count(`SELECT COUNT(*) FROM users WHERE password_hash = '' AND email_verified_at IS NOT NULL`); n != 1 {
		t.Fatal("the Google account should be the only one, unchanged and marked verified")
	}

	// Two overlapping tabs for the same email: first wins, second gets EMAIL_TAKEN.
	first, firstCode := e.mustSignup(map[string]any{"email": "tabs@example.com"})
	second, secondCode := e.mustSignup(map[string]any{"email": "tabs@example.com"})
	if rec := e.verify(first.VerificationID, firstCode); rec.Code != http.StatusCreated {
		t.Fatalf("verify first tab: %d", rec.Code)
	}
	expectError(t, e.verify(second.VerificationID, secondCode), http.StatusConflict, "EMAIL_TAKEN")
}

func TestSignupConfigurations(t *testing.T) {
	cases := []struct {
		name         string
		cfg          config.Config
		signupStatus int
		verification bool
		wantSiteKey  string
	}{
		{"nothing set", config.Config{}, http.StatusCreated, false, ""},
		{"no sender", config.Config{ResendAPIKey: "k"}, http.StatusServiceUnavailable, false, ""},
		{"no api key", config.Config{EmailFrom: "a@b.co"}, http.StatusServiceUnavailable, false, ""},
		{"turnstile only", config.Config{TurnstileSiteKey: "k", TurnstileSecretKey: "s"}, http.StatusServiceUnavailable, false, ""},
		{"half of turnstile", config.Config{ResendAPIKey: "re_test", EmailFrom: "a@b.co", TurnstileSiteKey: "k"}, http.StatusServiceUnavailable, false, ""},
		{"code without bot check", config.Config{ResendAPIKey: "re_test", EmailFrom: "a@b.co"}, http.StatusAccepted, true, ""},
		{"code with bot check", config.Config{ResendAPIKey: "re_test", EmailFrom: "a@b.co", TurnstileSiteKey: "ts_site", TurnstileSecretKey: "ts_secret"}, http.StatusAccepted, true, "ts_site"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(&signupProviders{usedTokens: map[string]bool{}})
			defer srv.Close()
			tc.cfg.ResendBaseURL, tc.cfg.TurnstileBaseURL = srv.URL, srv.URL
			env := newTestEnv(t, tc.cfg)
			if _, err := env.authSvc.CreateUser(t.Context(), "Old", "old@example.com", "password123", "", "", ""); err != nil {
				t.Fatal(err)
			}

			body := map[string]any{"name": "New", "email": "new@example.com", "password": "password123"}
			if tc.wantSiteKey != "" {
				body["turnstile_token"] = "good-config-token"
			}
			rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", body, nil)
			if rec.Code != tc.signupStatus {
				t.Fatalf("signup: expected %d, got %d: %s", tc.signupStatus, rec.Code, rec.Body.String())
			}
			if tc.signupStatus == http.StatusServiceUnavailable {
				expectError(t, rec, tc.signupStatus, "SIGNUP_UNAVAILABLE")
			}
			login := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/login",
				map[string]any{"email": "old@example.com", "password": "password123"}, nil)
			if login.Code != http.StatusOK {
				t.Fatalf("login must keep working, got %d", login.Code)
			}
			prov := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/auth/providers", nil, nil)
			provBody := prov.Body.String()
			if want := fmt.Sprintf(`"email_verification":%t`, tc.verification); !strings.Contains(provBody, want) {
				t.Fatalf("expected %s in %s", want, provBody)
			}
			if tc.wantSiteKey == "" {
				if strings.Contains(provBody, "turnstile_site_key") {
					t.Fatalf("site key should be omitted: %s", provBody)
				}
			} else if !strings.Contains(provBody, fmt.Sprintf(`"turnstile_site_key":%q`, tc.wantSiteKey)) ||
				strings.Contains(provBody, "ts_secret") || strings.Contains(provBody, "re_test") {
				t.Fatalf("unexpected providers response: %s", provBody)
			}
		})
	}
}

func TestSignupResendKeepsItsLimitWhenTheClientDisconnects(t *testing.T) {
	e := newSignupEnv(t)
	c, _ := e.mustSignup(nil)
	e.exec(`UPDATE pending_signups SET resend_at = ?`, ago(time.Second))

	// Hang up while Resend is accepting the email.
	ctx, hangUp := context.WithCancel(t.Context())
	defer hangUp()
	e.providers.set(func(p *signupProviders) { p.onEmail = hangUp })
	body := strings.NewReader(fmt.Sprintf(`{"verification_id":%q}`, c.VerificationID))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/signup/resend", body).WithContext(ctx)
	e.handler.ServeHTTP(httptest.NewRecorder(), req)

	if n := e.count(`SELECT COUNT(*) FROM signup_email_sends`); n != 2 {
		t.Fatalf("an email that went out must count, got %d of 2", n)
	}
	expectError(t, e.resend(c.VerificationID), http.StatusTooManyRequests, "RESEND_TOO_SOON")
}

func TestSignupResendAlwaysGivesAFullTenMinutes(t *testing.T) {
	e := newSignupEnv(t)
	c, _ := e.mustSignup(nil)
	e.exec(`UPDATE pending_signups SET created_at = ?, resend_at = ?`, ago(49*time.Minute), ago(time.Second))
	rec := e.resend(c.VerificationID)
	if left := time.Until(decodeChallenge(t, rec).ExpiresAt); rec.Code != http.StatusAccepted || left < 9*time.Minute {
		t.Fatalf("resend: %d, code lasts %s", rec.Code, left)
	}
	e.exec(`UPDATE pending_signups SET created_at = ?, resend_at = ?`, ago(51*time.Minute), ago(time.Second))
	expectError(t, e.resend(c.VerificationID), http.StatusNotFound, "VERIFICATION_NOT_FOUND")
}
