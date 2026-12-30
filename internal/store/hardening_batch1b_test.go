package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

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

	// 3. Once Josh settles his share, changing payer via PatchExpense or BulkUpdateExpenses MUST fail with ErrExpenseHasSettlements.
	if _, _, err := env.s.CreateExpenseSplitSettlement(ctx, CreateExpenseSplitSettlementInput{
		GroupID:       env.groupID,
		ExpenseID:     detail.Expense.ID,
		FromMemberID:  env.joshMemID,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     env.aliceUserID,
	}); err != nil {
		t.Fatalf("CreateExpenseSplitSettlement failed: %v", err)
	}

	if _, _, err := env.s.PatchExpense(ctx, detail.Expense.ID, false, func(existing *domain.Expense, group *domain.Group, members []domain.GroupMember) (*domain.Expense, error) {
		cp := *existing
		cp.PaidByMemberID = env.aliceMemID
		return &cp, nil
	}); !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements on settled single payer edit, got %v", err)
	}

	if _, err := env.s.BulkUpdateExpenses(ctx, env.groupID, BulkUpdateExpensePatch{
		ExpenseIDs:     []string{detail.Expense.ID},
		PaidByMemberID: strPtr(env.aliceMemID),
	}); !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements on settled bulk payer edit, got %v", err)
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
	if _, err := env.s.SetItemClaims(ctx, detail.Expense.ID, itemID, SetItemClaimsInput{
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
	tok, err := env.s.GetOrCreateExpenseShareToken(ctx, exp1.Expense.ID, false)
	if err != nil {
		t.Fatalf("create share token: %v", err)
	}
	guestMem, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, "", "Guest Dave")
	if err != nil {
		t.Fatalf("guest join: %v", err)
	}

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

func TestF04_F19_SafeShareLinkSeatClaimingReleaseAndResetRevocation(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	// Give placeholder Josh activity on a separate group expense E_other.
	if _, err := env.s.CreateExpense(ctx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Ski Passes",
		PaidCurrency:      "USD",
		PaidAmountMinor:   20000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 20000,
		PaidByMemberID:    env.joshMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-28",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.kyleMemID, ShareMinor: 10000},
			{MemberID: env.joshMemID, ShareMinor: 10000},
		},
	}); err != nil {
		t.Fatalf("create E_other: %v", err)
	}

	// Create shared itemized expense E_shared (neither Josh nor Bob has other activity except Josh on Ski Passes).
	expShared, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Apres Ski Drinks",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.kyleMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.aliceUserID,
		Items:          []ExpenseItemInput{{Description: "Cider", Quantity: 1, AmountMinor: 1200}},
	})
	if err != nil {
		t.Fatalf("create E_shared: %v", err)
	}
	tok, err := env.s.GetOrCreateExpenseShareToken(ctx, expShared.Expense.ID, false)
	if err != nil {
		t.Fatalf("get share token: %v", err)
	}

	// 1. GetSharedExpensePreview MUST list Bob (zero other activity) as claimable,
	// and MUST NOT list Josh (who paid Ski Passes elsewhere in the group) as claimable!
	preview, err := env.s.GetSharedExpensePreview(ctx, tok)
	if err != nil {
		t.Fatalf("GetSharedExpensePreview failed: %v", err)
	}
	hasBob, hasJosh := false, false
	for _, id := range preview.ClaimableMemberIDs {
		if id == env.bobMemID {
			hasBob = true
		}
		if id == env.joshMemID {
			hasJosh = true
		}
	}
	if !hasBob || hasJosh {
		t.Fatalf("expected ClaimableMemberIDs to contain Bob and exclude Josh, got %v", preview.ClaimableMemberIDs)
	}
	for _, m := range preview.Detail.Members {
		if m.ID == env.joshMemID {
			t.Fatalf("expected unrelated active placeholder Josh to be excluded from shared preview members")
		}
	}

	// 2. Attempting to claim Josh via share link MUST fail with ErrSeatRequiresGroupInvite (and wrap ErrConflict)!
	_, _, _, err = env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, env.joshMemID, "")
	if !errors.Is(err, ErrSeatRequiresGroupInvite) || !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrSeatRequiresGroupInvite/ErrConflict when claiming active group placeholder, got %v", err)
	}

	// Verify Josh's placeholder was NOT flipped to expense_only or claimed.
	joshReloaded, err := env.s.GetMemberByID(ctx, env.groupID, env.joshMemID)
	if err != nil {
		t.Fatalf("reload Josh: %v", err)
	}
	if joshReloaded.UserID != nil || joshReloaded.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("Josh seat was mutated on rejected claim: %+v", joshReloaded)
	}

	// 3. Guest CAN claim Bob (zero activity on other expenses).
	bobClaimed, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, env.bobMemID, "")
	if err != nil {
		t.Fatalf("claiming clean placeholder Bob should succeed: %v", err)
	}
	if bobClaimed.AccessScope != domain.MemberAccessScopeExpenseOnly {
		t.Fatalf("expected expense_only scope, got %s", bobClaimed.AccessScope)
	}

	// 4. ResetExpenseShareToken revokes expense_only guest's grant while preserving full group member's access!
	if _, err := env.s.ResetExpenseShareToken(ctx, expShared.Expense.ID); err != nil {
		t.Fatalf("ResetExpenseShareToken failed: %v", err)
	}
	if _, _, err := env.s.CanUserAccessExpense(ctx, expShared.Expense.ID, env.guestUserID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for guest after ResetExpenseShareToken, got %v", err)
	}
	if _, isFull, err := env.s.CanUserAccessExpense(ctx, expShared.Expense.ID, env.bobUserID); err != nil || !isFull {
		t.Fatalf("expected full group member Alice to retain access after reset, got isFull=%v err=%v", isFull, err)
	}

	// 5. ReleaseSeat unclaims Bob, deletes grants, restores access_scope='group' if seat has activity,
	// and refuses releasing the last group owner Kyle!
	if err := env.s.ReleaseSeat(ctx, env.groupID, env.kyleMemID); !errors.Is(err, ErrCannotRemoveLastOwner) {
		t.Fatalf("expected ErrCannotRemoveLastOwner when releasing sole owner Kyle, got %v", err)
	}

	// Give Bob a claim on E_shared (re-grant first or directly via expense_splits) so ReleaseSeat restores access_scope='group'.
	if _, err := env.s.DB().ExecContext(ctx, `INSERT INTO expense_share_grants (expense_id, member_id) VALUES (?, ?)`, expShared.Expense.ID, env.bobMemID); err != nil {
		t.Fatalf("re-grant bob: %v", err)
	}
	if _, err := env.s.SetItemClaims(ctx, expShared.Expense.ID, expShared.Items[0].ID, SetItemClaimsInput{
		MemberID: env.bobMemID,
		On:       boolPtr(true),
	}); err != nil {
		t.Fatalf("claim item for bob: %v", err)
	}

	if err := env.s.ReleaseSeat(ctx, env.groupID, env.bobMemID); err != nil {
		t.Fatalf("ReleaseSeat for Bob failed: %v", err)
	}
	bobAfterRelease, err := env.s.GetMemberByID(ctx, env.groupID, env.bobMemID)
	if err != nil {
		t.Fatalf("reload Bob after release: %v", err)
	}
	if bobAfterRelease.UserID != nil || bobAfterRelease.ClaimedAt != nil {
		t.Fatalf("expected Bob unclaimed after ReleaseSeat, got %+v", bobAfterRelease)
	}
	if bobAfterRelease.AccessScope != domain.MemberAccessScopeGroup {
		t.Fatalf("expected Bob access_scope restored to group (has activity), got %s", bobAfterRelease.AccessScope)
	}
	var grantCount int
	if err := env.s.DB().QueryRowContext(ctx, `SELECT COUNT(1) FROM expense_share_grants WHERE member_id = ?`, env.bobMemID).Scan(&grantCount); err != nil {
		t.Fatalf("count grants: %v", err)
	}
	if grantCount != 0 {
		t.Fatalf("expected 0 expense_share_grants after ReleaseSeat, got %d", grantCount)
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
	tok, err := env.s.GetOrCreateExpenseShareToken(ctx, exp.Expense.ID, false)
	if err != nil {
		t.Fatalf("share token: %v", err)
	}

	// Guest joins as a NEW expense_only seat and claims Salad on the SAME expense!
	guestMem, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, "", "Guest Dave")
	if err != nil {
		t.Fatalf("guest join: %v", err)
	}
	if _, err := env.s.SetItemClaims(ctx, exp.Expense.ID, exp.Items[1].ID, SetItemClaimsInput{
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
	tok, _ := env.s.GetOrCreateExpenseShareToken(ctx, exp.Expense.ID, false)
	guestMem, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, "", "Guest Dave")
	if err != nil {
		t.Fatalf("guest join: %v", err)
	}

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
		SimplifyDebts:       true,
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
	tok, _ := env.s.GetOrCreateExpenseShareToken(ctx, detail.Expense.ID, false)

	// Guest joins concurrently before "All" is tapped!
	guestMem, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, "", "Guest Dave")
	if err != nil {
		t.Fatalf("guest join: %v", err)
	}

	// Tap "All" server-side (All: true, no MemberIDs needed) -> MUST include all 4 full members + Guest Dave (5 total)!
	updated, err := env.s.SetItemClaims(ctx, detail.Expense.ID, detail.Items[0].ID, SetItemClaimsInput{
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
	if _, err := env.s.SetItemClaims(ctx, detail.Expense.ID, detail.Items[0].ID, SetItemClaimsInput{
		All:      true,
		MemberID: env.kyleMemID,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for All=true with MemberID, got %v", err)
	}
}

func TestF08_SettlementAndVoidTouchExpenseUpdatedAt(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	exp, err := env.s.CreateExpense(ctx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Concert",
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
			{MemberID: env.aliceMemID, ShareMinor: 1000},
		},
	})
	if err != nil {
		t.Fatalf("create exp: %v", err)
	}

	oldTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	backdate := func() {
		if _, err := env.s.DB().ExecContext(ctx, `UPDATE expenses SET updated_at = ? WHERE id = ?`, formatStoreTime(oldTime), exp.ID); err != nil {
			t.Fatalf("backdate updated_at: %v", err)
		}
	}

	// 1. Expense split settlement bumps updated_at.
	backdate()
	stl1, _, err := env.s.CreateExpenseSplitSettlement(ctx, CreateExpenseSplitSettlementInput{
		GroupID:       env.groupID,
		ExpenseID:     exp.ID,
		FromMemberID:  env.aliceMemID,
		PaymentMethod: domain.PaymentMethodVenmo,
		CreatedBy:     env.bobUserID,
	})
	if err != nil {
		t.Fatalf("CreateExpenseSplitSettlement: %v", err)
	}
	reloaded, err := env.s.GetExpense(ctx, exp.ID, false)
	if err != nil {
		t.Fatalf("GetExpense: %v", err)
	}
	if !reloaded.UpdatedAt.After(oldTime) {
		t.Fatalf("expected updated_at > %v after split settlement, got %v", oldTime, reloaded.UpdatedAt)
	}

	// 2. VoidSettlement bumps updated_at.
	backdate()
	if _, err := env.s.VoidSettlement(ctx, stl1.ID); err != nil {
		t.Fatalf("VoidSettlement: %v", err)
	}
	reloaded, _ = env.s.GetExpense(ctx, exp.ID, false)
	if !reloaded.UpdatedAt.After(oldTime) {
		t.Fatalf("expected updated_at > %v after void settlement, got %v", oldTime, reloaded.UpdatedAt)
	}

	// 3. CreateBalanceSettlement bumps updated_at.
	backdate()
	stl2, err := env.s.CreateBalanceSettlement(ctx, CreateBalanceSettlementInput{
		GroupID:       env.groupID,
		FromMemberID:  env.aliceMemID,
		ToMemberID:    env.kyleMemID,
		Currency:      "USD",
		AmountMinor:   1000,
		Mode:          domain.SettlementModeBalanceTotal,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     env.bobUserID,
	})
	if err != nil {
		t.Fatalf("CreateBalanceSettlement: %v", err)
	}
	reloaded, _ = env.s.GetExpense(ctx, exp.ID, false)
	if !reloaded.UpdatedAt.After(oldTime) {
		t.Fatalf("expected updated_at > %v after balance settlement, got %v", oldTime, reloaded.UpdatedAt)
	}
	_ = stl2
}

