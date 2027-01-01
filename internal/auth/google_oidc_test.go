package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func generateTestRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	return key
}

func makeTestJWKS(kid string, pub *rsa.PublicKey) []byte {
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	doc := map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"kid": kid,
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(eBytes),
			},
		},
	}
	b, _ := json.Marshal(doc)
	return b
}

func signTestJWT(t *testing.T, key *rsa.PrivateKey, header, claims map[string]any) string {
	t.Helper()
	hb, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	hEnc := base64.RawURLEncoding.EncodeToString(hb)
	cEnc := base64.RawURLEncoding.EncodeToString(cb)
	input := hEnc + "." + cEnc
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestGoogleOIDCClient_VerifyAndExchange(t *testing.T) {
	privKey := generateTestRSAKey(t)
	otherKey := generateTestRSAKey(t)
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	currentKid := "key-1"
	currentPub := &privKey.PublicKey

	jwksHits := 0
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jwksHits++
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(makeTestJWKS(currentKid, currentPub))
	}))
	t.Cleanup(jwksSrv.Close)

	expectedCode := "auth-code-123"
	expectedVerifier := "verifier-abcdefghijklmnopqrstuvwxyz-0123456789"
	expectedNonce := "nonce-xyz"

	validToken := signTestJWT(t, privKey,
		map[string]any{"alg": "RS256", "kid": "key-1", "typ": "JWT"},
		map[string]any{
			"iss":            "https://accounts.google.com",
			"sub":            "google-sub-001",
			"aud":            "client-id-123",
			"nonce":          expectedNonce,
			"exp":            now.Add(10 * time.Minute).Unix(),
			"iat":            now.Unix(),
			"email":          "Alice@Example.com",
			"email_verified": true,
			"name":           "Alice Smith",
		},
	)

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if r.FormValue("code") != expectedCode ||
			r.FormValue("code_verifier") != expectedVerifier ||
			r.FormValue("client_id") != "client-id-123" ||
			r.FormValue("client_secret") != "client-secret-xyz" ||
			r.FormValue("grant_type") != "authorization_code" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id_token": validToken,
		})
	}))
	t.Cleanup(tokenSrv.Close)

	client := NewGoogleOIDCClient("client-id-123", "client-secret-xyz", "https://app.example.com/api/v1/auth/google/callback")
	client.TokenURL = tokenSrv.URL
	client.JWKSURL = jwksSrv.URL
	client.NowFunc = func() time.Time { return now }

	// 1. Happy path exchange + verify.
	claims, err := client.ExchangeAndVerify(context.Background(), expectedCode, expectedVerifier, expectedNonce)
	if err != nil {
		t.Fatalf("ExchangeAndVerify failed: %v", err)
	}
	if claims.Subject != "google-sub-001" || claims.Email != "alice@example.com" || claims.Name != "Alice Smith" || !claims.EmailVerified {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if jwksHits != 1 {
		t.Fatalf("expected 1 jwks fetch, got %d", jwksHits)
	}

	// 2. Second verify uses cached JWKS.
	if _, err := client.VerifyIDToken(context.Background(), validToken, expectedNonce); err != nil {
		t.Fatalf("cached VerifyIDToken failed: %v", err)
	}
	if jwksHits != 1 {
		t.Fatalf("expected jwks cache hit, got %d fetches", jwksHits)
	}

	// 3. Key rotation triggers JWKS refresh on unknown kid.
	currentKid = "key-2"
	currentPub = &otherKey.PublicKey
	rotatedToken := signTestJWT(t, otherKey,
		map[string]any{"alg": "RS256", "kid": "key-2"},
		map[string]any{
			"iss":            "accounts.google.com",
			"sub":            "google-sub-002",
			"aud":            []string{"client-id-123", "other-aud"},
			"azp":            "client-id-123",
			"nonce":          expectedNonce,
			"exp":            now.Add(5 * time.Minute).Unix(),
			"iat":            now.Unix(),
			"email":          "bob@example.com",
			"email_verified": true,
			"name":           "Bob",
		},
	)
	rotatedClaims, err := client.VerifyIDToken(context.Background(), rotatedToken, expectedNonce)
	if err != nil {
		t.Fatalf("rotated key verify failed: %v", err)
	}
	if rotatedClaims.Subject != "google-sub-002" || jwksHits != 2 {
		t.Fatalf("expected rotated claims + 2 jwks fetches, got %+v hits=%d", rotatedClaims, jwksHits)
	}

	// 4. Reject invalid tokens across all security invariants.
	badCases := []struct {
		name    string
		token   string
		nonce   string
		wantErr error
	}{
		{
			name:    "wrong signature",
			token:   signTestJWT(t, privKey, map[string]any{"alg": "RS256", "kid": "key-2"}, map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": "client-id-123", "nonce": expectedNonce, "exp": now.Add(time.Hour).Unix(), "email": "a@b.com", "email_verified": true}),
			nonce:   expectedNonce,
			wantErr: ErrInvalidIDToken,
		},
		{
			name:    "wrong issuer",
			token:   signTestJWT(t, otherKey, map[string]any{"alg": "RS256", "kid": "key-2"}, map[string]any{"iss": "https://evil.example.com", "sub": "s", "aud": "client-id-123", "nonce": expectedNonce, "exp": now.Add(time.Hour).Unix(), "email": "a@b.com", "email_verified": true}),
			nonce:   expectedNonce,
			wantErr: ErrInvalidIDToken,
		},
		{
			name:    "wrong audience",
			token:   signTestJWT(t, otherKey, map[string]any{"alg": "RS256", "kid": "key-2"}, map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": "other-client", "nonce": expectedNonce, "exp": now.Add(time.Hour).Unix(), "email": "a@b.com", "email_verified": true}),
			nonce:   expectedNonce,
			wantErr: ErrInvalidIDToken,
		},
		{
			name:    "expired token",
			token:   signTestJWT(t, otherKey, map[string]any{"alg": "RS256", "kid": "key-2"}, map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": "client-id-123", "nonce": expectedNonce, "exp": now.Add(-5 * time.Minute).Unix(), "email": "a@b.com", "email_verified": true}),
			nonce:   expectedNonce,
			wantErr: ErrInvalidIDToken,
		},
		{
			name:    "nonce mismatch",
			token:   rotatedToken,
			nonce:   "wrong-nonce",
			wantErr: ErrInvalidIDToken,
		},
		{
			name:    "missing iat",
			token:   signTestJWT(t, otherKey, map[string]any{"alg": "RS256", "kid": "key-2"}, map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": "client-id-123", "nonce": expectedNonce, "exp": now.Add(time.Hour).Unix(), "email": "a@b.com", "email_verified": true}),
			nonce:   expectedNonce,
			wantErr: ErrInvalidIDToken,
		},
		{
			name:    "wrong azp with matching single aud",
			token:   signTestJWT(t, otherKey, map[string]any{"alg": "RS256", "kid": "key-2"}, map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": "client-id-123", "azp": "other-client", "nonce": expectedNonce, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "email": "a@b.com", "email_verified": true}),
			nonce:   expectedNonce,
			wantErr: ErrInvalidIDToken,
		},
		{
			name:    "unverified email",
			token:   signTestJWT(t, otherKey, map[string]any{"alg": "RS256", "kid": "key-2"}, map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": "client-id-123", "nonce": expectedNonce, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "email": "a@b.com", "email_verified": false}),
			nonce:   expectedNonce,
			wantErr: ErrEmailNotVerified,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.VerifyIDToken(context.Background(), tc.token, tc.nonce)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("%s: expected error %v, got %v", tc.name, tc.wantErr, err)
			}
		})
	}
}

func TestService_FindOrCreateOAuthUserAndSSOOnlyPasswordGuard(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := NewService(st)
	ctx := context.Background()

	// 1. Brand-new Google user creates SSO-only account (empty password_hash).
	res1, err := svc.FindOrCreateOAuthUser(ctx, "google", "sub-100", "NewUser@Example.com", "New User", "")
	if err != nil {
		t.Fatalf("FindOrCreateOAuthUser new: %v", err)
	}
	if !res1.Created || res1.LinkedFromPassword {
		t.Fatalf("expected created=true linked=false for brand-new user, got %+v", res1)
	}
	u1 := res1.User
	if u1.Email != "newuser@example.com" || u1.PasswordHash != "" {
		t.Fatalf("unexpected new user fields: %+v", u1)
	}

	// SSO-only user MUST NOT be able to sign in with any password (including empty).
	for _, pw := range []string{"", "password123", "anything"} {
		if _, err := svc.AuthenticateUser(ctx, "newuser@example.com", pw); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("expected ErrInvalidCredentials for SSO-only user with pw=%q, got %v", pw, err)
		}
	}

	// 2. Returning Google user by subject returns same user with created=false.
	res2, err := svc.FindOrCreateOAuthUser(ctx, "google", "sub-100", "newuser@example.com", "New User", "")
	if err != nil {
		t.Fatalf("FindOrCreateOAuthUser returning: %v", err)
	}
	if res2.Created || res2.LinkedFromPassword || res2.User.ID != u1.ID {
		t.Fatalf("expected existing user %s with created=false linked=false, got %+v", u1.ID, res2)
	}

	// 2b. A DIFFERENT Google subject claiming the same email MUST be rejected with ErrOAuthAccountConflict.
	if _, err := svc.FindOrCreateOAuthUser(ctx, "google", "sub-evil-999", "newuser@example.com", "Evil", ""); !errors.Is(err, ErrOAuthAccountConflict) {
		t.Fatalf("expected ErrOAuthAccountConflict for conflicting Google sub, got %v", err)
	}

	// 3. Existing unverified password user with matching verified email gets linked AND scrubbed
	//    to prevent pre-account takeover (clears password, payout details, sessions, and API tokens).
	localUser, err := svc.CreateUser(ctx, "Existing Local", "local@example.com", "secret123", "venmo", "@local-prehijack", "")
	if err != nil {
		t.Fatalf("CreateUser local: %v", err)
	}
	oldSessTok, _, _, err := svc.CreateSession(ctx, localUser.ID, DefaultSessionTTL)
	if err != nil {
		t.Fatalf("CreateSession local: %v", err)
	}
	oldAPITok, _, err := svc.CreateAPIToken(ctx, localUser.ID, "pre-link-token", []string{ScopeReadGroups})
	if err != nil {
		t.Fatalf("CreateAPIToken local: %v", err)
	}

	res3, err := svc.FindOrCreateOAuthUser(ctx, "google", "sub-200", "local@example.com", "Google Name", "")
	if err != nil {
		t.Fatalf("FindOrCreateOAuthUser link existing: %v", err)
	}
	if res3.Created || !res3.LinkedFromPassword || res3.User.ID != localUser.ID {
		t.Fatalf("expected link to existing user %s with LinkedFromPassword=true, got %+v", localUser.ID, res3)
	}
	if res3.User.PasswordHash != "" || res3.User.PaymentMethod != "" || res3.User.PaymentHandle != "" {
		t.Fatalf("expected password_hash and payout fields cleared on first link, got %+v", res3.User)
	}
	// Old password login MUST fail after link.
	if _, err := svc.AuthenticateUser(ctx, "local@example.com", "secret123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected old password login to fail after OAuth link, got %v", err)
	}
	// Old session MUST be invalidated.
	if _, _, err := svc.LookupSession(ctx, oldSessTok); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected old session to be invalidated after OAuth link, got %v", err)
	}
	// Old API token MUST be revoked.
	if _, _, err := svc.LookupAPIToken(ctx, oldAPITok); !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("expected old API token to be revoked after OAuth link, got %v", err)
	}

	// Subsequent sign-in with the linked Google subject is a normal returning login (LinkedFromPassword=false).
	res4, err := svc.FindOrCreateOAuthUser(ctx, "google", "sub-200", "local@example.com", "Google Name", "")
	if err != nil {
		t.Fatalf("FindOrCreateOAuthUser returning after link: %v", err)
	}
	if res4.Created || res4.LinkedFromPassword || res4.User.ID != localUser.ID {
		t.Fatalf("expected returning login with LinkedFromPassword=false, got %+v", res4)
	}
}

