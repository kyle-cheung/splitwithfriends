package domain

import (
	"errors"
	"math"
	"testing"
)

func TestCurrencyRegistry(t *testing.T) {
	// Guard 0-decimal launch currencies (stored *_minor amounts depend on Decimals never changing).
	for _, code := range []string{"VND", "JPY", "KRW", "IDR", "TWD"} {
		if info, ok := LookupCurrency(code); !ok || info.Decimals != 0 {
			t.Errorf("expected 0-decimal currency %s, got (%+v, %v)", code, info, ok)
		}
	}

	// Case-insensitive and whitespace-trimmed lookup
	if info, ok := LookupCurrency(" usd "); !ok || info.Code != "USD" {
		t.Errorf("LookupCurrency(' usd ') = (%+v, %v), want USD", info, ok)
	}

	if IsValidCurrency("XXX") || IsValidCurrency("") {
		t.Errorf("expected invalid currencies to return false")
	}

	// SupportedCurrencies returns defensive copy with valid entries
	list := SupportedCurrencies()
	if len(list) == 0 {
		t.Fatalf("expected non-empty supported currencies list")
	}
	seen := make(map[string]bool, len(list))
	for _, info := range list {
		if seen[info.Code] {
			t.Errorf("duplicate currency %s", info.Code)
		}
		seen[info.Code] = true
		if len(info.Code) != 3 || info.Name == "" || info.Symbol == "" {
			t.Errorf("incomplete currency entry %+v", info)
		}
		if info.Decimals < 0 || info.Decimals > 3 {
			t.Errorf("currency %s has unsupported decimals %d", info.Code, info.Decimals)
		}
	}
	list[0].Code = "MUTATED"
	if info, ok := LookupCurrency("USD"); !ok || info.Code != "USD" {
		t.Errorf("mutating SupportedCurrencies() affected registry")
	}
}

func TestFormatMinor(t *testing.T) {
	tests := []struct {
		amount   int64
		currency string
		want     string
	}{
		{0, "USD", "$0.00"},
		{1, "USD", "$0.01"},
		{123456789, "USD", "$1,234,567.89"},
		{-1250, "USD", "-$12.50"},
		{1250, "CHF", "CHF 12.50"},
		{-1250, "CHF", "-CHF 12.50"},
		{0, "VND", "₫0"},
		{120000, "VND", "₫120,000"},
		{-50000, "VND", "-₫50,000"},
		{250000, "IDR", "Rp 250,000"},
		{12345, "KWD", "KWD 12.345"},
		{1250, "usd", "$12.50"},
		{1250, "XYZ", "XYZ 12.50"},
		{1250, "", "12.50"},
		{math.MinInt64, "JPY", "-¥9,223,372,036,854,775,808"},
		{math.MaxInt64, "JPY", "¥9,223,372,036,854,775,807"},
	}

	for _, tc := range tests {
		got := FormatMinor(tc.amount, tc.currency)
		if got != tc.want {
			t.Errorf("FormatMinor(%d, %q) = %q, want %q", tc.amount, tc.currency, got, tc.want)
		}
	}
}

