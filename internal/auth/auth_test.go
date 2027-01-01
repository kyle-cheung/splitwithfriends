package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func newTestService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewService(st), st
}

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("s3cr3tpass")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if hash == "s3cr3tpass" || hash == "" {
		t.Fatalf("expected non-plaintext bcrypt hash, got %q", hash)
	}
	if !VerifyPassword(hash, "s3cr3tpass") {
		t.Fatalf("expected VerifyPassword to succeed")
	}
	if VerifyPassword(hash, "wrongpass") {
		t.Fatalf("expected VerifyPassword to fail on wrong password")
	}
	if VerifyPassword("", "s3cr3tpass") || VerifyPassword(hash, "") {
		t.Fatalf("expected VerifyPassword to reject empty hash or password")
	}

	if _, err := HashPassword("12345"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("expected ErrPasswordTooShort, got %v", err)
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("expected ErrPasswordTooLong, got %v", err)
	}
}

func TestGenerateToken(t *testing.T) {
	plain1, short1, hash1, err := GenerateToken("swf")
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}
	plain2, _, _, err := GenerateToken("swf")
	if err != nil {
		t.Fatalf("GenerateToken second call failed: %v", err)
	}
	if plain1 == plain2 {
		t.Fatalf("expected distinct tokens, got duplicate %q", plain1)
	}
	if !strings.HasPrefix(plain1, "swf_") {
		t.Fatalf("expected swf_ prefix, got %q", plain1)
	}
	if !strings.HasPrefix(plain1, short1) || len(short1) != 12 {
		t.Fatalf("unexpected prefixShort %q for %q", short1, plain1)
	}
	if len(hash1) != 64 || hash1 != HashToken(plain1) {
		t.Fatalf("unexpected sha256Hex %q", hash1)
	}

	ses, _, _, err := GenerateToken("ses_")
	if err != nil {
		t.Fatalf("GenerateToken(ses_) failed: %v", err)
	}
	if !strings.HasPrefix(ses, "ses_") || strings.HasPrefix(ses, "ses__") {
		t.Fatalf("unexpected ses_ token %q", ses)
	}

	bare, _, _, err := GenerateToken("")
	if err != nil {
		t.Fatalf("GenerateToken('') failed: %v", err)
	}
	if strings.HasPrefix(bare, "_") || len(bare) < 32 {
		t.Fatalf("unexpected bare token %q", bare)
	}
}

func TestScopesValidation(t *testing.T) {
	if IsValidScope("admin:all") || IsValidScope("") {
		t.Fatalf("expected unknown/empty scope to be invalid")
	}

	clean, err := ValidateScopes([]string{" read:groups ", ScopeReadBalances, ScopeReadGroups})
	if err != nil {
		t.Fatalf("ValidateScopes failed: %v", err)
	}
	if len(clean) != 2 || clean[0] != ScopeReadGroups || clean[1] != ScopeReadBalances {
		t.Fatalf("unexpected cleaned scopes: %#v", clean)
	}

	if _, err := ValidateScopes(nil); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for empty scopes, got %v", err)
	}
	if _, err := ValidateScopes([]string{ScopeReadGroups, "bad:scope"}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope for unknown scope, got %v", err)
	}
}

