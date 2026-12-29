package fx

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

var (
	// ErrInvalidRate is returned when an FX rate string or rational is invalid, non-positive, or out of safe bounds.
	ErrInvalidRate = errors.New("invalid fx rate")
	// ErrOverflow is returned when a converted minor-unit amount overflows int64.
	ErrOverflow = errors.New("fx conversion int64 overflow")
)

const (
	maxRateStringLen = 64
	maxRateExponent  = 12
)

var (
	minSafeRate = big.NewRat(1, 1_000_000_000_000) // 1e-12
	maxSafeRate = big.NewRat(1_000_000_000_000, 1) // 1e12
	ratOne      = big.NewRat(1, 1)
	ratTen      = big.NewRat(10, 1)
	bigOne      = big.NewInt(1)
	bigTwo      = big.NewInt(2)
)

// WeightedRate pairs a positive integer weight (typically unsettled minor units) with a positive FX rate.
type WeightedRate struct {
	Weight int64
	Rate   *big.Rat
}

// ParsePositiveRat parses a strict decimal (or bounded scientific-notation) positive FX rate
// string into an exact *big.Rat without floating-point rounding or unbounded exponent DoS.
func ParsePositiveRat(raw string) (*big.Rat, error) {
	s := strings.TrimSpace(raw)
	if len(s) == 0 || len(s) > maxRateStringLen {
		return nil, fmt.Errorf("%w: length out of bounds", ErrInvalidRate)
	}

	// Strict character and structure validation: [+]digits[.digits][e|E[+|-]digits]
	dotSeen := false
	expIdx := -1
	digitBeforeExp := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= '0' && ch <= '9':
			if expIdx < 0 {
				digitBeforeExp = true
			}
		case ch == '.':
			if dotSeen || expIdx >= 0 {
				return nil, fmt.Errorf("%w: malformed decimal %q", ErrInvalidRate, raw)
			}
			dotSeen = true
		case ch == 'e' || ch == 'E':
			if expIdx >= 0 || !digitBeforeExp || i == len(s)-1 {
				return nil, fmt.Errorf("%w: malformed exponent %q", ErrInvalidRate, raw)
			}
			expIdx = i
		case ch == '+' || ch == '-':
			if i == 0 && ch == '+' {
				continue
			}
			if expIdx >= 0 && i == expIdx+1 {
				continue
			}
			return nil, fmt.Errorf("%w: unexpected sign in %q", ErrInvalidRate, raw)
		default:
			return nil, fmt.Errorf("%w: unexpected character %q", ErrInvalidRate, ch)
		}
	}
	if !digitBeforeExp {
		return nil, fmt.Errorf("%w: no digits in %q", ErrInvalidRate, raw)
	}

	if expIdx >= 0 {
		expVal, err := strconv.Atoi(s[expIdx+1:])
		if err != nil || expVal < -maxRateExponent || expVal > maxRateExponent {
			return nil, fmt.Errorf("%w: exponent out of bounds in %q", ErrInvalidRate, raw)
		}
	}

	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() <= 0 {
		return nil, fmt.Errorf("%w: non-positive rate %q", ErrInvalidRate, raw)
	}
	if r.Cmp(minSafeRate) < 0 || r.Cmp(maxSafeRate) > 0 {
		return nil, fmt.Errorf("%w: rate %q outside safe range", ErrInvalidRate, raw)
	}
	return r, nil
}

// InvertRat returns the exact multiplicative inverse 1/r of a positive *big.Rat.
func InvertRat(r *big.Rat) (*big.Rat, error) {
	if r == nil || r.Sign() <= 0 {
		return nil, ErrInvalidRate
	}
	inv := new(big.Rat).Inv(r)
	if inv.Cmp(minSafeRate) < 0 || inv.Cmp(maxSafeRate) > 0 {
		return nil, fmt.Errorf("%w: inverted rate outside safe range", ErrInvalidRate)
	}
	return inv, nil
}

// FormatRateDecimal formats a positive *big.Rat as a clean decimal string preserving
// at least 12 significant digits (even for small 0-decimal rates like VND->USD) with
// trailing zeroes removed.
func FormatRateDecimal(r *big.Rat) string {
	if r == nil || r.Sign() <= 0 {
		return ""
	}
	prec := 12
	if r.Cmp(ratOne) < 0 {
		scaled := new(big.Rat).Set(r)
		leadingZeros := 0
		for leadingZeros < maxRateExponent {
			scaled.Mul(scaled, ratTen)
			if scaled.Cmp(ratOne) >= 0 {
				break
			}
			leadingZeros++
		}
		prec = leadingZeros + 12
	}

	s := r.FloatString(prec)
	if strings.ContainsRune(s, '.') {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

// ConvertMinorExact computes the exact rational value of amountMinor in toCurrency minor units:
// amountMinor * rate * 10^(to.Decimals - from.Decimals).
func ConvertMinorExact(amountMinor int64, fromCurrency, toCurrency string, rate *big.Rat) (*big.Rat, error) {
	fromInfo, ok := domain.LookupCurrency(fromCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, fromCurrency)
	}
	toInfo, ok := domain.LookupCurrency(toCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, toCurrency)
	}
	if fromInfo.Code == toInfo.Code {
		return new(big.Rat).SetInt64(amountMinor), nil
	}
	if rate == nil || rate.Sign() <= 0 {
		return nil, ErrInvalidRate
	}
	if amountMinor == 0 {
		return new(big.Rat), nil
	}

	res := new(big.Rat).SetInt64(amountMinor)
	res.Mul(res, rate)

	decDiff := toInfo.Decimals - fromInfo.Decimals
	if decDiff > 0 {
		res.Mul(res, pow10Rat(decDiff))
	} else if decDiff < 0 {
		res.Quo(res, pow10Rat(-decDiff))
	}
	return res, nil
}

