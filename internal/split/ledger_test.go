package split

import (
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func TestLedgerExcludesPendingItemizedAndIncludesFinalizedItemized(t *testing.T) {
	members := []domain.GroupMember{
		{ID: "alice", DisplayName: "Alice"},
		{ID: "bob", DisplayName: "Bob"},
		{ID: "charlie", DisplayName: "Charlie"},
	}

	t1 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 4, 2, 12, 0, 0, 0, time.UTC)

	expenses := []domain.Expense{
		// Pending itemized expense: MUST be completely ignored by balances, spend, and FIFO allocation
		// even if it somehow had splits attached in memory.
		{
			ID:                "exp_pending",
			SettleCurrency:    "USD",
			SettleAmountMinor: 9000,
			PaidByMemberID:    "alice",
			SplitType:         domain.SplitTypeItemized,
			AllocationStatus:  domain.AllocationStatusPending,
			ExpenseDate:       "2026-04-01",
			CreatedAt:         t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_pending", MemberID: "alice", ShareMinor: 3000},
				{ExpenseID: "exp_pending", MemberID: "bob", ShareMinor: 3000},
				{ExpenseID: "exp_pending", MemberID: "charlie", ShareMinor: 3000},
			},
		},
		// Finalized itemized expense: MUST participate identically to standard expenses
		{
			ID:                "exp_finalized",
			SettleCurrency:    "USD",
			SettleAmountMinor: 6000,
			PaidByMemberID:    "alice",
			SplitType:         domain.SplitTypeItemized,
			AllocationStatus:  domain.AllocationStatusFinalized,
			ExpenseDate:       "2026-04-02",
			CreatedAt:         t2,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_finalized", MemberID: "alice", ShareMinor: 1500},
				{ExpenseID: "exp_finalized", MemberID: "bob", ShareMinor: 2500},
				{ExpenseID: "exp_finalized", MemberID: "charlie", ShareMinor: 2000},
			},
		},
	}

	balances := ComputeGroupBalances(members, expenses, nil, true)
	usd, ok := balances["USD"]
	if !ok {
		t.Fatalf("expected USD balance summary")
	}

	if usd.TotalSpendMinor != 6000 {
		t.Errorf("TotalSpendMinor = %d, want 6000 (pending must be excluded)", usd.TotalSpendMinor)
	}
	assertNetSumZero(t, usd.NetByMember)
	if usd.NetByMember["alice"] != 4500 || usd.NetByMember["bob"] != -2500 || usd.NetByMember["charlie"] != -2000 {
		t.Errorf("unexpected NetByMember: %+v", usd.NetByMember)
	}

	// FIFO pairwise settlement allocation must skip exp_pending and allocate only to exp_finalized
	allocs := AllocatePairwiseSettlement(expenses, "bob", "alice", "USD", 5000)
	if len(allocs) != 1 {
		t.Fatalf("expected 1 allocation (skipping pending), got %+v", allocs)
	}
	if allocs[0] != (Allocation{ExpenseID: "exp_finalized", MemberID: "bob", AmountMinor: 2500}) {
		t.Errorf("unexpected allocation: %+v", allocs[0])
	}
}
