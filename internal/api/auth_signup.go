package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/email"
	"github.com/kyle-cheung/splitwithfriends/internal/turnstile"
)

// signupBotCheckAction must match the action the web app gives its Turnstile widget.
const signupBotCheckAction = "signup"

type verifySignupRequest struct {
	VerificationID string `json:"verification_id"`
	Code           string `json:"code"`
}

type resendSignupRequest struct {
	VerificationID string `json:"verification_id"`
}

type signupChallengeResponse struct {
	VerificationID string    `json:"verification_id"`
	Email          string    `json:"email"`
	ExpiresAt      time.Time `json:"expires_at"`
	ResendAt       time.Time `json:"resend_at"`
}

// Signup handles POST /api/v1/auth/signup (and /api/v1/auth/register). With email codes
// configured it answers 202 and creates nothing until VerifySignup.
func (h *AuthHandlers) Signup(w http.ResponseWriter, r *http.Request) {
	if !h.requirePasswordSignup(w) {
		return
	}
	mode := h.cfg.SignupMode()
	if mode == config.SignupUnavailable {
		WriteError(w, http.StatusServiceUnavailable, "SIGNUP_UNAVAILABLE", "Email sign-up is temporarily unavailable", nil)
		return
	}

	var req signupRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	input := auth.SignupInput{
		Name:            req.Name,
		Email:           req.Email,
		Password:        req.Password,
		PaymentMethod:   req.PaymentMethod,
		PaymentHandle:   req.PaymentHandle,
		DefaultCurrency: signupCurrency(req.DefaultCurrency, r),
	}

	if mode == config.SignupDirect {
		user, err := h.authSvc.CreateUser(r.Context(), input.Name, input.Email, input.Password, input.PaymentMethod, input.PaymentHandle, input.DefaultCurrency)
		if err != nil {
			writeAuthServiceError(w, err)
			return
		}
		h.startSignupSession(w, r, user)
		return
	}

	// Check the fields first: a Turnstile token works only once, so a typo shouldn't spend it.
	if err := h.authSvc.ValidateSignup(input); err != nil {
		writeAuthServiceError(w, err)
		return
	}
	if !h.passesBotCheck(w, r, req.TurnstileToken) {
		return
	}
	challenge, err := h.authSvc.StartSignup(r.Context(), input)
	if err != nil {
		writeSignupError(w, err)
		return
	}
	h.sendSignupCode(w, r, challenge, h.authSvc.AbandonSignup)
}

// ResendSignupCode handles POST /api/v1/auth/signup/resend.
func (h *AuthHandlers) ResendSignupCode(w http.ResponseWriter, r *http.Request) {
	if !h.requireSignupCodes(w) {
		return
	}
	var req resendSignupRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	challenge, err := h.authSvc.RenewSignupCode(r.Context(), req.VerificationID)
	if err != nil {
		writeSignupError(w, err)
		return
	}
	h.sendSignupCode(w, r, challenge, h.authSvc.ReleaseSignupResend)
}

// VerifySignup handles POST /api/v1/auth/signup/verify.
func (h *AuthHandlers) VerifySignup(w http.ResponseWriter, r *http.Request) {
	if !h.requireSignupCodes(w) {
		return
	}
	var req verifySignupRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	user, err := h.authSvc.CompleteSignup(r.Context(), req.VerificationID, req.Code)
	if err != nil {
		writeSignupError(w, err)
		return
	}
	h.startSignupSession(w, r, user)
}

func (h *AuthHandlers) requirePasswordSignup(w http.ResponseWriter) bool {
	if h.cfg.PasswordAuthEnabled() {
		return true
	}
	WriteError(w, http.StatusForbidden, "PASSWORD_AUTH_DISABLED", "Email and password sign-up is disabled on this server", nil)
	return false
}

func (h *AuthHandlers) requireSignupCodes(w http.ResponseWriter) bool {
	if !h.requirePasswordSignup(w) {
		return false
	}
	if h.mailer != nil {
		return true
	}
	WriteError(w, http.StatusServiceUnavailable, "SIGNUP_UNAVAILABLE", "Sign-up codes are not enabled on this server", nil)
	return false
}

func (h *AuthHandlers) passesBotCheck(w http.ResponseWriter, r *http.Request, token string) bool {
	if h.botCheck == nil {
		return true
	}
	err := h.botCheck.Verify(r.Context(), token, signupBotCheckAction)
	if err == nil {
		return true
	}
	if errors.Is(err, turnstile.ErrRejected) {
		WriteError(w, http.StatusBadRequest, "BOT_CHECK_FAILED", "We couldn't confirm you're not a bot. Please try again", nil)
		return false
	}
	slog.Default().Error("signup bot check unavailable", "error", err)
	WriteError(w, http.StatusServiceUnavailable, "BOT_CHECK_UNAVAILABLE", "Email sign-up is temporarily unavailable. Please try again shortly", nil)
	return false
}

