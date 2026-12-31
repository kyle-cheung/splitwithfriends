package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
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
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(signupRec.Body.Bytes(), &signupResp); err != nil {
		t.Fatalf("unmarshal signup: %v", err)
	}
	cookie := findCookie(signupRec.Result().Cookies(), SessionCookieName)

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

	// Session auth with CSRF still works.
	okRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/auth/me", map[string]any{
		"payment_method": "etransfer",
		"payment_handle": "alice@interac.ca",
	}, map[string]string{CSRFHeaderName: signupResp.CSRFToken}, cookie)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for session PATCH /auth/me, got %d: %s", okRec.Code, okRec.Body.String())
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
	manageInvitesTok, _, err := env.authSvc.CreateAPIToken(context.Background(), alice.user.ID, "manage-invites", []string{auth.ScopeManageInvites})
	if err != nil {
		t.Fatalf("create manage:invites token: %v", err)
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

	// read:groups Bearer token MUST NOT be allowed to GET /groups/{id}/invites.
	readInvRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+created.ID+"/invites", nil, map[string]string{
		"Authorization": "Bearer " + readGroupsTok,
	})
	if readInvRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read:groups GET /invites, got %d: %s", readInvRec.Code, readInvRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, readInvRec); errEnv.Error.Code != "INSUFFICIENT_SCOPE" {
		t.Fatalf("expected INSUFFICIENT_SCOPE, got %+v", errEnv)
	}

	// manage:invites Bearer token IS allowed to GET /groups/{id}/invites.
	mgrInvRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+created.ID+"/invites", nil, map[string]string{
		"Authorization": "Bearer " + manageInvitesTok,
	})
	if mgrInvRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for manage:invites GET /invites, got %d: %s", mgrInvRec.Code, mgrInvRec.Body.String())
	}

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
}

func TestSecurityHardening_ContentSecurityPolicyAllowlist(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	distFS := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<!doctype html><html><body>SPA</body></html>")},
	}
	router := NewRouter(st, config.Config{AppEnv: "test"}, distFS)

	rec := doJSONReq(t, router, http.MethodGet, "/", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", rec.Code)
	}

	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" {
		t.Fatalf("missing Content-Security-Policy header")
	}

	directives := make(map[string][]string)
	for _, raw := range strings.Split(csp, ";") {
		part := strings.TrimSpace(raw)
		if part == "" {
			continue
		}
		fields := strings.Fields(part)
		name := strings.ToLower(fields[0])
		if _, dup := directives[name]; dup {
			t.Fatalf("duplicate CSP directive %q in %q", name, csp)
		}
		directives[name] = fields[1:]
	}

	wantDirectives := map[string][]string{
		"default-src":     {"'self'"},
		"script-src":      {"'self'", "https://static.cloudflareinsights.com", "https://challenges.cloudflare.com"},
		"frame-src":       {"https://challenges.cloudflare.com"},
		"style-src":       {"'self'", "'unsafe-inline'", "https://fonts.googleapis.com"},
		"font-src":        {"'self'", "https://fonts.gstatic.com"},
		"img-src":         {"'self'", "data:", "blob:"},
		"connect-src":     {"'self'", "https://cloudflareinsights.com"},
		"frame-ancestors": {"'none'"},
		"base-uri":        {"'self'"},
		"object-src":      {"'none'"},
	}

	if len(directives) != len(wantDirectives) {
		t.Fatalf("unexpected CSP directive count: got %d (%v), want %d", len(directives), directives, len(wantDirectives))
	}

	for name, wantTokens := range wantDirectives {
		gotTokens, ok := directives[name]
		if !ok {
			t.Fatalf("missing CSP directive %q in %q", name, csp)
		}
		if !slices.Equal(gotTokens, wantTokens) {
			t.Fatalf("CSP %s = %v, want exact %v", name, gotTokens, wantTokens)
		}
	}

	// Guard against accidental wildcards or overly broad scheme/inline sources on script-src & connect-src.
	for _, name := range []string{"default-src", "script-src", "frame-src", "connect-src"} {
		for _, tok := range directives[name] {
			lower := strings.ToLower(tok)
			if strings.Contains(lower, "*") {
				t.Fatalf("CSP %s must not contain wildcard token %q", name, tok)
			}
			if lower == "https:" || lower == "http:" || lower == "data:" || lower == "blob:" {
				t.Fatalf("CSP %s must not allow broad scheme token %q", name, tok)
			}
			if lower == "'unsafe-inline'" || lower == "'unsafe-eval'" {
				t.Fatalf("CSP %s must not allow unsafe token %q", name, tok)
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
		if strings.Contains(r.URL.Path, panicSecret) {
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

func TestSecurityHardening_UnknownEmailLoginUsesConstantTimeDummyBcrypt(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	authSvc := auth.NewService(st)
	if _, err := authSvc.CreateUser(context.Background(), "Alice", "alice@example.com", "password123", "", "", ""); err != nil {
		t.Fatalf("create user: %v", err)
	}

	// Warm up dummy hash initialization once.
	_, _ = authSvc.AuthenticateUser(context.Background(), "warmup-missing@example.com", "wrongpassword")

	startUnknown := time.Now()
	_, err = authSvc.AuthenticateUser(context.Background(), "does-not-exist@example.com", "wrongpassword")
	unknownDur := time.Since(startUnknown)
	if err != auth.ErrInvalidCredentials {
		t.Fatalf("expected ErrInvalidCredentials for unknown email, got %v", err)
	}

	// Dummy bcrypt verification (cost 10) takes tens of milliseconds, whereas a raw
	// SQLite no-rows return without bcrypt would be < 1ms.
	if unknownDur < 5*time.Millisecond {
		t.Fatalf("unknown-email login returned suspiciously fast (%v); dummy bcrypt may not have run", unknownDur)
	}
}
