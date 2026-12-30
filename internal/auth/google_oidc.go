package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultGoogleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	DefaultGoogleTokenURL = "https://oauth2.googleapis.com/token"
	DefaultGoogleJWKSURL  = "https://www.googleapis.com/oauth2/v3/certs"

	googleHTTPTimeout     = 10 * time.Second
	googleMaxResponseSize = 1 << 20 // 1 MiB
	googleMinJWKSCacheTTL = 5 * time.Minute
	googleMaxJWKSCacheTTL = 24 * time.Hour
	googleDefaultJWKSTTL  = 1 * time.Hour
	googleClockSkewLeeway = 60 * time.Second
)

var (
	ErrOAuthTokenExchange = errors.New("google token exchange failed")
	ErrInvalidIDToken     = errors.New("invalid google id token")
	ErrEmailNotVerified   = errors.New("google account email is not verified")

	reCacheControlMaxAge = regexp.MustCompile(`(?i)\bmax-age=(\d+)\b`)
)

// GoogleOIDCClaims holds verified identity fields extracted from a Google OIDC ID token.
type GoogleOIDCClaims struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

// GoogleOIDCClient implements self-hosted Google OAuth 2.0 + OIDC (Auth Code + PKCE S256)
// with RS256 JWKS signature verification and strict claim validation.
type GoogleOIDCClient struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
	AuthURL      string
	TokenURL     string
	JWKSURL      string
	HTTPClient   *http.Client
	NowFunc      func() time.Time

	jwksMu      sync.RWMutex
	jwksKeys    map[string]*rsa.PublicKey
	jwksExpires time.Time
}

