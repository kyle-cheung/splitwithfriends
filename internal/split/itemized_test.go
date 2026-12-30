package split

import (
	"errors"
	"fmt"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func memberBreakdownMap(res ItemizedCompileResult) map[string]ItemizedMemberBreakdown {
	out := make(map[string]ItemizedMemberBreakdown, len(res.Members))
	for _, m := range res.Members {
		out[m.MemberID] = m
	}
	return out
}

func assertItemizedConservation(t *testing.T, res ItemizedCompileResult) {
	t.Helper()
	var sumTotal, sumSettle, sumItemSub, sumExtras int64
	for _, m := range res.Members {
		if m.TotalMinor < 0 {
			t.Fatalf("member %s has negative TotalMinor %d", m.MemberID, m.TotalMinor)
		}
		if m.SettleMinor < 0 {
			t.Fatalf("member %s has negative SettleMinor %d", m.MemberID, m.SettleMinor)
		}
		sumTotal += m.TotalMinor
		sumSettle += m.SettleMinor
		sumItemSub += m.ItemSubtotalMinor
		sumExtras += m.ExtrasMinor
	}
	if sumTotal != res.TotalMinor {
		t.Fatalf("sum(Members.TotalMinor) = %d, want TotalMinor = %d", sumTotal, res.TotalMinor)
	}
	if sumSettle != res.SettleTotalMinor {
		t.Fatalf("sum(Members.SettleMinor) = %d, want SettleTotalMinor = %d", sumSettle, res.SettleTotalMinor)
	}
	if sumItemSub+res.UnclaimedMinor != res.ItemsSubtotalMinor {
		t.Fatalf("sum(ItemSubtotalMinor)=%d + UnclaimedMinor=%d != ItemsSubtotalMinor=%d", sumItemSub, res.UnclaimedMinor, res.ItemsSubtotalMinor)
	}
	if sumExtras != res.ExtrasNetMinor {
		t.Fatalf("sum(ExtrasMinor) = %d, want ExtrasNetMinor = %d", sumExtras, res.ExtrasNetMinor)
	}

	var sumSplits int64
	for _, sp := range res.Splits {
		if sp.ShareMinor <= 0 {
			t.Fatalf("split for %s has non-positive ShareMinor %d", sp.MemberID, sp.ShareMinor)
		}
		sumSplits += sp.ShareMinor
	}
	if sumSplits != res.SettleTotalMinor {
		t.Fatalf("sum(Splits.ShareMinor) = %d, want SettleTotalMinor = %d", sumSplits, res.SettleTotalMinor)
	}
}

func TestCompileItemized_FourPitcherScenario(t *testing.T) {
	// 4x Sapporo Pitcher ($48.00):
	// Pitchers #1-#3 split 4 ways (kyle, alice, josh, bob) -> $3.00 each per pitcher
	// Pitcher #4 split 3 ways (alice, josh, bob; kyle skipped #4) -> $4.00 each
	// Expected: kyle = $9.00, alice/josh/bob = $13.00 each.
	res, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "kyle",
		Items: []ItemizedItemInput{
			{
				ID:          "pitchers",
				Quantity:    4,
				AmountMinor: 4800,
				UnitClaimants: map[int][]string{
					1: {"kyle", "alice", "josh", "bob"},
					2: {"kyle", "alice", "josh", "bob"},
					3: {"kyle", "alice", "josh", "bob"},
					4: {"alice", "josh", "bob"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("CompileItemized failed: %v", err)
	}
	assertItemizedConservation(t, res)

	if res.UnclaimedMinor != 0 {
		t.Fatalf("UnclaimedMinor = %d, want 0", res.UnclaimedMinor)
	}
	byMember := memberBreakdownMap(res)
	want := map[string]int64{
		"kyle":  900,
		"alice": 1300,
		"josh":  1300,
		"bob":   1300,
	}
	for id, w := range want {
		if got := byMember[id].TotalMinor; got != w {
			t.Errorf("member %s TotalMinor = %d, want %d", id, got, w)
		}
		if got := byMember[id].SettleMinor; got != w {
			t.Errorf("member %s SettleMinor = %d, want %d", id, got, w)
		}
	}
}

func TestCompileItemized_AllUnclaimedDefaultsToPayer(t *testing.T) {
	res, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "kyle",
		Items: []ItemizedItemInput{
			{ID: "item1", Quantity: 1, AmountMinor: 2899},
			{ID: "item2", Quantity: 2, AmountMinor: 1899},
		},
		TaxMinor: 420,
		TipMinor: 850,
	})
	if err != nil {
		t.Fatalf("CompileItemized failed: %v", err)
	}
	assertItemizedConservation(t, res)

	if res.ItemsSubtotalMinor != 4798 {
		t.Fatalf("ItemsSubtotalMinor = %d, want 4798", res.ItemsSubtotalMinor)
	}
	if res.UnclaimedMinor != 4798 {
		t.Fatalf("UnclaimedMinor = %d, want 4798", res.UnclaimedMinor)
	}
	if res.TotalMinor != 6068 {
		t.Fatalf("TotalMinor = %d, want 6068", res.TotalMinor)
	}
	if len(res.Splits) != 1 || res.Splits[0].MemberID != "kyle" || res.Splits[0].ShareMinor != 6068 {
		t.Fatalf("expected 100%% split on payer kyle (6068), got %+v", res.Splits)
	}
}

func TestCompileItemized_SettlementStabilityWhenOthersClaimUnclaimedItems(t *testing.T) {
	// Alice claims item 1 and settles her exact share.
	// Later Bob claims unclaimed item 2, then Charlie joins Bob on item 2, then Dave claims item 4.
	// Alice's share_minor MUST remain 100% unchanged to the single cent at every step!
	baseItems := func(item2Claimants, item4Claimants []string) []ItemizedItemInput {
		return []ItemizedItemInput{
			{ID: "i1", Quantity: 1, AmountMinor: 1999, UnitClaimants: map[int][]string{1: {"alice"}}},
			{ID: "i2", Quantity: 1, AmountMinor: 2345, UnitClaimants: map[int][]string{1: item2Claimants}},
			{ID: "i3", Quantity: 1, AmountMinor: 1567, UnitClaimants: map[int][]string{1: {"kyle"}}},
			{ID: "i4", Quantity: 3, AmountMinor: 1000, UnitClaimants: map[int][]string{1: item4Claimants}},
		}
	}

	step1, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "kyle",
		Items:          baseItems(nil, nil),
		TaxMinor:       543,
		TipMinor:       1100,
		FeeMinor:       150,
		DiscountMinor:  200,
	})
	if err != nil {
		t.Fatalf("step1 failed: %v", err)
	}
	assertItemizedConservation(t, step1)
	aliceShare1 := memberBreakdownMap(step1)["alice"].TotalMinor

	// Step 2: Bob claims item 2
	step2, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "kyle",
		Items:          baseItems([]string{"bob"}, nil),
		TaxMinor:       543,
		TipMinor:       1100,
		FeeMinor:       150,
		DiscountMinor:  200,
	})
	if err != nil {
		t.Fatalf("step2 failed: %v", err)
	}
	assertItemizedConservation(t, step2)
	aliceShare2 := memberBreakdownMap(step2)["alice"].TotalMinor
	if aliceShare2 != aliceShare1 {
		t.Fatalf("settlement stability broken after Bob claimed: alice went %d -> %d", aliceShare1, aliceShare2)
	}

	// Step 3: Charlie joins Bob on item 2 and Dave claims unit 1 of item 4
	step3, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "kyle",
		Items:          baseItems([]string{"bob", "charlie"}, []string{"dave"}),
		TaxMinor:       543,
		TipMinor:       1100,
		FeeMinor:       150,
		DiscountMinor:  200,
	})
	if err != nil {
		t.Fatalf("step3 failed: %v", err)
	}
	assertItemizedConservation(t, step3)
	aliceShare3 := memberBreakdownMap(step3)["alice"].TotalMinor
	if aliceShare3 != aliceShare1 {
		t.Fatalf("settlement stability broken after Charlie & Dave claimed: alice went %d -> %d", aliceShare1, aliceShare3)
	}
}

