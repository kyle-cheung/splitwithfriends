package split

import (
	"errors"
	"math"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func TestConvertMinorWithRateMicros_ExactHalfUpAndZeroDecimals(t *testing.T) {
	tests := []struct {
		name         string
		amountMinor  int64
		rateMicros   int64
		fromDecimals int
		toDecimals   int
		want         int64
	}{
		{
			name:         "exact half-up 100 USD minor at 1.005 yields 101 (not float64 100)",
			amountMinor:  100,
			rateMicros:   1_005_000,
			fromDecimals: 2,
			toDecimals:   2,
			want:         101,
		},
		{
			name:         "just below half rounds down",
			amountMinor:  100,
			rateMicros:   1_004_999,
			fromDecimals: 2,
			toDecimals:   2,
			want:         100,
		},
		{
			name:         "same currency 1.0 rate",
			amountMinor:  12345,
			rateMicros:   1_000_000,
			fromDecimals: 2,
			toDecimals:   2,
			want:         12345,
		},
		{
			name:         "zero amount returns zero",
			amountMinor:  0,
			rateMicros:   1_350_000,
			fromDecimals: 2,
			toDecimals:   2,
			want:         0,
		},
		{
			name:         "JPY (0 dec) to USD (2 dec) exact",
			amountMinor:  1000, // ¥1,000
			rateMicros:   6_700, // 0.006700 USD per JPY
			fromDecimals: 0,
			toDecimals:   2,
			want:         670, // $6.70
		},
		{
			name:         "JPY (0 dec) to USD (2 dec) half-up",
			amountMinor:  150,   // ¥150
			rateMicros:   6_700, // 150 * 0.0067 = $1.005 -> 100.5 cents -> 101 cents
			fromDecimals: 0,
			toDecimals:   2,
			want:         101,
		},
		{
			name:         "USD (2 dec) to JPY (0 dec) half-up",
			amountMinor:  1000,        // $10.00
			rateMicros:   150_250_000, // 150.25 JPY per USD -> 1502.5 -> 1503 JPY
			fromDecimals: 2,
			toDecimals:   0,
			want:         1503,
		},
		{
			name:         "USD (2 dec) to JPY (0 dec) rounds down below half",
			amountMinor:  1000,        // $10.00
			rateMicros:   150_240_000, // 150.24 JPY per USD -> 1502.4 -> 1502 JPY
			fromDecimals: 2,
			toDecimals:   0,
			want:         1502,
		},
		{
			name:         "boundary at domain.MaxAmountMinor succeeds",
			amountMinor:  domain.MaxAmountMinor,
			rateMicros:   1_000_000,
			fromDecimals: 2,
			toDecimals:   2,
			want:         domain.MaxAmountMinor,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ConvertMinorWithRateMicros(tc.amountMinor, tc.rateMicros, tc.fromDecimals, tc.toDecimals)
			if err != nil {
				t.Fatalf("ConvertMinorWithRateMicros failed: %v", err)
			}
			if got != tc.want {
				t.Fatalf("ConvertMinorWithRateMicros(%d, %d, %d, %d) = %d, want %d",
					tc.amountMinor, tc.rateMicros, tc.fromDecimals, tc.toDecimals, got, tc.want)
			}
		})
	}
}

func TestConvertMinorWithRateMicros_ErrorsAndOverflow(t *testing.T) {
	tests := []struct {
		name         string
		amountMinor  int64
		rateMicros   int64
		fromDecimals int
		toDecimals   int
	}{
		{
			name:         "negative amount",
			amountMinor:  -1,
			rateMicros:   1_000_000,
			fromDecimals: 2,
			toDecimals:   2,
		},
		{
			name:         "input exceeds MaxAmountMinor",
			amountMinor:  domain.MaxAmountMinor + 1,
			rateMicros:   1_000_000,
			fromDecimals: 2,
			toDecimals:   2,
		},
		{
			name:         "zero rate",
			amountMinor:  100,
			rateMicros:   0,
			fromDecimals: 2,
			toDecimals:   2,
		},
		{
			name:         "negative rate",
			amountMinor:  100,
			rateMicros:   -100,
			fromDecimals: 2,
			toDecimals:   2,
		},
		{
			name:         "invalid decimals negative",
			amountMinor:  100,
			rateMicros:   1_000_000,
			fromDecimals: -1,
			toDecimals:   2,
		},
		{
			name:         "invalid decimals too large",
			amountMinor:  100,
			rateMicros:   1_000_000,
			fromDecimals: 2,
			toDecimals:   7,
		},
		{
			name:         "converted exceeds MaxAmountMinor by 1",
			amountMinor:  domain.MaxAmountMinor,
			rateMicros:   1_000_001,
			fromDecimals: 2,
			toDecimals:   2,
		},
		{
			name:         "converted exceeds MaxAmountMinor via decimal scaling",
			amountMinor:  domain.MaxAmountMinor / 10,
			rateMicros:   1_000_000,
			fromDecimals: 0,
			toDecimals:   2,
		},
		{
			name:         "huge rate overflows int64",
			amountMinor:  domain.MaxAmountMinor,
			rateMicros:   math.MaxInt64,
			fromDecimals: 0,
			toDecimals:   2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ConvertMinorWithRateMicros(tc.amountMinor, tc.rateMicros, tc.fromDecimals, tc.toDecimals)
			if err == nil {
				t.Fatalf("expected error, got %d", got)
			}
			var vErr *ValidationError
			if !errors.As(err, &vErr) || vErr.Code != ErrCodeInvalidAmount {
				t.Fatalf("expected ValidationError(%s), got %v", ErrCodeInvalidAmount, err)
			}
		})
	}
}
