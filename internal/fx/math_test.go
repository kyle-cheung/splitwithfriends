package fx

import (
	"math/big"
	"testing"
)

func TestParsePositiveRatValidation(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"1", "1"},
		{"1.085", "1.085"},
		{"1.123456789012", "1.123456789012"},
		{"0.00003942", "0.00003942"},
		{"3.942e-5", "0.00003942"},
		{"25410.5", "25410.5"},
	}
	for _, tc := range valid {
		r, err := ParsePositiveRat(tc.in)
		if err != nil {
			t.Fatalf("ParsePositiveRat(%q) unexpected error: %v", tc.in, err)
		}
		if got := FormatRateDecimal(r); got != tc.want {
			t.Errorf("FormatRateDecimal(ParsePositiveRat(%q)) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"0",
		"-1.25",
		"1/2",
		"NaN",
		"Inf",
		"1e999999",
		"1e-99",
		"1e13",
		"12.34.56",
		"abc",
		"1.0e",
		"1.00000000000000000000000000000000000000000000000000000000000000000000",
	}
	for _, raw := range invalid {
		if _, err := ParsePositiveRat(raw); err == nil {
			t.Errorf("ParsePositiveRat(%q) expected error, got nil", raw)
		}
	}
}

func TestConvertMinorZeroAndTwoDecimalScaling(t *testing.T) {
	tests := []struct {
		name        string
		amountMinor int64
		from        string
		to          string
		rateStr     string
		wantMinor   int64
	}{
		{
			name:        "VND (0 dec) to USD (2 dec)",
			amountMinor: 100_000, // 100,000 VND
			from:        "VND",
			to:          "USD",
			rateStr:     "0.00004", // 1 USD = 25,000 VND
			wantMinor:   400,       // $4.00
		},
		{
			name:        "USD (2 dec) to VND (0 dec)",
			amountMinor: 400, // $4.00
			from:        "USD",
			to:          "VND",
			rateStr:     "25000", // 1 USD = 25,000 VND
			wantMinor:   100_000, // 100,000 VND
		},
		{
			name:        "JPY (0 dec) to EUR (2 dec)",
			amountMinor: 1500, // ¥1,500
			from:        "JPY",
			to:          "EUR",
			rateStr:     "0.0062", // 1 JPY = 0.0062 EUR
			wantMinor:   930,      // €9.30
		},
		{
			name:        "EUR (2 dec) to JPY (0 dec)",
			amountMinor: 930, // €9.30
			from:        "EUR",
			to:          "JPY",
			rateStr:     "161.29032258",
			wantMinor:   1500, // ¥1,500
		},
		{
			name:        "USD (2 dec) to CAD (2 dec)",
			amountMinor: 1000, // $10.00
			from:        "USD",
			to:          "CAD",
			rateStr:     "1.365",
			wantMinor:   1365, // CA$13.65
		},
		{
			name:        "Negative JPY to USD symmetric rounding",
			amountMinor: -1500,
			from:        "JPY",
			to:          "USD",
			rateStr:     "0.00665", // -1500 * 0.665 = -997.5 -> -998
			wantMinor:   -998,
		},
		{
			name:        "Positive JPY to USD symmetric rounding",
			amountMinor: 1500,
			from:        "JPY",
			to:          "USD",
			rateStr:     "0.00665", // +1500 * 0.665 = +997.5 -> +998
			wantMinor:   998,
		},
		{
			name:        "JPY (0 dec) to VND (0 dec)",
			amountMinor: 1000,
			from:        "JPY",
			to:          "VND",
			rateStr:     "165.5",
			wantMinor:   165_500,
		},
		{
			name:        "Identity conversion",
			amountMinor: 12345,
			from:        "USD",
			to:          "USD",
			rateStr:     "1",
			wantMinor:   12345,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, err := ParsePositiveRat(tc.rateStr)
			if err != nil {
				t.Fatalf("ParsePositiveRat(%q): %v", tc.rateStr, err)
			}
			got, err := ConvertMinor(tc.amountMinor, tc.from, tc.to, r)
			if err != nil {
				t.Fatalf("ConvertMinor failed: %v", err)
			}
			if got != tc.wantMinor {
				t.Errorf("ConvertMinor(%d %s->%s @ %s) = %d, want %d",
					tc.amountMinor, tc.from, tc.to, tc.rateStr, got, tc.wantMinor)
			}
		})
	}
}

