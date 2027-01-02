package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

type itemizedTestEnv struct {
	s           *Store
	aliceUserID string
	bobUserID   string
	guestUserID string
	groupID     string
	kyleMemID   string
	aliceMemID  string
	joshMemID   string
	bobMemID    string // unclaimed placeholder
}

func setupItemizedTestEnv(t *testing.T) *itemizedTestEnv {
	t.Helper()
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open memory DB failed: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	aliceUserID := NewID("usr")
	bobUserID := NewID("usr")
	guestUserID := NewID("usr")

	insertUser := func(id, name, email string) {
		if _, err := s.DB().ExecContext(
			ctx,
			`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, 'hashed')`,
			id, name, email,
		); err != nil {
			t.Fatalf("insert user %s: %v", name, err)
		}
	}
	insertUser(aliceUserID, "Kyle", "kyle@example.com")
	insertUser(bobUserID, "Alice", "alice@example.com")
	insertUser(guestUserID, "Guest Dave", "dave@example.com")

	groupID := NewID("grp")
	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO groups (id, name, default_currency, available_currencies, invite_token, created_by)
		 VALUES (?, 'Downtown Night', 'USD', '["USD","EUR","JPY"]', 'inv_secret_token_999', ?)`,
		groupID, aliceUserID,
	); err != nil {
		t.Fatalf("insert group: %v", err)
	}

	kyleMemID := NewID("mem")
	aliceMemID := NewID("mem")
	joshMemID := NewID("mem")
	bobMemID := NewID("mem")

	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope) VALUES (?, ?, ?, 'Kyle', 'owner', 'group')`,
		kyleMemID, groupID, aliceUserID,
	); err != nil {
		t.Fatalf("insert kyle member: %v", err)
	}
	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope) VALUES (?, ?, ?, 'Alice', 'member', 'group')`,
		aliceMemID, groupID, bobUserID,
	); err != nil {
		t.Fatalf("insert alice member: %v", err)
	}
	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope) VALUES (?, ?, NULL, 'Josh', 'member', 'group')`,
		joshMemID, groupID,
	); err != nil {
		t.Fatalf("insert josh placeholder: %v", err)
	}
	if _, err := s.DB().ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope) VALUES (?, ?, NULL, 'Bob', 'member', 'group')`,
		bobMemID, groupID,
	); err != nil {
		t.Fatalf("insert bob placeholder: %v", err)
	}

	return &itemizedTestEnv{
		s:           s,
		aliceUserID: aliceUserID,
		bobUserID:   bobUserID,
		guestUserID: guestUserID,
		groupID:     groupID,
		kyleMemID:   kyleMemID,
		aliceMemID:  aliceMemID,
		joshMemID:   joshMemID,
		bobMemID:    bobMemID,
	}
}

// insertTestUser adds a user row for tests that need more people than the fixture provides.
func (env *itemizedTestEnv) insertTestUser(t *testing.T, name string) string {
	t.Helper()
	id := NewID("usr")
	if _, err := env.s.DB().ExecContext(
		context.Background(),
		`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, 'hashed')`,
		id, name, id+"@example.com",
	); err != nil {
		t.Fatalf("insert user %s: %v", name, err)
	}
	return id
}

// seedLegacyShareGuest recreates a bill-only (expense_only) guest the way share links made them
// before claiming on a bill link joined the group. Share links no longer create these seats, but
// existing ones stay until the guest joins again, so the checks that confine them still matter.
// claimMemberID picks an unclaimed seat to take over; empty creates a new seat called name.
func (env *itemizedTestEnv) seedLegacyShareGuest(t *testing.T, expenseID, userID, claimMemberID, name string) *domain.GroupMember {
	t.Helper()
	ctx := context.Background()
	memberID := claimMemberID
	if memberID != "" {
		res, err := env.s.DB().ExecContext(ctx,
			`UPDATE group_members SET user_id = ?, claimed_at = CURRENT_TIMESTAMP, access_scope = 'expense_only'
			 WHERE id = ? AND group_id = ? AND user_id IS NULL`,
			userID, memberID, env.groupID)
		if err != nil {
			t.Fatalf("seed legacy guest on seat: %v", err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("seed legacy guest: seat %s is not an unclaimed placeholder", memberID)
		}
	} else {
		memberID = NewID("mem")
		if _, err := env.s.DB().ExecContext(ctx,
			`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, claimed_at)
			 VALUES (?, ?, ?, ?, 'member', 'expense_only', CURRENT_TIMESTAMP)`,
			memberID, env.groupID, userID, name); err != nil {
			t.Fatalf("seed legacy guest seat: %v", err)
		}
	}
	if _, err := env.s.DB().ExecContext(ctx,
		`INSERT INTO expense_share_grants (expense_id, member_id) VALUES (?, ?)`, expenseID, memberID); err != nil {
		t.Fatalf("seed legacy guest grant: %v", err)
	}
	m, err := env.s.GetMemberByID(ctx, env.groupID, memberID)
	if err != nil {
		t.Fatalf("reload legacy guest: %v", err)
	}
	return m
}

// ownerViewer is Kyle's full group seat, as an access check would return it.
func (env *itemizedTestEnv) ownerViewer() *domain.GroupMember {
	userID := env.aliceUserID
	return &domain.GroupMember{ID: env.kyleMemID, UserID: &userID, AccessScope: domain.MemberAccessScopeGroup}
}

func splitMap(splits []domain.ExpenseSplit) map[string]domain.ExpenseSplit {
	m := make(map[string]domain.ExpenseSplit, len(splits))
	for _, sp := range splits {
		m[sp.MemberID] = sp
	}
	return m
}

func boolPtr(v bool) *bool   { return &v }
func intPtr(v int) *int      { return &v }
func int64Ptr(v int64) *int64 { return &v }
func strPtr(v string) *string { return &v }

func TestItemizedLiveCreationAndUnclaimedDefaultsToPayer(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Korean BBQ",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		TaxMinor:       450,
		TipMinor:       900,
		Items: []ExpenseItemInput{
			{Description: "Army stew", Quantity: 1, AmountMinor: 2899},
			{Description: "Chicken cartilage", Quantity: 1, AmountMinor: 1899},
		},
	})
	if err != nil {
		t.Fatalf("CreateItemizedExpense failed: %v", err)
	}

	// Live immediately: total = 2899 + 1899 + 450 + 900 = 6148, 100% on payer Kyle!
	if detail.Expense.SettleAmountMinor != 6148 {
		t.Fatalf("SettleAmountMinor = %d, want 6148", detail.Expense.SettleAmountMinor)
	}
	if detail.Expense.UnclaimedMinor != 4798 {
		t.Fatalf("UnclaimedMinor = %d, want 4798", detail.Expense.UnclaimedMinor)
	}
	if detail.Expense.ItemCount != 2 {
		t.Fatalf("ItemCount = %d, want 2", detail.Expense.ItemCount)
	}
	if detail.Expense.HasShareToken {
		t.Fatalf("expected HasShareToken=false initially")
	}
	if len(detail.Expense.Splits) != 1 || detail.Expense.Splits[0].MemberID != env.kyleMemID || detail.Expense.Splits[0].ShareMinor != 6148 {
		t.Fatalf("expected live split 100%% on payer Kyle (6148), got %+v", detail.Expense.Splits)
	}

	// ListExpenses must also report ItemCount=2, UnclaimedMinor=4798, and live splits.
	listed, err := env.s.ListExpenses(ctx, env.groupID, ExpenseFilter{})
	if err != nil {
		t.Fatalf("ListExpenses failed: %v", err)
	}
	if len(listed) != 1 || listed[0].ItemCount != 2 || listed[0].UnclaimedMinor != 4798 {
		t.Fatalf("unexpected ListExpenses enrichment: %+v", listed)
	}

	// TotalSpendByCurrency must include live itemized expense immediately.
	spend, err := env.s.GetTotalSpendByCurrency(ctx, env.groupID)
	if err != nil {
		t.Fatalf("GetTotalSpendByCurrency failed: %v", err)
	}
	if spend["USD"] != 6148 {
		t.Fatalf("GetTotalSpendByCurrency[USD] = %d, want 6148", spend["USD"])
	}
}

func TestSetItemClaims_SmartToggleAndBatchModes(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Izakaya",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Sapporo pitcher", Quantity: 4, AmountMinor: 4800},
		},
	})
	if err != nil {
		t.Fatalf("CreateItemizedExpense failed: %v", err)
	}
	pitcherID := detail.Items[0].ID

	// 1. Batch set across all units, then toggle Kyle OFF unit #4 so Kyle holds 3/4 units.
	if _, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberIDs: []string{env.kyleMemID, env.aliceMemID},
	}); err != nil {
		t.Fatalf("batch set failed: %v", err)
	}
	if _, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		UnitIndex: intPtr(4),
		MemberID:  env.kyleMemID,
		On:        boolPtr(false),
	}); err != nil {
		t.Fatalf("unit 4 toggle off failed: %v", err)
	}

	// 2. Smart toggle (On == nil): 3/4 -> expands to 4/4, then 4/4 -> removes all 4.
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: env.kyleMemID,
	})
	if err != nil {
		t.Fatalf("smart toggle 3/4 -> 4/4 failed: %v", err)
	}
	if sp := splitMap(detail.Expense.Splits); sp[env.kyleMemID].ShareMinor != 2400 {
		t.Fatalf("expected kyle=2400 after smart-toggle expand, got %d", sp[env.kyleMemID].ShareMinor)
	}

	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: env.kyleMemID,
	})
	if err != nil {
		t.Fatalf("smart toggle 4/4 -> 0/4 failed: %v", err)
	}
	if sp := splitMap(detail.Expense.Splits); sp[env.kyleMemID].ShareMinor != 0 || sp[env.aliceMemID].ShareMinor != 4800 {
		t.Fatalf("expected kyle removed and alice=4800 after smart-toggle clear, got %+v", sp)
	}

	// 3. Batch clear all units -> reverts to 100% unclaimed on payer Kyle.
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberIDs: []string{},
	})
	if err != nil {
		t.Fatalf("batch clear failed: %v", err)
	}
	if detail.Expense.UnclaimedMinor != 4800 || len(detail.Expense.Splits) != 1 || detail.Expense.Splits[0].MemberID != env.kyleMemID || detail.Expense.Splits[0].ShareMinor != 4800 {
		t.Fatalf("expected unclaimed=4800 on payer kyle after clear, got unclaimed=%d splits=%+v", detail.Expense.UnclaimedMinor, detail.Expense.Splits)
	}
}

func TestItemizedPaidShareStaysEditable(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Dinner",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		TaxMinor:       543,
		TipMinor:       1100,
		Items: []ExpenseItemInput{
			{Description: "Salmon", Quantity: 1, AmountMinor: 1999, MemberIDs: []string{env.aliceMemID}},
			{Description: "Steak", Quantity: 1, AmountMinor: 2345}, // unclaimed
			{Description: "Ramen", Quantity: 1, AmountMinor: 1567, MemberIDs: []string{env.kyleMemID}},
		},
	})
	if err != nil {
		t.Fatalf("CreateItemizedExpense failed: %v", err)
	}

	salmonID := detail.Items[0].ID
	steakID := detail.Items[1].ID
	aliceShareBefore := splitMap(detail.Expense.Splits)[env.aliceMemID].ShareMinor
	if aliceShareBefore <= 0 {
		t.Fatalf("expected positive share for Alice, got %d", aliceShareBefore)
	}

	// Alice settles her exact share immediately!
	_, err = env.s.CreateSettlement(ctx, CreateSettlementInput{
		GroupID:       env.groupID,
		ExpenseID:     detail.Expense.ID,
		FromMemberID:  env.aliceMemID,
		PaymentMethod: domain.PaymentMethodVenmo,
		CreatedBy:     env.bobUserID,
	})
	if err != nil {
		t.Fatalf("CreateSettlement for Alice failed: %v", err)
	}

	// 1. Bob claims the UNRELATED unclaimed Steak -> MUST SUCCEED without disturbing Alice's paid share!
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, steakID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: env.bobMemID,
		On:       boolPtr(true),
	})
	if err != nil {
		t.Fatalf("Bob claiming unrelated item must succeed, got: %v", err)
	}
	aliceSplitAfter := splitMap(detail.Expense.Splits)[env.aliceMemID]
	if aliceSplitAfter.ShareMinor != aliceShareBefore || aliceSplitAfter.PaidMinor != aliceShareBefore {
		t.Fatalf("Alice's paid split changed: got share=%d paid=%d, want %d",
			aliceSplitAfter.ShareMinor, aliceSplitAfter.PaidMinor, aliceShareBefore)
	}

	// 2. Josh joins Alice on the Salmon -> her share drops below what she paid, and the payment stands.
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, salmonID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: env.joshMemID,
		On:       boolPtr(true),
	})
	if err != nil {
		t.Fatalf("splitting a paid item: %v", err)
	}
	aliceSplit := splitMap(detail.Expense.Splits)[env.aliceMemID]
	if aliceSplit.ShareMinor >= aliceShareBefore || aliceSplit.PaidMinor != aliceShareBefore {
		t.Fatalf("got share=%d paid=%d, want share below %d and paid %d", aliceSplit.ShareMinor, aliceSplit.PaidMinor, aliceShareBefore, aliceShareBefore)
	}

	// 3. The paid item can be deleted. Alice then has no share, and is owed back what she paid.
	detail, err = env.s.DeleteExpenseItem(ctx, detail.Expense.ID, salmonID)
	if err != nil {
		t.Fatalf("deleting a paid item: %v", err)
	}
	if _, stillThere := splitMap(detail.Expense.Splits)[env.aliceMemID]; stillThere {
		t.Fatalf("expected Alice to have no share, got %+v", detail.Expense.Splits)
	}
	balances, err := loadGroupBalancesWithExec(ctx, env.s.DB(), env.groupID)
	if err != nil {
		t.Fatalf("load balances: %v", err)
	}
	if got := balances["USD"].NetByMember[env.aliceMemID]; got != aliceShareBefore {
		t.Fatalf("Alice net = %d, want %d owed back", got, aliceShareBefore)
	}
}

func TestItemCRUD_AddUpdateShrinkQuantityAndDelete(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Tapas",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Patatas", Quantity: 1, AmountMinor: 1000, MemberIDs: []string{env.aliceMemID}},
		},
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	// Add 3x Sangria ($30.00) claimed by Alice on all 3 units
	added, detail, err := env.s.AddExpenseItem(ctx, detail.Expense.ID, ExpenseItemInput{
		Description: "Sangria",
		Quantity:    3,
		AmountMinor: 3000,
		MemberIDs:   []string{env.aliceMemID},
	})
	if err != nil {
		t.Fatalf("AddExpenseItem failed: %v", err)
	}
	if added == nil || added.Quantity != 3 || len(added.Claims) != 3 {
		t.Fatalf("unexpected added item: %+v", added)
	}
	if detail.Expense.SettleAmountMinor != 4000 {
		t.Fatalf("SettleAmountMinor = %d, want 4000", detail.Expense.SettleAmountMinor)
	}

	// Shrink quantity 3 -> 1 and amount 3000 -> 1000: claims on units 2 & 3 must be pruned!
	updated, detail, err := env.s.UpdateExpenseItem(ctx, detail.Expense.ID, added.ID, UpdateExpenseItemInput{
		Quantity:    intPtr(1),
		AmountMinor: int64Ptr(1000),
	})
	if err != nil {
		t.Fatalf("UpdateExpenseItem shrink failed: %v", err)
	}
	if updated.Quantity != 1 || len(updated.Claims) != 1 || updated.Claims[0].UnitIndex != 1 {
		t.Fatalf("expected pruned claims on unit 1 only, got %+v", updated.Claims)
	}
	if detail.Expense.SettleAmountMinor != 2000 {
		t.Fatalf("SettleAmountMinor = %d, want 2000", detail.Expense.SettleAmountMinor)
	}

	// Delete Sangria -> leaves Patatas ($10.00)
	detail, err = env.s.DeleteExpenseItem(ctx, detail.Expense.ID, added.ID)
	if err != nil {
		t.Fatalf("DeleteExpenseItem failed: %v", err)
	}
	if len(detail.Items) != 1 || detail.Expense.SettleAmountMinor != 1000 {
		t.Fatalf("unexpected state after delete: items=%d total=%d", len(detail.Items), detail.Expense.SettleAmountMinor)
	}

	// Deleting the LAST item must fail with split.ErrCodeNoItems and preserve the item!
	_, err = env.s.DeleteExpenseItem(ctx, detail.Expense.ID, detail.Items[0].ID)
	var vErr *split.ValidationError
	if !errors.As(err, &vErr) || vErr.Code != split.ErrCodeNoItems {
		t.Fatalf("expected NO_ITEMS validation error, got %v", err)
	}
}

func TestDurableShareTokenResetAndExpenseOnlyIsolation(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	exp1Detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Shared Sushi",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Omakase", Quantity: 1, AmountMinor: 8000},
		},
	})
	if err != nil {
		t.Fatalf("create exp1 failed: %v", err)
	}

	// Create a second private expense in the same group paid by placeholder Josh
	// so Josh has activity elsewhere in the group while Bob does not.
	exp2Detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Private Hotel",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.joshMemID,
		ExpenseDate:    "2026-12-28",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Room", Quantity: 1, AmountMinor: 25000},
		},
	})
	if err != nil {
		t.Fatalf("create exp2 failed: %v", err)
	}

	// 1. Lazy create durable share token
	tok1, err := env.s.GetOrCreateExpenseShareToken(ctx, exp1Detail.Expense.ID, false)
	if err != nil {
		t.Fatalf("GetOrCreateExpenseShareToken failed: %v", err)
	}
	if len(tok1) < 32 {
		t.Fatalf("expected >= 32 char base64url token, got %q", tok1)
	}

	// Calling again without reset returns the exact same durable token!
	tok1Again, err := env.s.GetOrCreateExpenseShareToken(ctx, exp1Detail.Expense.ID, false)
	if err != nil || tok1Again != tok1 {
		t.Fatalf("expected same token %q, got %q (err=%v)", tok1, tok1Again, err)
	}

	// General Expense DTO MUST report HasShareToken=true and MUST NEVER serialize raw share_token!
	loadedExp, err := env.s.GetExpense(ctx, exp1Detail.Expense.ID, false)
	if err != nil {
		t.Fatalf("GetExpense failed: %v", err)
	}
	if !loadedExp.HasShareToken {
		t.Fatalf("expected HasShareToken=true")
	}
	rawJSON, err := json.Marshal(loadedExp)
	if err != nil {
		t.Fatalf("marshal expense: %v", err)
	}
	if strings.Contains(string(rawJSON), tok1) {
		t.Fatalf("SECURITY VIOLATION: raw share_token leaked in Expense JSON: %s", string(rawJSON))
	}

	// 2. Preview via token returns group name + detail without leaking invite_token or share_token
	preview, err := env.s.GetSharedExpensePreview(ctx, tok1)
	if err != nil {
		t.Fatalf("GetSharedExpensePreview failed: %v", err)
	}
	if preview.GroupName != "Downtown Night" || preview.Detail.Expense.ID != exp1Detail.Expense.ID {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	previewJSON, _ := json.Marshal(preview)
	if strings.Contains(string(previewJSON), "inv_secret_token_999") || strings.Contains(string(previewJSON), tok1) {
		t.Fatalf("SECURITY VIOLATION: sensitive token leaked in SharedExpensePreview JSON")
	}
	// Every unclaimed seat is claimable, including Josh, who has activity on another expense.
	// The preview names him but carries nothing from that other expense.
	if got := strings.Join(preview.ClaimableMemberIDs, ","); !strings.Contains(got, env.bobMemID) || !strings.Contains(got, env.joshMemID) {
		t.Fatalf("expected Bob and Josh to be claimable, got %v", preview.ClaimableMemberIDs)
	}
	if strings.Contains(string(previewJSON), "Private Hotel") || strings.Contains(string(previewJSON), exp2Detail.Expense.ID) {
		t.Fatalf("SECURITY VIOLATION: shared preview leaked another expense: %s", previewJSON)
	}

	// 3. Reset token invalidates old token and generates a new one
	tok2, err := env.s.GetOrCreateExpenseShareToken(ctx, exp1Detail.Expense.ID, true)
	if err != nil {
		t.Fatalf("reset share token failed: %v", err)
	}
	if tok2 == tok1 {
		t.Fatalf("expected reset to generate a new token")
	}
	if _, _, err := env.s.GetExpenseIDByShareToken(ctx, tok1); !errors.Is(err, ErrShareLinkNotFound) {
		t.Fatalf("expected old token to return ErrShareLinkNotFound, got %v", err)
	}
	// Nobody can join through the old token.
	if _, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok1, env.guestUserID, env.bobMemID, ""); !errors.Is(err, ErrShareLinkNotFound) {
		t.Fatalf("expected joining through a reset token to fail with ErrShareLinkNotFound, got %v", err)
	}
	if bob, err := env.s.GetMemberByID(ctx, env.groupID, env.bobMemID); err != nil || bob.UserID != nil {
		t.Fatalf("Bob seat was claimed through a reset token: %+v err=%v", bob, err)
	}

	// 4. Full group member (Alice) calling GrantExpenseShareAccess keeps access_scope='group'
	aliceMem, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok2, env.bobUserID, "", "")
	if err != nil {
		t.Fatalf("GrantExpenseShareAccess for full member failed: %v", err)
	}
	if aliceMem.ID != env.aliceMemID || aliceMem.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("full group member should not be downgraded: %+v", aliceMem)
	}

	// 5. Claiming a seat on the bill link joins the group, even a seat with activity elsewhere.
	guestMem, gotExpID, gotGroupID, err := env.s.GrantExpenseShareAccess(ctx, tok2, env.guestUserID, env.joshMemID, "")
	if err != nil {
		t.Fatalf("claiming Josh via share link failed: %v", err)
	}
	if gotExpID != exp1Detail.Expense.ID || gotGroupID != env.groupID {
		t.Fatalf("unexpected ids: exp=%s group=%s", gotExpID, gotGroupID)
	}
	if guestMem.ID != env.joshMemID || guestMem.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("expected guest to claim Josh with group scope, got %+v", guestMem)
	}
	if m, isFull, err := env.s.CanUserAccessExpense(ctx, exp2Detail.Expense.ID, env.guestUserID); err != nil || !isFull || m.ID != env.joshMemID {
		t.Fatalf("expected the new member to read the group's other expense, got member=%+v isFull=%v err=%v", m, isFull, err)
	}
	if groups, err := env.s.LoadUserGroups(ctx, env.guestUserID); err != nil || len(groups) != 1 || groups[0].ID != env.groupID {
		t.Fatalf("expected the new member to see the group, got %d groups err=%v", len(groups), err)
	}

	// Joining as someone new joins the group too.
	ninaUserID := env.insertTestUser(t, "Nina")
	nina, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok2, ninaUserID, "", "Nina Newcomer")
	if err != nil {
		t.Fatalf("join as new member failed: %v", err)
	}
	if nina.DisplayName != "Nina Newcomer" || nina.AccessScope != domain.MemberAccessScopeGroup || nina.UserID == nil || *nina.UserID != ninaUserID {
		t.Fatalf("expected a new group-scope seat for Nina, got %+v", nina)
	}

	// 6. A bill-only guest from before this change stays confined to the bill until they join again.
	louUserID := env.insertTestUser(t, "Lou")
	lou := env.seedLegacyShareGuest(t, exp1Detail.Expense.ID, louUserID, env.bobMemID, "")
	m, isFull, err := env.s.CanUserAccessExpense(ctx, exp1Detail.Expense.ID, louUserID)
	if err != nil || isFull || m == nil || m.ID != env.bobMemID {
		t.Fatalf("expected legacy guest access to exp1 (isFull=false), got member=%+v isFull=%v err=%v", m, isFull, err)
	}
	if _, _, err = env.s.CanUserAccessExpense(ctx, exp2Detail.Expense.ID, louUserID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("SECURITY VIOLATION: expected ErrForbidden for expense_only user on exp2, got %v", err)
	}
	if louGroups, err := env.s.LoadUserGroups(ctx, louUserID); err != nil || len(louGroups) != 0 {
		t.Fatalf("SECURITY VIOLATION: expense_only user saw %d groups in LoadUserGroups (err=%v)", len(louGroups), err)
	}

	// - Full group member (Alice) CAN access both exp1 and exp2 with isFullGroupMember == true
	mFull, isFull, err := env.s.CanUserAccessExpense(ctx, exp2Detail.Expense.ID, env.bobUserID)
	if err != nil || !isFull || mFull.ID != env.aliceMemID {
		t.Fatalf("expected full member access to exp2, got member=%+v isFull=%v err=%v", mFull, isFull, err)
	}

	// - The legacy guest's claims on exp1 update splits live.
	updatedExp1, err := env.s.SetItemClaims(ctx, exp1Detail.Expense.ID, exp1Detail.Items[0].ID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: lou.ID,
		On:       boolPtr(true),
	})
	if err != nil {
		t.Fatalf("legacy guest claiming item on exp1 failed: %v", err)
	}
	if sp := splitMap(updatedExp1.Expense.Splits); sp[lou.ID].ShareMinor != 8000 {
		t.Fatalf("expected legacy guest share 8000, got %+v", sp)
	}

	// 7. Resetting the link revokes the legacy guest's grant but removes nobody who joined through it.
	if _, err := env.s.ResetExpenseShareToken(ctx, exp1Detail.Expense.ID); err != nil {
		t.Fatalf("ResetExpenseShareToken failed: %v", err)
	}
	if _, _, err := env.s.CanUserAccessExpense(ctx, exp1Detail.Expense.ID, louUserID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for legacy guest after ResetExpenseShareToken, got %v", err)
	}
	for name, userID := range map[string]string{"Alice": env.bobUserID, "Josh claimer": env.guestUserID, "Nina": ninaUserID} {
		if _, isFull, err := env.s.CanUserAccessExpense(ctx, exp1Detail.Expense.ID, userID); err != nil || !isFull {
			t.Fatalf("expected %s to keep group access after reset, got isFull=%v err=%v", name, isFull, err)
		}
	}

	// 8. ReleaseSeat refuses last owner Kyle, and for Bob unclaims the seat, restores access_scope='group', and deletes grants.
	if err := env.s.ReleaseSeat(ctx, env.groupID, env.kyleMemID); !errors.Is(err, ErrCannotRemoveLastOwner) {
		t.Fatalf("expected ErrCannotRemoveLastOwner when releasing sole owner Kyle, got %v", err)
	}
	if _, err := env.s.DB().ExecContext(ctx, `INSERT INTO expense_share_grants (expense_id, member_id) VALUES (?, ?)`, exp1Detail.Expense.ID, env.bobMemID); err != nil {
		t.Fatalf("re-grant bob: %v", err)
	}
	if err := env.s.ReleaseSeat(ctx, env.groupID, env.bobMemID); err != nil {
		t.Fatalf("ReleaseSeat for Bob failed: %v", err)
	}
	bobAfterRelease, err := env.s.GetMemberByID(ctx, env.groupID, env.bobMemID)
	if err != nil {
		t.Fatalf("reload Bob after release: %v", err)
	}
	if bobAfterRelease.UserID != nil || bobAfterRelease.ClaimedAt != nil || bobAfterRelease.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("expected Bob unclaimed and restored to group scope, got %+v", bobAfterRelease)
	}
	var grantCount int
	if err := env.s.DB().QueryRowContext(ctx, `SELECT COUNT(1) FROM expense_share_grants WHERE member_id = ?`, env.bobMemID).Scan(&grantCount); err != nil {
		t.Fatalf("count grants: %v", err)
	}
	if grantCount != 0 {
		t.Fatalf("expected 0 expense_share_grants after ReleaseSeat, got %d", grantCount)
	}
}

// The API handler checks access on the reader pool, then calls SetItemClaims on the writer. A
// ReleaseSeat that commits in between must not let the stale seat claim.
func TestSetItemClaimsRechecksViewerAfterReleaseSeat(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Receipt",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-30",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Pizza", Quantity: 2, AmountMinor: 2000}},
	})
	if err != nil {
		t.Fatalf("create itemized: %v", err)
	}
	expenseID, itemID := detail.Expense.ID, detail.Items[0].ID

	// What the handler read before the release committed.
	staleViewer, isFull, err := env.s.CanUserAccessExpense(ctx, expenseID, env.bobUserID)
	if err != nil || !isFull {
		t.Fatalf("access check: full=%v err=%v", isFull, err)
	}
	if err := env.s.ReleaseSeat(ctx, env.groupID, env.aliceMemID); err != nil {
		t.Fatalf("release seat: %v", err)
	}

	for name, in := range map[string]SetItemClaimsInput{
		"own toggle": {MemberID: staleViewer.ID, On: boolPtr(true)},
		"assign all": {All: true},
	} {
		if _, err := env.s.SetItemClaims(ctx, expenseID, itemID, staleViewer, in); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s with released seat: err = %v, want ErrForbidden", name, err)
		}
	}
	after, err := env.s.GetItemizedExpenseDetail(ctx, expenseID)
	if err != nil {
		t.Fatalf("detail: %v", err)
	}
	if n := len(after.Items[0].Claims); n != 0 {
		t.Fatalf("released seat still wrote %d claims", n)
	}
	if _, err := env.s.SetItemClaims(ctx, expenseID, itemID, nil, SetItemClaimsInput{All: true}); !errors.Is(err, ErrForbidden) {
		t.Errorf("nil viewer: err = %v, want ErrForbidden", err)
	}

	// A seat that still holds is accepted.
	owner, _, err := env.s.CanUserAccessExpense(ctx, expenseID, env.aliceUserID)
	if err != nil {
		t.Fatalf("owner access: %v", err)
	}
	if _, err := env.s.SetItemClaims(ctx, expenseID, itemID, owner, SetItemClaimsInput{All: true}); err != nil {
		t.Fatalf("owner claim: %v", err)
	}
}

// A share-link guest may only toggle their own claim, even when calling the store directly,
// and loses that once their seat is released.
func TestSetItemClaimsLimitsGuestsInTheWriteTransaction(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Receipt",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-30",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Pizza", Quantity: 2, AmountMinor: 2000}},
	})
	if err != nil {
		t.Fatalf("create itemized: %v", err)
	}
	expenseID, itemID := detail.Expense.ID, detail.Items[0].ID
	env.seedLegacyShareGuest(t, expenseID, env.guestUserID, "", "Guest Dave")
	guest, isFull, err := env.s.CanUserAccessExpense(ctx, expenseID, env.guestUserID)
	if err != nil || isFull {
		t.Fatalf("guest access: full=%v err=%v", isFull, err)
	}

	for name, in := range map[string]SetItemClaimsInput{
		"assign all":       {All: true},
		"replace set":      {MemberIDs: []string{guest.ID}},
		"toggle someone":   {MemberID: env.kyleMemID, On: boolPtr(true)},
		"toggle no member": {On: boolPtr(true)},
	} {
		if _, err := env.s.SetItemClaims(ctx, expenseID, itemID, guest, in); !errors.Is(err, ErrForbidden) {
			t.Errorf("guest %s: err = %v, want ErrForbidden", name, err)
		}
	}
	if _, err := env.s.SetItemClaims(ctx, expenseID, itemID, guest, SetItemClaimsInput{MemberID: guest.ID, On: boolPtr(true)}); err != nil {
		t.Fatalf("guest own toggle: %v", err)
	}

	if err := env.s.ReleaseSeat(ctx, env.groupID, guest.ID); err != nil {
		t.Fatalf("release guest: %v", err)
	}
	if _, err := env.s.SetItemClaims(ctx, expenseID, itemID, guest, SetItemClaimsInput{MemberID: guest.ID, On: boolPtr(false)}); !errors.Is(err, ErrForbidden) {
		t.Errorf("released guest toggle: err = %v, want ErrForbidden", err)
	}
}

func TestF01_ItemizedPayerEditRecompilesSplits_SingleAndBulk(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Ramen Night",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		TaxMinor:       200,
		Items: []ExpenseItemInput{
			{Description: "Tonkotsu", Quantity: 1, AmountMinor: 1800}, // unclaimed -> defaults to payer
			{Description: "Gyoza", Quantity: 1, AmountMinor: 1000, MemberIDs: []string{env.joshMemID}},
		},
	})
	if err != nil {
		t.Fatalf("CreateItemizedExpense failed: %v", err)
	}

	// Initially Kyle holds the unclaimed Tonkotsu share (plus proportional tax).
	spBefore := splitMap(detail.Expense.Splits)
	if spBefore[env.kyleMemID].ShareMinor <= 0 {
		t.Fatalf("expected Kyle to hold unclaimed share initially, got %+v", spBefore)
	}
	if _, hasAlice := spBefore[env.aliceMemID]; hasAlice {
		t.Fatalf("expected Alice to have no split initially, got %+v", spBefore)
	}

	// 1. Single PatchExpense changing payer Kyle -> Alice must recompile splits onto Alice.
	patched, _, err := env.s.PatchExpense(ctx, detail.Expense.ID, false, func(existing *domain.Expense, group *domain.Group, members []domain.GroupMember) (*domain.Expense, error) {
		cp := *existing
		cp.PaidByMemberID = env.aliceMemID
		return &cp, nil
	})
	if err != nil {
		t.Fatalf("PatchExpense payer change failed: %v", err)
	}
	spAfterSingle := splitMap(patched.Splits)
	if _, hasKyle := spAfterSingle[env.kyleMemID]; hasKyle {
		t.Fatalf("expected old payer Kyle to be removed from splits after payer edit, got %+v", spAfterSingle)
	}
	if spAfterSingle[env.aliceMemID].ShareMinor != spBefore[env.kyleMemID].ShareMinor {
		t.Fatalf("expected new payer Alice to inherit unclaimed share %d, got %d", spBefore[env.kyleMemID].ShareMinor, spAfterSingle[env.aliceMemID].ShareMinor)
	}

	// 2. BulkUpdateExpenses "Set paid by" Alice -> Kyle must also recompile splits onto Kyle.
	bulkUpdated, err := env.s.BulkUpdateExpenses(ctx, env.groupID, BulkUpdateExpensePatch{
		ExpenseIDs:     []string{detail.Expense.ID},
		PaidByMemberID: strPtr(env.kyleMemID),
	})
	if err != nil {
		t.Fatalf("BulkUpdateExpenses payer change failed: %v", err)
	}
	if len(bulkUpdated) != 1 {
		t.Fatalf("expected 1 bulk updated expense, got %d", len(bulkUpdated))
	}
	spAfterBulk := splitMap(bulkUpdated[0].Splits)
	if _, hasAlice := spAfterBulk[env.aliceMemID]; hasAlice {
		t.Fatalf("expected old payer Alice removed after bulk payer edit, got %+v", spAfterBulk)
	}
	if spAfterBulk[env.kyleMemID].ShareMinor != spBefore[env.kyleMemID].ShareMinor {
		t.Fatalf("expected new payer Kyle share %d, got %d", spBefore[env.kyleMemID].ShareMinor, spAfterBulk[env.kyleMemID].ShareMinor)
	}

	// 3. Paying a share does not lock the payer: a mistake can still be corrected afterwards.
	if _, err := env.s.CreateSettlement(ctx, CreateSettlementInput{
		GroupID:       env.groupID,
		ExpenseID:     detail.Expense.ID,
		FromMemberID:  env.joshMemID,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     env.aliceUserID,
	}); err != nil {
		t.Fatalf("CreateSettlement failed: %v", err)
	}

	if _, _, err := env.s.PatchExpense(ctx, detail.Expense.ID, false, func(existing *domain.Expense, group *domain.Group, members []domain.GroupMember) (*domain.Expense, error) {
		cp := *existing
		cp.PaidByMemberID = env.aliceMemID
		return &cp, nil
	}); err != nil {
		t.Fatalf("single payer edit after a payment: %v", err)
	}

	if _, err := env.s.BulkUpdateExpenses(ctx, env.groupID, BulkUpdateExpensePatch{
		ExpenseIDs:     []string{detail.Expense.ID},
		PaidByMemberID: strPtr(env.kyleMemID),
	}); err != nil {
		t.Fatalf("bulk payer edit after a payment: %v", err)
	}
}

func TestF02_ItemQuantityAndCountCaps(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	// 1. Reject quantity > 999 on create.
	_, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Too Many",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Shots", Quantity: 1000, AmountMinor: 100000},
		},
	})
	var vErr *split.ValidationError
	if !errors.As(err, &vErr) || vErr.Code != split.ErrCodeInvalidQuantity {
		t.Fatalf("expected INVALID_QUANTITY for qty=1000, got %v", err)
	}

	// 2. Reject > 200 items on create.
	tooMany := make([]ExpenseItemInput, 201)
	for i := range tooMany {
		tooMany[i] = ExpenseItemInput{Description: "Item", Quantity: 1, AmountMinor: 100}
	}
	_, err = env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Giant Receipt",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          tooMany,
	})
	if !errors.As(err, &vErr) || vErr.Code != split.ErrCodeInvalidItem {
		t.Fatalf("expected INVALID_ITEM for 201 items, got %v", err)
	}

	// 3. Accept exactly 200 items and reject adding item #201.
	exact200 := tooMany[:200]
	detail200, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Max 200 Receipt",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          exact200,
	})
	if err != nil {
		t.Fatalf("expected 200 items to succeed, got %v", err)
	}
	if _, _, err := env.s.AddExpenseItem(ctx, detail200.Expense.ID, ExpenseItemInput{
		Description: "Item 201",
		Quantity:    1,
		AmountMinor: 100,
	}); !errors.As(err, &vErr) || vErr.Code != split.ErrCodeInvalidItem {
		t.Fatalf("expected INVALID_ITEM on 201st AddExpenseItem, got %v", err)
	}

	// 4. Reject quantity > 999 on UpdateExpenseItem and AddExpenseItem.
	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Cap Checks",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Beer", Quantity: 999, AmountMinor: 99900},
		},
	})
	if err != nil {
		t.Fatalf("expected qty=999 to succeed, got %v", err)
	}
	itemID := detail.Items[0].ID

	if _, _, err := env.s.AddExpenseItem(ctx, detail.Expense.ID, ExpenseItemInput{
		Description: "Overflow Beer",
		Quantity:    1000,
		AmountMinor: 1000,
	}); !errors.As(err, &vErr) || vErr.Code != split.ErrCodeInvalidQuantity {
		t.Fatalf("expected INVALID_QUANTITY on AddExpenseItem qty=1000, got %v", err)
	}

	if _, _, err := env.s.UpdateExpenseItem(ctx, detail.Expense.ID, itemID, UpdateExpenseItemInput{
		Quantity: intPtr(1000),
	}); !errors.As(err, &vErr) || vErr.Code != split.ErrCodeInvalidQuantity {
		t.Fatalf("expected INVALID_QUANTITY on UpdateExpenseItem qty=1000, got %v", err)
	}

	// 5. Reject SetItemClaims if a legacy DB row has quantity > 999.
	if _, err := env.s.DB().ExecContext(ctx, `UPDATE expense_items SET quantity = 1000 WHERE id = ?`, itemID); err != nil {
		t.Fatalf("force legacy quantity=1000: %v", err)
	}
	if _, err := env.s.SetItemClaims(ctx, detail.Expense.ID, itemID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: env.kyleMemID,
		On:       boolPtr(true),
	}); !errors.As(err, &vErr) || vErr.Code != split.ErrCodeInvalidQuantity {
		t.Fatalf("expected INVALID_QUANTITY in SetItemClaims for legacy qty=1000, got %v", err)
	}
}

func TestF09_FXItemizedEditRecomputesSettleAmount(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	// Case 1: FX with explicit fx_rate_micros (JPY 0-decimal -> USD 2-decimal at 0.006755 => 6755 micros).
	autoSrc := domain.FXSourceAuto
	fxRate := int64(6755)
	// Initial: 1000 JPY * 6755 * 100 / 1_000_000 = 675.5 -> half-up rounds to 676 ($6.76)
	initialSettle := int64(676)
	detailFX, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:           env.groupID,
		Title:             "Tokyo Ramen",
		PaidCurrency:      "JPY",
		SettleCurrency:    "USD",
		FXRateMicros:      &fxRate,
		FXSource:          &autoSrc,
		SettleAmountMinor: &initialSettle,
		PaidByMemberID:    env.kyleMemID,
		ExpenseDate:       "2026-12-29",
		CreatedBy:         env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Ramen", Quantity: 1, AmountMinor: 1000, MemberIDs: []string{env.aliceMemID}},
		},
	})
	if err != nil {
		t.Fatalf("create JPY->USD itemized expense failed: %v", err)
	}
	if detailFX.Expense.PaidAmountMinor != 1000 || detailFX.Expense.SettleAmountMinor != 676 {
		t.Fatalf("initial amounts: paid=%d settle=%d, want 1000/676", detailFX.Expense.PaidAmountMinor, detailFX.Expense.SettleAmountMinor)
	}

	// Add 1000 JPY item -> new paid = 2000 JPY -> 2000 * 6755 * 100 / 1_000_000 = 1351 ($13.51).
	_, detailFX, err = env.s.AddExpenseItem(ctx, detailFX.Expense.ID, ExpenseItemInput{
		Description: "Sushi",
		Quantity:    1,
		AmountMinor: 1000,
		MemberIDs:   []string{env.kyleMemID},
	})
	if err != nil {
		t.Fatalf("AddExpenseItem on FX expense failed: %v", err)
	}
	if detailFX.Expense.PaidAmountMinor != 2000 || detailFX.Expense.SettleAmountMinor != 1351 {
		t.Fatalf("after add item: paid=%d settle=%d, want 2000/1351", detailFX.Expense.PaidAmountMinor, detailFX.Expense.SettleAmountMinor)
	}
	var splitSum int64
	for _, sp := range detailFX.Expense.Splits {
		splitSum += sp.ShareMinor
	}
	if splitSum != 1351 {
		t.Fatalf("FX splits sum = %d, want 1351", splitSum)
	}

	// Case 2: Manual FX without fx_rate_micros (EUR 100.00 -> USD 115.00), add EUR 20.00 -> proportional USD 138.00!
	manualSrc := domain.FXSourceManual
	manualSettle := int64(11500)
	detailManual, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:           env.groupID,
		Title:             "Paris Bistro",
		PaidCurrency:      "EUR",
		SettleCurrency:    "USD",
		FXSource:          &manualSrc,
		SettleAmountMinor: &manualSettle,
		PaidByMemberID:    env.kyleMemID,
		ExpenseDate:       "2026-12-29",
		CreatedBy:         env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Steak Frites", Quantity: 1, AmountMinor: 10000, MemberIDs: []string{env.aliceMemID}},
		},
	})
	if err != nil {
		t.Fatalf("create manual FX expense failed: %v", err)
	}
	_, detailManual, err = env.s.AddExpenseItem(ctx, detailManual.Expense.ID, ExpenseItemInput{
		Description: "Wine",
		Quantity:    1,
		AmountMinor: 2000,
		MemberIDs:   []string{env.kyleMemID},
	})
	if err != nil {
		t.Fatalf("AddExpenseItem on manual FX expense failed: %v", err)
	}
	if detailManual.Expense.PaidAmountMinor != 12000 || detailManual.Expense.SettleAmountMinor != 13800 {
		t.Fatalf("manual FX after add: paid=%d settle=%d, want 12000/13800", detailManual.Expense.PaidAmountMinor, detailManual.Expense.SettleAmountMinor)
	}
}

func TestF03_GuestIsolationInBulkAndExpenseWrites(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	// Create shared itemized expense E1 and have guest join as a new expense_only seat.
	exp1, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Shared Dinner",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Tacos", Quantity: 1, AmountMinor: 2000}},
	})
	if err != nil {
		t.Fatalf("create exp1: %v", err)
	}
	guestMem := env.seedLegacyShareGuest(t, exp1.Expense.ID, env.guestUserID, "", "Guest Dave")

	// 1. CreateExpense MUST reject expense_only guest as participant or payer.
	if _, err := env.s.CreateExpense(ctx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Group Groceries",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    env.kyleMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-29",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.kyleMemID, ShareMinor: 1000},
			{MemberID: guestMem.ID, ShareMinor: 1000},
		},
	}); !errors.Is(err, ErrInvalidMember) {
		t.Fatalf("expected ErrInvalidMember when creating regular expense with expense_only guest, got %v", err)
	}

	if _, err := env.s.CreateExpense(ctx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Guest Paid",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    guestMem.ID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-29",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.kyleMemID, ShareMinor: 2000},
		},
	}); !errors.Is(err, ErrInvalidMember) {
		t.Fatalf("expected ErrInvalidMember when creating expense with expense_only payer, got %v", err)
	}

	// 2. CreateItemizedExpense MUST reject expense_only guest as payer or initial claimant.
	if _, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Other Itemized",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Beer", Quantity: 1, AmountMinor: 1000, MemberIDs: []string{guestMem.ID}}},
	}); !errors.Is(err, ErrInvalidMember) {
		t.Fatalf("expected ErrInvalidMember when creating itemized expense with expense_only claimant, got %v", err)
	}

	// 3. Create a normal group expense E2 and run BulkUpdateExpenses SplitScopeAllGroup:
	// MUST NOT bill the expense_only guest!
	exp2, err := env.s.CreateExpense(ctx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Hotel",
		PaidCurrency:      "USD",
		PaidAmountMinor:   4000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 4000,
		PaidByMemberID:    env.kyleMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-29",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.kyleMemID, ShareMinor: 2000},
			{MemberID: env.aliceMemID, ShareMinor: 2000},
		},
	})
	if err != nil {
		t.Fatalf("create exp2: %v", err)
	}

	allScope := domain.SplitScopeAllGroup
	eqType := domain.SplitTypeEqual
	bulkRes, err := env.s.BulkUpdateExpenses(ctx, env.groupID, BulkUpdateExpensePatch{
		ExpenseIDs: []string{exp2.ID},
		SplitScope: &allScope,
		SplitType:  &eqType,
	})
	if err != nil {
		t.Fatalf("BulkUpdateExpenses all_group failed: %v", err)
	}
	for _, sp := range bulkRes[0].Splits {
		if sp.MemberID == guestMem.ID {
			t.Fatalf("F03 VIOLATION: expense_only guest was billed in BulkUpdateExpenses all_group!")
		}
	}
	if len(bulkRes[0].Splits) != 4 {
		t.Fatalf("expected 4 full group members billed, got %d", len(bulkRes[0].Splits))
	}

	// 4. Updating E2 to include guestMem (who has no grant on E2) MUST fail with ErrInvalidMember.
	exp2.Splits = append(exp2.Splits, domain.ExpenseSplit{MemberID: guestMem.ID, ShareMinor: 1000})
	if _, err := env.s.UpdateExpense(ctx, exp2); !errors.Is(err, ErrInvalidMember) {
		t.Fatalf("expected ErrInvalidMember when updating exp2 with unrelated expense_only guest, got %v", err)
	}
}

func TestF07_JoinGroupClaimSeat_MergeConflictReturnsErrConflict(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	// Create shared itemized expense where placeholder Bob already has a claim.
	exp, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Shared Pizza",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Pepperoni", Quantity: 1, AmountMinor: 2000, MemberIDs: []string{env.bobMemID}},
			{Description: "Salad", Quantity: 1, AmountMinor: 1000},
		},
	})
	if err != nil {
		t.Fatalf("create exp: %v", err)
	}

	// A legacy bill-only guest on a NEW seat claims Salad on the SAME expense!
	guestMem := env.seedLegacyShareGuest(t, exp.Expense.ID, env.guestUserID, "", "Guest Dave")
	if _, err := env.s.SetItemClaims(ctx, exp.Expense.ID, exp.Items[1].ID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: guestMem.ID,
		On:       boolPtr(true),
	}); err != nil {
		t.Fatalf("guest claim salad: %v", err)
	}

	// Guest tries to upgrade via group invite claiming placeholder Bob (overlapping on Shared Pizza) -> MUST fail with ErrSeatMergeConflict!
	_, _, err = env.s.JoinGroupClaimSeat(ctx, "inv_secret_token_999", env.guestUserID, env.bobMemID)
	if !errors.Is(err, ErrSeatMergeConflict) || !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrSeatMergeConflict/ErrConflict on overlapping seat merge, got %v", err)
	}

	// Verify neither seat was silently upgraded/claimed.
	guestAfter, err := env.s.GetMemberByID(ctx, env.groupID, guestMem.ID)
	if err != nil || guestAfter.AccessScope != domain.MemberAccessScopeExpenseOnly {
		t.Fatalf("expected guest to remain expense_only after conflict, got %+v err=%v", guestAfter, err)
	}
	bobAfter, err := env.s.GetMemberByID(ctx, env.groupID, env.bobMemID)
	if err != nil || bobAfter.UserID != nil {
		t.Fatalf("expected Bob placeholder to remain unclaimed after conflict, got %+v err=%v", bobAfter, err)
	}

	// Claiming non-overlapping placeholder Josh MUST succeed and merge cleanly!
	_, mergedMember, err := env.s.JoinGroupClaimSeat(ctx, "inv_secret_token_999", env.guestUserID, env.joshMemID)
	if err != nil {
		t.Fatalf("expected non-overlapping JoinGroupClaimSeat to succeed, got %v", err)
	}
	if mergedMember.ID != env.joshMemID || mergedMember.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("expected merged member Josh with group scope, got %+v", mergedMember)
	}
}

// A bill-only guest from before bill links joined the group upgrades in place when they join
// again: same seat, same claims, same payment, same balance.
func TestShareLinkJoinUpgradesLegacyGuestInPlace(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	detail, token, guestID := sharedTacos(t, env, 3000)
	// sharedTacos joins through the link, which now makes a full member. Turn that seat back
	// into a legacy bill-only guest so this test starts from the old state.
	if _, err := env.s.DB().ExecContext(ctx, `UPDATE group_members SET access_scope = 'expense_only' WHERE id = ?`, guestID); err != nil {
		t.Fatalf("make guest expense_only: %v", err)
	}
	if _, err := env.s.DB().ExecContext(ctx, `INSERT OR IGNORE INTO expense_share_grants (expense_id, member_id) VALUES (?, ?)`, detail.Expense.ID, guestID); err != nil {
		t.Fatalf("grant legacy guest: %v", err)
	}
	payment := pay(t, env, detail.Expense.ID, guestID, env.aliceMemID, 1000)
	assertViewerFigures(t, env, token, env.guestUserID, float64(2000), float64(-2000))
	if _, isFull, err := env.s.CanUserAccessExpense(ctx, detail.Expense.ID, env.guestUserID); err != nil || isFull {
		t.Fatalf("expected a bill-only guest before joining again, got isFull=%v err=%v", isFull, err)
	}

	member, _, _, err := env.s.GrantExpenseShareAccess(ctx, token, env.guestUserID, "", "")
	if err != nil {
		t.Fatalf("legacy guest join: %v", err)
	}
	if member.ID != guestID || member.AccessScope != domain.MemberAccessScopeGroup || member.DisplayName != "Guest Dave" {
		t.Fatalf("expected the same seat upgraded to group scope, got %+v", member)
	}
	if groups, err := env.s.LoadUserGroups(ctx, env.guestUserID); err != nil || len(groups) != 1 {
		t.Fatalf("expected the upgraded guest to see the group, got %d err=%v", len(groups), err)
	}
	after, err := env.s.GetItemizedExpenseDetail(ctx, detail.Expense.ID)
	if err != nil {
		t.Fatalf("reload expense: %v", err)
	}
	if sp := splitMap(after.Expense.Splits); sp[guestID].ShareMinor != 3000 {
		t.Fatalf("expected the guest's claim to survive the upgrade, got splits %+v", after.Expense.Splits)
	}
	settlements, err := env.s.ListSettlements(ctx, env.groupID, false)
	if err != nil || len(settlements) != 1 || settlements[0].ID != payment.ID || settlements[0].FromMemberID != guestID {
		t.Fatalf("expected the guest's payment to survive the upgrade, got %+v err=%v", settlements, err)
	}
	assertViewerFigures(t, env, token, env.guestUserID, float64(2000), float64(-2000))
}

// A legacy guest who picks a different unclaimed seat on join is merged into it with the invite
// flow's merge, which refuses when both seats are on the same expense.
func TestShareLinkJoinMergesLegacyGuestIntoPickedSeat(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	exp, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Shared Pizza",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items: []ExpenseItemInput{
			{Description: "Pepperoni", Quantity: 1, AmountMinor: 2000, MemberIDs: []string{env.bobMemID}},
			{Description: "Salad", Quantity: 1, AmountMinor: 1000},
		},
	})
	if err != nil {
		t.Fatalf("create exp: %v", err)
	}
	tok, err := env.s.GetOrCreateExpenseShareToken(ctx, exp.Expense.ID, false)
	if err != nil {
		t.Fatalf("share token: %v", err)
	}
	guest := env.seedLegacyShareGuest(t, exp.Expense.ID, env.guestUserID, "", "Guest Dave")
	if _, err := env.s.SetItemClaims(ctx, exp.Expense.ID, exp.Items[1].ID, env.ownerViewer(), SetItemClaimsInput{MemberID: guest.ID, On: boolPtr(true)}); err != nil {
		t.Fatalf("guest claim salad: %v", err)
	}

	// Bob is on the same expense, so merging would double-count: refused, nothing changes.
	if _, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, env.bobMemID, ""); !errors.Is(err, ErrSeatMergeConflict) {
		t.Fatalf("expected ErrSeatMergeConflict, got %v", err)
	}
	if g, err := env.s.GetMemberByID(ctx, env.groupID, guest.ID); err != nil || g.AccessScope != domain.MemberAccessScopeExpenseOnly {
		t.Fatalf("expected the guest to stay expense_only after the conflict, got %+v err=%v", g, err)
	}

	// Josh has no activity here: the guest's seat merges into Josh, claims and all.
	member, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, env.joshMemID, "")
	if err != nil {
		t.Fatalf("merge into Josh: %v", err)
	}
	if member.ID != env.joshMemID || member.AccessScope != domain.MemberAccessScopeGroup || member.UserID == nil || *member.UserID != env.guestUserID {
		t.Fatalf("expected the guest on Josh's seat with group scope, got %+v", member)
	}
	if _, err := env.s.GetMemberByID(ctx, env.groupID, guest.ID); err == nil {
		t.Fatalf("expected the old guest seat to be merged away")
	}
	after, err := env.s.GetItemizedExpenseDetail(ctx, exp.Expense.ID)
	if err != nil {
		t.Fatalf("reload expense: %v", err)
	}
	if sp := splitMap(after.Expense.Splits); sp[env.joshMemID].ShareMinor != 1000 || sp[guest.ID].ShareMinor != 0 {
		t.Fatalf("expected the Salad claim to move to Josh, got splits %+v", after.Expense.Splits)
	}
}

// Many people racing for one seat on a bill link: exactly one gets it.
func TestShareLinkSeatClaimRace(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Ramen",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Tonkotsu", Quantity: 1, AmountMinor: 1800}},
	})
	if err != nil {
		t.Fatalf("create expense: %v", err)
	}
	tok, err := env.s.GetOrCreateExpenseShareToken(ctx, detail.Expense.ID, false)
	if err != nil {
		t.Fatalf("share token: %v", err)
	}

	const racers = 8
	users := make([]string, racers)
	for i := range users {
		users[i] = env.insertTestUser(t, "Racer")
	}
	errs := make([]error, racers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range users {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _, _, errs[i] = env.s.GrantExpenseShareAccess(ctx, tok, users[i], env.bobMemID, "")
		}(i)
	}
	close(start)
	wg.Wait()

	winner := ""
	for i, err := range errs {
		switch {
		case err == nil:
			if winner != "" {
				t.Fatalf("two racers claimed Bob's seat: %s and %s", winner, users[i])
			}
			winner = users[i]
		case !errors.Is(err, ErrSeatAlreadyClaimed):
			t.Fatalf("racer %d: got %v, want ErrSeatAlreadyClaimed", i, err)
		}
	}
	bob, err := env.s.GetMemberByID(ctx, env.groupID, env.bobMemID)
	if err != nil || winner == "" || bob.UserID == nil || *bob.UserID != winner || bob.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("expected one winner on Bob's seat with group scope, got winner=%q seat=%+v err=%v", winner, bob, err)
	}
}

func TestF27_GuestCannotBePromotedToOwnerAndNotCountedAsGroupOwner(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	exp, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Coffee",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Latte", Quantity: 1, AmountMinor: 600}},
	})
	if err != nil {
		t.Fatalf("create exp: %v", err)
	}
	guestMem := env.seedLegacyShareGuest(t, exp.Expense.ID, env.guestUserID, "", "Guest Dave")

	// 1. Promoting expense_only member to owner MUST fail.
	if _, err := env.s.UpdateMemberRole(ctx, env.groupID, guestMem.ID, domain.MemberRoleOwner); !errors.Is(err, ErrCannotPromoteExpenseOnly) {
		t.Fatalf("expected ErrCannotPromoteExpenseOnly, got %v", err)
	}

	// 2. Even if an expense_only member somehow has role='owner' in DB, demoting or removing sole group owner MUST still fail!
	if _, err := env.s.DB().ExecContext(ctx, `UPDATE group_members SET role = 'owner' WHERE id = ?`, guestMem.ID); err != nil {
		t.Fatalf("force legacy guest owner: %v", err)
	}
	if _, err := env.s.UpdateMemberRole(ctx, env.groupID, env.kyleMemID, domain.MemberRoleMember); !errors.Is(err, ErrCannotRemoveLastOwner) {
		t.Fatalf("expected ErrCannotRemoveLastOwner when demoting sole group owner, got %v", err)
	}

	// Create a second group with zero expenses so RemoveMember hits owner-count check rather than activity check.
	grp2, members2, err := env.s.CreateGroup(ctx, CreateGroupInput{
		UserID:              env.aliceUserID,
		UserName:            "Kyle",
		Name:                "Solo Group",
		DefaultCurrency:     "USD",
		AvailableCurrencies: []string{"USD"},
		DefaultSplitType:    domain.SplitTypeEqual,
	})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	soloOwnerID := members2[0].ID
	fakeGuestOwnerID := NewID("mem")
	if _, err := env.s.DB().ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope) VALUES (?, ?, ?, 'Guest Owner', 'owner', 'expense_only')`,
		fakeGuestOwnerID, grp2.ID, env.guestUserID,
	); err != nil {
		t.Fatalf("insert fake guest owner: %v", err)
	}
	if err := env.s.RemoveMember(ctx, grp2.ID, soloOwnerID); !errors.Is(err, ErrCannotRemoveLastOwner) {
		t.Fatalf("expected ErrCannotRemoveLastOwner when removing sole group owner with expense_only owner present, got %v", err)
	}
}

