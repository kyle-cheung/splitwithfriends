package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

// Supported API token scopes.
const (
	ScopeReadGroups       = "read:groups"
	ScopeReadBalances     = "read:balances"
	ScopeWriteExpenses    = "write:expenses"
	ScopeWriteSettlements = "write:settlements"
	ScopeManageInvites    = "manage:invites"
	ScopeManageGroups     = "manage:groups"
)

// AllScopes lists every supported API token scope.
var AllScopes = []string{
	ScopeReadGroups,
	ScopeReadBalances,
	ScopeWriteExpenses,
	ScopeWriteSettlements,
	ScopeManageInvites,
	ScopeManageGroups,
}

// DefaultSessionTTL is used when CreateSession is called with a non-positive duration.
const DefaultSessionTTL = 30 * 24 * time.Hour

// Sentinel errors returned by the auth service.
var (
	ErrEmailTaken           = errors.New("email address is already registered")
	ErrInvalidCredentials   = errors.New("invalid email or password")
	ErrInvalidName          = errors.New("name must not be empty")
	ErrInvalidEmail         = errors.New("valid email address is required")
	ErrPasswordTooShort     = errors.New("password must be at least 6 characters")
	ErrPasswordTooLong      = errors.New("password must be at most 72 bytes")
	ErrInvalidPaymentMethod = errors.New("invalid payment method")
	ErrInvalidScope         = errors.New("invalid or empty API token scopes")
	ErrUserNotFound         = errors.New("user not found")
	ErrSessionNotFound      = errors.New("session not found")
	ErrSessionExpired       = errors.New("session expired")
	ErrTokenNotFound        = errors.New("API token not found")
	ErrTokenRevoked         = errors.New("API token has been revoked")
	ErrInvalidToken         = errors.New("invalid API token")
	ErrOAuthAccountConflict = errors.New("account is already linked to a different Google account")
)

// IsValidScope reports whether scope is one of the supported API token scopes.
func IsValidScope(scope string) bool {
	for _, s := range AllScopes {
		if s == scope {
			return true
		}
	}
	return false
}

// ValidateScopes trims, deduplicates, and validates a slice of API token scopes.
func ValidateScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, ErrInvalidScope
	}
	seen := make(map[string]struct{}, len(scopes))
	clean := make([]string, 0, len(scopes))
	for _, raw := range scopes {
		s := strings.TrimSpace(raw)
		if !IsValidScope(s) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidScope, raw)
		}
		if _, exists := seen[s]; exists {
			continue
		}
		seen[s] = struct{}{}
		clean = append(clean, s)
	}
	if len(clean) == 0 {
		return nil, ErrInvalidScope
	}
	return clean, nil
}