func TestParseAmountToMinor(t *testing.T) {
	valid := []struct {
		input    string
		currency string
		want     int64
	}{
		{"12.50", "USD", 1250},
		{"12.5", "USD", 1250},
		{"12", "USD", 1200},
		{"3212.", "USD", 321200},
		{"100.", "USD", 10000},
		{"0.01", "USD", 1},
		{".5", "USD", 50},
		{".05", "USD", 5},
		{"19.99", "USD", 1999},
		{"0.1", "USD", 10},
		{"0.29", "USD", 29},
		{"  42.05  ", "usd", 4205},
		{"123456789.99", "EUR", 12345678999},
		{"120000", "VND", 120000},
		{"500", "JPY", 500},
		{"1", "KRW", 1},
		{"1000000000000000", "JPY", MaxAmountMinor},
		{"10000000000000.00", "USD", MaxAmountMinor},
	}

	for _, tc := range valid {
		got, err := ParseAmountToMinor(tc.input, tc.currency)
		if err != nil {
			t.Errorf("ParseAmountToMinor(%q, %q) unexpected error: %v", tc.input, tc.currency, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseAmountToMinor(%q, %q) = %d, want %d", tc.input, tc.currency, got, tc.want)
		}
	}

	invalid := []struct {
		input    string
		currency string
		wantErr  error
	}{
		{"", "USD", ErrInvalidAmount},
		{"   ", "USD", ErrInvalidAmount},
		{"0", "USD", ErrAmountNotPositive},
		{"0.00", "USD", ErrAmountNotPositive},
		{"0.", "USD", ErrAmountNotPositive},
		{"0", "JPY", ErrAmountNotPositive},
		{"-1", "USD", ErrNegativeAmount},
		{"-0.01", "USD", ErrNegativeAmount},
		{"+10.00", "USD", ErrInvalidAmount},
		{"NaN", "USD", ErrInvalidAmount},
		{"Inf", "USD", ErrInvalidAmount},
		{"-Inf", "USD", ErrNegativeAmount},
		{"1e5", "USD", ErrInvalidAmount},
		{"12.345", "USD", ErrTooManyDecimals},
		{"12.000", "USD", ErrTooManyDecimals},
		{"100.5", "JPY", ErrTooManyDecimals},
		{"100.0", "VND", ErrTooManyDecimals},
		{"100.", "JPY", ErrTooManyDecimals},
		{"100.", "VND", ErrTooManyDecimals},
		{".", "USD", ErrInvalidAmount},
		{".", "JPY", ErrInvalidAmount},
		{"1.2.3", "USD", ErrInvalidAmount},
		{"$12.50", "USD", ErrInvalidAmount},
		{"1,200.50", "USD", ErrInvalidAmount},
		{"12 50", "USD", ErrInvalidAmount},
		{"abc", "USD", ErrInvalidAmount},
		{"10.00", "INVALID", ErrUnsupportedCurrency},
		{"1000000000000001", "JPY", ErrAmountOverflow},
		{"10000000000000.01", "USD", ErrAmountOverflow},
		{"9223372036854775807", "JPY", ErrAmountOverflow},
		{"9223372036854775808", "JPY", ErrAmountOverflow},
		{"92233720368547758.08", "USD", ErrAmountOverflow},
		{"99999999999999999999999", "USD", ErrAmountOverflow},
	}

	for _, tc := range invalid {
		got, err := ParseAmountToMinor(tc.input, tc.currency)
		if err == nil {
			t.Errorf("ParseAmountToMinor(%q, %q) = %d, want error %v", tc.input, tc.currency, got, tc.wantErr)
			continue
		}
		if !errors.Is(err, tc.wantErr) {
			t.Errorf("ParseAmountToMinor(%q, %q) error = %v, want %v", tc.input, tc.currency, err, tc.wantErr)
		}
	}

	// Non-negative parser allows zero (including trailing decimal point) but still rejects negative
	if got, err := ParseNonNegativeAmountToMinor("0.00", "USD"); err != nil || got != 0 {
		t.Errorf("ParseNonNegativeAmountToMinor('0.00', 'USD') = (%d, %v), want (0, nil)", got, err)
	}
	if got, err := ParseNonNegativeAmountToMinor("0.", "USD"); err != nil || got != 0 {
		t.Errorf("ParseNonNegativeAmountToMinor('0.', 'USD') = (%d, %v), want (0, nil)", got, err)
	}
	if _, err := ParseNonNegativeAmountToMinor("-0.01", "USD"); !errors.Is(err, ErrNegativeAmount) {
		t.Errorf("ParseNonNegativeAmountToMinor('-0.01', 'USD') err = %v, want ErrNegativeAmount", err)
	}
}
