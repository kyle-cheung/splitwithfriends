package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// AuthHandlers serves authentication, user profile, and API token management routes.
type AuthHandlers struct {
	authSvc      *auth.Service
	cfg          config.Config
	sessionTTL   time.Duration
	googleClient *auth.GoogleOIDCClient
}

// NewAuthHandlers constructs an AuthHandlers instance.
func NewAuthHandlers(authSvc *auth.Service, cfg config.Config) *AuthHandlers {
	var googleClient *auth.GoogleOIDCClient
	if cfg.GoogleOAuthEnabled() {
		baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		if baseURL == "" {
			baseURL = "http://localhost:8080"
		}
		googleClient = auth.NewGoogleOIDCClient(
			cfg.GoogleClientID,
			cfg.GoogleClientSecret,
			baseURL+"/api/v1/auth/google/callback",
		)
	}
	return NewAuthHandlersWithGoogle(authSvc, cfg, googleClient)
}

// NewAuthHandlersWithGoogle constructs an AuthHandlers instance with an explicit Google OIDC client
// (allowing tests to point at local mock token/JWKS servers).
func NewAuthHandlersWithGoogle(authSvc *auth.Service, cfg config.Config, googleClient *auth.GoogleOIDCClient) *AuthHandlers {
	return &AuthHandlers{
		authSvc:      authSvc,
		cfg:          cfg,
		sessionTTL:   auth.DefaultSessionTTL,
		googleClient: googleClient,
	}
}

// RegisterRoutes registers all auth and API token endpoints on mux.
func (h *AuthHandlers) RegisterRoutes(mux *http.ServeMux, wrapAuth func(scope string, h http.HandlerFunc) http.HandlerFunc) {
	if wrapAuth == nil {
		wrapAuth = RequireAuth
	}

	mux.HandleFunc("GET /api/v1/auth/providers", h.AuthProviders)
	mux.HandleFunc("GET /api/v1/auth/google/start", h.GoogleStart)
	mux.HandleFunc("GET /api/v1/auth/google/callback", h.GoogleCallback)

	mux.HandleFunc("POST /api/v1/auth/signup", h.Signup)
	mux.HandleFunc("POST /api/v1/auth/register", h.Signup)
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)
	mux.HandleFunc("POST /api/v1/auth/logout", wrapAuth("", h.Logout))
	mux.HandleFunc("GET /api/v1/auth/me", wrapAuth("", h.Me))
	mux.HandleFunc("PATCH /api/v1/auth/me", wrapAuth("", RequireSession(h.UpdateMe)))

	mux.HandleFunc("GET /api/v1/tokens", wrapAuth("", RequireSession(h.ListTokens)))
	mux.HandleFunc("POST /api/v1/tokens", wrapAuth("", RequireSession(h.CreateToken)))
	mux.HandleFunc("DELETE /api/v1/tokens/{id}", wrapAuth("", RequireSession(h.RevokeToken)))
}