func TestService_FirstGoogleLinkInvalidatesInFlightSessionAndPasswordLogin(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := NewService(st)
	ctx := context.Background()

	victim, err := svc.CreateUser(ctx, "Victim", "victim@example.com", "attacker-pw-123", "venmo", "@attacker", "")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	// Attacker obtains a session before victim links Google.
	attackerSess, _, _, err := svc.CreateSession(ctx, victim.ID, time.Hour)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	attackerSessHash := HashToken(attackerSess)

	// Attacker also authenticates with password right before victim links Google.
	authedBeforeLink, err := svc.AuthenticateUser(ctx, "victim@example.com", "attacker-pw-123")
	if err != nil {
		t.Fatalf("authenticate before link: %v", err)
	}

	// Victim completes first Google link -> wipes password_hash, sessions, tokens, payout.
	res, err := svc.FindOrCreateOAuthUser(ctx, "google", "google-sub-victim", "victim@example.com", "Victim", "")
	if err != nil {
		t.Fatalf("first google link: %v", err)
	}
	if !res.LinkedFromPassword {
		t.Fatalf("expected LinkedFromPassword=true")
	}

	// In-flight profile/payout write with revoked session hash MUST fail with ErrSessionNotFound.
	if _, err := svc.UpdateUserProfileForSession(ctx, victim.ID, attackerSessHash, "Victim", "venmo", "@attacker-again", "USD"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound on revoked session profile update, got %v", err)
	}

	// In-flight API token creation with revoked session hash MUST fail with ErrSessionNotFound.
	if _, _, err := svc.CreateAPITokenForSession(ctx, victim.ID, attackerSessHash, "backdoor", []string{ScopeReadGroups}); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound on revoked session token creation, got %v", err)
	}

	// In-flight password login session issuance MUST fail once password_hash was cleared.
	if _, _, _, err := svc.CreateSessionForPasswordHash(ctx, authedBeforeLink.ID, authedBeforeLink.PasswordHash, time.Hour); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on stale password login session issuance, got %v", err)
	}
}