// sendSignupCode emails the code and answers 202. undo runs if the email can't be sent.
func (h *AuthHandlers) sendSignupCode(w http.ResponseWriter, r *http.Request, c *auth.SignupChallenge, undo func(context.Context, *auth.SignupChallenge) error) {
	// Hanging up mid-send must not look like a failed send, or a bot could get its email
	// allowance back every time. The mailer has its own timeout.
	ctx := context.WithoutCancel(r.Context())
	if err := h.mailer.Send(ctx, signupCodeEmail(c)); err != nil {
		slog.Default().Error("send signup code", "error", err)
		if undoErr := undo(ctx, c); undoErr != nil {
			slog.Default().Error("undo unsent signup code", "error", undoErr)
		}
		WriteError(w, http.StatusServiceUnavailable, "EMAIL_SEND_FAILED", "We couldn't send your code. Please try again shortly", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusAccepted, signupChallengeResponse{
		VerificationID: c.VerificationID,
		Email:          c.Email,
		ExpiresAt:      c.ExpiresAt,
		ResendAt:       c.ResendAt,
	})
}

func (h *AuthHandlers) startSignupSession(w http.ResponseWriter, r *http.Request, user *domain.User) {
	sessionToken, csrfToken, expiresAt, err := h.authSvc.CreateSessionForPasswordHash(r.Context(), user.ID, user.PasswordHash, h.sessionTTL)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			WriteError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid email or password", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to create session", nil)
		return
	}
	h.setSessionCookie(w, r, sessionToken, expiresAt)
	w.Header().Set(CSRFHeaderName, csrfToken)
	WriteJSON(w, http.StatusCreated, authSessionResponse{User: user, CSRFToken: csrfToken})
}

// signupCodeEmail contains nothing the person typed, so the form can't be used to send
// someone else a message of the submitter's choosing.
func signupCodeEmail(c *auth.SignupChallenge) email.Message {
	const (
		expiry = "It expires in 10 minutes."
		ignore = "If you didn't try to sign up for Receipt Club, you can ignore this email."
	)
	return email.Message{
		To:      c.Email,
		Subject: "Your Receipt Club sign-up code",
		Text:    fmt.Sprintf("Your Receipt Club sign-up code is %s\n\n%s\n\n%s\n", c.Code, expiry, ignore),
		HTML: fmt.Sprintf(`<div style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif;max-width:420px;margin:0 auto;padding:32px 20px;color:#111827">
<p style="margin:0 0 16px;font-size:15px">Your Receipt Club sign-up code is</p>
<p style="margin:0 0 16px;font-size:32px;font-weight:600;letter-spacing:6px">%s</p>
<p style="margin:0 0 24px;font-size:15px">%s</p>
<p style="margin:0;font-size:13px;color:#6b7280">%s</p>
</div>`, c.Code, expiry, ignore),
	}
}

func writeSignupError(w http.ResponseWriter, err error) {
	var (
		wrong    *auth.SignupCodeError
		throttle *auth.SignupThrottleError
	)
	switch {
	case errors.As(err, &wrong):
		WriteError(w, http.StatusBadRequest, "INVALID_CODE", "That code isn't right", map[string]any{"attempts_remaining": wrong.AttemptsRemaining})
	case errors.As(err, &throttle):
		secs := max(1, int(math.Ceil(throttle.RetryAfter.Seconds())))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		code, message := "RESEND_TOO_SOON", "Please wait before asking for another code"
		if throttle.AddressLimit {
			code, message = "EMAIL_LIMIT_REACHED", "Too many codes have been sent to this address. Please try again later"
		}
		WriteError(w, http.StatusTooManyRequests, code, message, map[string]any{"retry_after_seconds": secs})
	case errors.Is(err, auth.ErrSignupCodeMalformed):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "code"})
	case errors.Is(err, auth.ErrSignupCodeExpired):
		WriteError(w, http.StatusGone, "CODE_EXPIRED", "This code no longer works. Please request a new one", nil)
	case errors.Is(err, auth.ErrSignupNotFound):
		WriteError(w, http.StatusNotFound, "VERIFICATION_NOT_FOUND", "This sign-up has expired or is already finished. Try logging in, or sign up again", nil)
	default:
		writeAuthServiceError(w, err)
	}
}