func TestF18_ServerSideAllClaimIncludesConcurrentlyJoinedGuest(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Dim Sum",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Har Gow", Quantity: 1, AmountMinor: 1000}},
	})
	if err != nil {
		t.Fatalf("create dim sum: %v", err)
	}
	// A legacy bill-only guest is on the bill before "All" is tapped!
	guestMem := env.seedLegacyShareGuest(t, detail.Expense.ID, env.guestUserID, "", "Guest Dave")

	// Tap "All" server-side (All: true, no MemberIDs needed) -> MUST include all 4 full members + Guest Dave (5 total)!
	updated, err := env.s.SetItemClaims(ctx, detail.Expense.ID, detail.Items[0].ID, env.ownerViewer(), SetItemClaimsInput{
		All: true,
	})
	if err != nil {
		t.Fatalf("SetItemClaims All=true failed: %v", err)
	}
	sp := splitMap(updated.Expense.Splits)
	if len(sp) != 5 {
		t.Fatalf("expected 5 claimants (4 group + 1 guest), got %d: %+v", len(sp), sp)
	}
	if sp[guestMem.ID].ShareMinor != 200 {
		t.Fatalf("expected guest share 200, got %d", sp[guestMem.ID].ShareMinor)
	}

	// Combining All=true with MemberID != "" must return ErrInvalidInput.
	if _, err := env.s.SetItemClaims(ctx, detail.Expense.ID, detail.Items[0].ID, env.ownerViewer(), SetItemClaimsInput{
		All:      true,
		MemberID: env.kyleMemID,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for All=true with MemberID, got %v", err)
	}
}

