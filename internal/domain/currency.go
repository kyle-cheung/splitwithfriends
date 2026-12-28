package domain

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// MaxAmountMinor is the maximum allowed minor-unit amount (1 quadrillion minor units),
// safely supporting large currencies (e.g., VND, $10T USD) while preventing int64 overflow
// during ledger accumulation.
const MaxAmountMinor int64 = 1_000_000_000_000_000

// CurrencyInfo describes display and precision metadata for an ISO 4217 currency.
type CurrencyInfo struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Symbol      string `json:"symbol"`
	Decimals    int    `json:"decimals"`
	SymbolAfter bool   `json:"symbol_after"`
}

var (
	ErrUnsupportedCurrency = errors.New("unsupported currency")
	ErrInvalidAmount       = errors.New("invalid amount")
	ErrAmountNotPositive   = errors.New("amount must be greater than zero")
	ErrNegativeAmount      = errors.New("amount must not be negative")
	ErrTooManyDecimals     = errors.New("amount has too many decimal places for currency")
	ErrAmountOverflow      = errors.New("amount exceeds supported range")
)

var supportedCurrencies = []CurrencyInfo{
	{Code: "USD", Name: "US Dollar", Symbol: "$", Decimals: 2},
	{Code: "CAD", Name: "Canadian Dollar", Symbol: "CA$", Decimals: 2},
	{Code: "EUR", Name: "Euro", Symbol: "€", Decimals: 2},
	{Code: "GBP", Name: "British Pound", Symbol: "£", Decimals: 2},
	{Code: "AUD", Name: "Australian Dollar", Symbol: "A$", Decimals: 2},
	{Code: "CHF", Name: "Swiss Franc", Symbol: "CHF", Decimals: 2},
	{Code: "SGD", Name: "Singapore Dollar", Symbol: "S$", Decimals: 2},
	{Code: "NZD", Name: "New Zealand Dollar", Symbol: "NZ$", Decimals: 2},
	{Code: "MXN", Name: "Mexican Peso", Symbol: "MX$", Decimals: 2},
	{Code: "THB", Name: "Thai Baht", Symbol: "฿", Decimals: 2},
	{Code: "VND", Name: "Vietnamese Dong", Symbol: "₫", Decimals: 0},
	{Code: "JPY", Name: "Japanese Yen", Symbol: "¥", Decimals: 0},
	{Code: "KRW", Name: "South Korean Won", Symbol: "₩", Decimals: 0},
	{Code: "IDR", Name: "Indonesian Rupiah", Symbol: "Rp", Decimals: 0},
	{Code: "TWD", Name: "New Taiwan Dollar", Symbol: "NT$", Decimals: 0},
}

var currencyRegistry = func() map[string]CurrencyInfo {
	m := make(map[string]CurrencyInfo, len(supportedCurrencies))
	for _, c := range supportedCurrencies {
		m[c.Code] = c
	}
	return m
}()

// LookupCurrency returns metadata for the given ISO 4217 currency code.
func LookupCurrency(code string) (CurrencyInfo, bool) {
	norm := strings.ToUpper(strings.TrimSpace(code))
	info, ok := currencyRegistry[norm]
	return info, ok
}

// SupportedCurrencies returns a copy of all supported currencies in display order.
func SupportedCurrencies() []CurrencyInfo {
	out := make([]CurrencyInfo, len(supportedCurrencies))
	copy(out, supportedCurrencies)
	return out
}

// IsValidCurrency reports whether code is a supported currency.
func IsValidCurrency(code string) bool {
	_, ok := LookupCurrency(code)
	return ok
}

// FormatMinor formats an integer minor-unit amount for display with thousands
// separators, exact currency decimal places, and clean negative placement.
func FormatMinor(amountMinor int64, currency string) string {
	info, ok := LookupCurrency(currency)
	if !ok {
		code := strings.ToUpper(strings.TrimSpace(currency))
		info = CurrencyInfo{
			Code:     code,
			Symbol:   code,
			Decimals: 2,
		}
	}
	return formatMinorWithInfo(amountMinor, info)
}

