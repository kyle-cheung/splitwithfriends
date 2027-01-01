package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// sharedTacos has Alice pay an itemized bill whose only item the guest claims through the share
// link, leaving the guest owing Alice the full amount.
func sharedTacos(t *testing.T, env *itemizedTestEnv, amountMinor int64) (detail *ItemizedExpenseDetail, token, guestID string) {
	t.Helper()
	ctx := context.Background()
	detail, err := env.s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        env.groupID,
		Title:          "Tacos",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: env.aliceMemID,
		ExpenseDate:    "2026-12-29",
		CreatedBy:      env.bobUserID,
		Items:          []ExpenseItemInput{{Description: "Tacos", Quantity: 1, AmountMinor: amountMinor}},
	})
	if err != nil {
		t.Fatalf("create itemized expense: %v", err)
	}
	token, err = env.s.GetOrCreateExpenseShareToken(ctx, detail.Expense.ID, false)
	if err != nil {
		t.Fatalf("share token: %v", err)
	}
	guest, _, _, err := env.s.GrantExpenseShareAccess(ctx, token, env.guestUserID, "", "Guest Dave")
	if err != nil {
		t.Fatalf("guest join: %v", err)
	}
	setGuestClaim(t, env, detail, guest.ID, true)
	return detail, token, guest.ID
}

func setGuestClaim(t *testing.T, env *itemizedTestEnv, detail *ItemizedExpenseDetail, guestID string, on bool) {
	t.Helper()
	if _, err := env.s.SetItemClaims(context.Background(), detail.Expense.ID, detail.Items[0].ID, env.ownerViewer(), SetItemClaimsInput{
		MemberID: guestID,
		On:       boolPtr(on),
	}); err != nil {
		t.Fatalf("set guest claim on=%v: %v", on, err)
	}
}

func pay(t *testing.T, env *itemizedTestEnv, expenseID, from, to string, amountMinor int64) *domain.Settlement {
	t.Helper()
	st, err := env.s.CreateSettlement(context.Background(), CreateSettlementInput{
		GroupID:       env.groupID,
		ExpenseID:     expenseID,
		FromMemberID:  from,
		ToMemberID:    to,
		Currency:      "USD",
		AmountMinor:   &amountMinor,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     env.guestUserID,
	})
	if err != nil {
		t.Fatalf("pay %d: %v", amountMinor, err)
	}
	return st
}

// assertViewerFigures checks the serialized preview, where a nil want means the key is absent.
func assertViewerFigures(t *testing.T, env *itemizedTestEnv, token, userID string, wantPayable, wantNet any) {
	t.Helper()
	preview, err := env.s.GetSharedExpensePreviewForUser(context.Background(), token, userID)
	if err != nil {
		t.Fatalf("shared preview: %v", err)
	}
	raw, err := json.Marshal(preview)
	if err != nil {
		t.Fatalf("marshal preview: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal preview: %v", err)
	}
	if got["viewer_payable_minor"] != wantPayable || got["viewer_net_minor"] != wantNet {
		t.Errorf("payable=%v net=%v, want payable=%v net=%v",
			got["viewer_payable_minor"], got["viewer_net_minor"], wantPayable, wantNet)
	}
}

// The guest already squared up with Alice, then ran up a bill with Kyle. Paying Alice again would
// only move the debt onto her.
func TestSharedPreview_NoSuggestionWhenPayerIsOwedNothing(t *testing.T) {
	env := setupItemizedTestEnv(t)
	_, token, guestID := sharedTacos(t, env, 3000)
	pay(t, env, "", guestID, env.aliceMemID, 3000)

	// The guest has since joined the whole group, so they can be on other expenses.
	if _, err := env.s.DB().Exec(`UPDATE group_members SET access_scope = 'group' WHERE id = ?`, guestID); err != nil {
		t.Fatalf("upgrade guest: %v", err)
	}
	if _, err := env.s.CreateExpense(context.Background(), &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Taxi",
		PaidCurrency:      "USD",
		PaidAmountMinor:   3000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 3000,
		PaidByMemberID:    env.kyleMemID,
		SplitType:         domain.SplitTypeExact,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-30",
		CreatedBy:         env.aliceUserID,
		Splits:            []domain.ExpenseSplit{{MemberID: guestID, ShareMinor: 3000}},
	}); err != nil {
		t.Fatalf("create taxi: %v", err)
	}

	assertViewerFigures(t, env, token, env.guestUserID, float64(0), float64(-3000))
	assertViewerFigures(t, env, token, "", nil, nil)
}

