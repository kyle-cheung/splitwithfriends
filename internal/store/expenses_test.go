package store

import (
	"context"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

func TestListExpensesChronologicalOrdering(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open memory DB failed: %v", err)
	}
	defer s.Close()

	userID := NewID("usr")
	groupID := NewID("grp")
	member1ID := NewID("mem")
	member2ID := NewID("mem")

	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, ?)`,
		userID, "Alice", "alice@example.com", "hashed",
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO groups (id, name, default_currency, available_currencies, invite_token, created_by)
		 VALUES (?, ?, 'USD', '["USD"]', ?, ?)`,
		groupID, "Trip", "inv_order_test", userID,
	); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES (?, ?, ?, ?, 'owner')`,
		member1ID, groupID, userID, "Alice",
	); err != nil {
		t.Fatalf("insert member1: %v", err)
	}
	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES (?, ?, NULL, ?, 'member')`,
		member2ID, groupID, "Bob",
	); err != nil {
		t.Fatalf("insert member2: %v", err)
	}

	makeExpense := func(id, title, expenseDate string, createdAt time.Time) *domain.Expense {
		t.Helper()
		created, err := s.CreateExpense(ctx, &domain.Expense{
			ID:                id,
			GroupID:           groupID,
			Title:             title,
			PaidCurrency:      "USD",
			PaidAmountMinor:   2000,
			SettleCurrency:    "USD",
			SettleAmountMinor: 2000,
			PaidByMemberID:    member1ID,
			SplitType:         domain.SplitTypeEqual,
			SplitScope:        domain.SplitScopeAllGroup,
			ExpenseDate:       expenseDate,
			CreatedBy:         userID,
			CreatedAt:         createdAt,
			UpdatedAt:         createdAt,
			Splits: []domain.ExpenseSplit{
				{MemberID: member1ID, ShareMinor: 1000},
				{MemberID: member2ID, ShareMinor: 1000},
			},
		})
		if err != nil {
			t.Fatalf("create expense %s: %v", id, err)
		}
		return created
	}

	baseTime := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	// Create expenses out of chronological order, including same-date and same-timestamp tiebreaks.
	makeExpense("exp_dec19_older", "Dec 19 Older", "2026-12-19", baseTime)
	makeExpense("exp_dec20_a", "Dec 20 A", "2026-12-20", baseTime.Add(1*time.Minute))
	makeExpense("exp_dec19_newer", "Dec 19 Newer", "2026-12-19", baseTime.Add(2*time.Minute))
	// Identical expense_date and created_at -> tiebreaks by id DESC ("exp_dec20_z" before "exp_dec20_a").
	makeExpense("exp_dec20_z", "Dec 20 Z", "2026-12-20", baseTime.Add(1*time.Minute))
	// Oldest expense_date created most recently -> must still appear last.
	expReDate := makeExpense("exp_dec15_recent_create", "Dec 15 Created Last", "2026-12-15", baseTime.Add(10*time.Minute))

	assertOrder := func(want []string, filter ExpenseFilter) {
		t.Helper()
		got, err := s.ListExpenses(ctx, groupID, filter)
		if err != nil {
			t.Fatalf("ListExpenses failed: %v", err)
		}
		if len(got) != len(want) {
			t.Fatalf("expected %d expenses, got %d", len(want), len(got))
		}
		for i, wantID := range want {
			if got[i].ID != wantID {
				gotIDs := make([]string, len(got))
				for j := range got {
					gotIDs[j] = got[j].ID
				}
				t.Fatalf("order mismatch at index %d: want %v, got %v", i, want, gotIDs)
			}
		}
	}

	assertOrder([]string{
		"exp_dec20_z",
		"exp_dec20_a",
		"exp_dec19_newer",
		"exp_dec19_older",
		"exp_dec15_recent_create",
	}, ExpenseFilter{})

	// Verify pagination respects expense_date DESC, created_at DESC, id DESC.
	assertOrder([]string{
		"exp_dec20_a",
		"exp_dec19_newer",
	}, ExpenseFilter{Limit: 2, Offset: 1})

	// Re-dating exp_dec15_recent_create to 2026-12-18 should place it after Dec 19 entries.
	// Re-dating it to 2026-12-21 should move it to the top.
	expReDate.ExpenseDate = "2026-12-18"
	if _, err := s.UpdateExpense(ctx, expReDate); err != nil {
		t.Fatalf("UpdateExpense re-date to 2026-12-18: %v", err)
	}
	assertOrder([]string{
		"exp_dec20_z",
		"exp_dec20_a",
		"exp_dec19_newer",
		"exp_dec19_older",
		"exp_dec15_recent_create",
	}, ExpenseFilter{})

	expReDate.ExpenseDate = "2026-12-19"
	if _, err := s.UpdateExpense(ctx, expReDate); err != nil {
		t.Fatalf("UpdateExpense re-date to 2026-12-19: %v", err)
	}
	// On 2026-12-19, expReDate has the newest created_at (baseTime+10m), so it leads Dec 19.
	assertOrder([]string{
		"exp_dec20_z",
		"exp_dec20_a",
		"exp_dec15_recent_create",
		"exp_dec19_newer",
		"exp_dec19_older",
	}, ExpenseFilter{})

	// Soft-deleting and restoring exp_dec19_older must preserve its original expense_date and created_at position.
	if err := s.SoftDeleteExpense(ctx, "exp_dec19_older"); err != nil {
		t.Fatalf("SoftDeleteExpense failed: %v", err)
	}
	if _, err := s.RestoreExpense(ctx, "exp_dec19_older"); err != nil {
		t.Fatalf("RestoreExpense failed: %v", err)
	}
	assertOrder([]string{
		"exp_dec20_z",
		"exp_dec20_a",
		"exp_dec15_recent_create",
		"exp_dec19_newer",
		"exp_dec19_older",
	}, ExpenseFilter{})
}