func TestCompileItemized_RoundingAndFXApportionment(t *testing.T) {
	// 3-way split on $10.00 where payer is in the claimant set:
	// Non-payers get floor(1000/3) = 333, payer absorbs 334.
	res, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "bob",
		Items: []ItemizedItemInput{
			{
				ID:            "shared",
				Quantity:      1,
				AmountMinor:   1000,
				UnitClaimants: map[int][]string{1: {"alice", "bob", "charlie"}},
			},
		},
		TaxMinor:          100, // paid total = 1100
		SettleAmountMinor: 800, // FX settled in another currency (e.g., EUR 8.00)
	})
	if err != nil {
		t.Fatalf("CompileItemized FX failed: %v", err)
	}
	assertItemizedConservation(t, res)

	byM := memberBreakdownMap(res)
	if byM["alice"].ItemSubtotalMinor != 333 || byM["charlie"].ItemSubtotalMinor != 333 || byM["bob"].ItemSubtotalMinor != 334 {
		t.Fatalf("unexpected item subtotals: %+v", byM)
	}
	// Non-payers settle: floor(800 * 333 / 1000) = 266 each; payer bob absorbs 800 - 532 = 268.
	if byM["alice"].SettleMinor != 266 || byM["charlie"].SettleMinor != 266 || byM["bob"].SettleMinor != 268 {
		t.Fatalf("unexpected FX settle shares: %+v", byM)
	}
}

