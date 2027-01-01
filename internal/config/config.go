package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Port                    string
	DBPath                  string
	AppEnv                  string
	BaseURL                 string
	SecureCookies           bool
	FXDisabled              bool
	GoogleClientID          string
	GoogleClientSecret      string
	DisablePasswordAuth     bool
	TrustProxyHeaders       string
	ReceiptAIProvider       string
	GeminiAPIKey            string
	GeminiModel             string
	GeminiBaseURL           string
	OpenAIAPIKey            string
	OpenAIModel             string
	OpenAIBaseURL           string
	ReceiptScanTimeoutSec   int
	ReceiptMaxUploadBytes   int64
	ReceiptUserDailyLimit       int
	ReceiptGlobalDailyLimit     int
	CloudflareWebAnalyticsToken string
	ResendAPIKey                string
	EmailFrom                   string
	ResendBaseURL               string
	TurnstileSiteKey            string
	TurnstileSecretKey          string
	TurnstileBaseURL            string
	// DBReadMaxOpenConns sizes the SQLite read-only pool. 0 means one shared pool (rollback).
	DBReadMaxOpenConns int

	// invalid holds settings that must stop startup; Validate reports them.
	invalid error
}

// Read pool bounds for DB_READ_MAX_OPEN_CONNS. They match store.DefaultReadMaxOpenConns and
// store.MaxReadMaxOpenConns (config does not import store).
const (
	DefaultDBReadMaxOpenConns = 4
	MaxDBReadMaxOpenConns     = 32
)

// Load reads application configuration from environment variables with sensible defaults.
func Load() Config {
	port := getEnv("PORT", "8080")
	dbPath := getEnv("DB_PATH", "./data/split.db")
	appEnv := strings.ToLower(getEnv("APP_ENV", "development"))
	baseURL := strings.TrimRight(getEnv("BASE_URL", fmt.Sprintf("http://localhost:%s", port)), "/")

	secureDefault := appEnv == "production"
	secureCookies := getEnvBool("SECURE_COOKIES", secureDefault)
	fxDisabled := getEnvBool("FX_DISABLED", false)

	googleClientID := getEnv("GOOGLE_CLIENT_ID", "")
	googleClientSecret := getEnv("GOOGLE_CLIENT_SECRET", "")
	disablePasswordAuth := !getEnvBool("AUTH_PASSWORD_ENABLED", true)

	trustProxyHeaders := strings.ToLower(getEnv("TRUST_PROXY_HEADERS", "auto"))
	switch trustProxyHeaders {
	case "auto", "cloudflare", "xff", "none":
	default:
		trustProxyHeaders = "auto"
	}

	receiptProvider := strings.ToLower(getEnv("RECEIPT_AI_PROVIDER", "auto"))
	switch receiptProvider {
	case "auto", "gemini", "openai", "mock":
	default:
		receiptProvider = "auto"
	}

	geminiAPIKey := getEnv("GEMINI_API_KEY", "")
	geminiModel := getEnv("GEMINI_MODEL", "gemini-3.5-flash-lite")
	geminiBaseURL := strings.TrimRight(getEnv("GEMINI_BASE_URL", "https://generativelanguage.googleapis.com"), "/")

	openAIAPIKey := getEnv("OPENAI_API_KEY", "")
	openAIModel := getEnv("OPENAI_MODEL", "gpt-4o-mini")
	openAIBaseURL := strings.TrimRight(getEnv("OPENAI_BASE_URL", "https://api.openai.com"), "/")

	receiptScanTimeoutSec := getEnvIntClamped("RECEIPT_SCAN_TIMEOUT_SECONDS", 30, 5, 55)
	receiptMaxUploadBytes := getEnvInt64Clamped("RECEIPT_MAX_UPLOAD_BYTES", 5*1024*1024, 262144, 5*1024*1024)
	receiptUserDailyLimit := getEnvIntClamped("RECEIPT_USER_DAILY_LIMIT", 50, 1, 1000)
	receiptGlobalDailyLimit := getEnvIntClamped("RECEIPT_GLOBAL_DAILY_LIMIT", 500, 0, 100000)
	cloudflareWebAnalyticsToken := getEnv("CLOUDFLARE_WEB_ANALYTICS_TOKEN", "")
	dbReadMaxOpenConns, dbReadErr := parseDBReadMaxOpenConns()

	return Config{
		Port:                    port,
		DBPath:                  dbPath,
		AppEnv:                  appEnv,
		BaseURL:                 baseURL,
		SecureCookies:           secureCookies,
		FXDisabled:              fxDisabled,
		GoogleClientID:          googleClientID,
		GoogleClientSecret:      googleClientSecret,
		DisablePasswordAuth:     disablePasswordAuth,
		TrustProxyHeaders:       trustProxyHeaders,
		ReceiptAIProvider:       receiptProvider,
		GeminiAPIKey:            geminiAPIKey,
		GeminiModel:             geminiModel,
		GeminiBaseURL:           geminiBaseURL,
		OpenAIAPIKey:            openAIAPIKey,
		OpenAIModel:             openAIModel,
		OpenAIBaseURL:           openAIBaseURL,
		ReceiptScanTimeoutSec:   receiptScanTimeoutSec,
		ReceiptMaxUploadBytes:   receiptMaxUploadBytes,
		ReceiptUserDailyLimit:       receiptUserDailyLimit,
		ReceiptGlobalDailyLimit:     receiptGlobalDailyLimit,
		CloudflareWebAnalyticsToken: cloudflareWebAnalyticsToken,
		ResendAPIKey:                getEnv("RESEND_API_KEY", ""),
		EmailFrom:                   getEnv("EMAIL_FROM", ""),
		ResendBaseURL:               strings.TrimRight(getEnv("RESEND_BASE_URL", "https://api.resend.com"), "/"),
		TurnstileSiteKey:            getEnv("TURNSTILE_SITE_KEY", ""),
		TurnstileSecretKey:          getEnv("TURNSTILE_SECRET_KEY", ""),
		TurnstileBaseURL:            strings.TrimRight(getEnv("TURNSTILE_BASE_URL", "https://challenges.cloudflare.com"), "/"),
		DBReadMaxOpenConns:          dbReadMaxOpenConns,
		invalid:                     dbReadErr,
	}
}