// The guest paid for tacos, then gave up the claim: no split is left, but the group owes them.
func TestSharedPreview_ReportsCreditWithoutSplit(t *testing.T) {
	env := setupItemizedTestEnv(t)
	detail, token, guestID := sharedTacos(t, env, 1000)
	pay(t, env, detail.Expense.ID, guestID, env.aliceMemID, 1000)
	assertViewerFigures(t, env, token, env.guestUserID, float64(0), float64(0))

	setGuestClaim(t, env, detail, guestID, false)
	assertViewerFigures(t, env, token, env.guestUserID, float64(0), float64(1000))
}

// Guest owes $10 on Alice's shared tacos and Kyle is also owed $10 on another bill.
// Paying Kyle via simplified settle-ups caps and then zeroes the viewer's payable on Alice's bill.
func TestR02_SharedExpensePreviewNetAwareViewerPayable(t *testing.T) {
	env := setupItemizedTestEnv(t)
	_, token, guestID := sharedTacos(t, env, 1000)
	if _, err := env.s.CreateExpense(context.Background(), &domain.Expense{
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
			{MemberID: env.joshMemID, ShareMinor: 1000},
		},
	}); err != nil {
		t.Fatalf("create drinks: %v", err)
	}

	assertViewerFigures(t, env, token, env.guestUserID, float64(1000), float64(-1000))
	pay(t, env, "", guestID, env.kyleMemID, 400)
	assertViewerFigures(t, env, token, env.guestUserID, float64(600), float64(-600))
	pay(t, env, "", guestID, env.kyleMemID, 600)
	assertViewerFigures(t, env, token, env.guestUserID, float64(0), float64(0))
}

func TestF08_SettlementAndVoidTouchExpenseUpdatedAt(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	detail, _, guestID := sharedTacos(t, env, 1000)
	oldTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	backdate := func() {
		if _, err := env.s.DB().ExecContext(ctx, `UPDATE expenses SET updated_at = ? WHERE id = ?`, formatStoreTime(oldTime), detail.Expense.ID); err != nil {
			t.Fatalf("backdate updated_at: %v", err)
		}
	}
	assertTouched := func(op string) {
		t.Helper()
		if exp, err := env.s.GetExpense(ctx, detail.Expense.ID, false); err != nil || !exp.UpdatedAt.After(oldTime) {
			t.Fatalf("%s did not touch updated_at: exp=%+v err=%v", op, exp, err)
		}
	}
	backdate()
	stl := pay(t, env, detail.Expense.ID, guestID, env.aliceMemID, 1000)
	assertTouched("CreateSettlement")
	backdate()
	if _, err := env.s.VoidSettlement(ctx, stl.ID); err != nil {
		t.Fatalf("VoidSettlement: %v", err)
	}
	assertTouched("VoidSettlement")
}

// latestChanges returns the payload of the newest history event and checks the hash chain.
func latestChanges(t *testing.T, env *itemizedTestEnv, expenseID, wantAction string) map[string]any {
	t.Helper()
	ctx := context.Background()
	page, err := env.s.GetExpenseHistoryPage(ctx, env.groupID, expenseID, env.aliceUserID, 50, 0, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Events) == 0 || page.Events[0].Action != wantAction {
		t.Fatalf("newest event = %+v, want action %s", page.Events, wantAction)
	}
	if ok, err := env.s.VerifyExpenseAuditChain(ctx, env.groupID, expenseID); err != nil || !ok {
		t.Fatalf("audit chain ok=%v err=%v", ok, err)
	}
	var changes map[string]any
	if err := json.Unmarshal(page.Events[0].Changes, &changes); err != nil {
		t.Fatalf("decode changes: %v", err)
	}
	return changes
}

func splitFigures(changes map[string]any) [3]any {
	return [3]any{changes["split_settled_before_minor"], changes["split_settled_after_minor"], changes["split_share_minor"]}
}