func TestCompileItemized_NonPayerClaimsEntireBill(t *testing.T) {
	// Payer paid $20.00, Bob claimed 100% of it. Payer's share is $0, Bob's is $20.00.
	res, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items: []ItemizedItemInput{
			{
				ID:            "i1",
				Quantity:      1,
				AmountMinor:   2000,
				UnitClaimants: map[int][]string{1: {"bob"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("CompileItemized failed: %v", err)
	}
	assertItemizedConservation(t, res)

	byM := memberBreakdownMap(res)
	if byM["alice"].TotalMinor != 0 || byM["bob"].TotalMinor != 2000 {
		t.Fatalf("unexpected shares: %+v", byM)
	}
	if len(res.Splits) != 1 || res.Splits[0].MemberID != "bob" || res.Splits[0].ShareMinor != 2000 {
		t.Fatalf("expected single split for bob=2000, got %+v", res.Splits)
	}
}

func TestCompileItemized_DiscountsFeesAndZeroDollarItems(t *testing.T) {
	// Case 1: Large discount reducing total below subtotal (still positive)
	res, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items: []ItemizedItemInput{
			{ID: "i1", Quantity: 1, AmountMinor: 1500, UnitClaimants: map[int][]string{1: {"alice"}}},
			{ID: "i2", Quantity: 1, AmountMinor: 2500, UnitClaimants: map[int][]string{1: {"bob"}}},
		},
		TaxMinor:      200,
		TipMinor:      300,
		FeeMinor:      100,
		DiscountMinor: 2000, // net total = 4000 + 600 - 2000 = 2600
	})
	if err != nil {
		t.Fatalf("discount case failed: %v", err)
	}
	assertItemizedConservation(t, res)
	if res.TotalMinor != 2600 {
		t.Fatalf("TotalMinor = %d, want 2600", res.TotalMinor)
	}
	byM := memberBreakdownMap(res)
	// Bob: floor(2600 * 2500 / 4000) = 1625; Alice: 2600 - 1625 = 975.
	if byM["bob"].TotalMinor != 1625 || byM["alice"].TotalMinor != 975 {
		t.Fatalf("unexpected discount shares: %+v", byM)
	}

	// Case 2: All-$0 items with a positive fee -> payer absorbs 100% of fee safely (no divide by zero)
	resZero, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items: []ItemizedItemInput{
			{ID: "freebie", Quantity: 1, AmountMinor: 0, UnitClaimants: map[int][]string{1: {"bob"}}},
		},
		FeeMinor: 500,
	})
	if err != nil {
		t.Fatalf("zero-item fee case failed: %v", err)
	}
	assertItemizedConservation(t, resZero)
	if len(resZero.Splits) != 1 || resZero.Splits[0].MemberID != "alice" || resZero.Splits[0].ShareMinor != 500 {
		t.Fatalf("expected payer alice to absorb 500 fee, got %+v", resZero.Splits)
	}
}

