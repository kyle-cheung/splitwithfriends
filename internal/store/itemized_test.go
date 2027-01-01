package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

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

func TestSetItemClaims_TogglePerUnitFourPitchersAndBatchModes(t *testing.T) {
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

	// 1. Batch "All" across all 4 pitchers (UnitIndex == nil, MemberID == "")
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberIDs: []string{env.kyleMemID, env.aliceMemID, env.joshMemID, env.bobMemID},
	})
	if err != nil {
		t.Fatalf("SetItemClaims All failed: %v", err)
	}
	sp := splitMap(detail.Expense.Splits)
	for _, id := range []string{env.kyleMemID, env.aliceMemID, env.joshMemID, env.bobMemID} {
		if sp[id].ShareMinor != 1200 {
			t.Fatalf("after All, member %s share = %d, want 1200", id, sp[id].ShareMinor)
		}
	}

	// 2. Toggle Kyle OFF unit #4 (Kyle skipped the 4th pitcher)
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		UnitIndex: intPtr(4),
		MemberID:  env.kyleMemID,
		On:        boolPtr(false),
	})
	if err != nil {
		t.Fatalf("SetItemClaims unit 4 toggle off failed: %v", err)
	}
	sp = splitMap(detail.Expense.Splits)
	if sp[env.kyleMemID].ShareMinor != 900 ||
		sp[env.aliceMemID].ShareMinor != 1300 ||
		sp[env.joshMemID].ShareMinor != 1300 ||
		sp[env.bobMemID].ShareMinor != 1300 {
		t.Fatalf("unexpected 4-pitcher shares: kyle=%d alice=%d josh=%d bob=%d",
			sp[env.kyleMemID].ShareMinor, sp[env.aliceMemID].ShareMinor, sp[env.joshMemID].ShareMinor, sp[env.bobMemID].ShareMinor)
	}

	// 3. Smart toggle (On == nil) on all units for Kyle: currently 3/4 -> should expand to 4/4!
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: env.kyleMemID,
	})
	if err != nil {
		t.Fatalf("smart toggle 3/4 -> 4/4 failed: %v", err)
	}
	sp = splitMap(detail.Expense.Splits)
	if sp[env.kyleMemID].ShareMinor != 1200 {
		t.Fatalf("expected kyle back at 1200, got %d", sp[env.kyleMemID].ShareMinor)
	}

	// 4. Smart toggle again (4/4 -> 0/4): removes Kyle from all 4 pitchers!
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: env.kyleMemID,
	})
	if err != nil {
		t.Fatalf("smart toggle 4/4 -> 0/4 failed: %v", err)
	}
	sp = splitMap(detail.Expense.Splits)
	if _, hasKyle := sp[env.kyleMemID]; hasKyle {
		t.Fatalf("expected kyle split to be 0/omitted, got %+v", sp[env.kyleMemID])
	}
	if sp[env.aliceMemID].ShareMinor != 1600 || sp[env.joshMemID].ShareMinor != 1600 || sp[env.bobMemID].ShareMinor != 1600 {
		t.Fatalf("expected 1600 each for alice/josh/bob, got %+v", sp)
	}

	// 5. Batch "All except Bob" on unit #1 only, then Clear all units!
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		UnitIndex: intPtr(1),
		MemberIDs: []string{env.kyleMemID, env.aliceMemID, env.joshMemID},
	})
	if err != nil {
		t.Fatalf("batch replace unit 1 failed: %v", err)
	}
	sp = splitMap(detail.Expense.Splits)
	if sp[env.kyleMemID].ShareMinor != 400 || sp[env.bobMemID].ShareMinor != 1200 {
		t.Fatalf("unexpected after unit 1 replace: kyle=%d bob=%d", sp[env.kyleMemID].ShareMinor, sp[env.bobMemID].ShareMinor)
	}

	// Clear all units -> reverts to 100% unclaimed on payer Kyle!
	detail, err = env.s.SetItemClaims(ctx, detail.Expense.ID, pitcherID, env.ownerViewer(), SetItemClaimsInput{
		MemberIDs: []string{},
	})
	if err != nil {
		t.Fatalf("batch clear failed: %v", err)
	}
	if detail.Expense.UnclaimedMinor != 4800 {
		t.Fatalf("UnclaimedMinor after clear = %d, want 4800", detail.Expense.UnclaimedMinor)
	}
	if len(detail.Expense.Splits) != 1 || detail.Expense.Splits[0].MemberID != env.kyleMemID || detail.Expense.Splits[0].ShareMinor != 4800 {
		t.Fatalf("expected payer kyle=4800 after clear, got %+v", detail.Expense.Splits)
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

	// Create a second private expense in the same group
	exp2Detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Private Hotel",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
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

	// 4. Full group member (Alice) calling GrantExpenseShareAccess keeps access_scope='group'
	aliceMem, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok2, env.bobUserID, "", "")
	if err != nil {
		t.Fatalf("GrantExpenseShareAccess for full member failed: %v", err)
	}
	if aliceMem.ID != env.aliceMemID || aliceMem.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("full group member should not be downgraded: %+v", aliceMem)
	}

	// 5. External guest claims placeholder Bob via share token -> access_scope='expense_only'
	guestMem, gotExpID, gotGroupID, err := env.s.GrantExpenseShareAccess(ctx, tok2, env.guestUserID, env.bobMemID, "")
	if err != nil {
		t.Fatalf("GrantExpenseShareAccess for guest failed: %v", err)
	}
	if gotExpID != exp1Detail.Expense.ID || gotGroupID != env.groupID {
		t.Fatalf("unexpected ids: exp=%s group=%s", gotExpID, gotGroupID)
	}
	if guestMem.ID != env.bobMemID || guestMem.AccessScope != domain.MemberAccessScopeExpenseOnly {
		t.Fatalf("expected guest to claim bobMemID with expense_only scope, got %+v", guestMem)
	}

	// 6. Access boundary check:
	// - Guest CAN access exp1 (isFullGroupMember == false)
	m, isFull, err := env.s.CanUserAccessExpense(ctx, exp1Detail.Expense.ID, env.guestUserID)
	if err != nil || isFull || m == nil || m.ID != env.bobMemID {
		t.Fatalf("expected guest access to exp1 (isFull=false), got member=%+v isFull=%v err=%v", m, isFull, err)
	}

	// - Guest CANNOT access exp2 (other private expense in the same group!) -> ErrForbidden
	_, _, err = env.s.CanUserAccessExpense(ctx, exp2Detail.Expense.ID, env.guestUserID)
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("SECURITY VIOLATION: expected ErrForbidden for expense_only user on exp2, got %v", err)
	}

	// - Guest does NOT see the group in LoadUserGroups!
	guestGroups, err := env.s.LoadUserGroups(ctx, env.guestUserID)
	if err != nil {
		t.Fatalf("LoadUserGroups failed: %v", err)
	}
	if len(guestGroups) != 0 {
		t.Fatalf("SECURITY VIOLATION: expense_only user saw %d groups in LoadUserGroups", len(guestGroups))
	}

	// - Full group member (Alice) CAN access both exp1 and exp2 with isFullGroupMember == true
	mFull, isFull, err := env.s.CanUserAccessExpense(ctx, exp2Detail.Expense.ID, env.bobUserID)
	if err != nil || !isFull || mFull.ID != env.aliceMemID {
		t.Fatalf("expected full member access to exp2, got member=%+v isFull=%v err=%v", mFull, isFull, err)
	}

	// - Guest can now claim their item on exp1 and splits update live!
	updatedExp1, err := env.s.SetItemClaims(ctx, exp1Detail.Expense.ID, exp1Detail.Items[0].ID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: guestMem.ID,
		On:       boolPtr(true),
	})
	if err != nil {
		t.Fatalf("guest claiming item on exp1 failed: %v", err)
	}
	if sp := splitMap(updatedExp1.Expense.Splits); sp[guestMem.ID].ShareMinor != 8000 {
		t.Fatalf("expected guest share 8000, got %+v", sp)
	}
}
