package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

const (
	OAuthStateCookieName = "swf_oauth_state"
	oauthStateCookiePath = "/api/v1/auth/google"
	oauthStateTTL        = 10 * time.Minute
	maxNextPathLen       = 512
)

type oauthStatePayload struct {
	State        string `json:"s"`
	Nonce        string `json:"n"`
	CodeVerifier string `json:"v"`
	Next         string `json:"next"`
	Currency     string `json:"cur,omitempty"`
	ExpiresAt    int64  `json:"exp"`
}

type authProvidersResponse struct {
	Google   bool `json:"google"`
	Password bool `json:"password"`
	// EmailVerification reports whether signing up by email needs an emailed code.
	EmailVerification bool   `json:"email_verification"`
	TurnstileSiteKey  string `json:"turnstile_site_key,omitempty"`
}

// AuthProviders handles GET /api/v1/auth/providers.
func (h *AuthHandlers) AuthProviders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	res := authProvidersResponse{
		Google:            h.googleClient != nil,
		Password:          h.cfg.PasswordAuthEnabled(),
		EmailVerification: h.cfg.PasswordAuthEnabled() && h.mailer != nil,
	}
	if res.EmailVerification && h.botCheck != nil {
		res.TurnstileSiteKey = h.cfg.TurnstileSiteKey
	}
	WriteJSON(w, http.StatusOK, res)
}

// GoogleStart handles GET /api/v1/auth/google/start?next=...&currency=...
// The optional currency becomes the default currency if this sign-in creates a new account.
func (h *AuthHandlers) GoogleStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if h.googleClient == nil {
		WriteError(w, http.StatusServiceUnavailable, "OAUTH_NOT_CONFIGURED", "Google sign-in is not configured on this server", nil)
		return
	}

	safeNext := sanitizeNextPath(r.URL.Query().Get("next"))
	var currency string
	if info, ok := domain.LookupCurrency(r.URL.Query().Get("currency")); ok {
		currency = info.Code
	}

	state, err := auth.GenerateRandomBase64URL(32)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to start Google sign-in", nil)
		return
	}
	nonce, err := auth.GenerateRandomBase64URL(32)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to start Google sign-in", nil)
		return
	}
	codeVerifier, err := auth.GenerateRandomBase64URL(32)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to start Google sign-in", nil)
		return
	}

	expiresAt := time.Now().UTC().Add(oauthStateTTL)
	cookieValue, err := h.encodeOAuthStateCookie(oauthStatePayload{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: codeVerifier,
		Next:         safeNext,
		Currency:     currency,
		ExpiresAt:    expiresAt.Unix(),
	})
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to start Google sign-in", nil)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     OAuthStateCookieName,
		Value:    cookieValue,
		Path:     oauthStateCookiePath,
		HttpOnly: true,
		Secure:   h.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  expiresAt,
		MaxAge:   int(oauthStateTTL.Seconds()),
	})

	authURL := h.googleClient.AuthCodeURL(state, nonce, codeVerifier)
	http.Redirect(w, r, authURL, http.StatusFound)
}

// GoogleCallback handles GET /api/v1/auth/google/callback.
func (h *AuthHandlers) GoogleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if h.googleClient == nil {
		WriteError(w, http.StatusServiceUnavailable, "OAUTH_NOT_CONFIGURED", "Google sign-in is not configured on this server", nil)
		return
	}

	// Read and verify the signed state cookie first without clearing a potentially newer sign-in attempt.
	safeNext := "/"
	cookie, err := r.Cookie(OAuthStateCookieName)
	var savedState *oauthStatePayload
	if err == nil && strings.TrimSpace(cookie.Value) != "" {
		if decoded, decErr := h.decodeOAuthStateCookie(cookie.Value); decErr == nil {
			savedState = decoded
			safeNext = sanitizeNextPath(decoded.Next)
		}
	}

	queryState := strings.TrimSpace(r.URL.Query().Get("state"))
	stateMatches := savedState != nil && queryState != "" &&
		subtle.ConstantTimeCompare([]byte(queryState), []byte(savedState.State)) == 1

	// Handle user cancellation or provider error cleanly.
	if oauthErr := strings.TrimSpace(r.URL.Query().Get("error")); oauthErr != "" {
		if stateMatches {
			h.clearOAuthStateCookie(w, r)
		}
		errCode := "google_failed"
		if strings.EqualFold(oauthErr, "access_denied") {
			errCode = "google_cancelled"
		}
		http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", errCode), http.StatusFound)
		return
	}

	if savedState == nil {
		slog.Default().Warn("google oauth callback rejected: missing or expired state cookie")
		http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", "google_state_expired"), http.StatusFound)
		return
	}

	if !stateMatches {
		slog.Default().Warn("google oauth callback rejected: state mismatch")
		http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", "google_state_expired"), http.StatusFound)
		return
	}

	// State matched this exact attempt — consume the one-time state cookie now.
	h.clearOAuthStateCookie(w, r)

	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		slog.Default().Warn("google oauth callback rejected: missing authorization code")
		http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", "google_failed"), http.StatusFound)
		return
	}

	claims, err := h.googleClient.ExchangeAndVerify(r.Context(), code, savedState.CodeVerifier, savedState.Nonce)
	if err != nil {
		errCode := "google_failed"
		if errors.Is(err, auth.ErrEmailNotVerified) {
			errCode = "google_email_unverified"
		}
		slog.Default().Warn("google oauth verification failed", "reason", errCode)
		http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", errCode), http.StatusFound)
		return
	}

	res, err := h.authSvc.FindOrCreateOAuthUser(
		r.Context(),
		"google",
		claims.Subject,
		claims.Email,
		claims.Name,
		signupCurrency(savedState.Currency, r),
	)
	if err != nil {
		if errors.Is(err, auth.ErrOAuthAccountConflict) {
			slog.Default().Warn("google oauth account conflict: email already linked to different google subject")
			http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", "google_account_conflict"), http.StatusFound)
			return
		}
		slog.Default().Error("google oauth account resolution failed", "error", err)
		http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", "google_failed"), http.StatusFound)
		return
	}

	sessionToken, _, expiresAt, err := h.authSvc.CreateSession(r.Context(), res.User.ID, h.sessionTTL)
	if err != nil {
		slog.Default().Error("google oauth session creation failed", "error", err)
		http.Redirect(w, r, appendQueryParam(safeNext, "auth_error", "google_failed"), http.StatusFound)
		return
	}

	h.setSessionCookie(w, r, sessionToken, expiresAt)

	target := safeNext
	if res.Created {
		target = appendQueryParam(target, "welcome", "1")
	} else if res.LinkedFromPassword {
		target = appendQueryParam(target, "linked", "1")
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (h *AuthHandlers) clearOAuthStateCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     OAuthStateCookieName,
		Value:    "",
		Path:     oauthStateCookiePath,
		HttpOnly: true,
		Secure:   h.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
	})
}