func TestCompileItemized_LargeAmountsNoOverflowAndZeroDecimalCurrencies(t *testing.T) {
	// Near MaxAmountMinor (e.g. VND / JPY huge amounts)
	large := domain.MaxAmountMinor / 10 // 100_000_000_000_000
	res, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items: []ItemizedItemInput{
			{ID: "i1", Quantity: 3, AmountMinor: large, UnitClaimants: map[int][]string{
				1: {"alice", "bob"},
				2: {"bob", "charlie"},
				3: {"charlie"},
			}},
			{ID: "i2", Quantity: 1, AmountMinor: large, UnitClaimants: map[int][]string{
				1: {"dave"},
			}},
		},
		TaxMinor: large / 10,
		TipMinor: large / 20,
	})
	if err != nil {
		t.Fatalf("large amount failed: %v", err)
	}
	assertItemizedConservation(t, res)

	// 0-decimal JPY / VND bill
	jpy, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "kenji",
		Items: []ItemizedItemInput{
			{ID: "ramen", Quantity: 3, AmountMinor: 3700, UnitClaimants: map[int][]string{
				1: {"kenji"},
				2: {"hana"},
				3: {"taro"},
			}},
			{ID: "gyoza", Quantity: 1, AmountMinor: 777, UnitClaimants: map[int][]string{
				1: {"hana", "taro"},
			}},
		},
		TaxMinor: 447,
	})
	if err != nil {
		t.Fatalf("JPY case failed: %v", err)
	}
	assertItemizedConservation(t, jpy)
}

func TestCompileItemized_ConservationSweep120Cases(t *testing.T) {
	members := []string{"m1", "m2", "m3", "m4", "m5"}
	for i := 1; i <= 120; i++ {
		payer := members[i%len(members)]
		qty1 := (i % 5) + 1
		qty2 := ((i * 3) % 4) + 1
		amt1 := int64(i*137 + 1)
		amt2 := int64(i*89 + 7)
		tax := int64((i * 19) % 500)
		tip := int64((i * 31) % 700)
		fee := int64((i * 7) % 150)
		disc := int64((i * 11) % 200)
		if disc >= amt1+amt2+tax+tip+fee {
			disc = 0
		}

		claims1 := make(map[int][]string)
		for u := 1; u <= qty1; u++ {
			if (u+i)%3 == 0 {
				continue // leave unclaimed
			}
			k := ((u + i) % len(members)) + 1
			claims1[u] = members[:k]
		}
		claims2 := make(map[int][]string)
		for u := 1; u <= qty2; u++ {
			if (u+i)%4 == 0 {
				continue
			}
			start := (u + i) % len(members)
			claims2[u] = members[start:]
		}

		var settleAmt int64
		if i%5 == 0 {
			settleAmt = int64(i*211 + 13)
		}

		res, err := CompileItemized(ItemizedCompileInput{
			PaidByMemberID: payer,
			Items: []ItemizedItemInput{
				{ID: fmt.Sprintf("a_%d", i), Quantity: qty1, AmountMinor: amt1, UnitClaimants: claims1},
				{ID: fmt.Sprintf("b_%d", i), Quantity: qty2, AmountMinor: amt2, UnitClaimants: claims2},
			},
			TaxMinor:          tax,
			TipMinor:          tip,
			FeeMinor:          fee,
			DiscountMinor:     disc,
			SettleAmountMinor: settleAmt,
		})
		if err != nil {
			t.Fatalf("case %d failed: %v", i, err)
		}
		assertItemizedConservation(t, res)
	}
}

