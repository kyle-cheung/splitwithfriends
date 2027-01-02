package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func TestSecurityHardening_PatchAuthMeRequiresSession(t *testing.T) {
	env := newTestEnv(t, config.Config{})

	// Signup Alice via session.
	signupRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name":           "Alice",
		"email":          "alice@example.com",
		"password":       "password123",
		"payment_method": "venmo",
		"payment_handle": "@alice-original",
	}, nil)
	if signupRec.Code != http.StatusCreated {
		t.Fatalf("signup failed (%d): %s", signupRec.Code, signupRec.Body.String())
	}
	var signupResp struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(signupRec.Body.Bytes(), &signupResp); err != nil {
		t.Fatalf("unmarshal signup: %v", err)
	}

	// Mint a Bearer token with EVERY scope.
	fullToken, _, err := env.authSvc.CreateAPIToken(context.Background(), signupResp.User.ID, "All Scopes", auth.AllScopes)
	if err != nil {
		t.Fatalf("create api token: %v", err)
	}

	// Bearer token MUST be rejected with 403 SESSION_REQUIRED on PATCH /api/v1/auth/me.
	rec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"payment_method": "cashapp",
		"payment_handle": "$attacker",
	}, map[string]string{
		"Authorization": "Bearer " + fullToken,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Bearer PATCH /auth/me, got %d: %s", rec.Code, rec.Body.String())
	}
	if envErr := decodeErrorEnvelope(t, rec); envErr.Error.Code != "SESSION_REQUIRED" {
		t.Fatalf("expected SESSION_REQUIRED, got %+v", envErr)
	}

	// Verify profile was NOT modified.
	user, err := env.authSvc.GetUserByID(context.Background(), signupResp.User.ID)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if user.PaymentMethod != "venmo" || user.PaymentHandle != "@alice-original" {
		t.Fatalf("Bearer request modified user payout profile: %+v", user)
	}
}

func TestSecurityHardening_InviteTokenNeverLeakedAndJoinRequiresSession(t *testing.T) {
	env := newGroupTestEnv(t, config.Config{BaseURL: "https://split.example.com"})
	alice := env.registerUser(t, "Alice", "alice@example.com", "venmo", "@alice")
	bob := env.registerUser(t, "Bob", "bob@example.com", "zelle", "bob@example.com")

	readGroupsTok, _, err := env.authSvc.CreateAPIToken(context.Background(), alice.user.ID, "read-groups", []string{auth.ScopeReadGroups})
	if err != nil {
		t.Fatalf("create read:groups token: %v", err)
	}
	manageGroupsTok, _, err := env.authSvc.CreateAPIToken(context.Background(), alice.user.ID, "manage-groups", []string{auth.ScopeManageGroups})
	if err != nil {
		t.Fatalf("create manage:groups token: %v", err)
	}
	bobFullTok, _, err := env.authSvc.CreateAPIToken(context.Background(), bob.user.ID, "bob-all", auth.AllScopes)
	if err != nil {
		t.Fatalf("create bob full token: %v", err)
	}

	// Create group via session.
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Secret Trip",
		"default_currency": "USD",
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var created groupDTO
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal group: %v", err)
	}

	// Fetch actual invite token via session on GET /invites.
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+created.ID+"/invites", nil, nil, alice.cookie)
	if invRec.Code != http.StatusOK {
		t.Fatalf("session GET /invites failed (%d): %s", invRec.Code, invRec.Body.String())
	}
	var inv inviteResponse
	if err := json.Unmarshal(invRec.Body.Bytes(), &inv); err != nil {
		t.Fatalf("unmarshal invite: %v", err)
	}
	if inv.InviteToken == "" {
		t.Fatalf("expected non-empty invite token from GET /invites")
	}

	// Assert POST /groups, GET /groups, GET /groups/{id}, PATCH /groups/{id} NEVER leak invite_token.
	assertNoInviteToken := func(label string, body string) {
		t.Helper()
		if strings.Contains(body, "invite_token") || strings.Contains(body, inv.InviteToken) {
			t.Fatalf("%s leaked invite_token: %s", label, body)
		}
	}
	assertNoInviteToken("POST /groups", createRec.Body.String())

	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups", nil, map[string]string{
		"Authorization": "Bearer " + readGroupsTok,
	})
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /groups with read:groups failed (%d)", listRec.Code)
	}
	assertNoInviteToken("GET /groups (Bearer read:groups)", listRec.Body.String())

	getRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+created.ID, nil, map[string]string{
		"Authorization": "Bearer " + readGroupsTok,
	})
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /groups/{id} with read:groups failed (%d)", getRec.Code)
	}
	assertNoInviteToken("GET /groups/{id} (Bearer read:groups)", getRec.Body.String())

	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+created.ID, map[string]any{
		"name": "Secret Trip Updated",
	}, map[string]string{
		"Authorization": "Bearer " + manageGroupsTok,
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH /groups/{id} failed (%d): %s", patchRec.Code, patchRec.Body.String())
	}
	assertNoInviteToken("PATCH /groups/{id} (Bearer manage:groups)", patchRec.Body.String())

	// Bearer token (even with all scopes!) MUST be blocked on POST /api/v1/join/{token}.
	bearerJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"add_to_historical_equal_expenses": true,
	}, map[string]string{
		"Authorization": "Bearer " + bobFullTok,
	})
	if bearerJoinRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Bearer POST /join/{token}, got %d: %s", bearerJoinRec.Code, bearerJoinRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, bearerJoinRec); errEnv.Error.Code != "SESSION_REQUIRED" {
		t.Fatalf("expected SESSION_REQUIRED on Bearer POST /join, got %+v", errEnv)
	}

	// Confirm Bob was NOT added to the group.
	if _, err := env.st.GetMemberByUserID(context.Background(), created.ID, bob.user.ID); err == nil {
		t.Fatalf("Bearer POST /join unexpectedly added Bob to group")
	}

	// Browser session + CSRF join succeeds and still does not leak invite_token in group DTO.
	sessionJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{}, bob.headers(), bob.cookie)
	if sessionJoinRec.Code != http.StatusOK {
		t.Fatalf("session POST /join failed (%d): %s", sessionJoinRec.Code, sessionJoinRec.Body.String())
	}
	assertNoInviteToken("POST /join/{token} response", sessionJoinRec.Body.String())
}

