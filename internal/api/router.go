package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"path"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/fx"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const (
	contentSecurityPolicy = "default-src 'self'; script-src 'self' https://static.cloudflareinsights.com https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data: blob:; connect-src 'self' https://cloudflareinsights.com; frame-ancestors 'none'; base-uri 'self'; object-src 'none'"

	defaultAuthRatePerSec       = 20.0 / 60.0  // 20 req/min sustained
	defaultAuthRateBurst        = 30
	defaultJoinRatePerSec       = 30.0 / 60.0  // 30 req/min sustained
	defaultJoinRateBurst        = 40
	defaultScanRatePerSec       = 15.0 / 60.0  // 15 req/min sustained
	defaultScanRateBurst        = 20
	defaultGeneralAPIRatePerSec = 120.0 / 60.0 // 120 req/min sustained
	defaultGeneralAPIRateBurst  = 240
	defaultLimiterTTL           = 10 * time.Minute
	defaultLimiterCleanup       = 1 * time.Minute
	defaultLimiterMaxBucket     = 10000
)

// NewRouter constructs the unified HTTP handler wiring healthz, all API route groups,
// OpenAPI discovery, optional embedded SPA assets, authentication, rate limiting,
// panic recovery, structured access logging, and browser security headers.
func NewRouter(st *store.Store, cfg config.Config, distFS fs.FS) http.Handler {
	return NewRouterWithServices(st, cfg, distFS, defaultFXService(st, cfg), receipt.NewServiceFromConfig(cfg))
}

func defaultFXService(st *store.Store, cfg config.Config) *fx.Service {
	if cfg.FXDisabled || strings.EqualFold(cfg.AppEnv, "test") {
		return fx.NewService(st, nil)
	}
	return fx.NewDefaultService(st)
}

// NewRouterWithFX constructs the unified HTTP handler with an explicit FX service
// (allowing tests to inject deterministic mock providers without hitting the live internet).
func NewRouterWithFX(st *store.Store, cfg config.Config, distFS fs.FS, fxSvc *fx.Service) http.Handler {
	return NewRouterWithServices(st, cfg, distFS, fxSvc, receipt.NewServiceFromConfig(cfg))
}

// NewRouterWithReceiptService constructs the unified HTTP handler with an explicit
// receipt scanning service (allowing tests to inject a MockExtractor or custom extractor).
func NewRouterWithReceiptService(st *store.Store, cfg config.Config, distFS fs.FS, receiptSvc *receipt.Service) http.Handler {
	return NewRouterWithServices(st, cfg, distFS, defaultFXService(st, cfg), receiptSvc)
}

// NewRouterWithServices constructs the unified HTTP handler with explicit FX and receipt services.
func NewRouterWithServices(st *store.Store, cfg config.Config, distFS fs.FS, fxSvc *fx.Service, receiptSvc *receipt.Service) http.Handler {
	if st != nil {
		st.SetMaxReceiptBytes(cfg.ReceiptMaxUploadBytes)
	}
	if receiptSvc == nil {
		receiptSvc = receipt.NewService(nil, cfg.ReceiptMaxUploadBytes)
	}
	authSvc := auth.NewService(st)
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if err := st.Ping(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status": "error",
				"error":  "database unavailable",
			})
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	NewAuthHandlers(authSvc, cfg).RegisterRoutes(mux, RequireAuth)
	NewGroupHandlers(st, cfg).RegisterRoutes(mux)
	NewExpenseHandlers(st).RegisterRoutes(mux)
	NewItemizedHandlers(st, cfg, receiptSvc).RegisterRoutes(mux)
	NewSettlementHandlers(st).RegisterRoutes(mux)
	NewBalanceHandlersWithFX(st, fxSvc).RegisterRoutes(mux)
	RegisterOpenAPIRoutes(mux)
	previews := NewLinkPreviews(st, cfg.BaseURL, cfg.TrustProxyHeaders)
	previews.RegisterRoutes(mux)

	if distFS != nil {
		mux.Handle("/", newSPAHandler(distFS, cfg.BaseURL, cfg.CloudflareWebAnalyticsToken, previews))
	}

	authLimiter := newIPRateLimiter(defaultAuthRatePerSec, defaultAuthRateBurst)
	joinLimiter := newIPRateLimiter(defaultJoinRatePerSec, defaultJoinRateBurst)
	scanLimiter := newIPRateLimiter(defaultScanRatePerSec, defaultScanRateBurst)
	generalLimiter := newIPRateLimiter(defaultGeneralAPIRatePerSec, defaultGeneralAPIRateBurst)

	var handler http.Handler = Authenticate(authSvc, mux)
	handler = routeRateLimitMiddlewareFull(authLimiter, joinLimiter, scanLimiter, generalLimiter, cfg.TrustProxyHeaders, handler)
	handler = RecoverMiddleware(handler)
	handler = accessLogMiddleware(handler)
	handler = securityHeadersMiddleware(handler)
	return handler
}