func TestUserLifecycle(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	// Validation checks.
	if _, err := svc.CreateUser(ctx, "", "a@b.com", "password", "", "", ""); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName, got %v", err)
	}
	if _, err := svc.CreateUser(ctx, "Alice", "not-an-email", "password", "", "", ""); !errors.Is(err, ErrInvalidEmail) {
		t.Fatalf("expected ErrInvalidEmail, got %v", err)
	}
	if _, err := svc.CreateUser(ctx, "Alice", "a@b.com", "123", "", "", ""); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("expected ErrPasswordTooShort, got %v", err)
	}
	if _, err := svc.CreateUser(ctx, "Alice", "a@b.com", "password", "crypto", "0x123", ""); !errors.Is(err, ErrInvalidPaymentMethod) {
		t.Fatalf("expected ErrInvalidPaymentMethod, got %v", err)
	}

	// Valid creation with email normalization.
	user, err := svc.CreateUser(ctx, "  Alice Smith  ", "  ALICE@Example.COM ", "hunter22", "Venmo", " @alice ", "")
	if err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	if !strings.HasPrefix(user.ID, "usr_") {
		t.Fatalf("expected usr_ id prefix, got %q", user.ID)
	}
	if user.Name != "Alice Smith" {
		t.Fatalf("expected trimmed name, got %q", user.Name)
	}
	if user.Email != "alice@example.com" {
		t.Fatalf("expected normalized email, got %q", user.Email)
	}
	if user.PaymentMethod != domain.PaymentMethodVenmo || user.PaymentHandle != "@alice" {
		t.Fatalf("unexpected payment info: %q / %q", user.PaymentMethod, user.PaymentHandle)
	}

	// Duplicate email rejected regardless of casing/whitespace.
	if _, err := svc.CreateUser(ctx, "Other", "alice@example.com ", "anotherpass", "", "", ""); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("expected ErrEmailTaken, got %v", err)
	}

	// AuthenticateUser.
	authed, err := svc.AuthenticateUser(ctx, " ALICE@example.com ", "hunter22")
	if err != nil {
		t.Fatalf("AuthenticateUser failed: %v", err)
	}
	if authed.ID != user.ID {
		t.Fatalf("expected user %s, got %s", user.ID, authed.ID)
	}
	if _, err := svc.AuthenticateUser(ctx, "alice@example.com", "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on bad password, got %v", err)
	}
	if _, err := svc.AuthenticateUser(ctx, "nobody@example.com", "hunter22"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on missing user, got %v", err)
	}

	// GetUserByID.
	fetched, err := svc.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetUserByID failed: %v", err)
	}
	if fetched.Email != user.Email {
		t.Fatalf("expected email %q, got %q", user.Email, fetched.Email)
	}
	if _, err := svc.GetUserByID(ctx, "usr_missing"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got %v", err)
	}

	// UpdateUserProfile.
	updated, err := svc.UpdateUserProfile(ctx, user.ID, "Alice Updated", domain.PaymentMethodETransfer, "alice@bank.ca", "USD")
	if err != nil {
		t.Fatalf("UpdateUserProfile failed: %v", err)
	}
	if updated.Name != "Alice Updated" || updated.PaymentMethod != domain.PaymentMethodETransfer || updated.PaymentHandle != "alice@bank.ca" {
		t.Fatalf("unexpected updated user: %+v", updated)
	}
	if _, err := svc.UpdateUserProfile(ctx, user.ID, "", "", "", "USD"); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName, got %v", err)
	}
	if _, err := svc.UpdateUserProfile(ctx, user.ID, "Alice", "bitcoin", "", "USD"); !errors.Is(err, ErrInvalidPaymentMethod) {
		t.Fatalf("expected ErrInvalidPaymentMethod, got %v", err)
	}
	if _, err := svc.UpdateUserProfile(ctx, "usr_missing", "Alice", "", "", "USD"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("expected ErrUserNotFound, got %v", err)
	}
}

