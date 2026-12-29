package split

import (
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func TestComputeItemized_FourPitchersScenario(t *testing.T) {
	// 4 pitchers of beer ($80.00 = 8000 minor):
	//   3 pitchers split 4 ways: Kyle, Alex, Joe, Bob
	//   1 pitcher split 3 ways: Alex, Joe, Bob
	// Tax: $7.00 (700), Tip: $16.00 (1600) -> Total: $103.00 (10300)
	items := []domain.ExpenseItem{
		{
			ID:            "itm_pitchers",
			Description:   "Pitcher of Beer",
			QuantityMilli: 4 * domain.QuantityScale,
			AmountMinor:   8000,
			Allocations: []domain.ExpenseItemAllocation{
				{
					ID:            "alc_1",
					ItemID:        "itm_pitchers",
					QuantityMilli: 3 * domain.QuantityScale,
					MemberIDs:     []string{"kyle", "alex", "joe", "bob"},
				},
				{
					ID:            "alc_2",
					ItemID:        "itm_pitchers",
					QuantityMilli: 1 * domain.QuantityScale,
					MemberIDs:     []string{"alex", "joe", "bob"},
				},
			},
		},
	}

	// Proportional tax & tip
	propCalc, err := ComputeItemized(ItemizedInput{
		Items:           items,
		TaxMinor:        700,
		TipMinor:        1600,
		ExtraChargeMode: domain.ExtraChargeModeProportional,
	})
	if err != nil {
		t.Fatalf("proportional ComputeItemized failed: %v", err)
	}
	if !propCalc.IsComplete {
		t.Fatalf("expected IsComplete=true")
	}
	if propCalc.ItemsSubtotalMinor != 8000 || propCalc.AllocatedSubtotalMinor != 8000 || propCalc.UnallocatedSubtotalMinor != 0 {
		t.Fatalf("unexpected subtotals: %+v", propCalc)
	}
	if propCalc.TotalMinor != 10300 || propCalc.UnallocatedTotalMinor != 0 {
		t.Fatalf("unexpected totals: %+v", propCalc)
	}
	if sumSplits(propCalc.Splits) != 10300 {
		t.Fatalf("splits sum = %d, want 10300", sumSplits(propCalc.Splits))
	}

	// Verify item summary
	sumPitch := propCalc.ItemSummaries["itm_pitchers"]
	if sumPitch.AllocatedQuantityMilli != 4000 || sumPitch.RemainingQuantityMilli != 0 ||
		sumPitch.AllocatedAmountMinor != 8000 || sumPitch.UnallocatedAmountMinor != 0 {
		t.Fatalf("unexpected item summary: %+v", sumPitch)
	}
	if sumPitch.AllocationAmounts["alc_1"] != 6000 || sumPitch.AllocationAmounts["alc_2"] != 2000 {
		t.Fatalf("unexpected allocation amounts: %+v", sumPitch.AllocationAmounts)
	}

	// Verify exact deterministic penny reconciliation
	wantProp := map[string]domain.ItemizedMemberShare{
		"alex": {MemberID: "alex", SubtotalMinor: 2167, TaxMinor: 190, TipMinor: 434, TotalMinor: 2791},
		"bob":  {MemberID: "bob", SubtotalMinor: 2167, TaxMinor: 190, TipMinor: 433, TotalMinor: 2790},
		"joe":  {MemberID: "joe", SubtotalMinor: 2166, TaxMinor: 189, TipMinor: 433, TotalMinor: 2788},
		"kyle": {MemberID: "kyle", SubtotalMinor: 1500, TaxMinor: 131, TipMinor: 300, TotalMinor: 1931},
	}
	if len(propCalc.MemberShares) != 4 {
		t.Fatalf("expected 4 member shares, got %d", len(propCalc.MemberShares))
	}
	for _, ms := range propCalc.MemberShares {
		if ms != wantProp[ms.MemberID] {
			t.Errorf("proportional share for %s = %+v, want %+v", ms.MemberID, ms, wantProp[ms.MemberID])
		}
	}

	// Equal tax & tip
	eqCalc, err := ComputeItemized(ItemizedInput{
		Items:           items,
		TaxMinor:        700,
		TipMinor:        1600,
		ExtraChargeMode: domain.ExtraChargeModeEqual,
	})
	if err != nil {
		t.Fatalf("equal ComputeItemized failed: %v", err)
	}
	if sumSplits(eqCalc.Splits) != 10300 {
		t.Fatalf("equal splits sum = %d, want 10300", sumSplits(eqCalc.Splits))
	}
	wantEq := map[string]domain.ItemizedMemberShare{
		"alex": {MemberID: "alex", SubtotalMinor: 2167, TaxMinor: 175, TipMinor: 400, TotalMinor: 2742},
		"bob":  {MemberID: "bob", SubtotalMinor: 2167, TaxMinor: 175, TipMinor: 400, TotalMinor: 2742},
		"joe":  {MemberID: "joe", SubtotalMinor: 2166, TaxMinor: 175, TipMinor: 400, TotalMinor: 2741},
		"kyle": {MemberID: "kyle", SubtotalMinor: 1500, TaxMinor: 175, TipMinor: 400, TotalMinor: 2075},
	}
	for _, ms := range eqCalc.MemberShares {
		if ms != wantEq[ms.MemberID] {
			t.Errorf("equal share for %s = %+v, want %+v", ms.MemberID, ms, wantEq[ms.MemberID])
		}
	}
}

func TestComputeItemized_FractionalQuantitiesAndPartialPreviewVsFinalized(t *testing.T) {
	// 2 dishes: Steak ($40.00 = 4000, qty 1000) and Fries ($10.00 = 1000, qty 1000)
	// Tax $5.00 (500), Tip $10.00 (1000) -> Total $65.00 (6500).
	// Step 1 (pending): Alice claims 0.5 of Steak (500 milli -> $20.00).
	pendingCalc, err := ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{
				ID:            "itm_steak",
				QuantityMilli: 1000,
				AmountMinor:   4000,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_1", QuantityMilli: 500, MemberIDs: []string{"alice"}},
				},
			},
			{
				ID:            "itm_fries",
				QuantityMilli: 1000,
				AmountMinor:   1000,
			},
		},
		TaxMinor:        500,
		TipMinor:        1000,
		ExtraChargeMode: domain.ExtraChargeModeProportional,
	})
	if err != nil {
		t.Fatalf("pending ComputeItemized failed: %v", err)
	}
	if pendingCalc.IsComplete {
		t.Fatalf("expected IsComplete=false while items remain unallocated")
	}
	if pendingCalc.Splits != nil {
		t.Fatalf("expected nil Splits while pending, got %+v", pendingCalc.Splits)
	}
	if pendingCalc.TotalItems != 2 || pendingCalc.UnallocatedItems != 2 {
		t.Fatalf("expected TotalItems=2 UnallocatedItems=2, got %d/%d", pendingCalc.TotalItems, pendingCalc.UnallocatedItems)
	}
	if len(pendingCalc.MemberShares) != 1 {
		t.Fatalf("expected 1 provisional claimant, got %+v", pendingCalc.MemberShares)
	}
	// Alice has $20 out of $50 subtotal = 40% of table -> Tax $2.00 (200), Tip $4.00 (400), Total $26.00 (2600).
	aliceProvisional := pendingCalc.MemberShares[0]
	if aliceProvisional.SubtotalMinor != 2000 || aliceProvisional.TaxMinor != 200 || aliceProvisional.TipMinor != 400 || aliceProvisional.TotalMinor != 2600 {
		t.Errorf("unexpected provisional alice share: %+v", aliceProvisional)
	}
	if pendingCalc.UnallocatedTotalMinor != 6500-2600 {
		t.Errorf("expected UnallocatedTotalMinor=3900, got %d", pendingCalc.UnallocatedTotalMinor)
	}

	// Step 2 (finalized): Bob claims remaining 0.5 of Steak ($20) and Fries ($10).
	// Alice's finalized share MUST match her exact proportional preview ($26.00)!
	finalCalc, err := ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{
				ID:            "itm_steak",
				QuantityMilli: 1000,
				AmountMinor:   4000,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_1", QuantityMilli: 500, MemberIDs: []string{"alice"}},
					{ID: "alc_2", QuantityMilli: 500, MemberIDs: []string{"bob"}},
				},
			},
			{
				ID:            "itm_fries",
				QuantityMilli: 1000,
				AmountMinor:   1000,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_3", QuantityMilli: 1000, MemberIDs: []string{"bob"}},
				},
			},
		},
		TaxMinor:        500,
		TipMinor:        1000,
		ExtraChargeMode: domain.ExtraChargeModeProportional,
	})
	if err != nil {
		t.Fatalf("final ComputeItemized failed: %v", err)
	}
	if !finalCalc.IsComplete || finalCalc.UnallocatedItems != 0 || finalCalc.UnallocatedTotalMinor != 0 {
		t.Fatalf("expected finalized complete calculation, got %+v", finalCalc)
	}
	if sumSplits(finalCalc.Splits) != 6500 {
		t.Fatalf("final splits sum = %d, want 6500", sumSplits(finalCalc.Splits))
	}
	if finalCalc.MemberShares[0] != aliceProvisional {
		t.Errorf("alice finalized %+v != provisional %+v", finalCalc.MemberShares[0], aliceProvisional)
	}
	bobFinal := finalCalc.MemberShares[1]
	if bobFinal.MemberID != "bob" || bobFinal.SubtotalMinor != 3000 || bobFinal.TaxMinor != 300 || bobFinal.TipMinor != 600 || bobFinal.TotalMinor != 3900 {
		t.Errorf("unexpected bob final share: %+v", bobFinal)
	}
}

