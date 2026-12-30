package split

import (
	"fmt"
	"math/big"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// FXRateMicrosScale is the fixed-point denominator for micro-unit exchange rates (1.000000 = 1_000_000).
const FXRateMicrosScale int64 = 1_000_000

const maxSupportedCurrencyDecimals = 6

var (
	bigFXRateScale = big.NewInt(FXRateMicrosScale)
	bigTen         = big.NewInt(10)
	bigOne         = big.NewInt(1)
)

// ConvertMinorWithRateMicros converts a non-negative integer minor-unit amount from a currency
// with fromDecimals fractional digits to a currency with toDecimals fractional digits using an
// exact fixed-point exchange rate in micro-units (1.000000 = 1_000_000 target major units per
// 1 source major unit).
//
// All arithmetic uses exact arbitrary-precision math/big.Int with half-up rounding and zero
// floating-point operations. Both input and converted output are bounded by domain.MaxAmountMinor.
func ConvertMinorWithRateMicros(amountMinor int64, rateMicros int64, fromDecimals, toDecimals int) (int64, error) {
	if amountMinor < 0 {
		return 0, newValidationError(
			ErrCodeInvalidAmount,
			"amount_minor must not be negative",
			map[string]any{"amount_minor": amountMinor},
		)
	}
	if amountMinor > domain.MaxAmountMinor {
		return 0, newValidationError(
			ErrCodeInvalidAmount,
			"amount_minor exceeds maximum supported amount",
			map[string]any{"amount_minor": amountMinor},
		)
	}
	if rateMicros <= 0 {
		return 0, newValidationError(
			ErrCodeInvalidAmount,
			"rate_micros must be greater than zero",
			map[string]any{"rate_micros": rateMicros},
		)
	}
	if fromDecimals < 0 || fromDecimals > maxSupportedCurrencyDecimals ||
		toDecimals < 0 || toDecimals > maxSupportedCurrencyDecimals {
		return 0, newValidationError(
			ErrCodeInvalidAmount,
			fmt.Sprintf("currency decimals must be within 0..%d", maxSupportedCurrencyDecimals),
			map[string]any{"from_decimals": fromDecimals, "to_decimals": toDecimals},
		)
	}
	if amountMinor == 0 {
		return 0, nil
	}

	// exact = amountMinor * rateMicros * 10^(toDecimals - fromDecimals) / 1_000_000
	num := new(big.Int).Mul(big.NewInt(amountMinor), big.NewInt(rateMicros))
	den := new(big.Int).Set(bigFXRateScale)

	if diff := toDecimals - fromDecimals; diff > 0 {
		num.Mul(num, pow10BigInt(diff))
	} else if diff < 0 {
		den.Mul(den, pow10BigInt(-diff))
	}

	q, rem := new(big.Int).QuoRem(num, den, new(big.Int))
	// Exact half-up rounding: round up whenever rem/den >= 1/2 (i.e. 2*rem >= den).
	twiceRem := new(big.Int).Lsh(rem, 1)
	if twiceRem.Cmp(den) >= 0 {
		q.Add(q, bigOne)
	}

	if !q.IsInt64() {
		return 0, newValidationError(
			ErrCodeInvalidAmount,
			"converted amount exceeds maximum supported amount",
			nil,
		)
	}
	converted := q.Int64()
	if converted > domain.MaxAmountMinor {
		return 0, newValidationError(
			ErrCodeInvalidAmount,
			"converted amount exceeds maximum supported amount",
			map[string]any{"converted_minor": converted},
		)
	}
	return converted, nil
}

func pow10BigInt(exp int) *big.Int {
	return new(big.Int).Exp(bigTen, big.NewInt(int64(exp)), nil)
}