// HashPassword returns a bcrypt hash of the plaintext password.
func HashPassword(password string) (string, error) {
	if len(password) < 6 {
		return "", ErrPasswordTooShort
	}
	if len(password) > 72 {
		return "", ErrPasswordTooLong
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		if errors.Is(err, bcrypt.ErrPasswordTooLong) {
			return "", ErrPasswordTooLong
		}
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

var (
	dummyPasswordHashOnce sync.Once
	dummyPasswordHash     string
)

func getDummyPasswordHash() string {
	dummyPasswordHashOnce.Do(func() {
		hash, err := bcrypt.GenerateFromPassword([]byte("dummy-constant-time-password-padding"), bcrypt.DefaultCost)
		if err == nil {
			dummyPasswordHash = string(hash)
		}
	})
	return dummyPasswordHash
}

// VerifyPassword reports whether password matches the stored bcrypt hash.
func VerifyPassword(hash, password string) bool {
	if hash == "" || password == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// HashToken returns the lowercase hex-encoded SHA-256 digest of a plaintext token.
func HashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// GenerateToken creates a cryptographically random URL-safe token with an optional prefix
// (e.g. "ses" -> "ses_...", "swf" -> "swf_..."), a short non-secret display prefix,
// and its hex-encoded SHA-256 hash.
func GenerateToken(prefix string) (plaintext, prefixShort, sha256Hex string, err error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", "", fmt.Errorf("generate random token: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw[:])

	prefix = strings.TrimSpace(prefix)
	switch {
	case prefix == "":
		plaintext = encoded
	case strings.HasSuffix(prefix, "_"):
		plaintext = prefix + encoded
	default:
		plaintext = prefix + "_" + encoded
	}

	shortLen := 12
	if len(plaintext) < shortLen {
		shortLen = len(plaintext)
	}
	prefixShort = plaintext[:shortLen]
	sha256Hex = HashToken(plaintext)
	return plaintext, prefixShort, sha256Hex, nil
}

// Service manages users, browser sessions, and personal API tokens.
type Service struct {
	store *store.Store
}

// NewService creates a new auth Service backed by st.
func NewService(st *store.Store) *Service {
	return &Service{store: st}
}

// CreateUser registers a new user account with validated fields and a bcrypt-hashed password.
// An empty defaultCurrency falls back to domain.FallbackCurrency.
func (s *Service) CreateUser(ctx context.Context, name, email, password, paymentMethod, paymentHandle, defaultCurrency string) (*domain.User, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrInvalidName
	}

	email = normalizeEmail(email)
	if !isValidEmail(email) {
		return nil, ErrInvalidEmail
	}

	if len(password) < 6 {
		return nil, ErrPasswordTooShort
	}

	paymentMethod = strings.ToLower(strings.TrimSpace(paymentMethod))
	if !domain.IsValidPaymentMethod(paymentMethod, true) {
		return nil, ErrInvalidPaymentMethod
	}
	paymentHandle = strings.TrimSpace(paymentHandle)

	defaultCurrency, err := normalizeCurrencyOrFallback(defaultCurrency)
	if err != nil {
		return nil, err
	}

	passwordHash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	user := &domain.User{
		ID:              store.NewID("usr"),
		Name:            name,
		Email:           email,
		PasswordHash:    passwordHash,
		PaymentMethod:   paymentMethod,
		PaymentHandle:   paymentHandle,
		DefaultCurrency: defaultCurrency,
		CreatedAt:       now,
	}

	_, err = s.store.DB().ExecContext(
		ctx,
		`INSERT INTO users (id, name, email, password_hash, payment_method, payment_handle, default_currency, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		user.ID,
		user.Name,
		user.Email,
		user.PasswordHash,
		user.PaymentMethod,
		user.PaymentHandle,
		user.DefaultCurrency,
		formatTime(user.CreatedAt),
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return nil, ErrEmailTaken
		}
		return nil, fmt.Errorf("insert user: %w", err)
	}

	return user, nil
}

// AuthenticateUser verifies an email and password pair and returns the matching user.
func (s *Service) AuthenticateUser(ctx context.Context, email, password string) (*domain.User, error) {
	email = normalizeEmail(email)
	if email == "" || password == "" {
		return nil, ErrInvalidCredentials
	}

	row := s.store.DB().QueryRowContext(
		ctx,
		`SELECT id, name, email, password_hash, payment_method, payment_handle, default_currency, created_at
		 FROM users
		 WHERE email = ?`,
		email,
	)
	user, err := scanUser(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Perform a dummy bcrypt verification so unknown-email logins do not return
			// noticeably faster than wrong-password logins.
			_ = VerifyPassword(getDummyPasswordHash(), password)
			return nil, ErrInvalidCredentials
		}
		return nil, fmt.Errorf("query user by email: %w", err)
	}

	if user.PasswordHash == "" {
		// Keep constant-time behavior for SSO-only accounts that have no local password.
		_ = VerifyPassword(getDummyPasswordHash(), password)
		return nil, ErrInvalidCredentials
	}

	if !VerifyPassword(user.PasswordHash, password) {
		return nil, ErrInvalidCredentials
	}

	return user, nil
}

// OAuthUserResult describes the outcome of FindOrCreateOAuthUser.
type OAuthUserResult struct {
	User               *domain.User
	Created            bool
	LinkedFromPassword bool
}

// FindOrCreateOAuthUser resolves an authenticated external OIDC identity (currently "google")
// to a local user account. Lookup order:
//  1. Existing user_identities row for (provider, providerSubject) -> returns existing user (Created=false).
//  2. Existing user row matching verified email:
//     - If already linked to a DIFFERENT provider_subject for this provider -> returns ErrOAuthAccountConflict.
//     - Otherwise links user_identities, and to prevent pre-account takeover on unverified password accounts,
//       clears password_hash, payout details, active sessions, and revokes existing API tokens (LinkedFromPassword=true).
//  3. Creates a new SSO-only user (empty password_hash) and links user_identities (Created=true).
//
// defaultCurrency only applies when a new user is created (empty -> domain.FallbackCurrency).
//
// Callers MUST verify email_verified == true from the OIDC provider before calling this method.
func (s *Service) FindOrCreateOAuthUser(ctx context.Context, provider, providerSubject, email, displayName, defaultCurrency string) (*OAuthUserResult, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != "google" {
		return nil, fmt.Errorf("unsupported oauth provider %q", provider)
	}
	providerSubject = strings.TrimSpace(providerSubject)
	if providerSubject == "" {
		return nil, errors.New("oauth subject must not be empty")
	}
	email = normalizeEmail(email)
	if !isValidEmail(email) {
		return nil, ErrInvalidEmail
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		if at := strings.IndexByte(email, '@'); at > 0 {
			displayName = email[:at]
		} else {
			displayName = "Member"
		}
	}
	if len([]rune(displayName)) > 80 {
		displayName = string([]rune(displayName)[:80])
	}
	defaultCurrency, err := normalizeCurrencyOrFallback(defaultCurrency)
	if err != nil {
		return nil, err
	}

	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin oauth user tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 1. Existing linked identity by (provider, provider_subject).
	var linkedUserID string
	var linkedEmail string
	err = tx.QueryRowContext(
		ctx,
		`SELECT user_id, email
		 FROM user_identities
		 WHERE provider = ? AND provider_subject = ?`,
		provider,
		providerSubject,
	).Scan(&linkedUserID, &linkedEmail)
	if err == nil {
		if linkedEmail != email {
			_, _ = tx.ExecContext(
				ctx,
				`UPDATE user_identities SET email = ? WHERE provider = ? AND provider_subject = ?`,
				email,
				provider,
				providerSubject,
			)
		}
		user, uErr := scanUser(tx.QueryRowContext(
			ctx,
			`SELECT id, name, email, password_hash, payment_method, payment_handle, default_currency, created_at
			 FROM users
			 WHERE id = ?`,
			linkedUserID,
		))
		if uErr != nil {
			return nil, fmt.Errorf("load linked oauth user: %w", uErr)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit oauth user lookup: %w", err)
		}
		return &OAuthUserResult{User: user}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("query user_identities: %w", err)
	}

	now := time.Now().UTC().Truncate(time.Second)

	// 2. Existing local account matching verified email -> link identity only if not already
	// linked to a different subject for this provider, and reset unverified password/session/token/payout state.
	existingUser, err := scanUser(tx.QueryRowContext(
		ctx,
		`SELECT id, name, email, password_hash, payment_method, payment_handle, default_currency, created_at
		 FROM users
		 WHERE email = ?`,
		email,
	))
	if err == nil {
		var existingProviderSubject string
		subErr := tx.QueryRowContext(
			ctx,
			`SELECT provider_subject
			 FROM user_identities
			 WHERE user_id = ? AND provider = ?
			 LIMIT 1`,
			existingUser.ID,
			provider,
		).Scan(&existingProviderSubject)
		if subErr == nil && existingProviderSubject != "" {
			return nil, ErrOAuthAccountConflict
		}
		if subErr != nil && !errors.Is(subErr, sql.ErrNoRows) {
			return nil, fmt.Errorf("check existing oauth identity: %w", subErr)
		}

		linkedFromPassword := existingUser.PasswordHash != ""
		if linkedFromPassword {
			// Clear local password and payout details, end all existing sessions, and revoke all API tokens
			// so an unverified pre-registered password account cannot retain access or hijack payouts.
			if _, updErr := tx.ExecContext(
				ctx,
				`UPDATE users
				 SET password_hash = '', payment_method = '', payment_handle = ''
				 WHERE id = ?`,
				existingUser.ID,
			); updErr != nil {
				return nil, fmt.Errorf("reset password account on first oauth link: %w", updErr)
			}
			if _, delErr := tx.ExecContext(
				ctx,
				`DELETE FROM sessions WHERE user_id = ?`,
				existingUser.ID,
			); delErr != nil {
				return nil, fmt.Errorf("clear sessions on first oauth link: %w", delErr)
			}
			if _, revErr := tx.ExecContext(
				ctx,
				`UPDATE api_tokens
				 SET revoked_at = COALESCE(revoked_at, ?)
				 WHERE user_id = ?`,
				formatTime(now),
				existingUser.ID,
			); revErr != nil {
				return nil, fmt.Errorf("revoke api tokens on first oauth link: %w", revErr)
			}
			existingUser.PasswordHash = ""
			existingUser.PaymentMethod = ""
			existingUser.PaymentHandle = ""
		}

		identityID := store.NewID("oid")
		if _, insErr := tx.ExecContext(
			ctx,
			`INSERT INTO user_identities (id, provider, provider_subject, user_id, email, created_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			identityID,
			provider,
			providerSubject,
			existingUser.ID,
			email,
			formatTime(now),
		); insErr != nil {
			return nil, fmt.Errorf("link oauth identity to existing user: %w", insErr)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit oauth identity link: %w", err)
		}
		return &OAuthUserResult{
			User:               existingUser,
			LinkedFromPassword: linkedFromPassword,
		}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("query existing user by email: %w", err)
	}

	// 3. Brand-new SSO-only user (empty password_hash).
	user := &domain.User{
		ID:              store.NewID("usr"),
		Name:            displayName,
		Email:           email,
		PasswordHash:    "",
		PaymentMethod:   "",
		PaymentHandle:   "",
		DefaultCurrency: defaultCurrency,
		CreatedAt:       now,
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO users (id, name, email, password_hash, payment_method, payment_handle, default_currency, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		user.ID,
		user.Name,
		user.Email,
		user.PasswordHash,
		user.PaymentMethod,
		user.PaymentHandle,
		user.DefaultCurrency,
		formatTime(user.CreatedAt),
	); err != nil {
		return nil, fmt.Errorf("insert oauth user: %w", err)
	}

	identityID := store.NewID("oid")
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO user_identities (id, provider, provider_subject, user_id, email, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		identityID,
		provider,
		providerSubject,
		user.ID,
		email,
		formatTime(now),
	); err != nil {
		return nil, fmt.Errorf("insert oauth identity: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit new oauth user: %w", err)
	}
	return &OAuthUserResult{User: user, Created: true}, nil
}

// GetUserByID retrieves a user by their unique ID.
func (s *Service) GetUserByID(ctx context.Context, userID string) (*domain.User, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, ErrUserNotFound
	}

	row := s.store.DB().QueryRowContext(
		ctx,
		`SELECT id, name, email, password_hash, payment_method, payment_handle, default_currency, created_at
		 FROM users
		 WHERE id = ?`,
		userID,
	)
	user, err := scanUser(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("query user by id: %w", err)
	}
	return user, nil
}

// UpdateUserProfile updates a user's display name and payout preferences.
func (s *Service) UpdateUserProfile(ctx context.Context, userID, name, paymentMethod, paymentHandle, defaultCurrency string) (*domain.User, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, ErrUserNotFound
	}

	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrInvalidName
	}

	paymentMethod = strings.ToLower(strings.TrimSpace(paymentMethod))
	if !domain.IsValidPaymentMethod(paymentMethod, true) {
		return nil, ErrInvalidPaymentMethod
	}
	paymentHandle = strings.TrimSpace(paymentHandle)
	defaultCurrency, err := normalizeCurrency(defaultCurrency)
	if err != nil {
		return nil, err
	}

	res, err := s.store.DB().ExecContext(
		ctx,
		`UPDATE users
		 SET name = ?, payment_method = ?, payment_handle = ?, default_currency = ?
		 WHERE id = ?`,
		name,
		paymentMethod,
		paymentHandle,
		defaultCurrency,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("update user profile: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("check updated user rows: %w", err)
	}
	if affected == 0 {
		return nil, ErrUserNotFound
	}

	return s.GetUserByID(ctx, userID)
}