func TestSecurityHardening_IdempotencyReplayChecksCurrentMembership(t *testing.T) {
	env := newGroupTestEnv(t, config.Config{BaseURL: "https://split.example.com"})
	NewExpenseHandlers(env.st).RegisterRoutes(env.mux)

	alice := env.registerUser(t, "Alice", "alice@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob@example.com", "", "")

	// Alice creates a group and gets invite token.
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Idempotency Auth Group",
		"default_currency": "USD",
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var grp groupDTO
	_ = json.Unmarshal(createRec.Body.Bytes(), &grp)

	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, nil, alice.cookie)
	var inv inviteResponse
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)

	// Bob joins the group.
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{}, bob.headers(), bob.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}
	var joined joinGroupResponse
	_ = json.Unmarshal(joinRec.Body.Bytes(), &joined)
	bobMemberID := joined.Member.ID

	// While a member, Bob performs idempotent POSTs on /invites/rotate and /members.
	rot1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/invites/rotate", nil, bob.headers(map[string]string{
		IdempotencyKeyHeader: "bob-rotate-key",
	}), bob.cookie)
	if rot1.Code != http.StatusOK {
		t.Fatalf("bob rotate failed (%d): %s", rot1.Code, rot1.Body.String())
	}
	var rotResp inviteResponse
	_ = json.Unmarshal(rot1.Body.Bytes(), &rotResp)

	addMem1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/members", map[string]any{
		"display_name": "Guest",
	}, bob.headers(map[string]string{
		IdempotencyKeyHeader: "bob-member-key",
	}), bob.cookie)
	if addMem1.Code != http.StatusCreated {
		t.Fatalf("bob add member failed (%d): %s", addMem1.Code, addMem1.Body.String())
	}

	// Verify replay works while Bob is still a member.
	rotReplayWhileMember := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/invites/rotate", nil, bob.headers(map[string]string{
		IdempotencyKeyHeader: "bob-rotate-key",
	}), bob.cookie)
	if rotReplayWhileMember.Code != http.StatusOK || rotReplayWhileMember.Header().Get(IdempotentReplayHeader) != "true" {
		t.Fatalf("expected 200 replay while member, got %d replay=%q", rotReplayWhileMember.Code, rotReplayWhileMember.Header().Get(IdempotentReplayHeader))
	}

	// Alice removes Bob from the group.
	delBob := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/groups/"+grp.ID+"/members/"+bobMemberID, nil, alice.headers(), alice.cookie)
	if delBob.Code != http.StatusNoContent {
		t.Fatalf("remove bob failed (%d): %s", delBob.Code, delBob.Body.String())
	}

	// Bob attempts to replay cached /invites/rotate -> MUST be 403 FORBIDDEN and NOT leak cached token!
	rotReplayRemoved := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/invites/rotate", nil, bob.headers(map[string]string{
		IdempotencyKeyHeader: "bob-rotate-key",
	}), bob.cookie)
	if rotReplayRemoved.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on removed member idempotency replay (/invites/rotate), got %d: %s", rotReplayRemoved.Code, rotReplayRemoved.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, rotReplayRemoved); errEnv.Error.Code != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN error code, got %+v", errEnv)
	}
	if rotReplayRemoved.Header().Get(IdempotentReplayHeader) != "" {
		t.Fatalf("removed member must not get %s header", IdempotentReplayHeader)
	}
	if strings.Contains(rotReplayRemoved.Body.String(), rotResp.InviteToken) {
		t.Fatalf("removed member replay leaked cached invite token")
	}

	// Bob attempts to replay cached /members -> MUST be 403 FORBIDDEN!
	memReplayRemoved := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/members", map[string]any{
		"display_name": "Guest",
	}, bob.headers(map[string]string{
		IdempotencyKeyHeader: "bob-member-key",
	}), bob.cookie)
	if memReplayRemoved.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on removed member idempotency replay (/members), got %d: %s", memReplayRemoved.Code, memReplayRemoved.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, memReplayRemoved); errEnv.Error.Code != "FORBIDDEN" {
		t.Fatalf("expected FORBIDDEN error code, got %+v", errEnv)
	}

	// Also verify /expenses idempotency replay is blocked if a cached entry exists for a removed member.
	_, err := env.st.DB().Exec(
		`INSERT INTO idempotency_keys (key, user_id, method, path, response_code, response_body)
		 VALUES (?, ?, 'POST', ?, 201, '{"id":"exp_cached"}')`,
		"bob-expense-key",
		bob.user.ID,
		"/api/v1/groups/"+grp.ID+"/expenses",
	)
	if err != nil {
		t.Fatalf("seed cached expense idempotency key: %v", err)
	}
	expReplayRemoved := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{}, bob.headers(map[string]string{
		IdempotencyKeyHeader: "bob-expense-key",
	}), bob.cookie)
	if expReplayRemoved.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on removed member idempotency replay (/expenses), got %d: %s", expReplayRemoved.Code, expReplayRemoved.Body.String())
	}
	if strings.Contains(expReplayRemoved.Body.String(), "exp_cached") {
		t.Fatalf("removed member replay leaked cached expense response")
	}
}

