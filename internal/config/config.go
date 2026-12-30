package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	Port          string
	DBPath        string
	AppEnv        string
	BaseURL       string
	SecureCookies         bool
	FXDisabled            bool
	ReceiptAIProvider     string
	GeminiAPIKey          string
	GeminiModel           string
	GeminiBaseURL         string
	OpenAIAPIKey          string
	OpenAIModel           string
	OpenAIBaseURL         string
	ReceiptScanTimeoutSec int
	ReceiptMaxUploadBytes int64
}

// Load reads application configuration from environment variables with sensible defaults.
func Load() Config {
	port := getEnv("PORT", "8080")
	dbPath := getEnv("DB_PATH", "./data/split.db")
	appEnv := strings.ToLower(getEnv("APP_ENV", "development"))
	baseURL := strings.TrimRight(getEnv("BASE_URL", fmt.Sprintf("http://localhost:%s", port)), "/")

	secureDefault := appEnv == "production"
	secureCookies := getEnvBool("SECURE_COOKIES", secureDefault)
	fxDisabled := getEnvBool("FX_DISABLED", false)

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

	return Config{
		Port:                  port,
		DBPath:                dbPath,
		AppEnv:                appEnv,
		BaseURL:               baseURL,
		SecureCookies:         secureCookies,
		FXDisabled:            fxDisabled,
		ReceiptAIProvider:     receiptProvider,
		GeminiAPIKey:          geminiAPIKey,
		GeminiModel:           geminiModel,
		GeminiBaseURL:         geminiBaseURL,
		OpenAIAPIKey:          openAIAPIKey,
		OpenAIModel:           openAIModel,
		OpenAIBaseURL:         openAIBaseURL,
		ReceiptScanTimeoutSec: receiptScanTimeoutSec,
		ReceiptMaxUploadBytes: receiptMaxUploadBytes,
	}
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