// UpdateUserProfileForSession updates a user's profile atomically only while the
// authorizing browser session still exists and has not expired (closing the mid-request
// TOCTOU window if the session is revoked by logout or first-time OAuth linking).
func (s *Service) UpdateUserProfileForSession(ctx context.Context, userID, sessionTokenHash, name, paymentMethod, paymentHandle, defaultCurrency string) (*domain.User, error) {
	userID = strings.TrimSpace(userID)
	sessionTokenHash = strings.TrimSpace(sessionTokenHash)
	if userID == "" {
		return nil, ErrUserNotFound
	}
	if sessionTokenHash == "" {
		return nil, ErrSessionNotFound
	}

	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrInvalidName
	}

	paymentMethod = strings.ToLower(strings.TrimSpace(paymentMethod))
	if !domain.IsValidPaymentMethod(paymentMethod, true) {
		return nil, ErrInvalidPaymentMethod
	}
	paymentHandle = strings.TrimSpace(paymentHandle)
	defaultCurrency, err := normalizeCurrency(defaultCurrency)
	if err != nil {
		return nil, err
	}

	now := formatTime(time.Now().UTC())
	res, err := s.store.DB().ExecContext(
		ctx,
		`UPDATE users
		 SET name = ?, payment_method = ?, payment_handle = ?, default_currency = ?
		 WHERE id = ?
		   AND EXISTS (
		     SELECT 1 FROM sessions
		     WHERE token_hash = ? AND user_id = ? AND expires_at > ?
		   )`,
		name,
		paymentMethod,
		paymentHandle,
		defaultCurrency,
		userID,
		sessionTokenHash,
		userID,
		now,
	)
	if err != nil {
		return nil, fmt.Errorf("update user profile for session: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("check updated user rows: %w", err)
	}
	if affected == 0 {
		return nil, ErrSessionNotFound
	}

	return s.GetUserByID(ctx, userID)
}