func TestSecurityHardening_RateLimiterTightLimitsAndCleanup(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	authLim := newIPRateLimiter(0.5, 2) // 0.5 req/sec, burst 2
	authLim.nowFunc = func() time.Time { return now }
	authLim.ttl = 5 * time.Minute
	authLim.cleanupInterval = 1 * time.Minute
	authLim.maxBuckets = 3

	joinLim := newIPRateLimiter(0.5, 1) // burst 1
	joinLim.nowFunc = func() time.Time { return now }

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	handler := routeRateLimitMiddleware(authLim, joinLim, okHandler)

	// 1. Auth endpoint allows burst=2 for IP1, then returns 429 RATE_LIMITED + Retry-After.
	for i := 0; i < 2; i++ {
		rec := doJSONReq(t, handler, http.MethodPost, "/api/v1/auth/login", nil, map[string]string{
			"X-Forwarded-For": "203.0.113.10, 10.0.0.1",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d expected 200, got %d", i+1, rec.Code)
		}
	}

	blocked := doJSONReq(t, handler, http.MethodPost, "/api/v1/auth/login", nil, map[string]string{
		"X-Forwarded-For": "203.0.113.10, 10.0.0.1",
	})
	if blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 RATE_LIMITED, got %d: %s", blocked.Code, blocked.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, blocked); errEnv.Error.Code != "RATE_LIMITED" {
		t.Fatalf("expected RATE_LIMITED code, got %+v", errEnv)
	}
	retryAfter, err := strconv.Atoi(blocked.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Fatalf("expected positive numeric Retry-After header, got %q", blocked.Header().Get("Retry-After"))
	}

	// 2. Different IP is NOT affected by IP1's exhaustion.
	otherIP := doJSONReq(t, handler, http.MethodPost, "/api/v1/auth/signup", nil, map[string]string{
		"X-Forwarded-For": "203.0.113.20",
	})
	if otherIP.Code != http.StatusOK {
		t.Fatalf("expected 200 for separate IP, got %d", otherIP.Code)
	}

	// 3. Join endpoint enforces its own limiter.
	j1 := doJSONReq(t, handler, http.MethodGet, "/api/v1/join/tok_abc", nil, map[string]string{
		"X-Forwarded-For": "203.0.113.10",
	})
	if j1.Code != http.StatusOK {
		t.Fatalf("expected 200 for first join request, got %d", j1.Code)
	}
	j2 := doJSONReq(t, handler, http.MethodPost, "/api/v1/join/tok_abc", nil, map[string]string{
		"X-Forwarded-For": "203.0.113.10",
	})
	if j2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on join burst exhaustion, got %d", j2.Code)
	}
	if errEnv := decodeErrorEnvelope(t, j2); errEnv.Error.Code != "RATE_LIMITED" {
		t.Fatalf("expected RATE_LIMITED on join, got %+v", errEnv)
	}

	// 4. Non-auth / non-join routes are unaffected.
	nonLimited := doJSONReq(t, handler, http.MethodGet, "/api/v1/groups", nil, map[string]string{
		"X-Forwarded-For": "203.0.113.10",
	})
	if nonLimited.Code != http.StatusOK {
		t.Fatalf("expected 200 on non-rate-limited route, got %d", nonLimited.Code)
	}

	// 4b. Signup verification/resend and OAuth start routes share the auth rate limiter.
	for _, tc := range []struct {
		method, path, ip string
	}{
		{http.MethodPost, "/api/v1/auth/signup/verify", "203.0.113.31"},
		{http.MethodPost, "/api/v1/auth/signup/resend", "203.0.113.32"},
		{http.MethodGet, "/api/v1/auth/google/start", "203.0.113.33"},
	} {
		for i := 0; i < 2; i++ {
			if rec := doJSONReq(t, handler, tc.method, tc.path, nil, map[string]string{"X-Forwarded-For": tc.ip}); rec.Code != http.StatusOK {
				t.Fatalf("%s %s attempt %d expected 200, got %d", tc.method, tc.path, i+1, rec.Code)
			}
		}
		if rec := doJSONReq(t, handler, tc.method, tc.path, nil, map[string]string{"X-Forwarded-For": tc.ip}); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("%s %s expected 429 RATE_LIMITED after burst, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 5. Advancing time refills tokens for IP1.
	now = now.Add(3 * time.Second)
	refilled := doJSONReq(t, handler, http.MethodPost, "/api/v1/auth/login", nil, map[string]string{
		"X-Forwarded-For": "203.0.113.10",
	})
	if refilled.Code != http.StatusOK {
		t.Fatalf("expected 200 after token refill, got %d", refilled.Code)
	}

	// 6. Memory cap & TTL cleanup keep bucket map bounded.
	for _, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3", "198.51.100.4"} {
		_ = doJSONReq(t, handler, http.MethodPost, "/api/v1/auth/register", nil, map[string]string{
			"X-Forwarded-For": ip,
		})
	}
	authLim.mu.Lock()
	countBeforeTTL := len(authLim.buckets)
	authLim.mu.Unlock()
	if countBeforeTTL > authLim.maxBuckets {
		t.Fatalf("bucket count %d exceeded maxBuckets %d", countBeforeTTL, authLim.maxBuckets)
	}

	now = now.Add(10 * time.Minute)
	_ = doJSONReq(t, handler, http.MethodPost, "/api/v1/auth/login", nil, map[string]string{
		"X-Forwarded-For": "198.51.100.99",
	})
	authLim.mu.Lock()
	countAfterTTL := len(authLim.buckets)
	authLim.mu.Unlock()
	if countAfterTTL != 1 {
		t.Fatalf("expected stale buckets evicted leaving 1 active IP, got %d", countAfterTTL)
	}
}