func formatMinorWithInfo(amountMinor int64, info CurrencyInfo) string {
	negative := amountMinor < 0
	var abs uint64
	if negative {
		abs = uint64(-(amountMinor + 1)) + 1
	} else {
		abs = uint64(amountMinor)
	}

	var numStr string
	if info.Decimals <= 0 {
		numStr = formatUintWithCommas(abs)
	} else {
		scale := pow10Uint64(info.Decimals)
		whole := abs / scale
		frac := abs % scale
		fracStr := strconv.FormatUint(frac, 10)
		if len(fracStr) < info.Decimals {
			fracStr = strings.Repeat("0", info.Decimals-len(fracStr)) + fracStr
		}
		numStr = formatUintWithCommas(whole) + "." + fracStr
	}

	sign := ""
	if negative {
		sign = "-"
	}

	if info.Symbol == "" {
		return sign + numStr
	}
	if info.SymbolAfter {
		return sign + numStr + info.Symbol
	}
	if info.Symbol == info.Code {
		return sign + info.Symbol + " " + numStr
	}
	return sign + info.Symbol + numStr
}

func formatUintWithCommas(v uint64) string {
	s := strconv.FormatUint(v, 10)
	n := len(s)
	if n <= 3 {
		return s
	}
	var b strings.Builder
	b.Grow(n + (n-1)/3)
	rem := n % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(s[:rem])
	for i := rem; i < n; i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func pow10Uint64(exp int) uint64 {
	var res uint64 = 1
	for range exp {
		res *= 10
	}
	return res
}

// ParseAmountToMinor strictly parses a positive decimal amount string into integer
// minor units for the given currency without floating-point arithmetic.
func ParseAmountToMinor(input string, currency string) (int64, error) {
	minor, err := parseAmountToMinor(input, currency, false)
	if err != nil {
		return 0, err
	}
	return minor, nil
}

// ParseNonNegativeAmountToMinor strictly parses a non-negative (>= 0) decimal amount
// string into integer minor units for the given currency without floating-point arithmetic.
func ParseNonNegativeAmountToMinor(input string, currency string) (int64, error) {
	return parseAmountToMinor(input, currency, true)
}

func parseAmountToMinor(input string, currency string, allowZero bool) (int64, error) {
	info, ok := LookupCurrency(currency)
	if !ok {
		return 0, fmt.Errorf("%w: %q", ErrUnsupportedCurrency, currency)
	}

	s := strings.TrimSpace(input)
	if s == "" {
		return 0, fmt.Errorf("%w: empty input", ErrInvalidAmount)
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("%w: %q", ErrNegativeAmount, input)
	}
	if strings.HasPrefix(s, "+") {
		return 0, fmt.Errorf("%w: explicit plus sign is not allowed", ErrInvalidAmount)
	}

	dotIdx := strings.IndexByte(s, '.')
	wholeStr := s
	fracStr := ""

	if dotIdx >= 0 {
		if strings.IndexByte(s[dotIdx+1:], '.') >= 0 {
			return 0, fmt.Errorf("%w: multiple decimal points", ErrInvalidAmount)
		}
		wholeStr = s[:dotIdx]
		fracStr = s[dotIdx+1:]
		if wholeStr == "" && fracStr == "" {
			return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, input)
		}
		if info.Decimals == 0 {
			return 0, fmt.Errorf("%w: %s does not allow decimal points", ErrTooManyDecimals, info.Code)
		}
		if len(fracStr) > info.Decimals {
			return 0, fmt.Errorf("%w: %s allows at most %d decimal places", ErrTooManyDecimals, info.Code, info.Decimals)
		}
	}

	if wholeStr == "" && fracStr == "" {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, input)
	}

	var whole int64
	for i := range len(wholeStr) {
		ch := wholeStr[i]
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("%w: unexpected character %q", ErrInvalidAmount, ch)
		}
		digit := int64(ch - '0')
		if whole > (math.MaxInt64-digit)/10 {
			return 0, ErrAmountOverflow
		}
		whole = whole*10 + digit
	}

	var frac int64
	for i := range len(fracStr) {
		ch := fracStr[i]
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("%w: unexpected character %q", ErrInvalidAmount, ch)
		}
		frac = frac*10 + int64(ch-'0')
	}
	for i := len(fracStr); i < info.Decimals; i++ {
		frac *= 10
	}

	scale := int64(pow10Uint64(info.Decimals))
	if whole > (math.MaxInt64-frac)/scale {
		return 0, ErrAmountOverflow
	}
	minor := whole*scale + frac
	if minor > MaxAmountMinor {
		return 0, ErrAmountOverflow
	}

	if minor == 0 && !allowZero {
		return 0, ErrAmountNotPositive
	}
	return minor, nil
}

// NewMoney constructs a Money value with canonical currency code and formatted string.
func NewMoney(amountMinor int64, currency string) Money {
	code := strings.ToUpper(strings.TrimSpace(currency))
	if info, ok := LookupCurrency(code); ok {
		code = info.Code
	}
	return Money{
		AmountMinor: amountMinor,
		Currency:    code,
		Formatted:   FormatMinor(amountMinor, code),
	}
}