func TestR20_R21_R19_ReceiptStorageHygiene(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	// 1. SetMaxReceiptBytes enforces custom cap and clamps > 5 MiB to 5 MiB.
	env.s.SetMaxReceiptBytes(10 * 1024 * 1024)
	if got := env.s.MaxReceiptBytes(); got != MaxReceiptSizeBytes {
		t.Fatalf("expected clamp to MaxReceiptSizeBytes (%d), got %d", MaxReceiptSizeBytes, got)
	}
	env.s.SetMaxReceiptBytes(16)
	if _, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/jpeg",
		ImageData:   make([]byte, 17),
	}); !errors.Is(err, ErrReceiptTooLarge) {
		t.Fatalf("expected ErrReceiptTooLarge for 17 bytes when cap=16, got %v", err)
	}
	env.s.SetMaxReceiptBytes(0) // reset to default 5 MiB

	// 2. R21: AttachReceiptToExpense deletes previously attached receipts on the same expense.
	rcp1, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/jpeg",
		ImageData:   []byte("receipt-one"),
	})
	if err != nil {
		t.Fatalf("SaveReceipt 1: %v", err)
	}
	rcp2, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/jpeg",
		ImageData:   []byte("receipt-two"),
	})
	if err != nil {
		t.Fatalf("SaveReceipt 2: %v", err)
	}

	exp, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Receipt Swap",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Burger", Quantity: 1, AmountMinor: 1500}},
		ReceiptID:      &rcp1.ID,
	})
	if err != nil {
		t.Fatalf("create itemized with rcp1: %v", err)
	}

	if err := env.s.AttachReceiptToExpense(ctx, rcp2.ID, exp.Expense.ID, env.groupID, env.aliceUserID); err != nil {
		t.Fatalf("AttachReceiptToExpense rcp2: %v", err)
	}
	if _, err := env.s.GetReceipt(ctx, rcp1.ID); !errors.Is(err, ErrReceiptNotFound) {
		t.Fatalf("expected superseded rcp1 to be deleted, got %v", err)
	}
	latestRcp, err := env.s.GetReceiptByExpenseID(ctx, exp.Expense.ID)
	if err != nil || latestRcp.ID != rcp2.ID {
		t.Fatalf("expected GetReceiptByExpenseID to deterministically return rcp2, got %+v err=%v", latestRcp, err)
	}

	// 3. R20: PurgeOrphanedReceipts deletes old unattached receipts while preserving recent & attached receipts.
	oldTime := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	oldOrphan, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/png",
		ImageData:   []byte("old-orphan"),
		CreatedAt:   oldTime,
	})
	if err != nil {
		t.Fatalf("save old orphan: %v", err)
	}
	freshOrphan, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/png",
		ImageData:   []byte("fresh-orphan"),
		CreatedAt:   time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("save fresh orphan: %v", err)
	}
	// Backdate attached rcp2 to verify attached receipts are NEVER purged.
	if _, err := env.s.DB().ExecContext(ctx, `UPDATE expense_receipts SET created_at = ? WHERE id = ?`, formatStoreTime(oldTime), rcp2.ID); err != nil {
		t.Fatalf("backdate rcp2: %v", err)
	}

	purged, err := env.s.PurgeOrphanedReceipts(ctx, 24*time.Hour)
	if err != nil {
		t.Fatalf("PurgeOrphanedReceipts: %v", err)
	}
	if purged != 1 {
		t.Fatalf("expected 1 purged orphan receipt, got %d", purged)
	}
	if _, err := env.s.GetReceipt(ctx, oldOrphan.ID); !errors.Is(err, ErrReceiptNotFound) {
		t.Fatalf("expected oldOrphan deleted, got %v", err)
	}
	if _, err := env.s.GetReceipt(ctx, freshOrphan.ID); err != nil {
		t.Fatalf("expected freshOrphan preserved, got %v", err)
	}
	if _, err := env.s.GetReceipt(ctx, rcp2.ID); err != nil {
		t.Fatalf("expected attached rcp2 preserved, got %v", err)
	}

	// 4. R20: DeleteGroup cleans up both expense-attached and group-linked unattached receipts!
	groupOnlyRcp, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		GroupID:     &env.groupID,
		UploadedBy:  env.aliceUserID,
		ContentType: "image/jpeg",
		ImageData:   []byte("group-draft-receipt"),
	})
	if err != nil {
		t.Fatalf("save groupOnlyRcp: %v", err)
	}
	if err := env.s.DeleteGroup(ctx, env.groupID); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	if _, err := env.s.GetReceipt(ctx, rcp2.ID); !errors.Is(err, ErrReceiptNotFound) {
		t.Fatalf("expected expense-attached receipt deleted with group, got %v", err)
	}
	if _, err := env.s.GetReceipt(ctx, groupOnlyRcp.ID); !errors.Is(err, ErrReceiptNotFound) {
		t.Fatalf("expected group-linked receipt deleted with group, got %v", err)
	}
}