func TestSecurityHardening_RouterRateLimitAndSecurityHeaders(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	distFS := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><html><body>SPA</body></html>")},
	}
	router := NewRouter(st, config.Config{AppEnv: "test"}, distFS)

	assertSecurityHeaders := func(label string, h http.Header) {
		t.Helper()
		if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s: X-Content-Type-Options = %q, want nosniff", label, got)
		}
		if got := h.Get("X-Frame-Options"); got != "DENY" {
			t.Fatalf("%s: X-Frame-Options = %q, want DENY", label, got)
		}
		if got := h.Get("Referrer-Policy"); got != "no-referrer" {
			t.Fatalf("%s: Referrer-Policy = %q, want no-referrer", label, got)
		}
		if got := h.Get("Content-Security-Policy"); got != contentSecurityPolicy {
			t.Fatalf("%s: Content-Security-Policy = %q, want %q", label, got, contentSecurityPolicy)
		}
	}

	// Verify headers on /healthz, unauthenticated API route, and SPA route.
	healthRec := doJSONReq(t, router, http.MethodGet, "/healthz", nil, nil)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("GET /healthz failed: %d", healthRec.Code)
	}
	assertSecurityHeaders("GET /healthz", healthRec.Header())

	unauthRec := doJSONReq(t, router, http.MethodGet, "/api/v1/auth/me", nil, nil)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/auth/me expected 401, got %d", unauthRec.Code)
	}
	assertSecurityHeaders("GET /api/v1/auth/me", unauthRec.Header())

	spaRec := doJSONReq(t, router, http.MethodGet, "/", nil, nil)
	if spaRec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", spaRec.Code)
	}
	assertSecurityHeaders("GET /", spaRec.Header())

	// Verify router rate-limits /api/v1/join/{token} after burst and still attaches security headers.
	var got429 *httptest.ResponseRecorder
	for i := 0; i < defaultJoinRateBurst+5; i++ {
		rec := doJSONReq(t, router, http.MethodGet, "/api/v1/join/nonexistent_token", nil, map[string]string{
			"X-Forwarded-For": "198.51.100.77",
		})
		if rec.Code == http.StatusTooManyRequests {
			got429 = rec
			break
		}
	}
	if got429 == nil {
		t.Fatalf("expected /api/v1/join/ to trigger 429 after burst %d", defaultJoinRateBurst)
	}
	if errEnv := decodeErrorEnvelope(t, got429); errEnv.Error.Code != "RATE_LIMITED" {
		t.Fatalf("expected RATE_LIMITED on router 429, got %+v", errEnv)
	}
	if got429.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}
	assertSecurityHeaders("429 /api/v1/join", got429.Header())

	// Policy invariants on CSP: no wildcards, broad schemes, or unsafe inline/eval on sensitive directives.
	directives := make(map[string][]string)
	for _, raw := range strings.Split(spaRec.Header().Get("Content-Security-Policy"), ";") {
		if fields := strings.Fields(strings.TrimSpace(raw)); len(fields) > 0 {
			directives[strings.ToLower(fields[0])] = fields[1:]
		}
	}
	for _, name := range []string{"default-src", "script-src", "frame-src", "connect-src"} {
		if len(directives[name]) == 0 {
			t.Fatalf("missing CSP directive %q", name)
		}
		for _, tok := range directives[name] {
			lower := strings.ToLower(tok)
			if strings.Contains(lower, "*") || lower == "https:" || lower == "http:" || lower == "data:" || lower == "blob:" || lower == "'unsafe-inline'" || lower == "'unsafe-eval'" {
				t.Fatalf("CSP %s must not allow unsafe/broad token %q", name, tok)
			}
		}
	}
}

