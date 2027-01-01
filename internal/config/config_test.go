package config

import (
	"strings"
	"testing"
)

func TestLoadDerivedDefaultsAndOverrides(t *testing.T) {
	t.Setenv("PORT", "18202")
	t.Setenv("APP_ENV", "development")
	t.Setenv("BASE_URL", "")
	t.Setenv("SECURE_COOKIES", "")
	t.Setenv("FX_DISABLED", "")

	cfg := Load()
	if cfg.IsProduction() || cfg.SecureCookies {
		t.Errorf("expected dev mode with SecureCookies=false, got env=%q secure=%v", cfg.AppEnv, cfg.SecureCookies)
	}
	if cfg.BaseURL != "http://localhost:18202" || cfg.Addr() != "0.0.0.0:18202" {
		t.Errorf("expected PORT-derived BaseURL/Addr, got base=%q addr=%q", cfg.BaseURL, cfg.Addr())
	}

	t.Setenv("APP_ENV", "production")
	t.Setenv("BASE_URL", "https://split.example.com///")
	cfg = Load()
	if !cfg.IsProduction() || !cfg.SecureCookies {
		t.Errorf("expected prod mode with SecureCookies=true, got env=%q secure=%v", cfg.AppEnv, cfg.SecureCookies)
	}
	if cfg.BaseURL != "https://split.example.com" {
		t.Errorf("expected trimmed BaseURL, got %q", cfg.BaseURL)
	}

	t.Setenv("SECURE_COOKIES", "false")
	t.Setenv("FX_DISABLED", "true")
	cfg = Load()
	if cfg.SecureCookies || !cfg.FXDisabled {
		t.Errorf("expected explicit bool overrides, got secure=%v fxDisabled=%v", cfg.SecureCookies, cfg.FXDisabled)
	}
}

func TestLoadReceiptConfigNormalizationAndClamping(t *testing.T) {
	t.Setenv("RECEIPT_AI_PROVIDER", "OPENAI")
	t.Setenv("GEMINI_BASE_URL", "https://gemini.internal.test///")
	t.Setenv("RECEIPT_SCAN_TIMEOUT_SECONDS", "1")
	t.Setenv("RECEIPT_MAX_UPLOAD_BYTES", "1024")

	cfg := Load()
	if cfg.ReceiptAIProvider != "openai" {
		t.Errorf("expected normalized ReceiptAIProvider openai, got %q", cfg.ReceiptAIProvider)
	}
	if cfg.GeminiBaseURL != "https://gemini.internal.test" {
		t.Errorf("expected trimmed GeminiBaseURL, got %q", cfg.GeminiBaseURL)
	}
	if cfg.ReceiptScanTimeoutSec != 5 || cfg.ReceiptMaxUploadBytes != 262144 {
		t.Errorf("expected low clamping (5, 262144), got (%d, %d)", cfg.ReceiptScanTimeoutSec, cfg.ReceiptMaxUploadBytes)
	}

	t.Setenv("RECEIPT_AI_PROVIDER", "invalid-provider")
	t.Setenv("RECEIPT_SCAN_TIMEOUT_SECONDS", "999")
	t.Setenv("RECEIPT_MAX_UPLOAD_BYTES", "999999999")

	cfg = Load()
	if cfg.ReceiptAIProvider != "auto" {
		t.Errorf("expected invalid provider fallback to auto, got %q", cfg.ReceiptAIProvider)
	}
	if cfg.ReceiptScanTimeoutSec != 55 || cfg.ReceiptMaxUploadBytes != 5*1024*1024 {
		t.Errorf("expected high clamping (55, 5MB), got (%d, %d)", cfg.ReceiptScanTimeoutSec, cfg.ReceiptMaxUploadBytes)
	}

	t.Setenv("RECEIPT_SCAN_TIMEOUT_SECONDS", "not-a-number")
	t.Setenv("RECEIPT_MAX_UPLOAD_BYTES", "huge")

	cfg = Load()
	if cfg.ReceiptScanTimeoutSec != 30 || cfg.ReceiptMaxUploadBytes != 5*1024*1024 {
		t.Errorf("expected parse-error defaults (30, 5MB), got (%d, %d)", cfg.ReceiptScanTimeoutSec, cfg.ReceiptMaxUploadBytes)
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
