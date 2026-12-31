package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/api"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
	"github.com/kyle-cheung/splitwithfriends/web"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg := config.Load()

	logSignupConfig(logger, cfg)

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("failed to open sqlite store", "db_path", cfg.DBPath, "error", err)
		os.Exit(1)
	}
	st.SetMaxReceiptBytes(cfg.ReceiptMaxUploadBytes)
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("failed to close sqlite store", "error", err)
		}
	}()

	distFS, err := web.DistFS()
	if err != nil {
		logger.Error("failed to load embedded web assets", "error", err)
		os.Exit(1)
	}

	router := api.NewRouter(st, cfg, distFS)

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second, // Must remain above config's 55s RECEIPT_SCAN_TIMEOUT_SECONDS ceiling.
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening on "+cfg.Addr(), "addr", cfg.Addr(), "db", cfg.DBPath, "env", cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		logger.Info("received shutdown signal", "signal", sig.String())
	case err := <-errCh:
		if err != nil {
			logger.Error("server exited with error", "error", err)
			os.Exit(1)
		}
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	logger.Info("server stopped cleanly")
}

// logSignupConfig points out email signup settings that leave it off or less protected.
func logSignupConfig(logger *slog.Logger, cfg config.Config) {
	if !cfg.PasswordAuthEnabled() {
		return
	}
	switch mode := cfg.SignupMode(); {
	case mode == config.SignupUnavailable:
		logger.Error("email signup is off until these variables are set", "missing", cfg.MissingSignupVars())
	case mode == config.SignupDirect && cfg.IsProduction():
		logger.Warn("email signup does not verify addresses; set RESEND_API_KEY and EMAIL_FROM to require a code")
	case mode == config.SignupWithCode && !cfg.TurnstileEnabled() && cfg.IsProduction():
		logger.Warn("email signup has no bot check; set TURNSTILE_SITE_KEY and TURNSTILE_SECRET_KEY")
	}
}