func TestCompileItemized_ValidationErrors(t *testing.T) {
	tests := []struct {
		name     string
		in       ItemizedCompileInput
		wantCode string
	}{
		{
			name:     "missing payer",
			in:       ItemizedCompileInput{Items: []ItemizedItemInput{{ID: "i1", Quantity: 1, AmountMinor: 100}}},
			wantCode: ErrCodeInvalidParticipant,
		},
		{
			name:     "no items",
			in:       ItemizedCompileInput{PaidByMemberID: "alice"},
			wantCode: ErrCodeNoItems,
		},
		{
			name: "zero quantity",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: 0, AmountMinor: 100}},
			},
			wantCode: ErrCodeInvalidQuantity,
		},
		{
			name: "negative item amount",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: 1, AmountMinor: -1}},
			},
			wantCode: ErrCodeInvalidAmount,
		},
		{
			name: "unit index out of range low",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items: []ItemizedItemInput{{
					ID:            "i1",
					Quantity:      2,
					AmountMinor:   200,
					UnitClaimants: map[int][]string{0: {"alice"}},
				}},
			},
			wantCode: ErrCodeInvalidUnitIndex,
		},
		{
			name: "unit index out of range high",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items: []ItemizedItemInput{{
					ID:            "i1",
					Quantity:      2,
					AmountMinor:   200,
					UnitClaimants: map[int][]string{3: {"alice"}},
				}},
			},
			wantCode: ErrCodeInvalidUnitIndex,
		},
		{
			name: "discount exceeds gross total",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: 1, AmountMinor: 500}},
				DiscountMinor:  600,
			},
			wantCode: ErrCodeInvalidDiscount,
		},
		{
			name: "discount zeroes total",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: 1, AmountMinor: 500}},
				DiscountMinor:  500,
			},
			wantCode: ErrCodeInvalidDiscount,
		},
		{
			name: "exceeds MaxAmountMinor",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: 1, AmountMinor: domain.MaxAmountMinor}},
				TaxMinor:       1,
			},
			wantCode: ErrCodeInvalidAmount,
		},
		{
			name: "quantity exceeds MaxItemQuantity",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: MaxItemQuantity + 1, AmountMinor: 1000}},
			},
			wantCode: ErrCodeInvalidQuantity,
		},
		{
			name: "item count exceeds MaxItemsPerExpense",
			in: func() ItemizedCompileInput {
				items := make([]ItemizedItemInput, MaxItemsPerExpense+1)
				for i := range items {
					items[i] = ItemizedItemInput{ID: fmt.Sprintf("i%d", i), Quantity: 1, AmountMinor: 100}
				}
				return ItemizedCompileInput{PaidByMemberID: "alice", Items: items}
			}(),
			wantCode: ErrCodeInvalidItem,
		},
		{
			name: "huge tax offset by huge discount cannot bypass MaxAmountMinor gross cap",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: 1, AmountMinor: domain.MaxAmountMinor - 100}},
				TaxMinor:       500,
				DiscountMinor:  500,
			},
			wantCode: ErrCodeInvalidAmount,
		},
		{
			name: "tax exceeds MaxAmountMinor individually",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items:          []ItemizedItemInput{{ID: "i1", Quantity: 1, AmountMinor: 100}},
				TaxMinor:       domain.MaxAmountMinor + 1,
				DiscountMinor:  domain.MaxAmountMinor,
			},
			wantCode: ErrCodeInvalidAmount,
		},
		{
			name: "subtotal exceeds MaxAmountMinor across multiple items",
			in: ItemizedCompileInput{
				PaidByMemberID: "alice",
				Items: []ItemizedItemInput{
					{ID: "i1", Quantity: 1, AmountMinor: domain.MaxAmountMinor / 2},
					{ID: "i2", Quantity: 1, AmountMinor: domain.MaxAmountMinor/2 + 1},
				},
			},
			wantCode: ErrCodeInvalidAmount,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileItemized(tc.in)
			if err == nil {
				t.Fatalf("expected validation error %s, got nil", tc.wantCode)
			}
			var vErr *ValidationError
			if !errors.As(err, &vErr) {
				t.Fatalf("expected *ValidationError, got %T (%v)", err, err)
			}
			if vErr.Code != tc.wantCode {
				t.Fatalf("got code %q, want %q (msg: %s)", vErr.Code, tc.wantCode, vErr.Message)
			}
		})
	}
}