// NewGoogleOIDCClient constructs a GoogleOIDCClient targeting Google's production OIDC endpoints.
func NewGoogleOIDCClient(clientID, clientSecret, redirectURI string) *GoogleOIDCClient {
	return &GoogleOIDCClient{
		ClientID:     strings.TrimSpace(clientID),
		ClientSecret: strings.TrimSpace(clientSecret),
		RedirectURI:  strings.TrimSpace(redirectURI),
		AuthURL:      DefaultGoogleAuthURL,
		TokenURL:     DefaultGoogleTokenURL,
		JWKSURL:      DefaultGoogleJWKSURL,
		HTTPClient: &http.Client{
			Timeout: googleHTTPTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		NowFunc: time.Now,
	}
}

// GenerateRandomBase64URL generates n cryptographically random bytes encoded as unpadded base64url.
func GenerateRandomBase64URL(n int) (string, error) {
	if n < 16 {
		n = 16
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// PKCEChallengeS256 returns the RFC 7636 S256 code_challenge for codeVerifier.
func PKCEChallengeS256(codeVerifier string) string {
	sum := sha256.Sum256([]byte(codeVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthCodeURL builds the Google OAuth 2.0 + OIDC authorization URL with PKCE S256 and nonce.
func (c *GoogleOIDCClient) AuthCodeURL(state, nonce, codeVerifier string) string {
	authURL := c.AuthURL
	if authURL == "" {
		authURL = DefaultGoogleAuthURL
	}
	params := url.Values{}
	params.Set("client_id", c.ClientID)
	params.Set("redirect_uri", c.RedirectURI)
	params.Set("response_type", "code")
	params.Set("scope", "openid email profile")
	params.Set("state", state)
	params.Set("nonce", nonce)
	params.Set("code_challenge", PKCEChallengeS256(codeVerifier))
	params.Set("code_challenge_method", "S256")
	params.Set("prompt", "select_account")
	return authURL + "?" + params.Encode()
}

// ExchangeAndVerify exchanges an authorization code + PKCE code_verifier at Google's token
// endpoint and cryptographically verifies the returned OIDC id_token (RS256 JWKS signature,
// iss, aud, azp, exp, iat, nonce, sub, email, and email_verified == true).
func (c *GoogleOIDCClient) ExchangeAndVerify(ctx context.Context, code, codeVerifier, expectedNonce string) (*GoogleOIDCClaims, error) {
	code = strings.TrimSpace(code)
	codeVerifier = strings.TrimSpace(codeVerifier)
	expectedNonce = strings.TrimSpace(expectedNonce)
	if code == "" || codeVerifier == "" || expectedNonce == "" {
		return nil, ErrInvalidIDToken
	}

	idToken, err := c.exchangeCode(ctx, code, codeVerifier)
	if err != nil {
		return nil, err
	}
	return c.VerifyIDToken(ctx, idToken, expectedNonce)
}

func (c *GoogleOIDCClient) exchangeCode(ctx context.Context, code, codeVerifier string) (string, error) {
	tokenURL := c.TokenURL
	if tokenURL == "" {
		tokenURL = DefaultGoogleTokenURL
	}

	form := url.Values{}
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)
	form.Set("code", code)
	form.Set("code_verifier", codeVerifier)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", c.RedirectURI)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: build request: %v", ErrOAuthTokenExchange, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: request failed", ErrOAuthTokenExchange)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, googleMaxResponseSize))
	if err != nil {
		return "", fmt.Errorf("%w: read response", ErrOAuthTokenExchange)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: status %d", ErrOAuthTokenExchange, resp.StatusCode)
	}

	var parsed struct {
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("%w: invalid json", ErrOAuthTokenExchange)
	}
	if strings.TrimSpace(parsed.IDToken) == "" {
		return "", fmt.Errorf("%w: missing id_token", ErrOAuthTokenExchange)
	}
	return strings.TrimSpace(parsed.IDToken), nil
}

// VerifyIDToken validates a raw JWT ID token against Google's JWKS and OIDC claims.
func (c *GoogleOIDCClient) VerifyIDToken(ctx context.Context, rawJWT, expectedNonce string) (*GoogleOIDCClaims, error) {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%w: malformed jwt", ErrInvalidIDToken)
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("%w: decode header", ErrInvalidIDToken)
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("%w: decode payload", ErrInvalidIDToken)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("%w: decode signature", ErrInvalidIDToken)
	}

	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, fmt.Errorf("%w: parse header", ErrInvalidIDToken)
	}
	if header.Alg != "RS256" || strings.TrimSpace(header.Kid) == "" {
		return nil, fmt.Errorf("%w: unsupported algorithm or missing kid", ErrInvalidIDToken)
	}

	pubKey, err := c.lookupPublicKey(ctx, header.Kid)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidIDToken, err)
	}

	signingInput := parts[0] + "." + parts[1]
	digest := sha256.Sum256([]byte(signingInput))
	if err := rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, digest[:], sigBytes); err != nil {
		return nil, fmt.Errorf("%w: signature verification failed", ErrInvalidIDToken)
	}

	var claims struct {
		Issuer        string          `json:"iss"`
		Subject       string          `json:"sub"`
		AudienceRaw   json.RawMessage `json:"aud"`
		Azp           string          `json:"azp"`
		Nonce         string          `json:"nonce"`
		ExpiresAt     int64           `json:"exp"`
		IssuedAt      int64           `json:"iat"`
		Email         string          `json:"email"`
		EmailVerified any             `json:"email_verified"`
		Name          string          `json:"name"`
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, fmt.Errorf("%w: parse claims", ErrInvalidIDToken)
	}

	// Verify issuer strictly.
	if claims.Issuer != "https://accounts.google.com" && claims.Issuer != "accounts.google.com" {
		return nil, fmt.Errorf("%w: invalid issuer", ErrInvalidIDToken)
	}

	// Verify audience (string or array per OIDC Core 1.0 Section 3.1.3.7).
	if !verifyAudience(claims.AudienceRaw, claims.Azp, c.ClientID) {
		return nil, fmt.Errorf("%w: audience mismatch", ErrInvalidIDToken)
	}

	// Verify expiration and issued-at timestamps.
	now := c.now().UTC()
	if claims.ExpiresAt <= 0 || now.After(time.Unix(claims.ExpiresAt, 0).UTC().Add(googleClockSkewLeeway)) {
		return nil, fmt.Errorf("%w: token expired", ErrInvalidIDToken)
	}
	if claims.IssuedAt <= 0 {
		return nil, fmt.Errorf("%w: missing iat", ErrInvalidIDToken)
	}
	if time.Unix(claims.IssuedAt, 0).UTC().After(now.Add(5 * time.Minute)) {
		return nil, fmt.Errorf("%w: token issued in the future", ErrInvalidIDToken)
	}

	// Verify nonce in constant time.
	if expectedNonce == "" || claims.Nonce == "" ||
		subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
		return nil, fmt.Errorf("%w: nonce mismatch", ErrInvalidIDToken)
	}

	// Verify subject and verified email.
	sub := strings.TrimSpace(claims.Subject)
	if sub == "" {
		return nil, fmt.Errorf("%w: missing subject", ErrInvalidIDToken)
	}

	emailVerified := parseClaimBool(claims.EmailVerified)
	if !emailVerified {
		return nil, ErrEmailNotVerified
	}

	email := normalizeEmail(claims.Email)
	if !isValidEmail(email) {
		return nil, fmt.Errorf("%w: invalid email claim", ErrInvalidIDToken)
	}

	return &GoogleOIDCClaims{
		Subject:       sub,
		Email:         email,
		EmailVerified: true,
		Name:          strings.TrimSpace(claims.Name),
	}, nil
}

