package domain

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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

// supportedCurrencies lists every active ISO 4217 currency (per CLDR 48 territory
// data), all of which our FX providers price. The first block keeps the original
// launch currencies in their original order so common picks stay at the top of
// pickers; the rest follow alphabetically by code. Decimals and symbols come from
// CLDR "en" (standard symbol, or the narrow symbol when it is unambiguous).
//
// Never change Decimals for an existing entry: stored *_minor amounts depend on it.
// After editing this list, run `go generate ./internal/domain` to refresh the
// frontend copy in web/src/lib/currencyData.generated.ts.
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

	{Code: "AED", Name: "United Arab Emirates Dirham", Symbol: "AED", Decimals: 2},
	{Code: "AFN", Name: "Afghan Afghani", Symbol: "؋", Decimals: 0},
	{Code: "ALL", Name: "Albanian Lek", Symbol: "ALL", Decimals: 0},
	{Code: "AMD", Name: "Armenian Dram", Symbol: "֏", Decimals: 2},
	{Code: "AOA", Name: "Angolan Kwanza", Symbol: "Kz", Decimals: 2},
	{Code: "ARS", Name: "Argentine Peso", Symbol: "ARS", Decimals: 2},
	{Code: "AWG", Name: "Aruban Florin", Symbol: "AWG", Decimals: 2},
	{Code: "AZN", Name: "Azerbaijani Manat", Symbol: "₼", Decimals: 2},
	{Code: "BAM", Name: "Bosnia-Herzegovina Convertible Mark", Symbol: "KM", Decimals: 2},
	{Code: "BBD", Name: "Barbadian Dollar", Symbol: "BBD", Decimals: 2},
	{Code: "BDT", Name: "Bangladeshi Taka", Symbol: "৳", Decimals: 2},
	{Code: "BHD", Name: "Bahraini Dinar", Symbol: "BHD", Decimals: 3},
	{Code: "BIF", Name: "Burundian Franc", Symbol: "BIF", Decimals: 0},
	{Code: "BMD", Name: "Bermudan Dollar", Symbol: "BMD", Decimals: 2},
	{Code: "BND", Name: "Brunei Dollar", Symbol: "BND", Decimals: 2},
	{Code: "BOB", Name: "Bolivian Boliviano", Symbol: "Bs", Decimals: 2},
	{Code: "BRL", Name: "Brazilian Real", Symbol: "R$", Decimals: 2},
	{Code: "BSD", Name: "Bahamian Dollar", Symbol: "BSD", Decimals: 2},
	{Code: "BTN", Name: "Bhutanese Ngultrum", Symbol: "BTN", Decimals: 2},
	{Code: "BWP", Name: "Botswanan Pula", Symbol: "P", Decimals: 2},
	{Code: "BYN", Name: "Belarusian Ruble", Symbol: "BYN", Decimals: 2},
	{Code: "BZD", Name: "Belize Dollar", Symbol: "BZD", Decimals: 2},
	{Code: "CDF", Name: "Congolese Franc", Symbol: "CDF", Decimals: 2},
	{Code: "CLP", Name: "Chilean Peso", Symbol: "CLP", Decimals: 0},
	{Code: "CNY", Name: "Chinese Yuan", Symbol: "CN¥", Decimals: 2},
	{Code: "COP", Name: "Colombian Peso", Symbol: "COP", Decimals: 0},
	{Code: "CRC", Name: "Costa Rican Colón", Symbol: "₡", Decimals: 2},
	{Code: "CUP", Name: "Cuban Peso", Symbol: "CUP", Decimals: 2},
	{Code: "CVE", Name: "Cape Verdean Escudo", Symbol: "CVE", Decimals: 2},
	{Code: "CZK", Name: "Czech Koruna", Symbol: "Kč", Decimals: 2},
	{Code: "DJF", Name: "Djiboutian Franc", Symbol: "DJF", Decimals: 0},
	{Code: "DKK", Name: "Danish Krone", Symbol: "DKK", Decimals: 2},
	{Code: "DOP", Name: "Dominican Peso", Symbol: "DOP", Decimals: 2},
	{Code: "DZD", Name: "Algerian Dinar", Symbol: "DZD", Decimals: 2},
	{Code: "EGP", Name: "Egyptian Pound", Symbol: "E£", Decimals: 2},
	{Code: "ERN", Name: "Eritrean Nakfa", Symbol: "ERN", Decimals: 2},
	{Code: "ETB", Name: "Ethiopian Birr", Symbol: "ETB", Decimals: 2},
	{Code: "FJD", Name: "Fijian Dollar", Symbol: "FJD", Decimals: 2},
	{Code: "FKP", Name: "Falkland Islands Pound", Symbol: "FKP", Decimals: 2},
	{Code: "GEL", Name: "Georgian Lari", Symbol: "₾", Decimals: 2},
	{Code: "GHS", Name: "Ghanaian Cedi", Symbol: "GH₵", Decimals: 2},
	{Code: "GIP", Name: "Gibraltar Pound", Symbol: "GIP", Decimals: 2},
	{Code: "GMD", Name: "Gambian Dalasi", Symbol: "GMD", Decimals: 2},
	{Code: "GNF", Name: "Guinean Franc", Symbol: "FG", Decimals: 0},
	{Code: "GTQ", Name: "Guatemalan Quetzal", Symbol: "Q", Decimals: 2},
	{Code: "GYD", Name: "Guyanaese Dollar", Symbol: "GYD", Decimals: 2},
	{Code: "HKD", Name: "Hong Kong Dollar", Symbol: "HK$", Decimals: 2},
	{Code: "HNL", Name: "Honduran Lempira", Symbol: "L", Decimals: 2},
	{Code: "HTG", Name: "Haitian Gourde", Symbol: "HTG", Decimals: 2},
	{Code: "HUF", Name: "Hungarian Forint", Symbol: "Ft", Decimals: 0},
	{Code: "ILS", Name: "Israeli New Shekel", Symbol: "₪", Decimals: 2},
	{Code: "INR", Name: "Indian Rupee", Symbol: "₹", Decimals: 2},
	{Code: "IQD", Name: "Iraqi Dinar", Symbol: "IQD", Decimals: 0},
	{Code: "IRR", Name: "Iranian Rial", Symbol: "IRR", Decimals: 0},
	{Code: "ISK", Name: "Icelandic Króna", Symbol: "ISK", Decimals: 0},
	{Code: "JMD", Name: "Jamaican Dollar", Symbol: "JMD", Decimals: 2},
	{Code: "JOD", Name: "Jordanian Dinar", Symbol: "JOD", Decimals: 3},
	{Code: "KES", Name: "Kenyan Shilling", Symbol: "KES", Decimals: 2},
	{Code: "KGS", Name: "Kyrgyz Som", Symbol: "KGS", Decimals: 2},
	{Code: "KHR", Name: "Cambodian Riel", Symbol: "៛", Decimals: 2},
	{Code: "KMF", Name: "Comorian Franc", Symbol: "CF", Decimals: 0},
	{Code: "KPW", Name: "North Korean Won", Symbol: "KPW", Decimals: 0},
	{Code: "KWD", Name: "Kuwaiti Dinar", Symbol: "KWD", Decimals: 3},
	{Code: "KYD", Name: "Cayman Islands Dollar", Symbol: "KYD", Decimals: 2},
	{Code: "KZT", Name: "Kazakhstani Tenge", Symbol: "₸", Decimals: 2},
	{Code: "LAK", Name: "Laotian Kip", Symbol: "₭", Decimals: 0},
	{Code: "LBP", Name: "Lebanese Pound", Symbol: "L£", Decimals: 0},
	{Code: "LKR", Name: "Sri Lankan Rupee", Symbol: "LKR", Decimals: 2},
	{Code: "LRD", Name: "Liberian Dollar", Symbol: "LRD", Decimals: 2},
	{Code: "LSL", Name: "Lesotho Loti", Symbol: "LSL", Decimals: 2},
	{Code: "LYD", Name: "Libyan Dinar", Symbol: "LYD", Decimals: 3},
	{Code: "MAD", Name: "Moroccan Dirham", Symbol: "MAD", Decimals: 2},
	{Code: "MDL", Name: "Moldovan Leu", Symbol: "MDL", Decimals: 2},
	{Code: "MGA", Name: "Malagasy Ariary", Symbol: "Ar", Decimals: 0},
	{Code: "MKD", Name: "Macedonian Denar", Symbol: "MKD", Decimals: 2},
	{Code: "MMK", Name: "Myanmar Kyat", Symbol: "K", Decimals: 0},
	{Code: "MNT", Name: "Mongolian Tugrik", Symbol: "₮", Decimals: 2},
	{Code: "MOP", Name: "Macanese Pataca", Symbol: "MOP", Decimals: 2},
	{Code: "MRU", Name: "Mauritanian Ouguiya", Symbol: "MRU", Decimals: 2},
	{Code: "MUR", Name: "Mauritian Rupee", Symbol: "MUR", Decimals: 2},
	{Code: "MVR", Name: "Maldivian Rufiyaa", Symbol: "MVR", Decimals: 2},
	{Code: "MWK", Name: "Malawian Kwacha", Symbol: "MWK", Decimals: 2},
	{Code: "MYR", Name: "Malaysian Ringgit", Symbol: "RM", Decimals: 2},
	{Code: "MZN", Name: "Mozambican Metical", Symbol: "MZN", Decimals: 2},
	{Code: "NAD", Name: "Namibian Dollar", Symbol: "NAD", Decimals: 2},
	{Code: "NGN", Name: "Nigerian Naira", Symbol: "₦", Decimals: 2},
	{Code: "NIO", Name: "Nicaraguan Córdoba", Symbol: "C$", Decimals: 2},
	{Code: "NOK", Name: "Norwegian Krone", Symbol: "NOK", Decimals: 2},
	{Code: "NPR", Name: "Nepalese Rupee", Symbol: "NPR", Decimals: 2},
	{Code: "OMR", Name: "Omani Rial", Symbol: "OMR", Decimals: 3},
	{Code: "PAB", Name: "Panamanian Balboa", Symbol: "PAB", Decimals: 2},
	{Code: "PEN", Name: "Peruvian Sol", Symbol: "PEN", Decimals: 2},
	{Code: "PGK", Name: "Papua New Guinean Kina", Symbol: "PGK", Decimals: 2},
	{Code: "PHP", Name: "Philippine Peso", Symbol: "₱", Decimals: 2},
	{Code: "PKR", Name: "Pakistani Rupee", Symbol: "PKR", Decimals: 0},
	{Code: "PLN", Name: "Polish Zloty", Symbol: "zł", Decimals: 2},
	{Code: "PYG", Name: "Paraguayan Guarani", Symbol: "₲", Decimals: 0},
	{Code: "QAR", Name: "Qatari Riyal", Symbol: "QAR", Decimals: 2},
	{Code: "RON", Name: "Romanian Leu", Symbol: "lei", Decimals: 2},
	{Code: "RSD", Name: "Serbian Dinar", Symbol: "RSD", Decimals: 0},
	{Code: "RUB", Name: "Russian Ruble", Symbol: "₽", Decimals: 2},
	{Code: "RWF", Name: "Rwandan Franc", Symbol: "RF", Decimals: 0},
	{Code: "SAR", Name: "Saudi Riyal", Symbol: "SAR", Decimals: 2},
	{Code: "SBD", Name: "Solomon Islands Dollar", Symbol: "SBD", Decimals: 2},
	{Code: "SCR", Name: "Seychellois Rupee", Symbol: "SCR", Decimals: 2},
	{Code: "SDG", Name: "Sudanese Pound", Symbol: "SDG", Decimals: 2},
	{Code: "SEK", Name: "Swedish Krona", Symbol: "SEK", Decimals: 2},
	{Code: "SHP", Name: "St. Helena Pound", Symbol: "SHP", Decimals: 2},
	{Code: "SLE", Name: "Sierra Leonean Leone", Symbol: "SLE", Decimals: 2},
	{Code: "SOS", Name: "Somali Shilling", Symbol: "SOS", Decimals: 0},
	{Code: "SRD", Name: "Surinamese Dollar", Symbol: "SRD", Decimals: 2},
	{Code: "SSP", Name: "South Sudanese Pound", Symbol: "SSP", Decimals: 2},
	{Code: "STN", Name: "São Tomé & Príncipe Dobra", Symbol: "Db", Decimals: 2},
	{Code: "SYP", Name: "Syrian Pound", Symbol: "SYP", Decimals: 0},
	{Code: "SZL", Name: "Swazi Lilangeni", Symbol: "SZL", Decimals: 2},
	{Code: "TJS", Name: "Tajikistani Somoni", Symbol: "TJS", Decimals: 2},
	{Code: "TMT", Name: "Turkmenistani Manat", Symbol: "TMT", Decimals: 2},
	{Code: "TND", Name: "Tunisian Dinar", Symbol: "TND", Decimals: 3},
	{Code: "TOP", Name: "Tongan Paʻanga", Symbol: "T$", Decimals: 2},
	{Code: "TRY", Name: "Turkish Lira", Symbol: "₺", Decimals: 2},
	{Code: "TTD", Name: "Trinidad & Tobago Dollar", Symbol: "TTD", Decimals: 2},
	{Code: "TZS", Name: "Tanzanian Shilling", Symbol: "TZS", Decimals: 2},
	{Code: "UAH", Name: "Ukrainian Hryvnia", Symbol: "₴", Decimals: 2},
	{Code: "UGX", Name: "Ugandan Shilling", Symbol: "UGX", Decimals: 0},
	{Code: "UYU", Name: "Uruguayan Peso", Symbol: "UYU", Decimals: 2},
	{Code: "UZS", Name: "Uzbekistani Som", Symbol: "UZS", Decimals: 2},
	{Code: "VES", Name: "Venezuelan Bolívar", Symbol: "VES", Decimals: 2},
	{Code: "VUV", Name: "Vanuatu Vatu", Symbol: "VUV", Decimals: 0},
	{Code: "WST", Name: "Samoan Tala", Symbol: "WST", Decimals: 2},
	{Code: "XAF", Name: "Central African CFA Franc", Symbol: "FCFA", Decimals: 0},
	{Code: "XCD", Name: "East Caribbean Dollar", Symbol: "EC$", Decimals: 2},
	{Code: "XCG", Name: "Caribbean Guilder", Symbol: "Cg.", Decimals: 2},
	{Code: "XOF", Name: "West African CFA Franc", Symbol: "F CFA", Decimals: 0},
	{Code: "XPF", Name: "CFP Franc", Symbol: "CFPF", Decimals: 0},
	{Code: "YER", Name: "Yemeni Rial", Symbol: "YER", Decimals: 0},
	{Code: "ZAR", Name: "South African Rand", Symbol: "R", Decimals: 2},
	{Code: "ZMW", Name: "Zambian Kwacha", Symbol: "ZK", Decimals: 2},
	{Code: "ZWG", Name: "Zimbabwean Gold", Symbol: "ZWG", Decimals: 2},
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
	if symbolNeedsSpace(info.Symbol) {
		return sign + info.Symbol + " " + numStr
	}
	return sign + info.Symbol + numStr
}

// symbolNeedsSpace reports whether a prefix symbol should be separated from the
// number: "$12.50" and "₹12.50" stay tight, "CHF 12.50" and "Rp 50,000" get a space.
// Mirrored by symbolPrefix in web/src/lib/currency.ts.
func symbolNeedsSpace(symbol string) bool {
	last, _ := utf8.DecodeLastRuneInString(symbol)
	return !unicode.Is(unicode.Sc, last)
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