func TestSecurityHardening_RedactLogPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/api/v1/join/secret_tok_123", "/api/v1/join/[redacted]"},
		{"/join/secret_tok_123", "/join/[redacted]"},
		{"/api/v1/join/secret_tok_123/extra", "/api/v1/join/[redacted]/extra"},
		{"/join/secret_tok_123/", "/join/[redacted]/"},
		{"/api/v1/join//secret_tok_123", "/api/v1/join/[redacted]"},
		{"/api/v1/join/", "/api/v1/join/"},
		{"/join/", "/join/"},
		{"/api/v1/shared/secretTokenXYZ", "/api/v1/shared/[redacted]"},
		{"/api/v1/shared/secretTokenXYZ/join", "/api/v1/shared/[redacted]/join"},
		{"/e/secretTokenXYZ", "/e/[redacted]"},
		{"/e/secretTokenXYZ/extra", "/e/[redacted]/extra"},
		{"/api/v1/claim/oldSecret", "/api/v1/claim/[redacted]"},
		{"/claim/oldSecret", "/claim/[redacted]"},
		{"//e/secret123", "/e/[redacted]"},
		{"/E/secret123", "/e/[redacted]"},
		{"//E/secret123/extra", "/e/[redacted]/extra"},
		{"//API/V1/SHARED/secret123/join", "/api/v1/shared/[redacted]/join"},
		{"/JOIN/secret123", "/join/[redacted]"},
		{"//api/v1/join/secret123", "/api/v1/join/[redacted]"},
		{"/scan/secret-token-123", "/scan/[redacted]"},
		{"/api/v1/scan-handoff/secret-token-123", "/api/v1/scan-handoff/[redacted]"},
		{"/api/v1/scan-handoff/secret-token-123/upload", "/api/v1/scan-handoff/[redacted]/upload"},
		{"/og/e/secretTokenXYZ.png", "/og/e/[redacted]"},
		{"/OG/JOIN/secretTokenXYZ.png", "/og/join/[redacted]"},
		{"/og/link.png", "/og/link.png"},
		{"/api/v1/receipt-handoffs/hnd_abc123", "/api/v1/receipt-handoffs/hnd_abc123"},
		{"/api/v1/groups/grp_123", "/api/v1/groups/grp_123"},
		{"/api/v1/rejoin/tok_123", "/api/v1/rejoin/tok_123"},
	}
	for _, tc := range cases {
		if got := redactLogPath(tc.in); got != tc.want {
			t.Errorf("redactLogPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Capture slog output for both accessLogMiddleware and RecoverMiddleware.
	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	accessSecret := "SUPER_SECRET_ACCESS_TOKEN_999"
	panicSecret := "SUPER_SECRET_PANIC_TOKEN_888"

	h := accessLogMiddleware(RecoverMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, panicSecret) || r.URL.Path == "/api/v1/groups" {
			panic("boom")
		}
		w.WriteHeader(http.StatusOK)
	})))

	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/v1/join/"+accessSecret, nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec1.Code)
	}

	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/join/"+panicSecret, nil))
	if rec2.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", rec2.Code)
	}

	recAPI := httptest.NewRecorder()
	h.ServeHTTP(recAPI, httptest.NewRequest(http.MethodGet, "/api/v1/groups", nil))
	if recAPI.Code != http.StatusInternalServerError || decodeErrorEnvelope(t, recAPI).Error.Code != "INTERNAL_ERROR" {
		t.Fatalf("expected 500 INTERNAL_ERROR JSON on /api/v1/groups panic, got %d: %s", recAPI.Code, recAPI.Body.String())
	}

	logged := logBuf.String()
	if strings.Contains(logged, accessSecret) {
		t.Fatalf("access log leaked invite token: %s", logged)
	}
	if strings.Contains(logged, panicSecret) {
		t.Fatalf("panic log leaked invite token: %s", logged)
	}
	if !strings.Contains(logged, "/api/v1/join/[redacted]") || !strings.Contains(logged, "/join/[redacted]") {
		t.Fatalf("expected redacted paths in logs, got: %s", logged)
	}
}