func TestAllExpenseReceiptStorageAndAudit(t *testing.T) {
	env := setupItemizedTestEnv(t)
	ctx := context.Background()

	aliceCtx := WithAuditActor(ctx, domain.AuditActor{
		UserID:     env.aliceUserID,
		MemberID:   env.kyleMemID,
		Name:       "Kyle",
		AuthMethod: "session",
	})

	// 1. UpdateReceiptExtraction updates extraction_json and rejects missing receipts.
	if err := env.s.UpdateReceiptExtraction(ctx, "rcp_missing", `{"provider":"mock"}`); !errors.Is(err, ErrReceiptNotFound) {
		t.Fatalf("expected ErrReceiptNotFound for missing receipt, got %v", err)
	}
	rcp1, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/png",
		ImageData:   []byte("receipt-one"),
	})
	if err != nil {
		t.Fatalf("save rcp1: %v", err)
	}
	if err := env.s.UpdateReceiptExtraction(ctx, rcp1.ID, `{"provider":"mock","merchant":"Cafe"}`); err != nil {
		t.Fatalf("UpdateReceiptExtraction: %v", err)
	}
	reloadedRcp1, err := env.s.GetReceipt(ctx, rcp1.ID)
	if err != nil || reloadedRcp1.ExtractionJSON == nil || *reloadedRcp1.ExtractionJSON != `{"provider":"mock","merchant":"Cafe"}` {
		t.Fatalf("expected persisted extraction_json, got rcp=%+v err=%v", reloadedRcp1, err)
	}

	// 2. CreateExpense atomically attaches receipt for non-itemized expense and rolls back on error.
	bobRcp, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.bobUserID,
		ContentType: "image/png",
		ImageData:   []byte("bob-receipt"),
	})
	if err != nil {
		t.Fatalf("save bobRcp: %v", err)
	}

	badExp := &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Should Rollback",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    env.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ReceiptID:         &bobRcp.ID,
		ExpenseDate:       "2026-06-01",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.aliceMemID, ShareMinor: 1000},
			{MemberID: env.bobMemID, ShareMinor: 1000},
		},
	}
	if _, err := env.s.CreateExpense(aliceCtx, badExp); !errors.Is(err, ErrReceiptForbidden) {
		t.Fatalf("expected ErrReceiptForbidden when attaching another user's receipt, got %v", err)
	}
	if _, err := env.s.GetExpense(ctx, badExp.ID, true); !errors.Is(err, ErrExpenseNotFound) {
		t.Fatalf("expected failed CreateExpense transaction to roll back expense insert, got %v", err)
	}

	equalExp, err := env.s.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Coffee Run",
		PaidCurrency:      "USD",
		PaidAmountMinor:   1600,
		SettleCurrency:    "USD",
		SettleAmountMinor: 1600,
		PaidByMemberID:    env.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ReceiptID:         &rcp1.ID,
		ExpenseDate:       "2026-06-01",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.aliceMemID, ShareMinor: 800},
			{MemberID: env.bobMemID, ShareMinor: 800},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense with receipt: %v", err)
	}
	if equalExp.ReceiptID == nil || *equalExp.ReceiptID != rcp1.ID {
		t.Fatalf("expected ReceiptID=%s on created equal expense, got %v", rcp1.ID, equalExp.ReceiptID)
	}

	// Cross-expense theft is rejected on CreateExpense.
	if _, err := env.s.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Theft Attempt",
		PaidCurrency:      "USD",
		PaidAmountMinor:   1000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 1000,
		PaidByMemberID:    env.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ReceiptID:         &rcp1.ID,
		ExpenseDate:       "2026-06-01",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.aliceMemID, ShareMinor: 500},
			{MemberID: env.bobMemID, ShareMinor: 500},
		},
	}); !errors.Is(err, ErrReceiptAlreadyAttached) {
		t.Fatalf("expected ErrReceiptAlreadyAttached, got %v", err)
	}

	// 3. SetExpenseReceipt (added -> idempotent same -> replaced) and DeleteExpenseReceipt (removed -> idempotent).
	plainExp, err := env.s.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Groceries",
		PaidCurrency:      "USD",
		PaidAmountMinor:   3000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 3000,
		PaidByMemberID:    env.aliceMemID,
		SplitType:         domain.SplitTypeExact,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-06-02",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.aliceMemID, ShareMinor: 1000},
			{MemberID: env.bobMemID, ShareMinor: 2000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense plain: %v", err)
	}

	rcpA, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/jpeg",
		ImageData:   []byte("receipt-A"),
	})
	if err != nil {
		t.Fatalf("save rcpA: %v", err)
	}
	rcpB, err := env.s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  env.aliceUserID,
		ContentType: "image/jpeg",
		ImageData:   []byte("receipt-B"),
	})
	if err != nil {
		t.Fatalf("save rcpB: %v", err)
	}

	// Attach A ("added") with optimistic lock expecting empty slot
	emptyExpected := ""
	afterAdd, err := env.s.SetExpenseReceipt(aliceCtx, plainExp.ID, env.groupID, rcpA.ID, env.aliceUserID, &emptyExpected)
	if err != nil {
		t.Fatalf("SetExpenseReceipt add: %v", err)
	}
	if afterAdd.ReceiptID == nil || *afterAdd.ReceiptID != rcpA.ID {
		t.Fatalf("expected ReceiptID=%s after add, got %v", rcpA.ID, afterAdd.ReceiptID)
	}

	// Stale expected_receipt_id ("") must fail with ErrReceiptConflict without wiping rcpA
	if _, err := env.s.SetExpenseReceipt(aliceCtx, plainExp.ID, env.groupID, rcpB.ID, env.aliceUserID, &emptyExpected); !errors.Is(err, ErrReceiptConflict) {
		t.Fatalf("expected ErrReceiptConflict on stale SetExpenseReceipt, got %v", err)
	}

	// Re-attaching A is idempotent (no duplicate audit event)
	if _, err := env.s.SetExpenseReceipt(aliceCtx, plainExp.ID, env.groupID, rcpA.ID, env.aliceUserID, &rcpA.ID); err != nil {
		t.Fatalf("SetExpenseReceipt idempotent: %v", err)
	}

	// Replace A with B ("replaced"); old receipt A is deleted
	afterReplace, err := env.s.SetExpenseReceipt(aliceCtx, plainExp.ID, env.groupID, rcpB.ID, env.aliceUserID, &rcpA.ID)
	if err != nil {
		t.Fatalf("SetExpenseReceipt replace: %v", err)
	}
	if afterReplace.ReceiptID == nil || *afterReplace.ReceiptID != rcpB.ID {
		t.Fatalf("expected ReceiptID=%s after replace, got %v", rcpB.ID, afterReplace.ReceiptID)
	}
	if _, err := env.s.GetReceipt(ctx, rcpA.ID); !errors.Is(err, ErrReceiptNotFound) {
		t.Fatalf("expected superseded rcpA deleted, got %v", err)
	}

	// Stale DeleteExpenseReceipt expecting rcpA must fail with ErrReceiptConflict without removing rcpB
	if _, err := env.s.DeleteExpenseReceipt(aliceCtx, plainExp.ID, env.groupID, env.aliceUserID, &rcpA.ID); !errors.Is(err, ErrReceiptConflict) {
		t.Fatalf("expected ErrReceiptConflict on stale DeleteExpenseReceipt, got %v", err)
	}

	// Delete receipt ("removed"); second delete is idempotent
	afterDel, err := env.s.DeleteExpenseReceipt(aliceCtx, plainExp.ID, env.groupID, env.aliceUserID, &rcpB.ID)
	if err != nil {
		t.Fatalf("DeleteExpenseReceipt: %v", err)
	}
	if afterDel.ReceiptID != nil {
		t.Fatalf("expected nil ReceiptID after delete, got %v", *afterDel.ReceiptID)
	}
	if len(afterDel.Splits) != 2 || afterDel.Splits[0].ShareMinor+afterDel.Splits[1].ShareMinor != 3000 {
		t.Fatalf("expected splits untouched after receipt removal, got %+v", afterDel.Splits)
	}
	if _, err := env.s.DeleteExpenseReceipt(aliceCtx, plainExp.ID, env.groupID, env.aliceUserID, nil); err != nil {
		t.Fatalf("DeleteExpenseReceipt idempotent: %v", err)
	}

	// Verify exact audit sequence and cryptographic chain integrity (no receipt IDs stored in changes).
	events, total, err := env.s.ListExpenseAuditEvents(ctx, env.groupID, plainExp.ID, 20, 0)
	if err != nil {
		t.Fatalf("ListExpenseAuditEvents: %v", err)
	}
	if total != 4 || len(events) != 4 {
		t.Fatalf("expected 4 audit events (created, added, replaced, removed), got total=%d len=%d", total, len(events))
	}
	// Ordered newest-first: removed, replaced, added, created.
	wantReceipts := []string{"removed", "replaced", "added"}
	for i, want := range wantReceipts {
		if events[i].Action != domain.AuditActionUpdated {
			t.Fatalf("event %d action=%q, want updated", i, events[i].Action)
		}
		var payload map[string]any
		if err := json.Unmarshal(events[i].Changes, &payload); err != nil {
			t.Fatalf("unmarshal event %d changes: %v", i, err)
		}
		if payload["receipt"] != want || len(payload) != 1 {
			t.Fatalf("event %d changes=%s, want only receipt=%q", i, string(events[i].Changes), want)
		}
	}
	validChain, err := env.s.VerifyExpenseAuditChain(ctx, env.groupID, plainExp.ID)
	if err != nil || !validChain {
		t.Fatalf("expected valid audit chain, valid=%v err=%v", validChain, err)
	}
}