// A $20 bill Bob paid for becomes a 2,000 yen bill he pays 1,500 yen toward. The dollar payment no
// longer counts toward the split, so voiding it must not report yen totals under USD.
func TestVoidSettlement_OmitsSplitFiguresWhenPaymentNoLongerCounts(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	exp, err := env.s.CreateExpense(ctx, &domain.Expense{
		GroupID:           env.groupID,
		Title:             "Ramen",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    env.aliceMemID,
		SplitType:         domain.SplitTypeExact,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-30",
		CreatedBy:         env.aliceUserID,
		Splits:            []domain.ExpenseSplit{{MemberID: env.bobMemID, ShareMinor: 2000}},
	})
	if err != nil {
		t.Fatalf("create expense: %v", err)
	}

	dollars := pay(t, env, exp.ID, env.bobMemID, env.aliceMemID, 1500)
	if got, want := splitFigures(latestChanges(t, env, exp.ID, domain.AuditActionSplitSettled)), [3]any{0.0, 1500.0, 2000.0}; got != want {
		t.Errorf("payment split figures = %v, want %v", got, want)
	}

	exp.PaidCurrency, exp.SettleCurrency = "JPY", "JPY"
	if _, err := env.s.UpdateExpense(ctx, exp); err != nil {
		t.Fatalf("change currency: %v", err)
	}
	yenAmount := int64(1500)
	yen, err := env.s.CreateSettlement(ctx, CreateSettlementInput{
		GroupID:       env.groupID,
		ExpenseID:     exp.ID,
		FromMemberID:  env.bobMemID,
		AmountMinor:   &yenAmount,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     env.aliceUserID,
	})
	if err != nil {
		t.Fatalf("pay yen: %v", err)
	}

	if _, err := env.s.VoidSettlement(ctx, dollars.ID); err != nil {
		t.Fatalf("void dollars: %v", err)
	}
	changes := latestChanges(t, env, exp.ID, domain.AuditActionSettlementVoided)
	if changes["currency"] != "USD" || changes["amount_minor"] != 1500.0 {
		t.Errorf("voided payment = %v %v, want USD 1500", changes["currency"], changes["amount_minor"])
	}
	for _, key := range []string{"split_settled_before_minor", "split_settled_after_minor", "split_share_minor"} {
		if v, present := changes[key]; present {
			t.Errorf("%s = %v, want it left out", key, v)
		}
	}

	if _, err := env.s.VoidSettlement(ctx, yen.ID); err != nil {
		t.Fatalf("void yen: %v", err)
	}
	if got, want := splitFigures(latestChanges(t, env, exp.ID, domain.AuditActionSettlementVoided)), [3]any{1500.0, 0.0, 2000.0}; got != want {
		t.Errorf("counted void split figures = %v, want %v", got, want)
	}
}

// Payment events written before the split figures became optional always carried them, zeros
// included. They must keep verifying and reading back unchanged under newer events.
func TestAuditChain_VerifiesPaymentEventsWrittenBeforeOptionalSplitFigures(t *testing.T) {
	ctx := context.Background()
	env := setupItemizedTestEnv(t)
	detail, _, guestID := sharedTacos(t, env, 1000)
	const oldPayload = `{"settlement_id":"stl_old","from_member_id":"m1","from_member_name":"Bob","to_member_id":"m2","to_member_name":"Alice","amount_minor":500,"currency":"USD","payment_method":"cash","split_settled_before_minor":0,"split_settled_after_minor":0,"split_share_minor":0}`

	tx, err := env.s.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertAuditEventTx(ctx, tx, env.groupID, detail.Expense.ID, domain.AuditActor{UserID: env.aliceUserID},
		domain.AuditActionSettlementVoided, json.RawMessage(oldPayload), detail.Expense.CreatedAt); err != nil {
		t.Fatalf("insert old event: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got, want := splitFigures(latestChanges(t, env, detail.Expense.ID, domain.AuditActionSettlementVoided)), [3]any{0.0, 0.0, 0.0}; got != want {
		t.Errorf("old event split figures = %v, want %v", got, want)
	}

	pay(t, env, detail.Expense.ID, guestID, env.aliceMemID, 1000)
	latestChanges(t, env, detail.Expense.ID, domain.AuditActionSplitSettled)
}
