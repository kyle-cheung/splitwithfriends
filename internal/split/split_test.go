package split

import (
	"errors"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func assertValidationCode(t *testing.T, err error, wantCode string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected validation error %q, got nil", wantCode)
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected *ValidationError, got %T (%v)", err, err)
	}
	if ve.Code != wantCode {
		t.Fatalf("validation error code = %q, want %q (message: %s)", ve.Code, wantCode, ve.Message)
	}
}

func sumSplits(splits []domain.ExpenseSplit) int64 {
	var total int64
	for _, s := range splits {
		total += s.ShareMinor
	}
	return total
}

func TestComputeEqual(t *testing.T) {
	// Deterministic sorted allocation regardless of input order
	s1, err := ComputeEqual(100, []string{"charlie", "alice", "bob"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s2, err := ComputeEqual(100, []string{"bob", "charlie", "alice"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := map[string]int64{"alice": 34, "bob": 33, "charlie": 33}
	for idx, splits := range [][]domain.ExpenseSplit{s1, s2} {
		if len(splits) != 3 {
			t.Fatalf("case %d: got %d splits, want 3", idx, len(splits))
		}
		if sumSplits(splits) != 100 {
			t.Fatalf("case %d: sum = %d, want 100", idx, sumSplits(splits))
		}
		if splits[0].MemberID != "alice" || splits[1].MemberID != "bob" || splits[2].MemberID != "charlie" {
			t.Fatalf("case %d: non-sorted output %+v", idx, splits)
		}
		for _, sp := range splits {
			if sp.ShareMinor != want[sp.MemberID] {
				t.Errorf("case %d: member %s share = %d, want %d", idx, sp.MemberID, sp.ShareMinor, want[sp.MemberID])
			}
		}
	}

	// Small amount less than participant count
	small, err := ComputeEqual(2, []string{"m5", "m1", "m3", "m2", "m4"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sumSplits(small) != 2 {
		t.Fatalf("sum = %d, want 2", sumSplits(small))
	}
	if small[0].ShareMinor != 1 || small[1].ShareMinor != 1 || small[2].ShareMinor != 0 {
		t.Errorf("unexpected small splits: %+v", small)
	}

	// Validation errors
	_, err = ComputeEqual(0, []string{"a"})
	assertValidationCode(t, err, ErrCodeInvalidAmount)
	_, err = ComputeEqual(-50, []string{"a"})
	assertValidationCode(t, err, ErrCodeInvalidAmount)
	_, err = ComputeEqual(100, nil)
	assertValidationCode(t, err, ErrCodeNoParticipants)
	_, err = ComputeEqual(100, []string{"a", "b", "a"})
	assertValidationCode(t, err, ErrCodeDuplicateParticipant)
	_, err = ComputeEqual(100, []string{"a", ""})
	assertValidationCode(t, err, ErrCodeInvalidParticipant)
}

func TestComputeExact(t *testing.T) {
	splits, err := ComputeExact(10000, map[string]int64{
		"charlie": 0,
		"alice":   6500,
		"bob":     3500,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(splits) != 3 || sumSplits(splits) != 10000 {
		t.Fatalf("unexpected splits: %+v", splits)
	}
	if splits[0].MemberID != "alice" || splits[0].ShareMinor != 6500 || splits[0].InputValueMinor == nil || *splits[0].InputValueMinor != 6500 {
		t.Errorf("alice split mismatch: %+v", splits[0])
	}
	if splits[1].MemberID != "bob" || splits[1].ShareMinor != 3500 || splits[1].InputValueMinor == nil || *splits[1].InputValueMinor != 3500 {
		t.Errorf("bob split mismatch: %+v", splits[1])
	}
	if splits[2].MemberID != "charlie" || splits[2].ShareMinor != 0 || splits[2].InputValueMinor == nil || *splits[2].InputValueMinor != 0 {
		t.Errorf("charlie split mismatch: %+v", splits[2])
	}
	// Ensure pointers are distinct
	if splits[0].InputValueMinor == splits[1].InputValueMinor {
		t.Errorf("expected distinct InputValueMinor pointers")
	}

	// Sum mismatch with structured details
	_, err = ComputeExact(10000, map[string]int64{"alice": 6000, "bob": 3500})
	assertValidationCode(t, err, ErrCodeSplitSumMismatch)
	var ve *ValidationError
	errors.As(err, &ve)
	if ve.Details["expected_minor"] != int64(10000) || ve.Details["actual_minor"] != int64(9500) {
		t.Errorf("unexpected mismatch details: %+v", ve.Details)
	}

	// Negative share
	_, err = ComputeExact(100, map[string]int64{"alice": 150, "bob": -50})
	assertValidationCode(t, err, ErrCodeInvalidAmount)

	// Empty participants & invalid total
	_, err = ComputeExact(100, map[string]int64{})
	assertValidationCode(t, err, ErrCodeNoParticipants)
	_, err = ComputeExact(0, map[string]int64{"alice": 0})
	assertValidationCode(t, err, ErrCodeInvalidAmount)
}

func TestComputePercentage(t *testing.T) {
	// Largest-remainder method: 100 * 3333/10000 = 33.33, 33.33, 33.34 -> charlie gets +1
	splits, err := ComputePercentage(100, map[string]int64{
		"alice":   3333,
		"bob":     3333,
		"charlie": 3334,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sumSplits(splits) != 100 {
		t.Fatalf("sum = %d, want 100", sumSplits(splits))
	}
	got := map[string]int64{}
	for _, s := range splits {
		got[s.MemberID] = s.ShareMinor
		if s.InputValueMinor == nil {
			t.Errorf("expected InputValueMinor for %s", s.MemberID)
		}
	}
	if got["alice"] != 33 || got["bob"] != 33 || got["charlie"] != 34 {
		t.Errorf("largest-remainder mismatch: got %+v, want alice=33 bob=33 charlie=34", got)
	}

	// Deterministic tie-breaking by memberID ascending when remainders are equal
	tieSplits, err := ComputePercentage(1, map[string]int64{
		"zoe":   2500,
		"bob":   2500,
		"alice": 2500,
		"dan":   2500,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sumSplits(tieSplits) != 1 {
		t.Fatalf("sum = %d, want 1", sumSplits(tieSplits))
	}
	if tieSplits[0].MemberID != "alice" || tieSplits[0].ShareMinor != 1 {
		t.Errorf("expected alice to win tie-break, got %+v", tieSplits)
	}

	// Huge amount near MaxInt64 does not overflow
	hugeTotal := int64(math.MaxInt64 - 7)
	hugeSplits, err := ComputePercentage(hugeTotal, map[string]int64{
		"a": 3333,
		"b": 3333,
		"c": 3334,
	})
	if err != nil {
		t.Fatalf("unexpected error for huge amount: %v", err)
	}
	if sumSplits(hugeSplits) != hugeTotal {
		t.Fatalf("huge sum = %d, want %d", sumSplits(hugeSplits), hugeTotal)
	}

	// Validation errors
	_, err = ComputePercentage(1000, map[string]int64{"a": 5000, "b": 4999})
	assertValidationCode(t, err, ErrCodePercentageSumMismatch)
	_, err = ComputePercentage(1000, map[string]int64{"a": 10500, "b": -500})
	assertValidationCode(t, err, ErrCodeInvalidAmount)
	_, err = ComputePercentage(1000, nil)
	assertValidationCode(t, err, ErrCodeNoParticipants)
	_, err = ComputePercentage(0, map[string]int64{"a": 10000})
	assertValidationCode(t, err, ErrCodeInvalidAmount)
}

func TestComputeSplitsUnified(t *testing.T) {
	eq, err := ComputeSplits(100, domain.SplitTypeEqual, []string{"b", "a"}, nil)
	if err != nil || len(eq) != 2 || sumSplits(eq) != 100 {
		t.Fatalf("equal dispatch failed: splits=%+v err=%v", eq, err)
	}

	ex, err := ComputeSplits(100, domain.SplitTypeExact, []string{"a", "b"}, map[string]int64{"a": 70, "b": 30})
	if err != nil || len(ex) != 2 || sumSplits(ex) != 100 {
		t.Fatalf("exact dispatch failed: splits=%+v err=%v", ex, err)
	}

	pct, err := ComputeSplits(100, domain.SplitTypePercentage, nil, map[string]int64{"a": 6000, "b": 4000})
	if err != nil || len(pct) != 2 || sumSplits(pct) != 100 {
		t.Fatalf("percentage dispatch failed: splits=%+v err=%v", pct, err)
	}

	// Extra input key not in memberIDs rejected
	_, err = ComputeSplits(100, domain.SplitTypeExact, []string{"a"}, map[string]int64{"a": 50, "b": 50})
	assertValidationCode(t, err, ErrCodeInvalidParticipant)

	// Invalid split type
	_, err = ComputeSplits(100, domain.SplitType("shares"), []string{"a"}, nil)
	assertValidationCode(t, err, ErrCodeInvalidSplitType)
}

func TestBackfillEqualExpense(t *testing.T) {
	now := time.Now().UTC()
	baseExpense := domain.Expense{
		ID:                "exp_1",
		SettleCurrency:    "USD",
		SettleAmountMinor: 1000,
		PaidByMemberID:    "alice",
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		Splits: []domain.ExpenseSplit{
			{ExpenseID: "exp_1", MemberID: "alice", ShareMinor: 500},
			{ExpenseID: "exp_1", MemberID: "bob", ShareMinor: 500},
		},
	}

	// Eligible backfill
	updated, ok, err := BackfillEqualExpense(baseExpense, "charlie")
	if err != nil || !ok {
		t.Fatalf("expected eligible backfill, got ok=%v err=%v", ok, err)
	}
	if len(updated) != 3 || sumSplits(updated) != 1000 {
		t.Fatalf("unexpected backfilled splits: %+v", updated)
	}
	for _, sp := range updated {
		if sp.ExpenseID != "exp_1" {
			t.Errorf("expected ExpenseID exp_1, got %q", sp.ExpenseID)
		}
	}
	if updated[0].ShareMinor != 334 || updated[1].ShareMinor != 333 || updated[2].ShareMinor != 333 {
		t.Errorf("expected [334, 333, 333], got %+v", updated)
	}

	// Eligible when only payer's own split is marked settled; keeps settled_minor <= share_minor
	payerSettled := baseExpense
	payerSettled.Splits = []domain.ExpenseSplit{
		{ExpenseID: "exp_1", MemberID: "alice", ShareMinor: 500, SettledMinor: 500, SettledAt: &now},
		{ExpenseID: "exp_1", MemberID: "bob", ShareMinor: 500, SettledMinor: 0},
	}
	updated2, ok, err := BackfillEqualExpense(payerSettled, "charlie")
	if err != nil || !ok {
		t.Fatalf("expected eligible backfill when only payer settled, got ok=%v err=%v", ok, err)
	}
	if updated2[0].SettledMinor != updated2[0].ShareMinor || updated2[0].SettledMinor != 334 {
		t.Errorf("expected payer SettledMinor to adjust to 334, got %+v", updated2[0])
	}

	// Ineligible: deleted
	deleted := baseExpense
	deleted.DeletedAt = &now
	if _, ok, err := BackfillEqualExpense(deleted, "charlie"); err != nil || ok {
		t.Errorf("deleted expense should not be eligible: ok=%v err=%v", ok, err)
	}

	// Ineligible: non-equal split type
	exact := baseExpense
	exact.SplitType = domain.SplitTypeExact
	if _, ok, err := BackfillEqualExpense(exact, "charlie"); err != nil || ok {
		t.Errorf("exact expense should not be eligible: ok=%v err=%v", ok, err)
	}

	// Ineligible: itemized split type
	itemized := baseExpense
	itemized.SplitType = domain.SplitTypeItemized
	if got, ok, err := BackfillEqualExpense(itemized, "charlie"); err != nil || ok || len(got) != len(baseExpense.Splits) {
		t.Errorf("itemized expense should not be eligible: ok=%v err=%v got=%+v", ok, err, got)
	}

	// Ineligible: selected_members scope
	selected := baseExpense
	selected.SplitScope = domain.SplitScopeSelectedMembers
	if _, ok, err := BackfillEqualExpense(selected, "charlie"); err != nil || ok {
		t.Errorf("selected_members expense should not be eligible: ok=%v err=%v", ok, err)
	}

	// Ineligible: non-payer split partially settled
	nonPayerSettled := baseExpense
	nonPayerSettled.Splits = []domain.ExpenseSplit{
		{ExpenseID: "exp_1", MemberID: "alice", ShareMinor: 500},
		{ExpenseID: "exp_1", MemberID: "bob", ShareMinor: 500, SettledMinor: 100},
	}
	if _, ok, err := BackfillEqualExpense(nonPayerSettled, "charlie"); err != nil || ok {
		t.Errorf("expense with settled non-payer should not be eligible: ok=%v err=%v", ok, err)
	}

	// Ineligible: member already in splits
	if _, ok, err := BackfillEqualExpense(baseExpense, "bob"); err != nil || ok {
		t.Errorf("existing participant should not be eligible: ok=%v err=%v", ok, err)
	}

	// Invalid empty newMemberID
	_, ok, err = BackfillEqualExpense(baseExpense, "")
	if ok {
		t.Errorf("expected ok=false for empty member")
	}
	assertValidationCode(t, err, ErrCodeInvalidParticipant)
}

func TestComputeGroupBalances_SimplifyVsDirectAndConservation(t *testing.T) {
	members := []domain.GroupMember{
		{ID: "alice", DisplayName: "Alice"},
		{ID: "bob", DisplayName: "Bob"},
		{ID: "charlie", DisplayName: "Charlie"},
	}

	now := time.Now().UTC()
	// Chain: Alice pays $60 for Bob; Bob pays $60 for Charlie.
	// Also include a deleted expense and a voided settlement to verify both are ignored.
	// Also test PaidCurrency != SettleCurrency (FX): Paid 12,000 JPY, settled as 80.00 USD.
	expenses := []domain.Expense{
		{
			ID:                "e1",
			PaidCurrency:      "USD",
			PaidAmountMinor:   6000,
			SettleCurrency:    "USD",
			SettleAmountMinor: 6000,
			PaidByMemberID:    "alice",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "e1", MemberID: "bob", ShareMinor: 6000},
			},
		},
		{
			ID:                "e2",
			PaidCurrency:      "JPY",
			PaidAmountMinor:   9000,
			SettleCurrency:    "USD",
			SettleAmountMinor: 6000,
			PaidByMemberID:    "bob",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "e2", MemberID: "charlie", ShareMinor: 6000},
			},
		},
		{
			ID:                "e_deleted",
			PaidCurrency:      "USD",
			PaidAmountMinor:   50000,
			SettleCurrency:    "USD",
			SettleAmountMinor: 50000,
			PaidByMemberID:    "charlie",
			DeletedAt:         &now,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "e_deleted", MemberID: "alice", ShareMinor: 50000},
			},
		},
		{
			ID:                "e_vnd",
			PaidCurrency:      "VND",
			PaidAmountMinor:   300000,
			SettleCurrency:    "VND",
			SettleAmountMinor: 300000,
			PaidByMemberID:    "charlie",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "e_vnd", MemberID: "alice", ShareMinor: 100000},
				{ExpenseID: "e_vnd", MemberID: "bob", ShareMinor: 100000},
				{ExpenseID: "e_vnd", MemberID: "charlie", ShareMinor: 100000},
			},
		},
	}

	settlements := []domain.Settlement{
		{
			ID:           "s_voided",
			FromMemberID: "charlie",
			ToMemberID:   "alice",
			Currency:     "USD",
			AmountMinor:  6000,
			VoidedAt:     &now,
		},
	}

	simplified := ComputeGroupBalances(members, expenses, settlements, true)
	direct := ComputeGroupBalances(members, expenses, settlements, false)

	// Should only have USD and VND (no JPY because e2 settled in USD)
	if len(simplified) != 2 {
		t.Fatalf("expected 2 currencies, got %d: %+v", len(simplified), simplified)
	}

	usdSimp := simplified["USD"]
	if usdSimp.TotalSpendMinor != 12000 {
		t.Errorf("USD TotalSpendMinor = %d, want 12000", usdSimp.TotalSpendMinor)
	}
	if usdSimp.NetByMember["alice"] != 6000 || usdSimp.NetByMember["bob"] != 0 || usdSimp.NetByMember["charlie"] != -6000 {
		t.Errorf("unexpected USD net balances: %+v", usdSimp.NetByMember)
	}
	assertNetSumZero(t, usdSimp.NetByMember)

	// Simplified collapses chain to 1 transfer: charlie -> alice $60
	if len(usdSimp.SimplifiedTransfers) != 1 ||
		usdSimp.SimplifiedTransfers[0] != (Transfer{FromMemberID: "charlie", ToMemberID: "alice", Currency: "USD", AmountMinor: 6000}) {
		t.Errorf("unexpected simplified transfers: %+v", usdSimp.SimplifiedTransfers)
	}
	if len(usdSimp.Transfers) != 1 || usdSimp.Transfers[0] != usdSimp.SimplifiedTransfers[0] {
		t.Errorf("simplifyDebts=true should expose SimplifiedTransfers in Transfers")
	}

	// Direct preserves pairwise links: bob -> alice $60, charlie -> bob $60
	usdDirect := direct["USD"]
	if len(usdDirect.DirectTransfers) != 2 {
		t.Fatalf("expected 2 direct transfers, got %+v", usdDirect.DirectTransfers)
	}
	if usdDirect.DirectTransfers[0] != (Transfer{FromMemberID: "bob", ToMemberID: "alice", Currency: "USD", AmountMinor: 6000}) ||
		usdDirect.DirectTransfers[1] != (Transfer{FromMemberID: "charlie", ToMemberID: "bob", Currency: "USD", AmountMinor: 6000}) {
		t.Errorf("unexpected direct transfers: %+v", usdDirect.DirectTransfers)
	}
	if len(usdDirect.Transfers) != 2 || usdDirect.Transfers[0] != usdDirect.DirectTransfers[0] {
		t.Errorf("simplifyDebts=false should expose DirectTransfers in Transfers")
	}

	// VND summary
	vnd := simplified["VND"]
	if vnd.TotalSpendMinor != 300000 {
		t.Errorf("VND TotalSpendMinor = %d, want 300000", vnd.TotalSpendMinor)
	}
	assertNetSumZero(t, vnd.NetByMember)
	if vnd.NetByMember["charlie"] != 200000 || vnd.NetByMember["alice"] != -100000 || vnd.NetByMember["bob"] != -100000 {
		t.Errorf("unexpected VND net: %+v", vnd.NetByMember)
	}

	// Now apply active settlement charlie -> alice $60 USD: USD becomes fully settled
	activeSettlements := []domain.Settlement{
		{
			ID:           "s_active",
			FromMemberID: "charlie",
			ToMemberID:   "alice",
			Currency:     "USD",
			AmountMinor:  6000,
		},
	}
	afterSettle := ComputeGroupBalances(members, expenses, activeSettlements, true)["USD"]
	assertNetSumZero(t, afterSettle.NetByMember)
	for _, m := range members {
		if afterSettle.NetByMember[m.ID] != 0 {
			t.Errorf("expected zero balance for %s after settlement, got %d", m.ID, afterSettle.NetByMember[m.ID])
		}
	}
	if len(afterSettle.SimplifiedTransfers) != 0 {
		t.Errorf("expected 0 simplified transfers after full settlement, got %+v", afterSettle.SimplifiedTransfers)
	}
}

func TestComputeGroupBalances_RandomizedConservationAndEquivalence(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	members := []domain.GroupMember{
		{ID: "m1"}, {ID: "m2"}, {ID: "m3"}, {ID: "m4"}, {ID: "m5"}, {ID: "m6"},
	}
	memberIDs := []string{"m1", "m2", "m3", "m4", "m5", "m6"}

	for trial := range 50 {
		var expenses []domain.Expense
		var settlements []domain.Settlement

		numExp := 1 + rng.Intn(15)
		for i := range numExp {
			amount := int64(1 + rng.Intn(50000))
			payer := memberIDs[rng.Intn(len(memberIDs))]
			k := 1 + rng.Intn(len(memberIDs))
			perm := rng.Perm(len(memberIDs))[:k]
			participants := make([]string, k)
			for j, idx := range perm {
				participants[j] = memberIDs[idx]
			}
			splits, err := ComputeEqual(amount, participants)
			if err != nil {
				t.Fatalf("trial %d: ComputeEqual failed: %v", trial, err)
			}
			expenses = append(expenses, domain.Expense{
				ID:                "e",
				SettleCurrency:    "USD",
				SettleAmountMinor: amount,
				PaidByMemberID:    payer,
				Splits:            splits,
			})
			_ = i
		}

		numSet := rng.Intn(8)
		for range numSet {
			from := memberIDs[rng.Intn(len(memberIDs))]
			to := memberIDs[rng.Intn(len(memberIDs))]
			if from == to {
				continue
			}
			settlements = append(settlements, domain.Settlement{
				FromMemberID: from,
				ToMemberID:   to,
				Currency:     "USD",
				AmountMinor:  int64(1 + rng.Intn(10000)),
			})
		}

		summary := ComputeGroupBalances(members, expenses, settlements, true)["USD"]
		assertNetSumZero(t, summary.NetByMember)

		// Verify BOTH SimplifiedTransfers and DirectTransfers reconstruct NetByMember identically
		assertTransfersMatchNet(t, "simplified", summary.SimplifiedTransfers, summary.NetByMember)
		assertTransfersMatchNet(t, "direct", summary.DirectTransfers, summary.NetByMember)

		// Simplified transfer count must never exceed N - 1
		if len(summary.SimplifiedTransfers) > len(members)-1 {
			t.Fatalf("trial %d: simplified transfers %d > N-1 (%d)", trial, len(summary.SimplifiedTransfers), len(members)-1)
		}
	}
}

func assertNetSumZero(t *testing.T, net map[string]int64) {
	t.Helper()
	var sum int64
	for _, v := range net {
		sum += v
	}
	if sum != 0 {
		t.Fatalf("conservation violated: sum(net) = %d (net=%+v)", sum, net)
	}
}

func assertTransfersMatchNet(t *testing.T, label string, transfers []Transfer, net map[string]int64) {
	t.Helper()
	reconstructed := make(map[string]int64, len(net))
	for k := range net {
		reconstructed[k] = 0
	}
	for _, tr := range transfers {
		if tr.AmountMinor <= 0 {
			t.Fatalf("%s: non-positive transfer %+v", label, tr)
		}
		reconstructed[tr.FromMemberID] -= tr.AmountMinor
		reconstructed[tr.ToMemberID] += tr.AmountMinor
	}
	for k, want := range net {
		if reconstructed[k] != want {
			t.Fatalf("%s: member %s reconstructed net %d != %d (transfers=%+v)", label, k, reconstructed[k], want, transfers)
		}
	}
}

func TestAllocatePairwiseSettlement_FIFO(t *testing.T) {
	t1 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 3, 1, 11, 0, 0, 0, time.UTC)
	deletedAt := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)

	expenses := []domain.Expense{
		// Same date & createdAt as exp_a, higher ID -> comes after exp_a
		{
			ID:             "exp_b",
			SettleCurrency: "USD",
			PaidByMemberID: "alice",
			ExpenseDate:    "2026-03-01",
			CreatedAt:      t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_b", MemberID: "bob", ShareMinor: 2000, SettledMinor: 0},
			},
		},
		// Earliest by (date, createdAt, id) and partially settled (remaining 1500)
		{
			ID:             "exp_a",
			SettleCurrency: "USD",
			PaidByMemberID: "alice",
			ExpenseDate:    "2026-03-01",
			CreatedAt:      t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_a", MemberID: "bob", ShareMinor: 2500, SettledMinor: 1000},
			},
		},
		// Later createdAt same date -> third
		{
			ID:             "exp_c",
			SettleCurrency: "USD",
			PaidByMemberID: "alice",
			ExpenseDate:    "2026-03-01",
			CreatedAt:      t2,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_c", MemberID: "bob", ShareMinor: 3000, SettledMinor: 0},
			},
		},
		// Later date -> fourth
		{
			ID:             "exp_d",
			SettleCurrency: "USD",
			PaidByMemberID: "alice",
			ExpenseDate:    "2026-03-05",
			CreatedAt:      t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_d", MemberID: "bob", ShareMinor: 4000, SettledMinor: 0},
			},
		},
		// Should be ignored: deleted
		{
			ID:             "exp_deleted",
			SettleCurrency: "USD",
			PaidByMemberID: "alice",
			ExpenseDate:    "2026-02-01",
			CreatedAt:      t1,
			DeletedAt:      &deletedAt,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_deleted", MemberID: "bob", ShareMinor: 5000},
			},
		},
		// Should be ignored: different currency
		{
			ID:             "exp_cad",
			SettleCurrency: "CAD",
			PaidByMemberID: "alice",
			ExpenseDate:    "2026-02-01",
			CreatedAt:      t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_cad", MemberID: "bob", ShareMinor: 5000},
			},
		},
		// Should be ignored: already fully settled
		{
			ID:             "exp_settled",
			SettleCurrency: "USD",
			PaidByMemberID: "alice",
			ExpenseDate:    "2026-02-01",
			CreatedAt:      t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_settled", MemberID: "bob", ShareMinor: 5000, SettledMinor: 5000},
			},
		},
		// Should be ignored: paid by someone else
		{
			ID:             "exp_other_payer",
			SettleCurrency: "USD",
			PaidByMemberID: "charlie",
			ExpenseDate:    "2026-02-01",
			CreatedAt:      t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_other_payer", MemberID: "bob", ShareMinor: 5000},
			},
		},
	}

	// Partial allocation: 4500 -> exp_a (1500), exp_b (2000), exp_c (1000)
	allocs := AllocatePairwiseSettlement(expenses, "bob", "alice", "USD", 4500)
	want := []Allocation{
		{ExpenseID: "exp_a", MemberID: "bob", AmountMinor: 1500},
		{ExpenseID: "exp_b", MemberID: "bob", AmountMinor: 2000},
		{ExpenseID: "exp_c", MemberID: "bob", AmountMinor: 1000},
	}
	if len(allocs) != len(want) {
		t.Fatalf("got %d allocations (%+v), want %d", len(allocs), allocs, len(want))
	}
	for i := range want {
		if allocs[i] != want[i] {
			t.Errorf("allocation[%d] = %+v, want %+v", i, allocs[i], want[i])
		}
	}

	// Overpayment: 50000 caps cleanly at total remaining (1500 + 2000 + 3000 + 4000 = 10500)
	overAllocs := AllocatePairwiseSettlement(expenses, "bob", "alice", "usd", 50000)
	var sum int64
	for _, a := range overAllocs {
		sum += a.AmountMinor
	}
	if len(overAllocs) != 4 || sum != 10500 {
		t.Errorf("overpayment should cap at 10500 across 4 expenses, got %d across %d: %+v", sum, len(overAllocs), overAllocs)
	}

	// Edge cases: non-positive amount or self-transfer
	if got := AllocatePairwiseSettlement(expenses, "bob", "alice", "USD", 0); len(got) != 0 {
		t.Errorf("expected empty allocations for 0 amount, got %+v", got)
	}
	if got := AllocatePairwiseSettlement(expenses, "alice", "alice", "USD", 1000); len(got) != 0 {
		t.Errorf("expected empty allocations for self transfer, got %+v", got)
	}
}