func TestConvertMinorZeroSumConservationAndNoGhostBalance(t *testing.T) {
	// 3-way split in EUR with non-trivial rate: Alice +6666, Bob -3333, Carol -3333, Dave 0 (settled).
	rate, err := ParsePositiveRat("1.07")
	if err != nil {
		t.Fatalf("ParsePositiveRat: %v", err)
	}
	nets := map[string]int64{
		"mem_alice": 6666,
		"mem_bob":   -3333,
		"mem_carol": -3333,
		"mem_dave":  0,
	}

	converted, err := ConvertMinorZeroSum(nets, "EUR", "USD", rate)
	if err != nil {
		t.Fatalf("ConvertMinorZeroSum failed: %v", err)
	}

	// Dave had 0 net in EUR -> must NOT appear in converted map (zero ghost balance).
	if _, exists := converted["mem_dave"]; exists {
		t.Fatalf("expected settled member mem_dave to be excluded, got %d", converted["mem_dave"])
	}

	// Zero-sum invariant must hold strictly.
	var sum int64
	for _, v := range converted {
		sum += v
	}
	if sum != 0 {
		t.Fatalf("expected strict zero-sum, got sum=%d (%+v)", sum, converted)
	}
	if converted["mem_alice"] <= 0 || converted["mem_bob"] >= 0 || converted["mem_carol"] >= 0 {
		t.Fatalf("expected signs preserved, got %+v", converted)
	}

	// 5-way VND -> USD with tiny and large numbers.
	vndRate, _ := ParsePositiveRat("0.0000394218")
	vndNets := map[string]int64{
		"m1": 500_003,
		"m2": -125_001,
		"m3": -125_001,
		"m4": -125_001,
		"m5": -125_000,
	}
	vndConv, err := ConvertMinorZeroSum(vndNets, "VND", "USD", vndRate)
	if err != nil {
		t.Fatalf("VND ConvertMinorZeroSum failed: %v", err)
	}
	var vndSum int64
	for _, v := range vndConv {
		vndSum += v
	}
	if vndSum != 0 {
		t.Fatalf("expected strict zero-sum for VND->USD, got sum=%d (%+v)", vndSum, vndConv)
	}

	// Tiny VND balance (10 VND ~= $0.00039) rounds to 0 in USD while maintaining zero-sum.
	tinyNets := map[string]int64{"a": 10, "b": -10}
	tinyConv, err := ConvertMinorZeroSum(tinyNets, "VND", "USD", vndRate)
	if err != nil {
		t.Fatalf("tiny VND ConvertMinorZeroSum failed: %v", err)
	}
	if tinyConv["a"]+tinyConv["b"] != 0 {
		t.Fatalf("expected zero-sum for tiny VND, got %+v", tinyConv)
	}
	if tinyConv["a"] != 0 || tinyConv["b"] != 0 {
		t.Fatalf("expected 10 VND to round to 0 USD cents, got %+v", tinyConv)
	}
}

func TestWeightedAverageRate(t *testing.T) {
	r1, _ := ParsePositiveRat("1.05")
	r2, _ := ParsePositiveRat("1.15")

	// Equal weights -> exact midpoint 1.10.
	avg, err := WeightedAverageRate([]WeightedRate{
		{Weight: 5000, Rate: r1},
		{Weight: 5000, Rate: r2},
	})
	if err != nil {
		t.Fatalf("WeightedAverageRate failed: %v", err)
	}
	if got := FormatRateDecimal(avg); got != "1.1" {
		t.Errorf("expected 1.1, got %s", got)
	}

	// 3:1 weighting -> (3*1.05 + 1*1.15)/4 = 4.30/4 = 1.075.
	avg2, err := WeightedAverageRate([]WeightedRate{
		{Weight: 3000, Rate: r1},
		{Weight: 1000, Rate: r2},
	})
	if err != nil {
		t.Fatalf("WeightedAverageRate 3:1 failed: %v", err)
	}
	want := big.NewRat(1075, 1000)
	if avg2.Cmp(want) != 0 {
		t.Errorf("expected exact 1.075, got %s", avg2.RatString())
	}
}