func TestCompileItemized_NonPayerRoundingPayerAbsorbsForSettlementStability(t *testing.T) {
	// F21 settlement stability: when payer ("alice") is NOT among a unit's claimants,
	// every non-payer claimant still gets floor(unitMinor / k) and payer absorbs the
	// 0..(k-1) rounding residue. That way a non-payer's settled share cannot shift by 1¢
	// if another claimant's member ID sorts differently after a merge/edit.
	res1, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items: []ItemizedItemInput{
			{
				ID:            "pitcher",
				Quantity:      1,
				AmountMinor:   1000,
				UnitClaimants: map[int][]string{1: {"bob", "charlie", "dave"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("CompileItemized failed: %v", err)
	}
	assertItemizedConservation(t, res1)

	byM1 := memberBreakdownMap(res1)
	if byM1["bob"].TotalMinor != 333 || byM1["charlie"].TotalMinor != 333 || byM1["dave"].TotalMinor != 333 {
		t.Fatalf("expected all non-payer claimants to receive floor 333, got %+v", byM1)
	}
	if byM1["alice"].TotalMinor != 1 || byM1["alice"].ItemSubtotalMinor != 1 {
		t.Fatalf("expected payer alice to absorb 1 remainder cent, got %+v", byM1["alice"])
	}

	// Verify SUM(net) == 0 ledger conservation.
	var sumNet int64
	for _, m := range res1.Members {
		paid := int64(0)
		if m.MemberID == "alice" {
			paid = res1.SettleTotalMinor
		}
		sumNet += paid - m.SettleMinor
	}
	if sumNet != 0 {
		t.Fatalf("expected ledger SUM(net) == 0, got %d", sumNet)
	}

	// Replacing "bob" with "zack" changes alphabetical ordering ("charlie" is now first),
	// yet charlie and dave MUST keep the exact same 333 share.
	res2, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items: []ItemizedItemInput{
			{
				ID:            "pitcher",
				Quantity:      1,
				AmountMinor:   1000,
				UnitClaimants: map[int][]string{1: {"zack", "charlie", "dave"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("CompileItemized (reordered IDs) failed: %v", err)
	}
	assertItemizedConservation(t, res2)

	byM2 := memberBreakdownMap(res2)
	if byM2["charlie"].TotalMinor != 333 || byM2["dave"].TotalMinor != 333 || byM2["zack"].TotalMinor != 333 || byM2["alice"].TotalMinor != 1 {
		t.Fatalf("expected identical non-payer shares regardless of member ID sort order, got %+v", byM2)
	}
}

func TestCompileItemized_SparseMaxQuantityAndMaxItems(t *testing.T) {
	// MaxItemQuantity (999) with sparse claims: unit 1 gets base+1 (2), unit 500 gets base (1),
	// empty slice on unit 2 stays unclaimed, remaining 997 units stay unclaimed.
	res, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items: []ItemizedItemInput{
			{
				ID:          "bulk",
				Quantity:    MaxItemQuantity,
				AmountMinor: 1000, // base=1, rem=1 -> unit 1 = 2, units 2..999 = 1
				UnitClaimants: map[int][]string{
					1:   {"bob"},
					2:   {},
					500: {"charlie"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("sparse MaxItemQuantity failed: %v", err)
	}
	assertItemizedConservation(t, res)

	byM := memberBreakdownMap(res)
	if byM["bob"].ItemSubtotalMinor != 2 || byM["charlie"].ItemSubtotalMinor != 1 {
		t.Fatalf("unexpected sparse unit claims: %+v", byM)
	}
	if res.UnclaimedMinor != 997 {
		t.Fatalf("UnclaimedMinor = %d, want 997", res.UnclaimedMinor)
	}

	// Exact MaxItemsPerExpense (200) must succeed.
	items := make([]ItemizedItemInput, MaxItemsPerExpense)
	for i := range items {
		items[i] = ItemizedItemInput{ID: fmt.Sprintf("i%d", i), Quantity: 1, AmountMinor: 100}
	}
	resMax, err := CompileItemized(ItemizedCompileInput{
		PaidByMemberID: "alice",
		Items:          items,
	})
	if err != nil {
		t.Fatalf("MaxItemsPerExpense (%d) should succeed, got %v", MaxItemsPerExpense, err)
	}
	assertItemizedConservation(t, resMax)
}