// ConvertMinor converts an exact int64 minor-unit amount from fromCurrency to toCurrency
// using rate (major toCurrency per 1 major fromCurrency) and symmetric half-away-from-zero rounding.
func ConvertMinor(amountMinor int64, fromCurrency, toCurrency string, rate *big.Rat) (int64, error) {
	exact, err := ConvertMinorExact(amountMinor, fromCurrency, toCurrency, rate)
	if err != nil {
		return 0, err
	}
	return RoundRatHalfAwayFromZero(exact)
}

// RoundRatHalfAwayFromZero rounds r to the nearest int64 using symmetric half-away-from-zero
// rounding so that Round(-x) == -Round(x).
func RoundRatHalfAwayFromZero(r *big.Rat) (int64, error) {
	if r == nil || r.Sign() == 0 {
		return 0, nil
	}
	neg := r.Sign() < 0
	absNum := new(big.Int).Abs(r.Num())
	den := r.Denom()

	q, rem := new(big.Int).QuoRem(absNum, den, new(big.Int))
	doubleRem := new(big.Int).Mul(rem, bigTwo)
	if doubleRem.Cmp(den) >= 0 {
		q.Add(q, bigOne)
	}
	if neg {
		q.Neg(q)
	}
	if !q.IsInt64() {
		return 0, ErrOverflow
	}
	return q.Int64(), nil
}

// ConvertMinorZeroSum converts every non-zero member balance in netByMember from fromCurrency
// to toCurrency using exact rational arithmetic and Hamilton largest-remainder allocation.
//
// Guarantees:
//   - Members with net == 0 in fromCurrency are excluded (zero ghost FX balance).
//   - When SUM(netByMember) == 0, SUM(result) == 0 holds strictly in integer minor units.
//   - Signs are never inverted (positive -> >= 0, negative -> <= 0).
//   - Deterministic tie-breaking by memberID ASC.
func ConvertMinorZeroSum(
	netByMember map[string]int64,
	fromCurrency, toCurrency string,
	rate *big.Rat,
) (map[string]int64, error) {
	fromInfo, ok := domain.LookupCurrency(fromCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, fromCurrency)
	}
	toInfo, ok := domain.LookupCurrency(toCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, toCurrency)
	}

	out := make(map[string]int64)
	if fromInfo.Code == toInfo.Code {
		for id, net := range netByMember {
			if net != 0 {
				out[id] = net
			}
		}
		return out, nil
	}
	if rate == nil || rate.Sign() <= 0 {
		return nil, ErrInvalidRate
	}

	type entry struct {
		memberID string
		floorVal int64
		rem      *big.Rat // strictly in [0, 1)
	}

	entries := make([]entry, 0, len(netByMember))
	exactSum := new(big.Rat)
	floorSum := new(big.Int)

	for id, net := range netByMember {
		if net == 0 {
			continue
		}
		exact, err := ConvertMinorExact(net, fromInfo.Code, toInfo.Code, rate)
		if err != nil {
			return nil, err
		}
		exactSum.Add(exactSum, exact)

		// Euclidean floor: num = q*den + m with 0 <= m < den (since den > 0).
		q, m := new(big.Int).DivMod(exact.Num(), exact.Denom(), new(big.Int))
		if !q.IsInt64() {
			return nil, ErrOverflow
		}
		fl := q.Int64()
		floorSum.Add(floorSum, q)

		entries = append(entries, entry{
			memberID: id,
			floorVal: fl,
			rem:      new(big.Rat).SetFrac(m, exact.Denom()),
		})
	}

	if len(entries) == 0 {
		return out, nil
	}

	targetSum, err := RoundRatHalfAwayFromZero(exactSum)
	if err != nil {
		return nil, err
	}

	leftoverBig := new(big.Int).Sub(big.NewInt(targetSum), floorSum)
	if !leftoverBig.IsInt64() {
		return nil, ErrOverflow
	}
	leftover := int(leftoverBig.Int64())

	sort.Slice(entries, func(i, j int) bool {
		if cmp := entries[i].rem.Cmp(entries[j].rem); cmp != 0 {
			return cmp > 0
		}
		return entries[i].memberID < entries[j].memberID
	})

	for i, e := range entries {
		val := e.floorVal
		if i < leftover {
			if val == math.MaxInt64 {
				return nil, ErrOverflow
			}
			val++
		}
		out[e.memberID] = val
	}

	return out, nil
}

// WeightedAverageRate computes SUM(weight_i * rate_i) / SUM(weight_i) in exact *big.Rat.
func WeightedAverageRate(items []WeightedRate) (*big.Rat, error) {
	if len(items) == 0 {
		return nil, ErrInvalidRate
	}
	num := new(big.Rat)
	totalWeight := new(big.Int)

	for _, item := range items {
		if item.Weight <= 0 || item.Rate == nil || item.Rate.Sign() <= 0 {
			return nil, ErrInvalidRate
		}
		w := new(big.Rat).SetInt64(item.Weight)
		term := new(big.Rat).Mul(w, item.Rate)
		num.Add(num, term)
		totalWeight.Add(totalWeight, big.NewInt(item.Weight))
	}
	if totalWeight.Sign() <= 0 {
		return nil, ErrInvalidRate
	}
	denom := new(big.Rat).SetInt(totalWeight)
	return new(big.Rat).Quo(num, denom), nil
}

func pow10Rat(exp int) *big.Rat {
	v := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exp)), nil)
	return new(big.Rat).SetInt(v)
}
