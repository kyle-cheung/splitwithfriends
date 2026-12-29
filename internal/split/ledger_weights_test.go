package split

import (
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func TestComputeCurrencyDateWeightsExcludesSettledCurrenciesAndSettledExpenses(t *testing.T) {
	members := []domain.GroupMember{
		{ID: "mem_a", DisplayName: "Alice"},
		{ID: "mem_b", DisplayName: "Bob"},
	}

	// Expense 1 (Jan 10, EUR): fully settled.
	// Expense 2 (Feb 10, EUR): unsettled €50 owed by Bob to Alice.
	// Expense 3 (Jan 15, JPY): fully settled -> JPY must be completely omitted!
	expenses := []domain.Expense{
		{
			ID:                "exp_1",
			SettleCurrency:    "EUR",
			SettleAmountMinor: 10000,
			PaidByMemberID:    "mem_a",
			ExpenseDate:       "2026-01-10",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_1", MemberID: "mem_a", ShareMinor: 5000},
				{ExpenseID: "exp_1", MemberID: "mem_b", ShareMinor: 5000, SettledMinor: 5000},
			},
		},
		{
			ID:                "exp_2",
			SettleCurrency:    "EUR",
			SettleAmountMinor: 10000,
			PaidByMemberID:    "mem_a",
			ExpenseDate:       "2026-02-10",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_2", MemberID: "mem_a", ShareMinor: 5000},
				{ExpenseID: "exp_2", MemberID: "mem_b", ShareMinor: 5000, SettledMinor: 0},
			},
		},
		{
			ID:                "exp_3",
			SettleCurrency:    "JPY",
			SettleAmountMinor: 4000,
			PaidByMemberID:    "mem_a",
			ExpenseDate:       "2026-01-15",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_3", MemberID: "mem_a", ShareMinor: 2000},
				{ExpenseID: "exp_3", MemberID: "mem_b", ShareMinor: 2000, SettledMinor: 2000},
			},
		},
	}

	settlements := []domain.Settlement{
		{
			ID:           "stl_1",
			FromMemberID: "mem_b",
			ToMemberID:   "mem_a",
			Currency:     "EUR",
			AmountMinor:  5000,
			CreatedAt:    time.Date(2026, 1, 11, 10, 0, 0, 0, time.UTC),
			Splits: []domain.SettlementSplit{
				{SettlementID: "stl_1", ExpenseID: "exp_1", MemberID: "mem_b", AmountMinor: 5000},
			},
		},
		{
			ID:           "stl_2",
			FromMemberID: "mem_b",
			ToMemberID:   "mem_a",
			Currency:     "JPY",
			AmountMinor:  2000,
			CreatedAt:    time.Date(2026, 1, 16, 10, 0, 0, 0, time.UTC),
			Splits: []domain.SettlementSplit{
				{SettlementID: "stl_2", ExpenseID: "exp_3", MemberID: "mem_b", AmountMinor: 2000},
			},
		},
	}

	balances := ComputeGroupBalances(members, expenses, settlements, true)
	weights := ComputeCurrencyDateWeights(expenses, settlements, balances)

	// Fully settled JPY must NOT appear (zero ghost balance, zero FX lookup).
	if _, hasJPY := weights["JPY"]; hasJPY {
		t.Fatalf("expected fully settled JPY to be omitted from weights, got %+v", weights["JPY"])
	}

	// EUR must ONLY weight the unsettled Feb 10 expense, NOT the settled Jan 10 expense.
	eurWeights := weights["EUR"]
	if len(eurWeights) != 1 || eurWeights["2026-02-10"] != 5000 {
		t.Fatalf("expected EUR weights to contain only 2026-02-10:5000, got %+v", eurWeights)
	}
}

func TestComputeCurrencyDateWeightsMultipleDatesAndFallback(t *testing.T) {
	members := []domain.GroupMember{
		{ID: "mem_a", DisplayName: "Alice"},
		{ID: "mem_b", DisplayName: "Bob"},
	}

	expenses := []domain.Expense{
		{
			ID:                "exp_1",
			SettleCurrency:    "VND",
			SettleAmountMinor: 200000,
			PaidByMemberID:    "mem_a",
			ExpenseDate:       "2026-03-01",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_1", MemberID: "mem_a", ShareMinor: 100000},
				{ExpenseID: "exp_1", MemberID: "mem_b", ShareMinor: 100000},
			},
		},
		{
			ID:                "exp_2",
			SettleCurrency:    "VND",
			SettleAmountMinor: 600000,
			PaidByMemberID:    "mem_a",
			ExpenseDate:       "2026-03-05",
			Splits: []domain.ExpenseSplit{
				{ExpenseID: "exp_2", MemberID: "mem_a", ShareMinor: 300000},
				{ExpenseID: "exp_2", MemberID: "mem_b", ShareMinor: 300000},
			},
		},
	}

	balances := ComputeGroupBalances(members, expenses, nil, true)
	weights := ComputeCurrencyDateWeights(expenses, nil, balances)

	vnd := weights["VND"]
	if vnd["2026-03-01"] != 100000 || vnd["2026-03-05"] != 300000 {
		t.Fatalf("expected VND weights {2026-03-01: 100000, 2026-03-05: 300000}, got %+v", vnd)
	}
}