// Validate reports settings that must stop startup instead of being clamped or defaulted.
func (c Config) Validate() error {
	return c.invalid
}

// parseDBReadMaxOpenConns reads DB_READ_MAX_OPEN_CONNS. Unset uses the default; 0 selects
// the single shared pool; anything else outside 1..MaxDBReadMaxOpenConns is an error,
// because silently clamping a pool-layout switch would hide a typo in a rollback.
func parseDBReadMaxOpenConns() (int, error) {
	const key = "DB_READ_MAX_OPEN_CONNS"
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return DefaultDBReadMaxOpenConns, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > MaxDBReadMaxOpenConns {
		return DefaultDBReadMaxOpenConns, fmt.Errorf("%s must be an integer from 0 to %d, got %q", key, MaxDBReadMaxOpenConns, raw)
	}
	return n, nil
}

// GoogleOAuthEnabled reports whether both GOOGLE_CLIENT_ID and GOOGLE_CLIENT_SECRET are configured.
func (c Config) GoogleOAuthEnabled() bool {
	return strings.TrimSpace(c.GoogleClientID) != "" && strings.TrimSpace(c.GoogleClientSecret) != ""
}

// PasswordAuthEnabled reports whether email/password signup and login are enabled.
func (c Config) PasswordAuthEnabled() bool {
	return !c.DisablePasswordAuth
}

// Addr returns the host:port listen address for the HTTP server.
func (c Config) Addr() string {
	return "0.0.0.0:" + c.Port
}

// IsProduction reports whether the application is running in production mode.
func (c Config) IsProduction() bool {
	return c.AppEnv == "production"
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvIntClamped(key string, fallback, minVal, maxVal int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	if parsed < minVal {
		return minVal
	}
	if parsed > maxVal {
		return maxVal
	}
	return parsed
}

func getEnvInt64Clamped(key string, fallback, minVal, maxVal int64) int64 {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return fallback
	}
	if parsed < minVal {
		return minVal
	}
	if parsed > maxVal {
		return maxVal
	}
	return parsed
}