// CreateSession creates a new persisted session for userID and returns the plaintext
// session token, CSRF token, and expiration timestamp.
func (s *Service) CreateSession(ctx context.Context, userID string, ttl time.Duration) (sessionToken, csrfToken string, expiresAt time.Time, err error) {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}

	sessionToken, _, tokenHash, err := GenerateToken("ses")
	if err != nil {
		return "", "", time.Time{}, err
	}

	csrfToken, _, _, err = GenerateToken("csrf")
	if err != nil {
		return "", "", time.Time{}, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	expiresAt = now.Add(ttl)

	_, err = s.store.DB().ExecContext(
		ctx,
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		tokenHash,
		userID,
		csrfToken,
		formatTime(expiresAt),
		formatTime(now),
	)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("insert session: %w", err)
	}

	return sessionToken, csrfToken, expiresAt, nil
}

// CreateSessionForPasswordHash creates a persisted session only if userID still has
// the exact non-empty password_hash verified during AuthenticateUser, closing the race
// window where first-time Google OAuth linking clears password_hash mid-login.
func (s *Service) CreateSessionForPasswordHash(ctx context.Context, userID, expectedPasswordHash string, ttl time.Duration) (sessionToken, csrfToken string, expiresAt time.Time, err error) {
	if strings.TrimSpace(expectedPasswordHash) == "" {
		return "", "", time.Time{}, ErrInvalidCredentials
	}
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}

	sessionToken, _, tokenHash, err := GenerateToken("ses")
	if err != nil {
		return "", "", time.Time{}, err
	}

	csrfToken, _, _, err = GenerateToken("csrf")
	if err != nil {
		return "", "", time.Time{}, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	expiresAt = now.Add(ttl)

	res, err := s.store.DB().ExecContext(
		ctx,
		`INSERT INTO sessions (token_hash, user_id, csrf_token, expires_at, created_at)
		 SELECT ?, ?, ?, ?, ?
		 WHERE EXISTS (
		   SELECT 1 FROM users
		   WHERE id = ? AND password_hash = ? AND password_hash <> ''
		 )`,
		tokenHash,
		userID,
		csrfToken,
		formatTime(expiresAt),
		formatTime(now),
		userID,
		expectedPasswordHash,
	)
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("insert conditional session: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return "", "", time.Time{}, fmt.Errorf("check conditional session rows: %w", err)
	}
	if affected == 0 {
		return "", "", time.Time{}, ErrInvalidCredentials
	}

	return sessionToken, csrfToken, expiresAt, nil
}