func TestR02_SharedExpensePreviewNetAwareViewerPayable(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)

	// Setup classic 3-person simplified debt chain:
	// Expense 1: Kyle pays $20 split Kyle ($10) + Alice ($10) -> Kyle +10, Alice -10.
	if _, err := env.s.CreateExpense(ctx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Drinks",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    env.kyleMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-28",
		CreatedBy:         env.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: env.kyleMemID, ShareMinor: 1000},
			{MemberID: env.aliceMemID, ShareMinor: 1000},
		},
	}); err != nil {
		t.Fatalf("create exp1: %v", err)
	}

	// Expense 2 (shared itemized): Alice pays $20 split Alice ($10) + Guest Dave ($10) -> Kyle +10, Alice 0, Guest -10.
	exp2, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Late Night Tacos",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.aliceMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.bobUserID,
		Items: []ExpenseItemInput{
			{Description: "Alice Tacos", Quantity: 1, AmountMinor: 1000, MemberIDs: []string{env.aliceMemID}},
			{Description: "Guest Tacos", Quantity: 1, AmountMinor: 1000},
		},
	})
	if err != nil {
		t.Fatalf("create exp2: %v", err)
	}
	tok, err := env.s.GetOrCreateExpenseShareToken(ctx, exp2.Expense.ID, false)
	if err != nil {
		t.Fatalf("share token: %v", err)
	}
	guestMem, _, _, err := env.s.GrantExpenseShareAccess(ctx, tok, env.guestUserID, "", "Guest Dave")
	if err != nil {
		t.Fatalf("guest join: %v", err)
	}
	if _, err := env.s.SetItemClaims(ctx, exp2.Expense.ID, exp2.Items[1].ID, SetItemClaimsInput{
		MemberID: guestMem.ID,
		On:       boolPtr(true),
	}); err != nil {
		t.Fatalf("guest claim tacos: %v", err)
	}

	// Before simplified settlement: Guest owes $10 net -> ViewerPayableMinor=1000, ViewerNetSettled=false.
	previewBefore, err := env.s.GetSharedExpensePreviewForUser(ctx, tok, env.guestUserID)
	if err != nil {
		t.Fatalf("preview before settlement: %v", err)
	}
	if previewBefore.ViewerPayableMinor == nil || *previewBefore.ViewerPayableMinor != 1000 || previewBefore.ViewerNetSettled {
		t.Fatalf("expected ViewerPayableMinor=1000 ViewerNetSettled=false before settlement, got payable=%v settled=%v",
			previewBefore.ViewerPayableMinor, previewBefore.ViewerNetSettled)
	}

	// Partial simplified settlement: Guest pays Kyle $4 (net becomes -$6).
	if _, err := env.s.CreateBalanceSettlement(ctx, CreateBalanceSettlementInput{
		GroupID:       env.groupID,
		FromMemberID:  guestMem.ID,
		ToMemberID:    env.kyleMemID,
		Currency:      "USD",
		AmountMinor:   400,
		Mode:          domain.SettlementModePartial,
		PaymentMethod: domain.PaymentMethodVenmo,
		CreatedBy:     env.guestUserID,
	}); err != nil {
		t.Fatalf("partial simplified settlement: %v", err)
	}

	previewPartial, err := env.s.GetSharedExpensePreviewForUser(ctx, tok, env.guestUserID)
	if err != nil {
		t.Fatalf("preview after partial simplified settlement: %v", err)
	}
	if previewPartial.ViewerPayableMinor == nil || *previewPartial.ViewerPayableMinor != 600 || previewPartial.ViewerNetSettled {
		t.Fatalf("expected capped ViewerPayableMinor=600 ViewerNetSettled=false, got payable=%v settled=%v",
			previewPartial.ViewerPayableMinor, previewPartial.ViewerNetSettled)
	}

	// Remaining simplified settlement: Guest pays Kyle $6 (net becomes 0 even though exp2 split settled_minor is still 0!).
	if _, err := env.s.CreateBalanceSettlement(ctx, CreateBalanceSettlementInput{
		GroupID:       env.groupID,
		FromMemberID:  guestMem.ID,
		ToMemberID:    env.kyleMemID,
		Currency:      "USD",
		AmountMinor:   600,
		Mode:          domain.SettlementModeBalanceTotal,
		PaymentMethod: domain.PaymentMethodVenmo,
		CreatedBy:     env.guestUserID,
	}); err != nil {
		t.Fatalf("final simplified settlement: %v", err)
	}

	previewSettled, err := env.s.GetSharedExpensePreviewForUser(ctx, tok, env.guestUserID)
	if err != nil {
		t.Fatalf("preview after full simplified settlement: %v", err)
	}
	if previewSettled.ViewerPayableMinor == nil || *previewSettled.ViewerPayableMinor != 0 || !previewSettled.ViewerNetSettled {
		t.Fatalf("expected ViewerPayableMinor=0 ViewerNetSettled=true after simplified settlement, got payable=%v settled=%v",
			previewSettled.ViewerPayableMinor, previewSettled.ViewerNetSettled)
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
