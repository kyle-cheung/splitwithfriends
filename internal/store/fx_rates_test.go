package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFXRatesStoreCRUDAndNearestFallback(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()

	// Missing rate returns ErrFXRateNotFound.
	if _, err := st.GetFXRate(ctx, "2026-03-10", "EUR", "USD"); !errors.Is(err, ErrFXRateNotFound) {
		t.Fatalf("expected ErrFXRateNotFound, got %v", err)
	}
	if _, err := st.GetNearestFXRate(ctx, "2026-03-10", "EUR", "USD"); !errors.Is(err, ErrFXRateNotFound) {
		t.Fatalf("expected ErrFXRateNotFound from nearest, got %v", err)
	}

	t0 := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	records := []FXRateRecord{
		{RateDate: "2026-03-08", BaseCurrency: "eur", QuoteCurrency: "usd", RateDecimal: "1.0800", Source: "fawazahmed0", FetchedAt: t0},
		{RateDate: "2026-03-12", BaseCurrency: "EUR", QuoteCurrency: "USD", RateDecimal: "1.0950", Source: "fawazahmed0", FetchedAt: t0},
		{RateDate: "2026-03-10", BaseCurrency: "VND", QuoteCurrency: "USD", RateDecimal: "0.00003942", Source: "fawazahmed0", FetchedAt: t0},
	}
	if err := st.UpsertFXRates(ctx, records); err != nil {
		t.Fatalf("UpsertFXRates failed: %v", err)
	}

	// Exact hit normalizes casing.
	got, err := st.GetFXRate(ctx, "2026-03-08", "EUR", "USD")
	if err != nil {
		t.Fatalf("GetFXRate failed: %v", err)
	}
	if got.RateDecimal != "1.0800" || got.Source != "fawazahmed0" || got.BaseCurrency != "EUR" || got.QuoteCurrency != "USD" {
		t.Fatalf("unexpected rate record: %+v", got)
	}

	// Upsert updates existing row idempotently.
	if err := st.UpsertFXRates(ctx, []FXRateRecord{
		{RateDate: "2026-03-08", BaseCurrency: "EUR", QuoteCurrency: "USD", RateDecimal: "1.0825", Source: "frankfurter", FetchedAt: t0.Add(time.Hour)},
	}); err != nil {
		t.Fatalf("second UpsertFXRates failed: %v", err)
	}
	got, err = st.GetFXRate(ctx, "2026-03-08", "EUR", "USD")
	if err != nil {
		t.Fatalf("GetFXRate after upsert failed: %v", err)
	}
	if got.RateDecimal != "1.0825" || got.Source != "frankfurter" {
		t.Fatalf("expected updated rate 1.0825 / frankfurter, got %+v", got)
	}

	// Batch lookup returns only matching keys.
	batch, err := st.GetFXRatesBatch(ctx, []FXRateKey{
		{RateDate: "2026-03-08", BaseCurrency: "EUR", QuoteCurrency: "USD"},
		{RateDate: "2026-03-10", BaseCurrency: "VND", QuoteCurrency: "USD"},
		{RateDate: "2026-03-11", BaseCurrency: "EUR", QuoteCurrency: "USD"},
	})
	if err != nil {
		t.Fatalf("GetFXRatesBatch failed: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("expected 2 batch matches, got %d", len(batch))
	}
	if batch[FXRateKey{RateDate: "2026-03-10", BaseCurrency: "VND", QuoteCurrency: "USD"}].RateDecimal != "0.00003942" {
		t.Fatalf("unexpected VND rate in batch: %+v", batch)
	}

	// Nearest lookup: 2026-03-09 is closer to 2026-03-08 (1 day vs 3 days).
	near, err := st.GetNearestFXRate(ctx, "2026-03-09", "EUR", "USD")
	if err != nil {
		t.Fatalf("GetNearestFXRate(2026-03-09) failed: %v", err)
	}
	if near.RateDate != "2026-03-08" {
		t.Fatalf("expected 2026-03-08, got %s", near.RateDate)
	}

	// Nearest lookup: 2026-03-11 is closer to 2026-03-12 (1 day vs 3 days).
	near, err = st.GetNearestFXRate(ctx, "2026-03-11", "EUR", "USD")
	if err != nil {
		t.Fatalf("GetNearestFXRate(2026-03-11) failed: %v", err)
	}
	if near.RateDate != "2026-03-12" {
		t.Fatalf("expected 2026-03-12, got %s", near.RateDate)
	}

	// Equidistant tie-break: 2026-03-10 is 2 days from both 2026-03-08 and 2026-03-12 -> prefers earlier (<= targetDate).
	near, err = st.GetNearestFXRate(ctx, "2026-03-10", "EUR", "USD")
	if err != nil {
		t.Fatalf("GetNearestFXRate(2026-03-10) failed: %v", err)
	}
	if near.RateDate != "2026-03-08" {
		t.Fatalf("expected equidistant tie-break to pick earlier date 2026-03-08, got %s", near.RateDate)
	}
}