func TestSessionLifecycle(t *testing.T) {
	svc, st := newTestService(t)
	ctx := context.Background()

	user, err := svc.CreateUser(ctx, "Bob", "bob@example.com", "password123", "", "", "")
	if err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}

	sessionToken, csrfToken, expiresAt, err := svc.CreateSession(ctx, user.ID, time.Hour)
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	if !strings.HasPrefix(sessionToken, "ses_") {
		t.Fatalf("expected ses_ prefix, got %q", sessionToken)
	}
	if csrfToken == "" {
		t.Fatalf("expected non-empty CSRF token")
	}
	if !expiresAt.After(time.Now().UTC()) {
		t.Fatalf("expected future expiresAt, got %v", expiresAt)
	}

	foundUser, foundCSRF, err := svc.LookupSession(ctx, sessionToken)
	if err != nil {
		t.Fatalf("LookupSession failed: %v", err)
	}
	if foundUser.ID != user.ID || foundCSRF != csrfToken {
		t.Fatalf("session lookup mismatch: user=%s csrf=%s", foundUser.ID, foundCSRF)
	}

	if err := svc.DeleteSession(ctx, sessionToken); err != nil {
		t.Fatalf("DeleteSession failed: %v", err)
	}
	if _, _, err := svc.LookupSession(ctx, sessionToken); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound after delete, got %v", err)
	}

	// Expired session is rejected and cleaned up.
	expiredToken, _, _, err := svc.CreateSession(ctx, user.ID, time.Hour)
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	if _, err := st.DB().ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, past, HashToken(expiredToken)); err != nil {
		t.Fatalf("backdate session: %v", err)
	}
	if _, _, err := svc.LookupSession(ctx, expiredToken); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired, got %v", err)
	}
	var count int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(1) FROM sessions WHERE token_hash = ?`, HashToken(expiredToken)).Scan(&count); err != nil {
		t.Fatalf("count expired session: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected expired session to be purged, found %d", count)
	}
}

func TestAPITokenLifecycle(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	alice, err := svc.CreateUser(ctx, "Alice", "alice@example.com", "password123", "", "", "")
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := svc.CreateUser(ctx, "Bob", "bob@example.com", "password123", "", "", "")
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}

	// Empty list initially.
	initial, err := svc.ListAPITokens(ctx, alice.ID)
	if err != nil {
		t.Fatalf("ListAPITokens failed: %v", err)
	}
	if len(initial) != 0 {
		t.Fatalf("expected 0 tokens initially, got %d", len(initial))
	}

	// Validation failures.
	if _, _, err := svc.CreateAPIToken(ctx, alice.ID, "", []string{ScopeReadGroups}); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("expected ErrInvalidName, got %v", err)
	}
	if _, _, err := svc.CreateAPIToken(ctx, alice.ID, "CLI", []string{"invalid:scope"}); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("expected ErrInvalidScope, got %v", err)
	}

	// Create valid API token.
	plaintext, tok, err := svc.CreateAPIToken(ctx, alice.ID, "CLI Agent", []string{ScopeReadGroups, ScopeWriteExpenses, ScopeReadGroups})
	if err != nil {
		t.Fatalf("CreateAPIToken failed: %v", err)
	}
	if !strings.HasPrefix(plaintext, "swf_") {
		t.Fatalf("expected swf_ token prefix, got %q", plaintext)
	}
	if tok.TokenPrefix == "" || !strings.HasPrefix(plaintext, tok.TokenPrefix) {
		t.Fatalf("expected token prefix %q to match plaintext %q", tok.TokenPrefix, plaintext)
	}
	if tok.TokenHash != "" {
		t.Fatalf("expected TokenHash not populated on returned domain.APIToken")
	}
	if len(tok.Scopes) != 2 {
		t.Fatalf("expected deduplicated scopes of len 2, got %#v", tok.Scopes)
	}

	// LookupAPIToken succeeds and updates last_used_at.
	foundUser, foundTok, err := svc.LookupAPIToken(ctx, plaintext)
	if err != nil {
		t.Fatalf("LookupAPIToken failed: %v", err)
	}
	if foundUser.ID != alice.ID || foundTok.ID != tok.ID {
		t.Fatalf("unexpected lookup result: user=%s tok=%s", foundUser.ID, foundTok.ID)
	}
	if foundTok.LastUsedAt == nil {
		t.Fatalf("expected last_used_at to be updated on lookup")
	}

	// ListAPITokens returns token with last_used_at set and no hash.
	listed, err := svc.ListAPITokens(ctx, alice.ID)
	if err != nil {
		t.Fatalf("ListAPITokens failed: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != tok.ID || listed[0].LastUsedAt == nil || listed[0].TokenHash != "" {
		t.Fatalf("unexpected listed tokens: %+v", listed)
	}

	// Bob cannot revoke Alice's token.
	if err := svc.RevokeAPIToken(ctx, bob.ID, tok.ID); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("expected ErrTokenNotFound when revoking another user's token, got %v", err)
	}

	// Alice revokes token.
	if err := svc.RevokeAPIToken(ctx, alice.ID, tok.ID); err != nil {
		t.Fatalf("RevokeAPIToken failed: %v", err)
	}
	// Revoking again is idempotent.
	if err := svc.RevokeAPIToken(ctx, alice.ID, tok.ID); err != nil {
		t.Fatalf("second RevokeAPIToken failed: %v", err)
	}

	// Lookup after revoke returns ErrTokenRevoked.
	if _, _, err := svc.LookupAPIToken(ctx, plaintext); !errors.Is(err, ErrTokenRevoked) {
		t.Fatalf("expected ErrTokenRevoked, got %v", err)
	}

	// Unknown token returns ErrInvalidToken.
	if _, _, err := svc.LookupAPIToken(ctx, "swf_does_not_exist"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken, got %v", err)
	}
}

func TestUnknownEmailLoginUsesConstantTimeDummyBcrypt(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	if _, err := svc.CreateUser(ctx, "Alice", "alice@example.com", "password123", "", "", ""); err != nil {
		t.Fatalf("create user: %v", err)
	}

	// Warm up dummy hash initialization once.
	_, _ = svc.AuthenticateUser(ctx, "warmup-missing@example.com", "wrongpassword")

	startUnknown := time.Now()
	_, err := svc.AuthenticateUser(ctx, "does-not-exist@example.com", "wrongpassword")
	unknownDur := time.Since(startUnknown)
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials for unknown email, got %v", err)
	}

	// Dummy bcrypt verification (cost 10) takes tens of milliseconds, whereas a raw
	// SQLite no-rows return without bcrypt would be < 1ms.
	if unknownDur < 5*time.Millisecond {
		t.Fatalf("unknown-email login returned suspiciously fast (%v); dummy bcrypt may not have run", unknownDur)
	}
}
