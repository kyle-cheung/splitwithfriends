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
	SecureCookies bool
	FXDisabled    bool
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

	return Config{
		Port:          port,
		DBPath:        dbPath,
		AppEnv:        appEnv,
		BaseURL:       baseURL,
		SecureCookies: secureCookies,
		FXDisabled:    fxDisabled,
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
