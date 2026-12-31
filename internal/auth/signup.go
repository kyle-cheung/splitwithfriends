package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const (
	signupCodeTTL        = 10 * time.Minute
	signupResendDelay    = time.Minute
	signupMaxAttempts    = 5
	signupPendingTTL     = time.Hour
	signupSendWindow     = time.Hour
	signupMaxSends       = 5
	signupCodeDigits     = 6
	maxEmailLength       = 254
	signupCodeUpperBound = 1_000_000
)

// Sentinel errors for email signups that need a code.
var (
	ErrSignupNotFound      = errors.New("signup not found or no longer valid")
	ErrSignupCodeExpired   = errors.New("signup code has expired")
	ErrSignupCodeMalformed = errors.New("enter the 6-digit code from the email")
)

// SignupCodeError reports a wrong code.
type SignupCodeError struct{ AttemptsRemaining int }

func (e *SignupCodeError) Error() string { return "incorrect signup code" }

// SignupThrottleError reports that another code can't be sent yet.
type SignupThrottleError struct {
	RetryAfter time.Duration
	// AddressLimit is true when the address has had its hourly allowance, and false when
	// this signup only has to wait for its next resend.
	AddressLimit bool
}

func (e *SignupThrottleError) Error() string { return "too many signup codes requested" }

// SignupInput is what a person submits to create an email account.
type SignupInput struct {
	Name            string
	Email           string
	Password        string
	PaymentMethod   string
	PaymentHandle   string
	DefaultCurrency string
}

// SignupChallenge is a signup waiting for its code. Code goes in the email and nowhere else.
type SignupChallenge struct {
	VerificationID string
	Email          string
	Code           string
	ExpiresAt      time.Time
	ResendAt       time.Time

	sendID string
	// replaced is the signup as it was before a resend, to put back if the email fails.
	replaced *pendingSignup
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// newPasswordUser validates in and returns the user it describes, without a password hash.
func newPasswordUser(in SignupInput) (*domain.User, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, ErrInvalidName
	}
	email := normalizeEmail(in.Email)
	if !isValidEmail(email) {
		return nil, ErrInvalidEmail
	}
	if len(in.Password) < 6 {
		return nil, ErrPasswordTooShort
	}
	if len(in.Password) > 72 {
		return nil, ErrPasswordTooLong
	}
	paymentMethod := strings.ToLower(strings.TrimSpace(in.PaymentMethod))
	if !domain.IsValidPaymentMethod(paymentMethod, true) {
		return nil, ErrInvalidPaymentMethod
	}
	currency, err := normalizeCurrencyOrFallback(in.DefaultCurrency)
	if err != nil {
		return nil, err
	}
	return &domain.User{
		ID:              store.NewID("usr"),
		Name:            name,
		Email:           email,
		PaymentMethod:   paymentMethod,
		PaymentHandle:   strings.TrimSpace(in.PaymentHandle),
		DefaultCurrency: currency,
		CreatedAt:       time.Now().UTC().Truncate(time.Second),
	}, nil
}

