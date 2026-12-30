package split

import (
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func TestLedgerIncludesLiveItemizedExpenses(t *testing.T) {
	members := []domain.GroupMember{
		{ID: "alice", DisplayName: "Alice"},
		{ID: "bob", DisplayName: "Bob"},
		{ID: "charlie", DisplayName: "Charlie"},
	}

	t1 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 4, 2, 12, 0, 0, 0, time.UTC)

	expenses := []domain.Expense{
		// Live itemized expense with unclaimed items absorbed by payer (alice)
		{
			ID:                "exp_itemized_unclaimed",
			SettleCurrency:    "USD",
			SettleAmountMinor: 9000,
			PaidByMemberID:    "alice",
			SplitType:         domain.SplitTypeItemized,
			UnclaimedMinor:    9000,
			ExpenseDate:       "2026-04-01",
			CreatedAt:         t1,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_itemized_unclaimed", MemberID: "alice", ShareMinor: 9000},
			},
		},
		// Live itemized expense with claimed items across alice, bob, charlie
		{
			ID:                "exp_itemized_claimed",
			SettleCurrency:    "USD",
			SettleAmountMinor: 6000,
			PaidByMemberID:    "alice",
			SplitType:         domain.SplitTypeItemized,
			ExpenseDate:       "2026-04-02",
			CreatedAt:         t2,
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_itemized_claimed", MemberID: "alice", ShareMinor: 1500},
				{ExpenseID: "exp_itemized_claimed", MemberID: "bob", ShareMinor: 2500},
				{ExpenseID: "exp_itemized_claimed", MemberID: "charlie", ShareMinor: 2000},
			},
		},
	}

	balances := ComputeGroupBalances(members, expenses, nil, true)
	usd, ok := balances["USD"]
	if !ok {
		t.Fatalf("expected USD balance summary")
	}

	if usd.TotalSpendMinor != 15000 {
		t.Errorf("TotalSpendMinor = %d, want 15000", usd.TotalSpendMinor)
	}
	assertNetSumZero(t, usd.NetByMember)
	// On exp_itemized_unclaimed, alice paid 9000 and owes 9000 -> net 0.
	// On exp_itemized_claimed, alice paid 6000 and owes 1500 -> +4500; bob -2500; charlie -2000.
	if usd.NetByMember["alice"] != 4500 || usd.NetByMember["bob"] != -2500 || usd.NetByMember["charlie"] != -2000 {
		t.Errorf("unexpected NetByMember: %+v", usd.NetByMember)
	}

	allocs := AllocatePairwiseSettlement(expenses, "bob", "alice", "USD", 5000)
	if len(allocs) != 1 {
		t.Fatalf("expected 1 allocation, got %+v", allocs)
	}
	if allocs[0] != (Allocation{ExpenseID: "exp_itemized_claimed", MemberID: "bob", AmountMinor: 2500}) {
		t.Errorf("unexpected allocation: %+v", allocs[0])
	}
}