func verifyAudience(raw json.RawMessage, azp, expectedClientID string) bool {
	if len(raw) == 0 || expectedClientID == "" {
		return false
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if subtle.ConstantTimeCompare([]byte(single), []byte(expectedClientID)) != 1 {
			return false
		}
		if azp != "" && subtle.ConstantTimeCompare([]byte(azp), []byte(expectedClientID)) != 1 {
			return false
		}
		return true
	}
	var multi []string
	if err := json.Unmarshal(raw, &multi); err == nil && len(multi) > 0 {
		found := false
		for _, a := range multi {
			if subtle.ConstantTimeCompare([]byte(a), []byte(expectedClientID)) == 1 {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		if len(multi) > 1 {
			return subtle.ConstantTimeCompare([]byte(azp), []byte(expectedClientID)) == 1
		}
		return true
	}
	return false
}

func parseClaimBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return strings.EqualFold(strings.TrimSpace(b), "true")
	default:
		return false
	}
}

func (c *GoogleOIDCClient) lookupPublicKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	now := c.now()

	c.jwksMu.RLock()
	if c.jwksKeys != nil && now.Before(c.jwksExpires) {
		if k, ok := c.jwksKeys[kid]; ok {
			c.jwksMu.RUnlock()
			return k, nil
		}
	}
	c.jwksMu.RUnlock()

	// Refresh JWKS (either cache expired or Google rotated keys and introduced a new kid).
	keys, ttl, err := c.fetchJWKS(ctx)
	if err != nil {
		return nil, err
	}

	c.jwksMu.Lock()
	c.jwksKeys = keys
	c.jwksExpires = c.now().Add(ttl)
	c.jwksMu.Unlock()

	k, ok := keys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown jwk kid %q", kid)
	}
	return k, nil
}

func (c *GoogleOIDCClient) fetchJWKS(ctx context.Context) (map[string]*rsa.PublicKey, time.Duration, error) {
	jwksURL := c.JWKSURL
	if jwksURL == "" {
		jwksURL = DefaultGoogleJWKSURL
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build jwks request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, 0, errors.New("fetch google jwks failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("fetch google jwks status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, googleMaxResponseSize))
	if err != nil {
		return nil, 0, errors.New("read google jwks failed")
	}

	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			Alg string `json:"alg"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, 0, errors.New("parse google jwks failed")
	}

	keys := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Kty != "RSA" || k.Kid == "" || k.N == "" || k.E == "" {
			continue
		}
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		pub, err := parseRSAPublicKey(k.N, k.E)
		if err != nil {
			continue
		}
		keys[k.Kid] = pub
	}
	if len(keys) == 0 {
		return nil, 0, errors.New("google jwks returned no usable rsa keys")
	}

	ttl := parseJWKSCacheTTL(resp.Header.Get("Cache-Control"))
	return keys, ttl, nil
}

func parseRSAPublicKey(nB64, eB64 string) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(nB64)
	if err != nil || len(nBytes) == 0 {
		return nil, errors.New("invalid jwk modulus")
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(eB64)
	if err != nil || len(eBytes) == 0 || len(eBytes) > 8 {
		return nil, errors.New("invalid jwk exponent")
	}
	var e int
	for _, b := range eBytes {
		e = (e << 8) | int(b)
	}
	if e < 3 {
		return nil, errors.New("invalid rsa exponent")
	}
	return &rsa.PublicKey{
		N: new(big.Int).SetBytes(nBytes),
		E: e,
	}, nil
}

func parseJWKSCacheTTL(cacheControl string) time.Duration {
	m := reCacheControlMaxAge.FindStringSubmatch(cacheControl)
	if len(m) != 2 {
		return googleDefaultJWKSTTL
	}
	secs, err := strconv.Atoi(m[1])
	if err != nil || secs <= 0 {
		return googleDefaultJWKSTTL
	}
	d := time.Duration(secs) * time.Second
	if d < googleMinJWKSCacheTTL {
		return googleMinJWKSCacheTTL
	}
	if d > googleMaxJWKSCacheTTL {
		return googleMaxJWKSCacheTTL
	}
	return d
}

func (c *GoogleOIDCClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{
		Timeout: googleHTTPTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (c *GoogleOIDCClient) now() time.Time {
	if c.NowFunc != nil {
		return c.NowFunc()
	}
	return time.Now()
}