func insertUser(ctx context.Context, db execer, user *domain.User, emailVerifiedAt *time.Time) error {
	var verified any
	if emailVerifiedAt != nil {
		verified = formatTime(*emailVerifiedAt)
	}
	_, err := db.ExecContext(
		ctx,
		`INSERT INTO users (id, name, email, password_hash, payment_method, payment_handle, default_currency, created_at, email_verified_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		user.ID,
		user.Name,
		user.Email,
		user.PasswordHash,
		user.PaymentMethod,
		user.PaymentHandle,
		user.DefaultCurrency,
		formatTime(user.CreatedAt),
		verified,
	)
	if err != nil {
		if isUniqueConstraintErr(err) {
			return ErrEmailTaken
		}
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

// ValidateSignup checks the submitted fields without touching the database.
func (s *Service) ValidateSignup(in SignupInput) error {
	user, err := newPasswordUser(in)
	if err != nil {
		return err
	}
	return checkDeliverable(user.Email)
}

// checkDeliverable accepts only a bare address. A form like "x<a@b.co>" reaches the same inbox
// as "a@b.co" but looks like a different address to the hourly limit.
func checkDeliverable(email string) error {
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > maxEmailLength {
		return ErrInvalidEmail
	}
	return nil
}

// StartSignup stores a signup and returns the code to email. No account exists until
// CompleteSignup. If the email can't be sent, call AbandonSignup.
func (s *Service) StartSignup(ctx context.Context, in SignupInput) (*SignupChallenge, error) {
	user, err := newPasswordUser(in)
	if err != nil {
		return nil, err
	}
	if err := checkDeliverable(user.Email); err != nil {
		return nil, err
	}
	if user.PasswordHash, err = HashPassword(in.Password); err != nil {
		return nil, err
	}
	verificationID, _, idHash, err := GenerateToken("vrf")
	if err != nil {
		return nil, err
	}
	code, err := generateSignupCode()
	if err != nil {
		return nil, err
	}

	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin signup tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(ctx, `DELETE FROM pending_signups WHERE created_at <= ?`, formatTime(now.Add(-signupPendingTTL))); err != nil {
		return nil, fmt.Errorf("clear old signups: %w", err)
	}
	var taken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE email = ?)`, user.Email).Scan(&taken); err != nil {
		return nil, fmt.Errorf("check signup email: %w", err)
	}
	if taken {
		return nil, ErrEmailTaken
	}
	sendID, err := reserveSignupSend(ctx, tx, user.Email, now)
	if err != nil {
		return nil, err
	}

	challenge := &SignupChallenge{
		VerificationID: verificationID,
		Email:          user.Email,
		Code:           code,
		ExpiresAt:      now.Add(signupCodeTTL),
		ResendAt:       now.Add(signupResendDelay),
		sendID:         sendID,
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO pending_signups (id_hash, email, name, password_hash, payment_method, payment_handle, default_currency,
		                              code_hash, code_expires_at, resend_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		idHash,
		user.Email,
		user.Name,
		user.PasswordHash,
		user.PaymentMethod,
		user.PaymentHandle,
		user.DefaultCurrency,
		hashSignupCode(verificationID, code),
		formatTime(challenge.ExpiresAt),
		formatTime(challenge.ResendAt),
		formatTime(now),
	); err != nil {
		return nil, fmt.Errorf("insert pending signup: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit pending signup: %w", err)
	}
	return challenge, nil
}

// RenewSignupCode replaces a signup's code and returns the new one to email. If the email
// can't be sent, call ReleaseSignupResend.
func (s *Service) RenewSignupCode(ctx context.Context, verificationID string) (*SignupChallenge, error) {
	code, err := generateSignupCode()
	if err != nil {
		return nil, err
	}
	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin signup resend tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Truncate(time.Second)
	pending, err := loadPendingSignup(ctx, tx, verificationID, now)
	if err != nil {
		return nil, err
	}
	// Too close to the signup's own deadline to give a new code its full 10 minutes.
	if now.Add(signupCodeTTL).After(pending.createdAt.Add(signupPendingTTL)) {
		return nil, ErrSignupNotFound
	}
	if wait := pending.resendAt.Sub(now); wait > 0 {
		return nil, &SignupThrottleError{RetryAfter: wait}
	}
	sendID, err := reserveSignupSend(ctx, tx, pending.user.Email, now)
	if err != nil {
		return nil, err
	}

	challenge := &SignupChallenge{
		VerificationID: verificationID,
		Email:          pending.user.Email,
		Code:           code,
		ExpiresAt:      now.Add(signupCodeTTL),
		ResendAt:       now.Add(signupResendDelay),
		sendID:         sendID,
		replaced:       pending,
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE pending_signups SET code_hash = ?, attempts = 0, code_expires_at = ?, resend_at = ? WHERE id_hash = ?`,
		hashSignupCode(verificationID, code),
		formatTime(challenge.ExpiresAt),
		formatTime(challenge.ResendAt),
		HashToken(verificationID),
	); err != nil {
		return nil, fmt.Errorf("renew signup code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit signup resend: %w", err)
	}
	return challenge, nil
}

// AbandonSignup removes a signup whose first email couldn't be sent, so it doesn't count
// towards the address's limit.
func (s *Service) AbandonSignup(ctx context.Context, c *SignupChallenge) error {
	if _, err := s.store.DB().ExecContext(ctx, `DELETE FROM pending_signups WHERE id_hash = ?`, HashToken(c.VerificationID)); err != nil {
		return fmt.Errorf("remove abandoned signup: %w", err)
	}
	return s.releaseSignupSend(ctx, c)
}

// ReleaseSignupResend undoes a resend that failed: the earlier code works again, and the
// person can ask for another straight away.
func (s *Service) ReleaseSignupResend(ctx context.Context, c *SignupChallenge) error {
	if _, err := s.store.DB().ExecContext(
		ctx,
		`UPDATE pending_signups SET code_hash = ?, attempts = ?, code_expires_at = ?, resend_at = ?
		 WHERE id_hash = ? AND code_hash = ?`,
		c.replaced.codeHash,
		c.replaced.attempts,
		formatTime(c.replaced.codeExpiresAt),
		formatTime(time.Now()),
		HashToken(c.VerificationID),
		hashSignupCode(c.VerificationID, c.Code),
	); err != nil {
		return fmt.Errorf("reopen signup resend: %w", err)
	}
	return s.releaseSignupSend(ctx, c)
}

func (s *Service) releaseSignupSend(ctx context.Context, c *SignupChallenge) error {
	if _, err := s.store.DB().ExecContext(ctx, `DELETE FROM signup_email_sends WHERE id = ?`, c.sendID); err != nil {
		return fmt.Errorf("release signup send: %w", err)
	}
	return nil
}

// CompleteSignup creates the account once the right code is entered.
func (s *Service) CompleteSignup(ctx context.Context, verificationID, rawCode string) (*domain.User, error) {
	code, err := normalizeSignupCode(rawCode)
	if err != nil {
		return nil, err
	}
	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin signup verify tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Truncate(time.Second)
	pending, err := loadPendingSignup(ctx, tx, verificationID, now)
	if err != nil {
		return nil, err
	}
	if pending.attempts >= signupMaxAttempts || !pending.codeExpiresAt.After(now) {
		return nil, ErrSignupCodeExpired
	}
	if subtle.ConstantTimeCompare([]byte(pending.codeHash), []byte(hashSignupCode(verificationID, code))) != 1 {
		if _, err := tx.ExecContext(ctx, `UPDATE pending_signups SET attempts = attempts + 1 WHERE id_hash = ?`, HashToken(verificationID)); err != nil {
			return nil, fmt.Errorf("count signup attempt: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit signup attempt: %w", err)
		}
		return nil, &SignupCodeError{AttemptsRemaining: signupMaxAttempts - pending.attempts - 1}
	}

	user := pending.user
	user.ID = store.NewID("usr")
	user.CreatedAt = now
	if err := insertUser(ctx, tx, user, &now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM pending_signups WHERE id_hash = ?`, HashToken(verificationID)); err != nil {
		return nil, fmt.Errorf("remove completed signup: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit verified signup: %w", err)
	}
	return user, nil
}

type pendingSignup struct {
	user          *domain.User
	codeHash      string
	attempts      int
	codeExpiresAt time.Time
	resendAt      time.Time
	createdAt     time.Time
}

func loadPendingSignup(ctx context.Context, tx *sql.Tx, verificationID string, now time.Time) (*pendingSignup, error) {
	p := pendingSignup{user: &domain.User{}}
	var expiresRaw, resendRaw, createdRaw any
	err := tx.QueryRowContext(
		ctx,
		`SELECT email, name, password_hash, payment_method, payment_handle, default_currency,
		        code_hash, attempts, code_expires_at, resend_at, created_at
		 FROM pending_signups
		 WHERE id_hash = ?`,
		HashToken(verificationID),
	).Scan(
		&p.user.Email,
		&p.user.Name,
		&p.user.PasswordHash,
		&p.user.PaymentMethod,
		&p.user.PaymentHandle,
		&p.user.DefaultCurrency,
		&p.codeHash,
		&p.attempts,
		&expiresRaw,
		&resendRaw,
		&createdRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSignupNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load pending signup: %w", err)
	}
	for _, field := range []struct {
		raw  any
		dest *time.Time
	}{{expiresRaw, &p.codeExpiresAt}, {resendRaw, &p.resendAt}, {createdRaw, &p.createdAt}} {
		if *field.dest, err = parseSQLiteTime(field.raw); err != nil {
			return nil, fmt.Errorf("parse pending signup time: %w", err)
		}
	}
	if !p.createdAt.Add(signupPendingTTL).After(now) {
		return nil, ErrSignupNotFound
	}
	return &p, nil
}

// reserveSignupSend counts an email against the address's hourly limit before it is sent, so
// simultaneous requests can't slip past it.
func reserveSignupSend(ctx context.Context, tx *sql.Tx, email string, now time.Time) (string, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM signup_email_sends WHERE sent_at <= ?`, formatTime(now.Add(-signupSendWindow))); err != nil {
		return "", fmt.Errorf("clear old signup sends: %w", err)
	}
	var (
		sent      int
		oldestRaw any
	)
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), MIN(sent_at) FROM signup_email_sends WHERE email = ?`, email).Scan(&sent, &oldestRaw); err != nil {
		return "", fmt.Errorf("count signup sends: %w", err)
	}
	if sent >= signupMaxSends {
		oldest, err := parseSQLiteTime(oldestRaw)
		if err != nil {
			return "", fmt.Errorf("parse signup send time: %w", err)
		}
		return "", &SignupThrottleError{RetryAfter: oldest.Add(signupSendWindow).Sub(now), AddressLimit: true}
	}
	id := store.NewID("snd")
	if _, err := tx.ExecContext(ctx, `INSERT INTO signup_email_sends (id, email, sent_at) VALUES (?, ?, ?)`, id, email, formatTime(now)); err != nil {
		return "", fmt.Errorf("record signup send: %w", err)
	}
	return id, nil
}

func generateSignupCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(signupCodeUpperBound))
	if err != nil {
		return "", fmt.Errorf("generate signup code: %w", err)
	}
	return fmt.Sprintf("%0*d", signupCodeDigits, n.Int64()), nil
}

// hashSignupCode mixes in the verification ID, which is itself stored only as a hash, so the
// database alone isn't enough to work out a 6-digit code.
func hashSignupCode(verificationID, code string) string {
	return HashToken(verificationID + ":" + code)
}

func normalizeSignupCode(raw string) (string, error) {
	code := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(raw))
	if len(code) != signupCodeDigits || strings.Trim(code, "0123456789") != "" {
		return "", ErrSignupCodeMalformed
	}
	return code, nil
}