func TestComputeItemized_ZeroDecimalAndMaxAmountNoOverflow(t *testing.T) {
	// Large VND/JPY style amounts near domain.MaxAmountMinor without overflow
	itemAmt := domain.MaxAmountMinor - 10_000_000
	taxAmt := int64(7_000_000)
	tipAmt := int64(3_000_000)
	// Total = domain.MaxAmountMinor exactly
	calc, err := ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{
				ID:            "itm_big",
				QuantityMilli: 3 * domain.QuantityScale,
				AmountMinor:   itemAmt,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_1", QuantityMilli: 1000, MemberIDs: []string{"alice"}},
					{ID: "alc_2", QuantityMilli: 2000, MemberIDs: []string{"bob", "charlie"}},
				},
			},
		},
		TaxMinor:        taxAmt,
		TipMinor:        tipAmt,
		ExtraChargeMode: domain.ExtraChargeModeProportional,
	})
	if err != nil {
		t.Fatalf("large ComputeItemized failed: %v", err)
	}
	if !calc.IsComplete {
		t.Fatalf("expected IsComplete=true")
	}
	if calc.TotalMinor != domain.MaxAmountMinor {
		t.Fatalf("TotalMinor = %d, want %d", calc.TotalMinor, domain.MaxAmountMinor)
	}
	if sumSplits(calc.Splits) != domain.MaxAmountMinor {
		t.Fatalf("sumSplits = %d, want %d", sumSplits(calc.Splits), domain.MaxAmountMinor)
	}

	// JPY 3-way split on odd yen amount: 1000 JPY split across 3 people -> 334, 333, 333
	jpyCalc, err := ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{
				ID:            "itm_ramen",
				QuantityMilli: 1000,
				AmountMinor:   1000,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_1", QuantityMilli: 1000, MemberIDs: []string{"c", "a", "b"}},
				},
			},
		},
		TaxMinor:        100,
		ExtraChargeMode: domain.ExtraChargeModeProportional,
	})
	if err != nil {
		t.Fatalf("JPY ComputeItemized failed: %v", err)
	}
	if sumSplits(jpyCalc.Splits) != 1100 {
		t.Fatalf("JPY splits sum = %d, want 1100", sumSplits(jpyCalc.Splits))
	}
}

