package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrFXRateNotFound is returned when no matching historical FX rate exists in SQLite.
var ErrFXRateNotFound = errors.New("fx rate not found")

// FXRateKey uniquely identifies a cached daily FX rate.
type FXRateKey struct {
	RateDate      string
	BaseCurrency  string
	QuoteCurrency string
}

// FXRateRecord represents a cached daily historical exchange rate row in fx_rates.
type FXRateRecord struct {
	RateDate      string
	BaseCurrency  string
	QuoteCurrency string
	RateDecimal   string
	Source        string
	FetchedAt     time.Time
}

// GetFXRate looks up an exact cached rate for (rateDate, baseCurrency, quoteCurrency).
func (s *Store) GetFXRate(ctx context.Context, rateDate, baseCurrency, quoteCurrency string) (*FXRateRecord, error) {
	base := strings.ToUpper(strings.TrimSpace(baseCurrency))
	quote := strings.ToUpper(strings.TrimSpace(quoteCurrency))
	date := strings.TrimSpace(rateDate)

	var rec FXRateRecord
	var fetchedRaw any
	err := s.readDB.QueryRowContext(
		ctx,
		`SELECT rate_date, base_currency, quote_currency, rate_decimal, source, fetched_at
		 FROM fx_rates
		 WHERE rate_date = ? AND base_currency = ? AND quote_currency = ?`,
		date, base, quote,
	).Scan(&rec.RateDate, &rec.BaseCurrency, &rec.QuoteCurrency, &rec.RateDecimal, &rec.Source, &fetchedRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFXRateNotFound
		}
		return nil, fmt.Errorf("query fx_rates: %w", err)
	}

	fetchedAt, err := parseStoreTime(fetchedRaw)
	if err != nil {
		return nil, fmt.Errorf("parse fx_rates.fetched_at: %w", err)
	}
	rec.FetchedAt = fetchedAt
	return &rec, nil
}

// GetFXRatesBatch looks up multiple exact FX rate keys inside a single short read-only transaction.
func (s *Store) GetFXRatesBatch(ctx context.Context, keys []FXRateKey) (map[FXRateKey]FXRateRecord, error) {
	out := make(map[FXRateKey]FXRateRecord, len(keys))
	if len(keys) == 0 {
		return out, nil
	}

	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin fx batch read tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx,
		`SELECT rate_date, base_currency, quote_currency, rate_decimal, source, fetched_at
		 FROM fx_rates
		 WHERE rate_date = ? AND base_currency = ? AND quote_currency = ?`,
	)
	if err != nil {
		return nil, fmt.Errorf("prepare fx batch query: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, rawKey := range keys {
		k := FXRateKey{
			RateDate:      strings.TrimSpace(rawKey.RateDate),
			BaseCurrency:  strings.ToUpper(strings.TrimSpace(rawKey.BaseCurrency)),
			QuoteCurrency: strings.ToUpper(strings.TrimSpace(rawKey.QuoteCurrency)),
		}
		if _, seen := out[k]; seen {
			continue
		}
		var rec FXRateRecord
		var fetchedRaw any
		err := stmt.QueryRowContext(ctx, k.RateDate, k.BaseCurrency, k.QuoteCurrency).
			Scan(&rec.RateDate, &rec.BaseCurrency, &rec.QuoteCurrency, &rec.RateDecimal, &rec.Source, &fetchedRaw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("query fx rate %+v: %w", k, err)
		}
		fetchedAt, err := parseStoreTime(fetchedRaw)
		if err != nil {
			return nil, fmt.Errorf("parse fx_rates.fetched_at: %w", err)
		}
		rec.FetchedAt = fetchedAt
		out[k] = rec
	}

	return out, nil
}

// GetNearestFXRate returns the cached rate for (baseCurrency, quoteCurrency) closest
// to targetDate (YYYY-MM-DD), breaking equidistant ties in favor of the earlier date.
func (s *Store) GetNearestFXRate(ctx context.Context, targetDate, baseCurrency, quoteCurrency string) (*FXRateRecord, error) {
	base := strings.ToUpper(strings.TrimSpace(baseCurrency))
	quote := strings.ToUpper(strings.TrimSpace(quoteCurrency))
	date := strings.TrimSpace(targetDate)

	var rec FXRateRecord
	var fetchedRaw any
	err := s.readDB.QueryRowContext(
		ctx,
		`SELECT rate_date, base_currency, quote_currency, rate_decimal, source, fetched_at
		 FROM fx_rates
		 WHERE base_currency = ? AND quote_currency = ?
		 ORDER BY ABS(julianday(rate_date) - julianday(?)) ASC,
		          CASE WHEN rate_date <= ? THEN 0 ELSE 1 END ASC,
		          rate_date DESC
		 LIMIT 1`,
		base, quote, date, date,
	).Scan(&rec.RateDate, &rec.BaseCurrency, &rec.QuoteCurrency, &rec.RateDecimal, &rec.Source, &fetchedRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrFXRateNotFound
		}
		return nil, fmt.Errorf("query nearest fx_rates: %w", err)
	}

	fetchedAt, err := parseStoreTime(fetchedRaw)
	if err != nil {
		return nil, fmt.Errorf("parse fx_rates.fetched_at: %w", err)
	}
	rec.FetchedAt = fetchedAt
	return &rec, nil
}

// UpsertFXRates atomically inserts or updates a batch of FX rate rows in a single short transaction.
func (s *Store) UpsertFXRates(ctx context.Context, records []FXRateRecord) error {
	if len(records) == 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin fx upsert tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO fx_rates (rate_date, base_currency, quote_currency, rate_decimal, source, fetched_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(rate_date, base_currency, quote_currency) DO UPDATE SET
		     rate_decimal = excluded.rate_decimal,
		     source = excluded.source,
		     fetched_at = excluded.fetched_at`,
	)
	if err != nil {
		return fmt.Errorf("prepare fx upsert stmt: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	now := time.Now().UTC()
	for _, rec := range records {
		date := strings.TrimSpace(rec.RateDate)
		base := strings.ToUpper(strings.TrimSpace(rec.BaseCurrency))
		quote := strings.ToUpper(strings.TrimSpace(rec.QuoteCurrency))
		rateDec := strings.TrimSpace(rec.RateDecimal)
		src := strings.TrimSpace(rec.Source)
		if date == "" || base == "" || quote == "" || rateDec == "" || src == "" {
			return fmt.Errorf("fx rate record missing required fields")
		}
		fetched := rec.FetchedAt
		if fetched.IsZero() {
			fetched = now
		}
		if _, err := stmt.ExecContext(ctx, date, base, quote, rateDec, src, fetched.UTC().Format(time.RFC3339)); err != nil {
			return fmt.Errorf("upsert fx rate (%s %s->%s): %w", date, base, quote, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit fx upsert tx: %w", err)
	}
	return nil
}