type signupRequest struct {
	Name          string `json:"name"`
	Email         string `json:"email"`
	Password      string `json:"password"`
	PaymentMethod string `json:"payment_method"`
	PaymentHandle string `json:"payment_handle"`
	// DefaultCurrency is optional; when omitted it is inferred from Accept-Language.
	DefaultCurrency string `json:"default_currency"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type updateMeRequest struct {
	Name            *string `json:"name"`
	PaymentMethod   *string `json:"payment_method"`
	PaymentHandle   *string `json:"payment_handle"`
	DefaultCurrency *string `json:"default_currency"`
}

type createTokenRequest struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

type authSessionResponse struct {
	User      *domain.User `json:"user"`
	CSRFToken string       `json:"csrf_token,omitempty"`
}

// Signup handles POST /api/v1/auth/signup (and /api/v1/auth/register).
func (h *AuthHandlers) Signup(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.PasswordAuthEnabled() {
		WriteError(w, http.StatusForbidden, "PASSWORD_AUTH_DISABLED", "Email and password sign-up is disabled on this server", nil)
		return
	}

	var req signupRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	user, err := h.authSvc.CreateUser(
		r.Context(),
		req.Name,
		req.Email,
		req.Password,
		req.PaymentMethod,
		req.PaymentHandle,
		signupCurrency(req.DefaultCurrency, r),
	)
	if err != nil {
		writeAuthServiceError(w, err)
		return
	}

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
	WriteJSON(w, http.StatusCreated, authSessionResponse{
		User:      user,
		CSRFToken: csrfToken,
	})
}

// Login handles POST /api/v1/auth/login.
func (h *AuthHandlers) Login(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.PasswordAuthEnabled() {
		WriteError(w, http.StatusForbidden, "PASSWORD_AUTH_DISABLED", "Email and password sign-in is disabled on this server", nil)
		return
	}

	var req loginRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	user, err := h.authSvc.AuthenticateUser(r.Context(), req.Email, req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			WriteError(w, http.StatusUnauthorized, "INVALID_CREDENTIALS", "Invalid email or password", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to authenticate user", nil)
		return
	}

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
	WriteJSON(w, http.StatusOK, authSessionResponse{
		User:      user,
		CSRFToken: csrfToken,
	})
}

// Logout handles POST /api/v1/auth/logout.
func (h *AuthHandlers) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		if err := h.authSvc.DeleteSession(r.Context(), cookie.Value); err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to end session", nil)
			return
		}
	}

	h.clearSessionCookie(w, r)
	WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Me handles GET /api/v1/auth/me.
func (h *AuthHandlers) Me(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	if p == nil || p.User == nil {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
		return
	}

	if p.CSRFToken != "" {
		w.Header().Set(CSRFHeaderName, p.CSRFToken)
	}
	WriteJSON(w, http.StatusOK, authSessionResponse{
		User:      p.User,
		CSRFToken: p.CSRFToken,
	})
}

// UpdateMe handles PATCH /api/v1/auth/me.
func (h *AuthHandlers) UpdateMe(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	if p == nil || p.User == nil {
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
		return
	}

	var req updateMeRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	name := p.User.Name
	if req.Name != nil {
		name = *req.Name
	}
	paymentMethod := p.User.PaymentMethod
	if req.PaymentMethod != nil {
		paymentMethod = *req.PaymentMethod
	}
	paymentHandle := p.User.PaymentHandle
	if req.PaymentHandle != nil {
		paymentHandle = *req.PaymentHandle
	}
	defaultCurrency := p.User.DefaultCurrency
	if req.DefaultCurrency != nil {
		defaultCurrency = *req.DefaultCurrency
	}

	var (
		updated *domain.User
		err     error
	)
	if p.SessionTokenHash != "" {
		updated, err = h.authSvc.UpdateUserProfileForSession(r.Context(), p.User.ID, p.SessionTokenHash, name, paymentMethod, paymentHandle, defaultCurrency)
	} else {
		updated, err = h.authSvc.UpdateUserProfile(r.Context(), p.User.ID, name, paymentMethod, paymentHandle, defaultCurrency)
	}
	if err != nil {
		writeAuthServiceError(w, err)
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{"user": updated})
}

// ListTokens handles GET /api/v1/tokens.
func (h *AuthHandlers) ListTokens(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	tokens, err := h.authSvc.ListAPITokens(r.Context(), p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list API tokens", nil)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

// CreateToken handles POST /api/v1/tokens.
func (h *AuthHandlers) CreateToken(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	var req createTokenRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	var (
		plaintext string
		tok       *domain.APIToken
		err       error
	)
	if p.SessionTokenHash != "" {
		plaintext, tok, err = h.authSvc.CreateAPITokenForSession(r.Context(), p.User.ID, p.SessionTokenHash, req.Name, req.Scopes)
	} else {
		plaintext, tok, err = h.authSvc.CreateAPIToken(r.Context(), p.User.ID, req.Name, req.Scopes)
	}
	if err != nil {
		writeAuthServiceError(w, err)
		return
	}

	WriteJSON(w, http.StatusCreated, map[string]any{
		"token":           tok,
		"plaintext":       plaintext,
		"plaintext_token": plaintext,
	})
}

// RevokeToken handles DELETE /api/v1/tokens/{id}.
func (h *AuthHandlers) RevokeToken(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	tokenID := strings.TrimSpace(r.PathValue("id"))
	if tokenID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Token ID is required", nil)
		return
	}

	if err := h.authSvc.RevokeAPIToken(r.Context(), p.User.ID, tokenID); err != nil {
		if errors.Is(err, auth.ErrTokenNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "API token not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to revoke API token", nil)
		return
	}

	WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *AuthHandlers) setSessionCookie(w http.ResponseWriter, r *http.Request, sessionToken string, expiresAt time.Time) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 0 {
		maxAge = 0
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sessionToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  expiresAt.UTC(),
		MaxAge:   maxAge,
	})
}

func (h *AuthHandlers) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   h.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
	})
}

func (h *AuthHandlers) isSecureRequest(r *http.Request) bool {
	if h.cfg.SecureCookies {
		return true
	}
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if i := strings.IndexByte(proto, ','); i >= 0 {
		proto = strings.TrimSpace(proto[:i])
	}
	return strings.EqualFold(proto, "https")
}

func writeAuthServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrEmailTaken):
		WriteError(w, http.StatusConflict, "EMAIL_TAKEN", "An account with this email already exists", nil)
	case errors.Is(err, auth.ErrInvalidName):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "name"})
	case errors.Is(err, auth.ErrInvalidEmail):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "email"})
	case errors.Is(err, auth.ErrPasswordTooShort), errors.Is(err, auth.ErrPasswordTooLong):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "password"})
	case errors.Is(err, auth.ErrInvalidPaymentMethod):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "payment_method"})
	case errors.Is(err, domain.ErrUnsupportedCurrency):
		WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", "Unsupported default_currency", map[string]any{"field": "default_currency"})
	case errors.Is(err, auth.ErrInvalidScope):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{
			"field":          "scopes",
			"allowed_scopes": auth.AllScopes,
		})
	case errors.Is(err, auth.ErrSessionNotFound), errors.Is(err, auth.ErrSessionExpired):
		WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
	case errors.Is(err, auth.ErrUserNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "User not found", nil)
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error", nil)
	}
}

// signupCurrency returns the currency a new account should start with: the one the
// client asked for, otherwise a guess from the request's Accept-Language region.
func signupCurrency(requested string, r *http.Request) string {
	if strings.TrimSpace(requested) != "" {
		return requested
	}
	return domain.InferCurrencyFromAcceptLanguage(r.Header.Get("Accept-Language"))
}