func TestComputeItemized_DiscountsFeesZeroDollarItemsAndValidation(t *testing.T) {
	// Zero-dollar item + fee + discount in proportional mode
	calc, err := ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{
				ID:            "itm_main",
				QuantityMilli: 1000,
				AmountMinor:   5000,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_1", QuantityMilli: 1000, MemberIDs: []string{"alice"}},
				},
			},
			{
				ID:            "itm_water",
				QuantityMilli: 1000,
				AmountMinor:   0,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_2", QuantityMilli: 1000, MemberIDs: []string{"bob"}},
				},
			},
		},
		FeeMinor:        500,
		DiscountMinor:   1000,
		ExtraChargeMode: domain.ExtraChargeModeProportional,
	})
	if err != nil {
		t.Fatalf("zero-dollar + fee + discount failed: %v", err)
	}
	// Total = 5000 + 500 - 1000 = 4500. Alice has 100% of subtotal so Alice gets all fee & discount -> 4500, Bob -> 0.
	if sumSplits(calc.Splits) != 4500 {
		t.Fatalf("splits sum = %d, want 4500", sumSplits(calc.Splits))
	}
	if calc.MemberShares[0].MemberID != "alice" || calc.MemberShares[0].TotalMinor != 4500 {
		t.Errorf("unexpected alice share: %+v", calc.MemberShares[0])
	}
	if calc.MemberShares[1].MemberID != "bob" || calc.MemberShares[1].TotalMinor != 0 {
		t.Errorf("unexpected bob share: %+v", calc.MemberShares[1])
	}

	// Same setup in EQUAL mode: Bob has $0 subtotal, $2.50 fee, -$5.00 discount = -$2.50 -> must reject INVALID_DISCOUNT!
	_, err = ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{
				ID:            "itm_main",
				QuantityMilli: 1000,
				AmountMinor:   5000,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_1", QuantityMilli: 1000, MemberIDs: []string{"alice"}},
				},
			},
			{
				ID:            "itm_water",
				QuantityMilli: 1000,
				AmountMinor:   0,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "alc_2", QuantityMilli: 1000, MemberIDs: []string{"bob"}},
				},
			},
		},
		FeeMinor:        500,
		DiscountMinor:   1000,
		ExtraChargeMode: domain.ExtraChargeModeEqual,
	})
	assertValidationCode(t, err, ErrCodeInvalidDiscount)

	// Discount exceeding gross total rejected
	_, err = ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{ID: "i1", QuantityMilli: 1000, AmountMinor: 1000},
		},
		DiscountMinor: 1500,
	})
	assertValidationCode(t, err, ErrCodeInvalidDiscount)

	// Over-allocation rejected with OVER_ALLOCATED
	_, err = ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{
				ID:            "i1",
				QuantityMilli: 2000,
				AmountMinor:   2000,
				Allocations: []domain.ExpenseItemAllocation{
					{ID: "a1", QuantityMilli: 1500, MemberIDs: []string{"alice"}},
					{ID: "a2", QuantityMilli: 600, MemberIDs: []string{"bob"}},
				},
			},
		},
	})
	assertValidationCode(t, err, ErrCodeOverAllocated)

	// Empty items rejected
	_, err = ComputeItemized(ItemizedInput{})
	assertValidationCode(t, err, ErrCodeNoItems)

	// Non-positive item quantity rejected
	_, err = ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{{ID: "i1", QuantityMilli: 0, AmountMinor: 1000}},
	})
	assertValidationCode(t, err, ErrCodeInvalidQuantity)

	// Invalid extra_charge_mode rejected
	_, err = ComputeItemized(ItemizedInput{
		Items:           []domain.ExpenseItem{{ID: "i1", QuantityMilli: 1000, AmountMinor: 1000}},
		ExtraChargeMode: domain.ExtraChargeMode("weird"),
	})
	assertValidationCode(t, err, ErrCodeInvalidExtraChargeMode)

	// Pending equal mode with 0 claimants returns empty MemberShares and full UnallocatedTotalMinor
	unclaimed, err := ComputeItemized(ItemizedInput{
		Items: []domain.ExpenseItem{
			{ID: "i1", QuantityMilli: 1000, AmountMinor: 2500},
		},
		TaxMinor:        250,
		ExtraChargeMode: domain.ExtraChargeModeEqual,
	})
	if err != nil {
		t.Fatalf("unclaimed ComputeItemized failed: %v", err)
	}
	if unclaimed.IsComplete || unclaimed.Splits != nil || len(unclaimed.MemberShares) != 0 || unclaimed.UnallocatedTotalMinor != 2750 {
		t.Fatalf("unexpected unclaimed result: %+v", unclaimed)
	}
}