func (h *AuthHandlers) oauthStateHMACKey() []byte {
	secret := h.cfg.GoogleClientSecret
	if secret == "" && h.googleClient != nil {
		secret = h.googleClient.ClientSecret
	}
	sum := sha256.Sum256([]byte("swf-oauth-state-v1:" + secret))
	return sum[:]
}

func (h *AuthHandlers) encodeOAuthStateCookie(p oauthStatePayload) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, h.oauthStateHMACKey())
	_, _ = mac.Write([]byte(payloadB64))
	sigB64 := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payloadB64 + "." + sigB64, nil
}

func (h *AuthHandlers) decodeOAuthStateCookie(value string) (*oauthStatePayload, error) {
	payloadB64, sigB64, ok := strings.Cut(strings.TrimSpace(value), ".")
	if !ok || payloadB64 == "" || sigB64 == "" {
		return nil, errors.New("malformed oauth state cookie")
	}

	gotSig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return nil, errors.New("invalid oauth state signature encoding")
	}
	mac := hmac.New(sha256.New, h.oauthStateHMACKey())
	_, _ = mac.Write([]byte(payloadB64))
	expectedSig := mac.Sum(nil)
	if subtle.ConstantTimeCompare(gotSig, expectedSig) != 1 {
		return nil, errors.New("oauth state signature mismatch")
	}

	raw, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return nil, errors.New("invalid oauth state payload encoding")
	}

	var p oauthStatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("invalid oauth state payload json")
	}
	if p.State == "" || p.Nonce == "" || p.CodeVerifier == "" {
		return nil, errors.New("incomplete oauth state payload")
	}
	if p.ExpiresAt <= 0 || time.Now().UTC().Unix() > p.ExpiresAt {
		return nil, errors.New("oauth state expired")
	}
	return &p, nil
}

// sanitizeNextPath enforces a strict same-origin relative path to prevent open redirects.
func sanitizeNextPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxNextPathLen {
		return "/"
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/\\") {
		return "/"
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return "/"
	}
	if parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil {
		return "/"
	}
	// Validate decoded path as well so percent-encoded backslashes (%5c), double slashes, or control chars cannot escape origin.
	if !strings.HasPrefix(parsed.Path, "/") || strings.HasPrefix(parsed.Path, "//") {
		return "/"
	}
	for i := 0; i < len(parsed.Path); i++ {
		c := parsed.Path[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "/"
		}
	}
	lowerPath := strings.ToLower(parsed.Path)
	if lowerPath == "/api" || strings.HasPrefix(lowerPath, "/api/") {
		return "/"
	}

	// Rebuild cleanly using EscapedPath without fragment or scheme/host components.
	out := parsed.EscapedPath()
	if !strings.HasPrefix(out, "/") || strings.HasPrefix(out, "//") {
		return "/"
	}
	if parsed.RawQuery != "" {
		out += "?" + parsed.RawQuery
	}
	return out
}

func appendQueryParam(pathStr, key, val string) string {
	parsed, err := url.Parse(sanitizeNextPath(pathStr))
	if err != nil {
		parsed = &url.URL{Path: "/"}
	}
	q := parsed.Query()
	q.Set(key, val)
	parsed.RawQuery = q.Encode()
	return parsed.String()
}
