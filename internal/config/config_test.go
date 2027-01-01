package config

import (
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("DB_PATH", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("BASE_URL", "")
	t.Setenv("SECURE_COOKIES", "")
	t.Setenv("FX_DISABLED", "")

	cfg := Load()

	if cfg.Port != "8080" {
		t.Errorf("expected default Port 8080, got %q", cfg.Port)
	}
	if cfg.DBPath != "./data/split.db" {
		t.Errorf("expected default DBPath ./data/split.db, got %q", cfg.DBPath)
	}
	if cfg.AppEnv != "development" {
		t.Errorf("expected default AppEnv development, got %q", cfg.AppEnv)
	}
	if cfg.BaseURL != "http://localhost:8080" {
		t.Errorf("expected default BaseURL http://localhost:8080, got %q", cfg.BaseURL)
	}
	if cfg.SecureCookies {
		t.Errorf("expected SecureCookies false in development, got true")
	}
	if cfg.FXDisabled {
		t.Errorf("expected FXDisabled false by default, got true")
	}
	if cfg.Addr() != "0.0.0.0:8080" {
		t.Errorf("expected Addr 0.0.0.0:8080, got %q", cfg.Addr())
	}
}

func TestLoadProductionDefaultsAndOverrides(t *testing.T) {
	t.Setenv("PORT", "9090")
	t.Setenv("DB_PATH", "/data/prod.db")
	t.Setenv("APP_ENV", "production")
	t.Setenv("BASE_URL", "https://split.example.com/")
	t.Setenv("SECURE_COOKIES", "")

	cfg := Load()

	if cfg.Port != "9090" {
		t.Errorf("expected Port 9090, got %q", cfg.Port)
	}
	if cfg.DBPath != "/data/prod.db" {
		t.Errorf("expected DBPath /data/prod.db, got %q", cfg.DBPath)
	}
	if !cfg.IsProduction() {
		t.Errorf("expected IsProduction true")
	}
	if cfg.BaseURL != "https://split.example.com" {
		t.Errorf("expected trimmed BaseURL, got %q", cfg.BaseURL)
	}
	if !cfg.SecureCookies {
		t.Errorf("expected SecureCookies true in production by default")
	}

	t.Setenv("SECURE_COOKIES", "false")
	t.Setenv("FX_DISABLED", "true")
	cfg = Load()
	if cfg.SecureCookies {
		t.Errorf("expected SecureCookies override false to take effect")
	}
	if !cfg.FXDisabled {
		t.Errorf("expected FXDisabled override true to take effect")
	}
}

func TestLoadBaseURLDefaultsToPort(t *testing.T) {
	t.Setenv("PORT", "18202")
	t.Setenv("BASE_URL", "")

	cfg := Load()

	if cfg.Port != "18202" {
		t.Errorf("expected Port 18202, got %q", cfg.Port)
	}
	if cfg.BaseURL != "http://localhost:18202" {
		t.Errorf("expected BaseURL http://localhost:18202, got %q", cfg.BaseURL)
	}

	t.Setenv("BASE_URL", "https://custom.example.com/")
	cfg = Load()
	if cfg.BaseURL != "https://custom.example.com" {
		t.Errorf("expected explicit BASE_URL override https://custom.example.com, got %q", cfg.BaseURL)
	}
}

func TestLoadReceiptConfigDefaultsAndClamping(t *testing.T) {
	t.Setenv("RECEIPT_AI_PROVIDER", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("GEMINI_BASE_URL", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_MODEL", "")
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv("RECEIPT_SCAN_TIMEOUT_SECONDS", "")
	t.Setenv("RECEIPT_MAX_UPLOAD_BYTES", "")

	cfg := Load()
	if cfg.ReceiptAIProvider != "auto" {
		t.Errorf("expected default ReceiptAIProvider auto, got %q", cfg.ReceiptAIProvider)
	}
	if cfg.GeminiAPIKey != "" || cfg.OpenAIAPIKey != "" {
		t.Errorf("expected empty API keys by default")
	}
	if cfg.GeminiModel != "gemini-3.5-flash-lite" {
		t.Errorf("expected default GeminiModel gemini-3.5-flash-lite, got %q", cfg.GeminiModel)
	}
	if cfg.GeminiBaseURL != "https://generativelanguage.googleapis.com" {
		t.Errorf("expected default GeminiBaseURL, got %q", cfg.GeminiBaseURL)
	}
	if cfg.OpenAIModel != "gpt-4o-mini" {
		t.Errorf("expected default OpenAIModel gpt-4o-mini, got %q", cfg.OpenAIModel)
	}
	if cfg.OpenAIBaseURL != "https://api.openai.com" {
		t.Errorf("expected default OpenAIBaseURL, got %q", cfg.OpenAIBaseURL)
	}
	if cfg.ReceiptScanTimeoutSec != 30 {
		t.Errorf("expected default ReceiptScanTimeoutSec 30, got %d", cfg.ReceiptScanTimeoutSec)
	}
	if cfg.ReceiptMaxUploadBytes != 5*1024*1024 {
		t.Errorf("expected default ReceiptMaxUploadBytes 5MB, got %d", cfg.ReceiptMaxUploadBytes)
	}

	// Overrides & clamping low
	t.Setenv("RECEIPT_AI_PROVIDER", "OPENAI")
	t.Setenv("GEMINI_API_KEY", "gem-key")
	t.Setenv("GEMINI_MODEL", "gemini-2.5-pro")
	t.Setenv("GEMINI_BASE_URL", "https://gemini.internal.test///")
	t.Setenv("OPENAI_API_KEY", "oai-key")
	t.Setenv("OPENAI_MODEL", "gpt-4.1-mini")
	t.Setenv("OPENAI_BASE_URL", "https://openai.internal.test/")
	t.Setenv("RECEIPT_SCAN_TIMEOUT_SECONDS", "1")
	t.Setenv("RECEIPT_MAX_UPLOAD_BYTES", "1024")

	cfg = Load()
	if cfg.ReceiptAIProvider != "openai" {
		t.Errorf("expected normalized ReceiptAIProvider openai, got %q", cfg.ReceiptAIProvider)
	}
	if cfg.GeminiAPIKey != "gem-key" || cfg.OpenAIAPIKey != "oai-key" {
		t.Errorf("expected API keys to load")
	}
	if cfg.GeminiModel != "gemini-2.5-pro" || cfg.OpenAIModel != "gpt-4.1-mini" {
		t.Errorf("expected custom models to load")
	}
	if cfg.GeminiBaseURL != "https://gemini.internal.test" {
		t.Errorf("expected trimmed GeminiBaseURL, got %q", cfg.GeminiBaseURL)
	}
	if cfg.OpenAIBaseURL != "https://openai.internal.test" {
		t.Errorf("expected trimmed OpenAIBaseURL, got %q", cfg.OpenAIBaseURL)
	}
	if cfg.ReceiptScanTimeoutSec != 5 {
		t.Errorf("expected clamped low ReceiptScanTimeoutSec 5, got %d", cfg.ReceiptScanTimeoutSec)
	}
	if cfg.ReceiptMaxUploadBytes != 262144 {
		t.Errorf("expected clamped low ReceiptMaxUploadBytes 262144, got %d", cfg.ReceiptMaxUploadBytes)
	}

	// Invalid provider & clamping high
	t.Setenv("RECEIPT_AI_PROVIDER", "invalid-provider")
	t.Setenv("RECEIPT_SCAN_TIMEOUT_SECONDS", "999")
	t.Setenv("RECEIPT_MAX_UPLOAD_BYTES", "999999999")

	cfg = Load()
	if cfg.ReceiptAIProvider != "auto" {
		t.Errorf("expected invalid provider to fall back to auto, got %q", cfg.ReceiptAIProvider)
	}
	if cfg.ReceiptScanTimeoutSec != 55 {
		t.Errorf("expected clamped high ReceiptScanTimeoutSec 55, got %d", cfg.ReceiptScanTimeoutSec)
	}
	if cfg.ReceiptMaxUploadBytes != 5*1024*1024 {
		t.Errorf("expected clamped high ReceiptMaxUploadBytes 5MB, got %d", cfg.ReceiptMaxUploadBytes)
	}

	// Unparseable numbers fall back to defaults
	t.Setenv("RECEIPT_SCAN_TIMEOUT_SECONDS", "not-a-number")
	t.Setenv("RECEIPT_MAX_UPLOAD_BYTES", "huge")

	cfg = Load()
	if cfg.ReceiptScanTimeoutSec != 30 {
		t.Errorf("expected default ReceiptScanTimeoutSec 30 on parse error, got %d", cfg.ReceiptScanTimeoutSec)
	}
	if cfg.ReceiptMaxUploadBytes != 5*1024*1024 {
		t.Errorf("expected default ReceiptMaxUploadBytes 5MB on parse error, got %d", cfg.ReceiptMaxUploadBytes)
	}
}

func TestLoadCloudflareWebAnalyticsToken(t *testing.T) {
	t.Setenv("CLOUDFLARE_WEB_ANALYTICS_TOKEN", "")
	cfg := Load()
	if cfg.CloudflareWebAnalyticsToken != "" {
		t.Errorf("expected empty CloudflareWebAnalyticsToken by default, got %q", cfg.CloudflareWebAnalyticsToken)
	}

	t.Setenv("CLOUDFLARE_WEB_ANALYTICS_TOKEN", "  abc123def456  ")
	cfg = Load()
	if cfg.CloudflareWebAnalyticsToken != "abc123def456" {
		t.Errorf("expected trimmed CloudflareWebAnalyticsToken, got %q", cfg.CloudflareWebAnalyticsToken)
	}
}

func TestLoadDBReadMaxOpenConns(t *testing.T) {
	cases := []struct {
		raw     string
		want    int
		wantErr bool
	}{
		{raw: "", want: DefaultDBReadMaxOpenConns},
		{raw: "   ", want: DefaultDBReadMaxOpenConns},
		{raw: "0", want: 0},
		{raw: "1", want: 1},
		{raw: " 8 ", want: 8},
		{raw: "32", want: MaxDBReadMaxOpenConns},
		{raw: "33", wantErr: true},
		{raw: "-1", wantErr: true},
		{raw: "four", wantErr: true},
		{raw: "2.5", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			t.Setenv("DB_READ_MAX_OPEN_CONNS", tc.raw)
			cfg := Load()
			err := cfg.Validate()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "DB_READ_MAX_OPEN_CONNS") {
					t.Fatalf("Validate() = %v, want an error naming DB_READ_MAX_OPEN_CONNS", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() = %v", err)
			}
			if cfg.DBReadMaxOpenConns != tc.want {
				t.Fatalf("DBReadMaxOpenConns = %d, want %d", cfg.DBReadMaxOpenConns, tc.want)
			}
		})
	}
}