func TestSecurityHardening_ClientIPModes(t *testing.T) {
	reqSpoofed := httptest.NewRequest(http.MethodGet, "/", nil)
	reqSpoofed.RemoteAddr = "10.0.0.9:4321"
	reqSpoofed.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.55, 10.0.0.2")
	reqSpoofed.Header.Set("CF-Connecting-IP", "198.51.100.99")

	if got := clientIPWithMode(reqSpoofed, "auto"); got != "203.0.113.55" {
		t.Fatalf("auto mode clientIP = %q, want 203.0.113.55", got)
	}
	if got := clientIPWithMode(reqSpoofed, "cloudflare"); got != "198.51.100.99" {
		t.Fatalf("cloudflare mode clientIP = %q, want 198.51.100.99", got)
	}
	if got := clientIPWithMode(reqSpoofed, "none"); got != "10.0.0.9" {
		t.Fatalf("none mode clientIP = %q, want 10.0.0.9", got)
	}
}

func TestHardeningB1_F16_F17_IdempotencyConcurrencyAndReceiptReplayGuard(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f16@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob-f16@example.com", "", "")

	g := env.createGroup(t, alice, "Idem Group", "USD", []string{"Bob"})
	aliceMemID := memberIDByName(t, g.Members, "Alice")
	bobMemID := memberIDByName(t, g.Members, "Bob")

	// F16: 8 concurrent POST /api/v1/groups/{id}/expenses with identical Idempotency-Key -> only 1 expense created!
	const workers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	ids := make([]string, workers)
	codes := make([]int, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			headers := alice.headers()
			headers[IdempotencyKeyHeader] = "concurrent-idem-key-1"
			rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses", map[string]any{
				"title":             "Concurrent Coffee",
				"paid_currency":     "USD",
				"paid_amount_minor": 1200,
				"paid_by_member_id": aliceMemID,
				"split_type":        "equal",
			}, headers, alice.cookie)
			codes[idx] = rec.Code
			var exp expenseResponse
			_ = json.Unmarshal(rec.Body.Bytes(), &exp)
			ids[idx] = exp.ID
		}(i)
	}
	close(start)
	wg.Wait()

	firstID := ids[0]
	if firstID == "" {
		t.Fatalf("expected non-empty expense id, codes=%v", codes)
	}
	for i := 0; i < workers; i++ {
		if codes[i] != http.StatusCreated {
			t.Fatalf("worker %d got status %d, want 201", i, codes[i])
		}
		if ids[i] != firstID {
			t.Fatalf("worker %d got duplicate expense id %s != %s", i, ids[i], firstID)
		}
	}

	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/expenses", nil, nil, alice.cookie)
	var listResp struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Expenses) != 1 {
		t.Fatalf("expected exactly 1 expense committed for concurrent idem key, got %d", len(listResp.Expenses))
	}

	// F17: Bob joins group, creates a receipt-first expense with Idempotency-Key, then Bob's seat is released.
	// Replaying /api/v1/receipts/create-expense MUST return 403 FORBIDDEN!
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/invites", nil, nil, alice.cookie)
	var inv inviteResponse
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": bobMemID,
	}, bob.headers(), bob.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	bobHeaders := bob.headers()
	bobHeaders[IdempotencyKeyHeader] = "receipt-replay-key-1"
	rcpCreate := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"group_id":           g.ID,
		"title":              "Team Lunch",
		"currency":           "USD",
		"create_share_token": true,
		"items": []map[string]any{
			{"description": "Sandwich", "quantity": 1, "amount_minor": 1500},
		},
	}, bobHeaders, bob.cookie)
	if rcpCreate.Code != http.StatusCreated {
		t.Fatalf("bob receipt create failed (%d): %s", rcpCreate.Code, rcpCreate.Body.String())
	}

	relRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+bobMemID+"/release", nil, alice.headers(), alice.cookie)
	if relRec.Code != http.StatusOK {
		t.Fatalf("release bob seat failed (%d): %s", relRec.Code, relRec.Body.String())
	}

	replayRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"group_id": g.ID,
		"title":    "Team Lunch",
		"currency": "USD",
		"items": []map[string]any{
			{"description": "Sandwich", "quantity": 1, "amount_minor": 1500},
		},
	}, bobHeaders, bob.cookie)
	if replayRec.Code != http.StatusForbidden {
		t.Fatalf("SECURITY VIOLATION: removed member replayed /receipts/create-expense and got %d: %s", replayRec.Code, replayRec.Body.String())
	}
}