// LookupSession resolves a plaintext session token to its user and CSRF token.
// Expired sessions are removed and rejected with ErrSessionExpired.
func (s *Service) LookupSession(ctx context.Context, sessionToken string) (user *domain.User, csrfToken string, err error) {
	sessionToken = strings.TrimSpace(sessionToken)
	if sessionToken == "" {
		return nil, "", ErrSessionNotFound
	}

	tokenHash := HashToken(sessionToken)

	var (
		u            domain.User
		createdAtRaw any
		expiresAtRaw any
	)
	err = s.store.DB().QueryRowContext(
		ctx,
		`SELECT u.id, u.name, u.email, u.password_hash, u.payment_method, u.payment_handle, u.default_currency, u.created_at,
		        s.csrf_token, s.expires_at
		 FROM sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ?`,
		tokenHash,
	).Scan(
		&u.ID,
		&u.Name,
		&u.Email,
		&u.PasswordHash,
		&u.PaymentMethod,
		&u.PaymentHandle,
		&u.DefaultCurrency,
		&createdAtRaw,
		&csrfToken,
		&expiresAtRaw,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrSessionNotFound
		}
		return nil, "", fmt.Errorf("lookup session: %w", err)
	}

	u.CreatedAt, err = parseSQLiteTime(createdAtRaw)
	if err != nil {
		return nil, "", fmt.Errorf("parse user created_at: %w", err)
	}

	expiresAt, err := parseSQLiteTime(expiresAtRaw)
	if err != nil {
		return nil, "", fmt.Errorf("parse session expires_at: %w", err)
	}

	if !expiresAt.After(time.Now().UTC()) {
		_, _ = s.store.DB().ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
		return nil, "", ErrSessionExpired
	}

	return &u, csrfToken, nil
}