type statusResponseWriter struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (w *statusResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status = code
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusResponseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (w *statusResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

type ipBucket struct {
	tokens     float64
	lastRefill time.Time
	lastSeen   time.Time
}

type ipRateLimiter struct {
	mu              sync.Mutex
	ratePerSec      float64
	burst           float64
	ttl             time.Duration
	cleanupInterval time.Duration
	maxBuckets      int
	lastCleanup     time.Time
	nowFunc         func() time.Time
	buckets         map[string]*ipBucket
}

func newIPRateLimiter(ratePerSec float64, burst int) *ipRateLimiter {
	if ratePerSec <= 0 {
		ratePerSec = 1
	}
	if burst < 1 {
		burst = 1
	}
	now := time.Now()
	return &ipRateLimiter{
		ratePerSec:      ratePerSec,
		burst:           float64(burst),
		ttl:             defaultLimiterTTL,
		cleanupInterval: defaultLimiterCleanup,
		maxBuckets:      defaultLimiterMaxBucket,
		lastCleanup:     now,
		nowFunc:         time.Now,
		buckets:         make(map[string]*ipBucket),
	}
}

func (l *ipRateLimiter) allow(ip string) (bool, time.Duration) {
	now := l.nowFunc()

	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastCleanup) >= l.cleanupInterval || len(l.buckets) >= l.maxBuckets {
		l.cleanupLocked(now)
	}

	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= l.maxBuckets {
			l.evictOldestLocked()
		}
		b = &ipBucket{
			tokens:     l.burst,
			lastRefill: now,
			lastSeen:   now,
		}
		l.buckets[ip] = b
	} else {
		if elapsed := now.Sub(b.lastRefill).Seconds(); elapsed > 0 {
			b.tokens = math.Min(l.burst, b.tokens+elapsed*l.ratePerSec)
			b.lastRefill = now
		}
		b.lastSeen = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	needed := 1.0 - b.tokens
	waitSeconds := math.Ceil(needed / l.ratePerSec)
	if waitSeconds < 1 {
		waitSeconds = 1
	}
	return false, time.Duration(waitSeconds) * time.Second
}

func (l *ipRateLimiter) cleanupLocked(now time.Time) {
	cutoff := now.Add(-l.ttl)
	for ip, b := range l.buckets {
		if b.lastSeen.Before(cutoff) {
			delete(l.buckets, ip)
		}
	}
	l.lastCleanup = now
}

func (l *ipRateLimiter) evictOldestLocked() {
	var oldestIP string
	var oldestTime time.Time
	first := true
	for ip, b := range l.buckets {
		if first || b.lastSeen.Before(oldestTime) {
			oldestIP = ip
			oldestTime = b.lastSeen
			first = false
		}
	}
	if !first {
		delete(l.buckets, oldestIP)
	}
}

func (l *ipRateLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allowed, retryAfter := l.allow(clientIP(r)); !allowed {
			writeRateLimited(w, retryAfter)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func routeRateLimitMiddleware(authLimiter, joinLimiter *ipRateLimiter, next http.Handler) http.Handler {
	return routeRateLimitMiddlewareFull(authLimiter, joinLimiter, nil, nil, "auto", next)
}

func routeRateLimitMiddlewareWithScan(authLimiter, joinLimiter, scanLimiter *ipRateLimiter, next http.Handler) http.Handler {
	return routeRateLimitMiddlewareFull(authLimiter, joinLimiter, scanLimiter, nil, "auto", next)
}

func routeRateLimitMiddlewareFull(authLimiter, joinLimiter, scanLimiter, generalLimiter *ipRateLimiter, trustProxyHeaders string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var limiter *ipRateLimiter
		switch {
		case r.URL.Path == "/api/v1/auth/login" ||
			r.URL.Path == "/api/v1/auth/signup" ||
			r.URL.Path == "/api/v1/auth/register" ||
			r.URL.Path == "/api/v1/auth/signup/verify" ||
			r.URL.Path == "/api/v1/auth/signup/resend" ||
			r.URL.Path == "/api/v1/auth/google/start" ||
			r.URL.Path == "/api/v1/auth/google/callback":
			limiter = authLimiter
		case strings.HasPrefix(r.URL.Path, "/api/v1/join/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/claim/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/shared/") ||
			strings.HasPrefix(r.URL.Path, "/api/v1/scan-handoff/") ||
			r.URL.Path == "/api/v1/receipt-handoffs":
			limiter = joinLimiter
		case r.URL.Path == "/api/v1/receipts/scan" ||
			(r.Method == http.MethodPost && r.URL.Path == "/api/v1/receipts") ||
			(r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/receipts/") && strings.HasSuffix(r.URL.Path, "/extract")):
			limiter = scanLimiter
		case strings.HasPrefix(r.URL.Path, "/api/v1/"):
			limiter = generalLimiter
		}

		if limiter != nil {
			if allowed, retryAfter := limiter.allow(clientIPWithMode(r, trustProxyHeaders)); !allowed {
				writeRateLimited(w, retryAfter)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func writeRateLimited(w http.ResponseWriter, retryAfter time.Duration) {
	secs := int(math.Ceil(retryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	WriteError(
		w,
		http.StatusTooManyRequests,
		"RATE_LIMITED",
		"Too many requests, please try again later",
		map[string]any{"retry_after_seconds": secs},
	)
}

func clientIP(r *http.Request) string {
	return clientIPWithMode(r, "auto")
}

func clientIPWithMode(r *http.Request, trustMode string) string {
	mode := strings.ToLower(strings.TrimSpace(trustMode))
	if mode == "" {
		mode = "auto"
	}

	if mode == "cloudflare" {
		if cfIP := normalizeIPToken(r.Header.Get("CF-Connecting-IP")); cfIP != "" {
			return cfIP
		}
	}

	if mode != "none" {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if extracted := extractXFFClientIP(xff); extracted != "" {
				return extracted
			}
		}
	}

	if remote := normalizeIPToken(r.RemoteAddr); remote != "" {
		return remote
	}
	return "unknown"
}

// extractXFFClientIP picks the rightmost public (non-private/loopback/link-local) IP
// from X-Forwarded-For so clients cannot bypass rate limits by prepending spoofed IPs,
// while still skipping internal private proxy hops. Falls back to the rightmost valid IP.
func extractXFFClientIP(xff string) string {
	parts := strings.Split(xff, ",")
	var fallback string
	for i := len(parts) - 1; i >= 0; i-- {
		candidate := normalizeIPToken(parts[i])
		if candidate == "" {
			continue
		}
		if fallback == "" {
			fallback = candidate
		}
		if ip := net.ParseIP(candidate); ip != nil && isPublicIP(ip) {
			return candidate
		}
	}
	return fallback
}

func normalizeIPToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(s); err == nil && host != "" {
		s = strings.TrimSpace(host)
	}
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	return s
}

func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	return true
}

// redactLogPath normalizes the path and replaces any secret token segment following
// /join/, /api/v1/join/, /claim/, /api/v1/claim/, /shared/, /api/v1/shared/, /e/,
// /scan/, /api/v1/scan-handoff/, /og/e/ or /og/join/ (matched case-insensitively) with
// [redacted] so invite, share-link, phone-handoff and link-preview image tokens are never
// written to access or panic logs.
func redactLogPath(rawPath string) string {
	if rawPath == "" {
		return ""
	}
	trailingSlash := strings.HasSuffix(rawPath, "/")
	clean := path.Clean(rawPath)
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	lower := strings.ToLower(clean)

	for _, prefix := range []string{
		"/api/v1/join/",
		"/join/",
		"/api/v1/claim/",
		"/claim/",
		"/api/v1/shared/",
		"/shared/",
		"/e/",
		"/api/v1/scan-handoff/",
		"/scan/",
		"/og/e/",
		"/og/join/",
	} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimLeft(clean[len(prefix):], "/")
			if rest == "" {
				return rawPath
			}
			var redacted string
			if idx := strings.IndexByte(rest, '/'); idx >= 0 {
				redacted = prefix + "[redacted]" + rest[idx:]
			} else {
				redacted = prefix + "[redacted]"
			}
			if trailingSlash && !strings.HasSuffix(redacted, "/") {
				redacted += "/"
			}
			return redacted
		}
	}
	return rawPath
}

// RecoverMiddleware catches panics from downstream handlers and returns a clean
// 500 INTERNAL_ERROR JSON response for API routes (or plain 500 for non-API routes).
func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sr, ok := w.(*statusResponseWriter)
		if !ok {
			sr = &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}
		}

		defer func() {
			if rec := recover(); rec != nil {
				slog.Default().Error(
					"http handler panic",
					"method", r.Method,
					"path", redactLogPath(r.URL.Path),
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				if !sr.wroteHeader {
					if isAPIPath(r.URL.Path) {
						WriteError(sr, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error", nil)
					} else {
						http.Error(sr, "Internal Server Error", http.StatusInternalServerError)
					}
				}
			}
		}()

		next.ServeHTTP(sr, r)
	})
}

func accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sr := &statusResponseWriter{
			ResponseWriter: w,
			status:         http.StatusOK,
		}

		next.ServeHTTP(sr, r)

		if r.URL.Path == "/healthz" && sr.status < http.StatusBadRequest {
			return
		}

		slog.Default().Info(
			"http request",
			"method", r.Method,
			"path", redactLogPath(r.URL.Path),
			"status", sr.status,
			"bytes", sr.bytes,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

func isAPIPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") || p == "/healthz"
}