func TestHardeningB1_F20_PerUserAndGlobalDailyScanLimiters(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	lim := newUserDailyRateLimiter(2, 24*time.Hour)
	lim.nowFunc = func() time.Time { return now }

	if ok, _ := lim.allow("u1"); !ok {
		t.Fatalf("expected 1st scan allowed")
	}
	if ok, _ := lim.allow("u1"); !ok {
		t.Fatalf("expected 2nd scan allowed")
	}
	if ok, retry := lim.allow("u1"); ok || retry <= 0 {
		t.Fatalf("expected 3rd scan rejected with positive retryAfter, got ok=%v retry=%v", ok, retry)
	}
	if ok, _ := lim.allow("u2"); !ok {
		t.Fatalf("expected independent user u2 allowed")
	}
	now = now.Add(24 * time.Hour)
	if ok, _ := lim.allow("u1"); !ok {
		t.Fatalf("expected u1 allowed after 24h window reset")
	}

	// Global daily receipt scan cap stops scanning across multiple distinct users.
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mockReceiptSvc := receipt.NewService(receipt.NewMockExtractor(), 5*1024*1024)
	scanRouter := NewRouterWithReceiptService(st, config.Config{
		AppEnv:                  "test",
		ReceiptMaxUploadBytes:   5 * 1024 * 1024,
		ReceiptUserDailyLimit:   50,
		ReceiptGlobalDailyLimit: 2,
	}, nil, mockReceiptSvc)

	authSvc := auth.NewService(st)
	pngBytes := makeTestPNGBytes(t)
	var tokens []string
	for i, email := range []string{"u1@example.com", "u2@example.com", "u3@example.com"} {
		u, err := authSvc.CreateUser(context.Background(), "User", email, "password123", "", "", "")
		if err != nil {
			t.Fatalf("create user %d: %v", i, err)
		}
		tok, _, err := authSvc.CreateAPIToken(context.Background(), u.ID, "scan", []string{auth.ScopeWriteExpenses})
		if err != nil {
			t.Fatalf("create token %d: %v", i, err)
		}
		tokens = append(tokens, tok)
	}

	scan := func(token string) *httptest.ResponseRecorder {
		return doMultipartUpload(t, scanRouter, "/api/v1/receipts/scan", "image", "receipt.png", pngBytes, nil, map[string]string{
			"Authorization":   "Bearer " + token,
			"X-Forwarded-For": "198.51.100.200",
		})
	}
	if r1 := scan(tokens[0]); r1.Code != http.StatusOK {
		t.Fatalf("scan 1 expected 200, got %d: %s", r1.Code, r1.Body.String())
	}
	if r2 := scan(tokens[1]); r2.Code != http.StatusOK {
		t.Fatalf("scan 2 expected 200, got %d: %s", r2.Code, r2.Body.String())
	}
	r3 := scan(tokens[2])
	if r3.Code != http.StatusTooManyRequests {
		t.Fatalf("scan 3 expected 429 global cap, got %d: %s", r3.Code, r3.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, r3); errEnv.Error.Code != "RATE_LIMITED" {
		t.Fatalf("expected RATE_LIMITED on global cap, got %+v", errEnv)
	}
}

// Preview lookups are unauthenticated and cost a DB query (plus a render for images), so pages
// and images each have their own per-IP budget. A page past its budget still loads, with the
// generic card, and never eats into the image budget; images past theirs get 429.
func TestSecurityHardening_LinkPreviewLookupsAreRateLimited(t *testing.T) {
	env := newLinkPreviewEnv(t)
	get := func(target, ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		return rec
	}
	const ip = "203.0.113.7"
	page := "/e/" + env.shareToken
	billImage := "https://split.example.com/og/e/" + env.shareToken + ".png"

	for i := 0; i < linkPreviewPageRateBurst; i++ {
		if got := metaContent(get(page, ip).Body.String(), "og:image"); got != billImage {
			t.Fatalf("page %d: og:image = %q, want the bill's", i, got)
		}
	}
	limited := get(page, ip)
	if limited.Code != http.StatusOK || metaContent(limited.Body.String(), "og:image") != "https://split.example.com/og/link.png" {
		t.Fatalf("page past its budget: status %d, og:image %q, want 200 with the generic card",
			limited.Code, metaContent(limited.Body.String(), "og:image"))
	}
	if got := metaContent(get(page, "198.51.100.9").Body.String(), "og:image"); got != billImage {
		t.Fatalf("another client lost its page budget: og:image = %q", got)
	}

	for i := 0; i < linkPreviewImageRateBurst; i++ {
		if rec := get("/og/e/tok"+strconv.Itoa(i)+".png", ip); rec.Code != http.StatusOK {
			t.Fatalf("image %d after the page budget ran out: status %d", i, rec.Code)
		}
	}
	blocked := get("/og/join/another.png", ip)
	if blocked.Code != http.StatusTooManyRequests || blocked.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After after the image burst, got %d", blocked.Code)
	}
	if rec := get("/og/e/tok.png", "198.51.100.9"); rec.Code != http.StatusOK {
		t.Fatalf("another client was limited: %d", rec.Code)
	}
}