// DeleteSession revokes a browser session by its plaintext token.
func (s *Service) DeleteSession(ctx context.Context, sessionToken string) error {
	sessionToken = strings.TrimSpace(sessionToken)
	if sessionToken == "" {
		return nil
	}

	tokenHash := HashToken(sessionToken)
	if _, err := s.store.DB().ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// CreateAPIToken creates a scoped personal access token for userID.
// The plaintext token is returned once and only its SHA-256 hash is stored.
func (s *Service) CreateAPIToken(ctx context.Context, userID, name string, scopes []string) (plaintext string, token *domain.APIToken, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, ErrInvalidName
	}

	cleanScopes, err := ValidateScopes(scopes)
	if err != nil {
		return "", nil, err
	}

	scopesJSON, err := json.Marshal(cleanScopes)
	if err != nil {
		return "", nil, fmt.Errorf("marshal scopes: %w", err)
	}

	plaintext, prefixShort, tokenHash, err := GenerateToken("swf")
	if err != nil {
		return "", nil, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	tok := &domain.APIToken{
		ID:          store.NewID("tok"),
		UserID:      userID,
		Name:        name,
		TokenPrefix: prefixShort,
		Scopes:      cleanScopes,
		CreatedAt:   now,
	}

	_, err = s.store.DB().ExecContext(
		ctx,
		`INSERT INTO api_tokens (id, user_id, name, token_prefix, token_hash, scopes, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		tok.ID,
		tok.UserID,
		tok.Name,
		tok.TokenPrefix,
		tokenHash,
		string(scopesJSON),
		formatTime(tok.CreatedAt),
	)
	if err != nil {
		return "", nil, fmt.Errorf("insert api token: %w", err)
	}

	return plaintext, tok, nil
}

// CreateAPITokenForSession creates a scoped personal access token atomically only
// while the authorizing browser session is still active and unexpired.
func (s *Service) CreateAPITokenForSession(ctx context.Context, userID, sessionTokenHash, name string, scopes []string) (plaintext string, token *domain.APIToken, err error) {
	sessionTokenHash = strings.TrimSpace(sessionTokenHash)
	if sessionTokenHash == "" {
		return "", nil, ErrSessionNotFound
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil, ErrInvalidName
	}

	cleanScopes, err := ValidateScopes(scopes)
	if err != nil {
		return "", nil, err
	}

	scopesJSON, err := json.Marshal(cleanScopes)
	if err != nil {
		return "", nil, fmt.Errorf("marshal scopes: %w", err)
	}

	plaintext, prefixShort, tokenHash, err := GenerateToken("swf")
	if err != nil {
		return "", nil, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	tok := &domain.APIToken{
		ID:          store.NewID("tok"),
		UserID:      userID,
		Name:        name,
		TokenPrefix: prefixShort,
		Scopes:      cleanScopes,
		CreatedAt:   now,
	}

	res, err := s.store.DB().ExecContext(
		ctx,
		`INSERT INTO api_tokens (id, user_id, name, token_prefix, token_hash, scopes, created_at)
		 SELECT ?, ?, ?, ?, ?, ?, ?
		 WHERE EXISTS (
		   SELECT 1 FROM sessions
		   WHERE token_hash = ? AND user_id = ? AND expires_at > ?
		 )`,
		tok.ID,
		tok.UserID,
		tok.Name,
		tok.TokenPrefix,
		tokenHash,
		string(scopesJSON),
		formatTime(tok.CreatedAt),
		sessionTokenHash,
		userID,
		formatTime(now),
	)
	if err != nil {
		return "", nil, fmt.Errorf("insert api token for session: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return "", nil, fmt.Errorf("check inserted api token rows: %w", err)
	}
	if affected == 0 {
		return "", nil, ErrSessionNotFound
	}

	return plaintext, tok, nil
}

// ListAPITokens returns all API tokens belonging to userID without exposing token hashes or secrets.
func (s *Service) ListAPITokens(ctx context.Context, userID string) ([]domain.APIToken, error) {
	rows, err := s.store.DB().QueryContext(
		ctx,
		`SELECT id, user_id, name, token_prefix, scopes, last_used_at, created_at, revoked_at
		 FROM api_tokens
		 WHERE user_id = ?
		 ORDER BY created_at DESC, id DESC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	defer rows.Close()

	tokens := make([]domain.APIToken, 0)
	for rows.Next() {
		var (
			tok           domain.APIToken
			scopesRaw     string
			lastUsedRaw   any
			createdAtRaw  any
			revokedAtRaw  any
		)
		if err := rows.Scan(
			&tok.ID,
			&tok.UserID,
			&tok.Name,
			&tok.TokenPrefix,
			&scopesRaw,
			&lastUsedRaw,
			&createdAtRaw,
			&revokedAtRaw,
		); err != nil {
			return nil, fmt.Errorf("scan api token: %w", err)
		}

		if err := json.Unmarshal([]byte(scopesRaw), &tok.Scopes); err != nil {
			return nil, fmt.Errorf("unmarshal token scopes: %w", err)
		}
		if tok.Scopes == nil {
			tok.Scopes = []string{}
		}

		tok.CreatedAt, err = parseSQLiteTime(createdAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse token created_at: %w", err)
		}
		tok.LastUsedAt, err = parseNullableSQLiteTime(lastUsedRaw)
		if err != nil {
			return nil, fmt.Errorf("parse token last_used_at: %w", err)
		}
		tok.RevokedAt, err = parseNullableSQLiteTime(revokedAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse token revoked_at: %w", err)
		}

		tokens = append(tokens, tok)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate api tokens: %w", err)
	}
	return tokens, nil
}

// RevokeAPIToken marks an API token owned by userID as revoked.
func (s *Service) RevokeAPIToken(ctx context.Context, userID, tokenID string) error {
	userID = strings.TrimSpace(userID)
	tokenID = strings.TrimSpace(tokenID)
	if userID == "" || tokenID == "" {
		return ErrTokenNotFound
	}

	var exists int
	if err := s.store.DB().QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM api_tokens WHERE id = ? AND user_id = ?`,
		tokenID,
		userID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("check api token existence: %w", err)
	}
	if exists == 0 {
		return ErrTokenNotFound
	}

	now := time.Now().UTC().Truncate(time.Second)
	_, err := s.store.DB().ExecContext(
		ctx,
		`UPDATE api_tokens
		 SET revoked_at = COALESCE(revoked_at, ?)
		 WHERE id = ? AND user_id = ?`,
		formatTime(now),
		tokenID,
		userID,
	)
	if err != nil {
		return fmt.Errorf("revoke api token: %w", err)
	}
	return nil
}

// LookupAPIToken validates a plaintext Bearer token, verifies it is not revoked,
// updates its last_used_at timestamp, and returns the owning user and token metadata.
func (s *Service) LookupAPIToken(ctx context.Context, plaintext string) (*domain.User, *domain.APIToken, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return nil, nil, ErrInvalidToken
	}

	tokenHash := HashToken(plaintext)

	var (
		u                domain.User
		tok              domain.APIToken
		userCreatedRaw   any
		scopesRaw        string
		lastUsedRaw      any
		tokenCreatedRaw  any
		revokedAtRaw     any
	)
	err := s.store.DB().QueryRowContext(
		ctx,
		`SELECT u.id, u.name, u.email, u.password_hash, u.payment_method, u.payment_handle, u.default_currency, u.created_at,
		        t.id, t.user_id, t.name, t.token_prefix, t.scopes, t.last_used_at, t.created_at, t.revoked_at
		 FROM api_tokens t
		 JOIN users u ON u.id = t.user_id
		 WHERE t.token_hash = ?`,
		tokenHash,
	).Scan(
		&u.ID,
		&u.Name,
		&u.Email,
		&u.PasswordHash,
		&u.PaymentMethod,
		&u.PaymentHandle,
		&u.DefaultCurrency,
		&userCreatedRaw,
		&tok.ID,
		&tok.UserID,
		&tok.Name,
		&tok.TokenPrefix,
		&scopesRaw,
		&lastUsedRaw,
		&tokenCreatedRaw,
		&revokedAtRaw,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrInvalidToken
		}
		return nil, nil, fmt.Errorf("lookup api token: %w", err)
	}

	if err := json.Unmarshal([]byte(scopesRaw), &tok.Scopes); err != nil {
		return nil, nil, fmt.Errorf("unmarshal token scopes: %w", err)
	}
	if tok.Scopes == nil {
		tok.Scopes = []string{}
	}

	u.CreatedAt, err = parseSQLiteTime(userCreatedRaw)
	if err != nil {
		return nil, nil, fmt.Errorf("parse user created_at: %w", err)
	}
	tok.CreatedAt, err = parseSQLiteTime(tokenCreatedRaw)
	if err != nil {
		return nil, nil, fmt.Errorf("parse token created_at: %w", err)
	}
	tok.RevokedAt, err = parseNullableSQLiteTime(revokedAtRaw)
	if err != nil {
		return nil, nil, fmt.Errorf("parse token revoked_at: %w", err)
	}
	if tok.RevokedAt != nil {
		return nil, nil, ErrTokenRevoked
	}

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := s.store.DB().ExecContext(
		ctx,
		`UPDATE api_tokens SET last_used_at = ? WHERE id = ?`,
		formatTime(now),
		tok.ID,
	); err != nil {
		return nil, nil, fmt.Errorf("update token last_used_at: %w", err)
	}
	tok.LastUsedAt = &now

	return &u, &tok, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

// normalizeCurrency canonicalizes a supported ISO 4217 code ("cad" -> "CAD").
func normalizeCurrency(code string) (string, error) {
	info, ok := domain.LookupCurrency(code)
	if !ok {
		return "", fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, code)
	}
	return info.Code, nil
}

// normalizeCurrencyOrFallback is normalizeCurrency with "" meaning domain.FallbackCurrency.
func normalizeCurrencyOrFallback(code string) (string, error) {
	if strings.TrimSpace(code) == "" {
		return domain.FallbackCurrency, nil
	}
	return normalizeCurrency(code)
}

func scanUser(row rowScanner) (*domain.User, error) {
	var (
		u            domain.User
		createdAtRaw any
	)
	if err := row.Scan(
		&u.ID,
		&u.Name,
		&u.Email,
		&u.PasswordHash,
		&u.PaymentMethod,
		&u.PaymentHandle,
		&u.DefaultCurrency,
		&createdAtRaw,
	); err != nil {
		return nil, err
	}
	createdAt, err := parseSQLiteTime(createdAtRaw)
	if err != nil {
		return nil, err
	}
	u.CreatedAt = createdAt
	return &u, nil
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func isValidEmail(email string) bool {
	if email == "" || strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 {
		return false
	}
	// Reject multiple '@' characters.
	if strings.IndexByte(email[at+1:], '@') >= 0 {
		return false
	}
	return true
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "constraint failed: UNIQUE")
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func parseNullableSQLiteTime(v any) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	t, err := parseSQLiteTime(v)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func parseSQLiteTime(v any) (time.Time, error) {
	switch val := v.(type) {
	case time.Time:
		return val.UTC(), nil
	case string:
		return parseTimeString(val)
	case []byte:
		return parseTimeString(string(val))
	default:
		return time.Time{}, fmt.Errorf("unsupported time value %T", v)
	}
}

func parseTimeString(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp format %q", s)
}
