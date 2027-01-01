package main

import (
	"context"
	"errors"
	"fmt"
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

	if err := run(logger); err != nil {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}

// run owns every resource it opens, so the SQLite store is closed (reader pool, then
// writer) on every return path, including a failed graceful shutdown.
func run(logger *slog.Logger) (err error) {
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	logSignupConfig(logger, cfg)

	st, err := store.OpenWithOptions(cfg.DBPath, storeOptions(cfg))
	if err != nil {
		return fmt.Errorf("open sqlite store %q: %w", cfg.DBPath, err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			logger.Error("failed to close sqlite store", "error", closeErr)
			err = errors.Join(err, closeErr)
		}
	}()
	st.SetMaxReceiptBytes(cfg.ReceiptMaxUploadBytes)

	distFS, err := web.DistFS()
	if err != nil {
		return fmt.Errorf("load embedded web assets: %w", err)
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
		logger.Info("listening on "+cfg.Addr(),
			"addr", cfg.Addr(),
			"db", cfg.DBPath,
			"env", cfg.AppEnv,
			"db_read_pool", st.UsingSeparateReadPool(),
			"db_read_max_open_conns", cfg.DBReadMaxOpenConns,
		)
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
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		// Requests still running after the deadline are cut off by closing their
		// connections; the store is then closed by the deferred call above.
		_ = srv.Close()
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	logger.Info("server stopped cleanly")
	return nil
}

// storeOptions maps DB_READ_MAX_OPEN_CONNS onto the store's pool layout:
// 0 shares the single writer connection (rollback); 1..32 sizes the read-only pool.
func storeOptions(cfg config.Config) store.Options {
	if cfg.DBReadMaxOpenConns == 0 {
		return store.Options{SinglePool: true}
	}
	return store.Options{ReadMaxOpenConns: cfg.DBReadMaxOpenConns}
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
