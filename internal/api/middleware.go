package api

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

const (
	// SessionCookieName is the HTTP cookie name storing the browser session token.
	SessionCookieName = "swf_session"

	// CSRFHeaderName is the request/response header carrying the session CSRF token.
	CSRFHeaderName = "X-CSRF-Token"

	AuthMethodSession = "session"
	AuthMethodBearer  = "bearer"
)

// Principal represents the authenticated caller attached to a request context.
type Principal struct {
	User             *domain.User
	AuthMethod       string // "session" or "bearer"
	CSRFToken        string
	SessionTokenHash string
	Scopes           map[string]bool
	TokenID          string
}

// HasScope reports whether the principal is authorized for the given scope.
// Session-authenticated users are implicitly authorized for all scopes.
func (p *Principal) HasScope(scope string) bool {
	if p == nil || p.User == nil {
		return false
	}
	if p.AuthMethod == AuthMethodSession {
		return true
	}
	if scope == "" {
		return true
	}
	return p.Scopes[scope]
}

type principalContextKey struct{}

// ContextWithPrincipal attaches p to ctx.
func ContextWithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

// PrincipalFromContext retrieves the authenticated Principal from ctx, or nil if unauthenticated.
func PrincipalFromContext(ctx context.Context) *Principal {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(principalContextKey{}).(*Principal)
	return p
}

// Authenticate inspects Authorization Bearer tokens first, then the swf_session cookie,
// attaching a Principal to the request context when credentials are valid.
// Invalid/revoked Bearer tokens immediately fail with 401 JSON.
// Missing or invalid session cookies leave Principal nil so public routes still function.
func Authenticate(authSvc *auth.Service, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
		if authHeader != "" {
			scheme, token, ok := strings.Cut(authHeader, " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") {
				WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid Authorization header", nil)
				return
			}
			token = strings.TrimSpace(token)
			user, apiTok, err := authSvc.LookupAPIToken(r.Context(), token)
			if err != nil {
				WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid or revoked API token", nil)
				return
			}

			scopeMap := make(map[string]bool, len(apiTok.Scopes))
			for _, sc := range apiTok.Scopes {
				scopeMap[sc] = true
			}

			principal := &Principal{
				User:       user,
				AuthMethod: AuthMethodBearer,
				Scopes:     scopeMap,
				TokenID:    apiTok.ID,
			}
			next.ServeHTTP(w, r.WithContext(ContextWithPrincipal(r.Context(), principal)))
			return
		}

		if cookie, err := r.Cookie(SessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
			if user, csrfToken, err := authSvc.LookupSession(r.Context(), cookie.Value); err == nil {
				principal := &Principal{
					User:             user,
					AuthMethod:       AuthMethodSession,
					CSRFToken:        csrfToken,
					SessionTokenHash: auth.HashToken(strings.TrimSpace(cookie.Value)),
				}
				r = r.WithContext(ContextWithPrincipal(r.Context(), principal))
			}
		}

		next.ServeHTTP(w, r)
	})
}

// RequireAuth enforces authentication, session CSRF verification on mutating methods,
// and Bearer token scope checks.
func RequireAuth(requiredScope string, next http.HandlerFunc) http.HandlerFunc {
	if requiredScope == "" {
		return RequireAuthScopes(nil, next)
	}
	return RequireAuthScopes([]string{requiredScope}, next)
}

// RequireAuthScopes enforces authentication and requires every listed scope for Bearer tokens.
func RequireAuthScopes(requiredScopes []string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFromContext(r.Context())
		if p == nil || p.User == nil {
			WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
			return
		}

		if p.AuthMethod == AuthMethodSession && isMutatingMethod(r.Method) {
			got := strings.TrimSpace(r.Header.Get(CSRFHeaderName))
			if p.CSRFToken == "" || got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(p.CSRFToken)) != 1 {
				WriteError(w, http.StatusForbidden, "CSRF_INVALID", "Invalid or missing CSRF token", nil)
				return
			}
		}

		if p.AuthMethod == AuthMethodBearer {
			for _, scope := range requiredScopes {
				if strings.TrimSpace(scope) == "" {
					continue
				}
				if !p.Scopes[scope] {
					WriteError(w, http.StatusForbidden, "INSUFFICIENT_SCOPE", "API token lacks required scope",
						map[string]any{"required_scope": scope})
					return
				}
			}
		}

		next(w, r)
	}
}

// RequireSession enforces that the authenticated caller is using a browser session
// rather than an API Bearer token. Should be composed inside RequireAuth.
func RequireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFromContext(r.Context())
		if p == nil || p.User == nil {
			WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
			return
		}
		if p.AuthMethod != AuthMethodSession {
			WriteError(w, http.StatusForbidden, "SESSION_REQUIRED", "This endpoint requires session authentication", nil)
			return
		}
		next(w, r)
	}
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
