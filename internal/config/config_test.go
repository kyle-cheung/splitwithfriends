package config

import "testing"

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
