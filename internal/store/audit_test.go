package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

type auditFixture struct {
	st          *Store
	aliceUserID string
	bobUserID   string
	carolUserID string
	groupID     string
	inviteToken string
	aliceMemID  string
	bobMemID    string
}

func setupAuditFixture(t *testing.T) *auditFixture {
	t.Helper()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	aliceID := NewID("usr")
	bobID := NewID("usr")
	carolID := NewID("usr")
	for _, u := range []struct {
		id, name, email string
	}{
		{aliceID, "Alice", "alice@example.com"},
		{bobID, "Bob", "bob@example.com"},
		{carolID, "Carol", "carol@example.com"},
	} {
		if _, err := st.DB().ExecContext(
			ctx,
			`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, 'hashed')`,
			u.id, u.name, u.email,
		); err != nil {
			t.Fatalf("insert user %s: %v", u.name, err)
		}
	}

	grp, members, err := st.CreateGroup(ctx, CreateGroupInput{
		UserID:              aliceID,
		UserName:            "Alice",
		Name:                "Audit Trip",
		DefaultCurrency:     "USD",
		AvailableCurrencies: []string{"USD", "CAD"},
		DefaultSplitType:    domain.SplitTypeEqual,
		SimplifyDebts:       true,
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	_, bobMem, _, err := st.JoinGroupAsNewMember(ctx, grp.InviteToken, bobID, "Bob", false)
	if err != nil {
		t.Fatalf("join bob: %v", err)
	}

	return &auditFixture{
		st:          st,
		aliceUserID: aliceID,
		bobUserID:   bobID,
		carolUserID: carolID,
		groupID:     grp.ID,
		inviteToken: grp.InviteToken,
		aliceMemID:  members[0].ID,
		bobMemID:    bobMem.ID,
	}
}

func decodeChangesMap(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal audit changes %s: %v", string(raw), err)
	}
	return m
}

func TestExpenseAuditAllActionsAndDiffs(t *testing.T) {
	f := setupAuditFixture(t)
	ctx := context.Background()

	aliceCtx := WithAuditActor(ctx, domain.AuditActor{
		UserID:     f.aliceUserID,
		MemberID:   f.aliceMemID,
		Name:       "Alice",
		AuthMethod: "session",
	})
	bobBearerCtx := WithAuditActor(ctx, domain.AuditActor{
		UserID:     f.bobUserID,
		MemberID:   f.bobMemID,
		Name:       "Bob",
		AuthMethod: "bearer",
	})

	// 1. created
	exp1, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Dinner",
		PaidCurrency:      "USD",
		PaidAmountMinor:   12000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 12000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 6000},
			{MemberID: f.bobMemID, ShareMinor: 6000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense exp1: %v", err)
	}

	exp2, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Taxi",
		PaidCurrency:      "USD",
		PaidAmountMinor:   4000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 4000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-28",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 2000},
			{MemberID: f.bobMemID, ShareMinor: 2000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense exp2: %v", err)
	}

	events, total, err := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListExpenseAuditEvents after create: %v", err)
	}
	if total != 1 || len(events) != 1 {
		t.Fatalf("expected 1 created event, got total=%d len=%d", total, len(events))
	}
	evCreated := events[0]
	if evCreated.Action != domain.AuditActionCreated || evCreated.AuthMethod != "session" || evCreated.ActorName != "Alice" {
		t.Fatalf("unexpected created event metadata: %+v", evCreated)
	}
	createdMap := decodeChangesMap(t, evCreated.Changes)
	if createdMap["title"] != "Dinner" || int64(createdMap["paid_amount_minor"].(float64)) != 12000 ||
		createdMap["paid_by_member_name"] != "Alice" || int(createdMap["participant_count"].(float64)) != 2 {
		t.Fatalf("unexpected created changes payload: %v", createdMap)
	}

	// 2. updated (and no-op update produces zero new events)
	if _, err := f.st.UpdateExpense(bobBearerCtx, &domain.Expense{
		ID:                exp1.ID,
		GroupID:           f.groupID,
		Title:             "Dinner",
		PaidCurrency:      "USD",
		PaidAmountMinor:   12000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 12000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 6000},
			{MemberID: f.bobMemID, ShareMinor: 6000},
		},
	}); err != nil {
		t.Fatalf("no-op UpdateExpense: %v", err)
	}
	_, total, err = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if err != nil {
		t.Fatalf("list after no-op update: %v", err)
	}
	if total != 1 {
		t.Fatalf("expected no-op update to record 0 events (still 1), got %d", total)
	}

	// Actual update changing title, date, amount, and splits
	if _, err := f.st.UpdateExpense(bobBearerCtx, &domain.Expense{
		ID:                exp1.ID,
		GroupID:           f.groupID,
		Title:             "Sushi Dinner",
		PaidCurrency:      "USD",
		PaidAmountMinor:   15000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 15000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeExact,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-28",
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 9000},
			{MemberID: f.bobMemID, ShareMinor: 6000},
		},
	}); err != nil {
		t.Fatalf("actual UpdateExpense: %v", err)
	}
	events, total, err = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if err != nil || total != 2 {
		t.Fatalf("expected 2 events after update, got total=%d err=%v", total, err)
	}
	evUpdated := events[0]
	if evUpdated.Action != domain.AuditActionUpdated || evUpdated.AuthMethod != "bearer" || evUpdated.ActorName != "Bob" {
		t.Fatalf("unexpected updated event: %+v", evUpdated)
	}
	updMap := decodeChangesMap(t, evUpdated.Changes)
	if updMap["paid_by"] != nil || updMap["split_scope"] != nil {
		t.Fatalf("unchanged fields must be omitted, got %v", updMap)
	}
	if updMap["settle_currency"] != "USD" {
		t.Fatalf("expected settle_currency='USD' when splits changed, got %v", updMap["settle_currency"])
	}
	splitDiffs := updMap["splits"].([]any)
	// Only Alice's share changed (6000 -> 9000); Bob stayed 6000.
	if len(splitDiffs) != 1 {
		t.Fatalf("expected 1 split diff (Alice only), got %v", splitDiffs)
	}
	aliceDiff := splitDiffs[0].(map[string]any)
	if aliceDiff["member_id"] != f.aliceMemID || int64(aliceDiff["from_share_minor"].(float64)) != 6000 || int64(aliceDiff["to_share_minor"].(float64)) != 9000 {
		t.Fatalf("unexpected alice split diff: %v", aliceDiff)
	}

	// 3. bulk_updated (reset exp1 back to equal; exp2 is already equal -> exp2 unchanged so no no-op!)
	eq := domain.SplitTypeEqual
	if _, err := f.st.BulkUpdateExpenses(aliceCtx, f.groupID, BulkUpdateExpensePatch{
		ExpenseIDs: []string{exp1.ID, exp2.ID},
		SplitType:  &eq,
	}); err != nil {
		t.Fatalf("BulkUpdateExpenses: %v", err)
	}
	events1, total1, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if total1 != 3 || events1[0].Action != domain.AuditActionBulkUpdated {
		t.Fatalf("expected bulk_updated on exp1 (total=3), got total=%d top=%+v", total1, events1[0])
	}
	_, total2, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp2.ID, 50, 0)
	if total2 != 1 {
		t.Fatalf("expected unchanged exp2 to skip bulk_updated no-op (total=1), got %d", total2)
	}

	// 4. backfilled via invite_join (Carol joins with backfill=true)
	_, carolMem, backfilledJoin, err := f.st.JoinGroupAsNewMember(ctx, f.inviteToken, f.carolUserID, "Carol", true)
	if err != nil {
		t.Fatalf("JoinGroupAsNewMember backfill: %v", err)
	}
	if backfilledJoin != 2 {
		t.Fatalf("expected 2 backfilled expenses on join, got %d", backfilledJoin)
	}
	events1, total1, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if total1 != 4 || events1[0].Action != domain.AuditActionBackfilled || events1[0].ActorName != "Carol" {
		t.Fatalf("expected invite_join backfilled event by Carol, got total=%d top=%+v", total1, events1[0])
	}
	bfJoin := decodeChangesMap(t, events1[0].Changes)
	if bfJoin["source"] != "invite_join" || bfJoin["added_member_id"] != carolMem.ID || bfJoin["added_member_name"] != "Carol" {
		t.Fatalf("unexpected invite_join backfill changes: %v", bfJoin)
	}
	// Verify Carol's split diff has from_share_minor == nil
	foundCarolAdded := false
	for _, rawDiff := range bfJoin["splits"].([]any) {
		d := rawDiff.(map[string]any)
		if d["member_id"] == carolMem.ID {
			if d["from_share_minor"] != nil || int64(d["to_share_minor"].(float64)) != 5000 {
				t.Fatalf("expected Carol from=null to=5000, got %v", d)
			}
			foundCarolAdded = true
		}
	}
	if !foundCarolAdded {
		t.Fatalf("missing Carol added diff in backfill payload: %v", bfJoin)
	}

	// 5. backfilled via placeholder_add (Alice adds Dave with backfill=true)
	daveMem, backfilledPlaceholder, err := f.st.AddPlaceholderMemberWithBackfill(aliceCtx, f.groupID, "Dave", true)
	if err != nil {
		t.Fatalf("AddPlaceholderMemberWithBackfill: %v", err)
	}
	if backfilledPlaceholder != 2 {
		t.Fatalf("expected 2 backfilled expenses on placeholder add, got %d", backfilledPlaceholder)
	}
	events2, _, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp2.ID, 50, 0)
	if events2[0].Action != domain.AuditActionBackfilled || events2[0].ActorName != "Alice" {
		t.Fatalf("expected placeholder_add backfilled event by Alice, got %+v", events2[0])
	}
	bfPh := decodeChangesMap(t, events2[0].Changes)
	if bfPh["source"] != "placeholder_add" || bfPh["added_member_id"] != daveMem.ID || bfPh["added_member_name"] != "Dave" {
		t.Fatalf("unexpected placeholder_add backfill changes: %v", bfPh)
	}

	// 6. split_settled via expense_split (Bob partially settles exp1: 1000 of his 3750 share)
	partialAmt := int64(1000)
	note := "venmo part 1"
	stlSplit, _, err := f.st.CreateExpenseSplitSettlement(bobBearerCtx, CreateExpenseSplitSettlementInput{
		GroupID:       f.groupID,
		ExpenseID:     exp1.ID,
		FromMemberID:  f.bobMemID,
		AmountMinor:   &partialAmt,
		PaymentMethod: domain.PaymentMethodVenmo,
		Note:          &note,
		CreatedBy:     f.bobUserID,
	})
	if err != nil {
		t.Fatalf("CreateExpenseSplitSettlement: %v", err)
	}
	events1, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if events1[0].Action != domain.AuditActionSplitSettled || events1[0].AuthMethod != "bearer" || events1[0].ActorName != "Bob" {
		t.Fatalf("expected split_settled by Bob bearer, got %+v", events1[0])
	}
	ssMap := decodeChangesMap(t, events1[0].Changes)
	if ssMap["settlement_id"] != stlSplit.ID || ssMap["settlement_mode"] != "expense_split" ||
		int64(ssMap["amount_minor"].(float64)) != 1000 || int64(ssMap["settlement_total_minor"].(float64)) != 1000 ||
		int64(ssMap["split_settled_before_minor"].(float64)) != 0 || int64(ssMap["split_settled_after_minor"].(float64)) != 1000 ||
		int64(ssMap["split_share_minor"].(float64)) != 3750 || ssMap["is_fully_settled"] != false || ssMap["note"] != "venmo part 1" {
		t.Fatalf("unexpected expense_split split_settled changes: %v", ssMap)
	}

	// 7. split_settled via balance_total (Bob settles remaining balance to Alice across exp1 + exp2: 2750 + 1000 = 3750)
	stlBal, err := f.st.CreateBalanceSettlement(bobBearerCtx, CreateBalanceSettlementInput{
		GroupID:       f.groupID,
		FromMemberID:  f.bobMemID,
		ToMemberID:    f.aliceMemID,
		Currency:      "USD",
		AmountMinor:   3750,
		Mode:          domain.SettlementModeBalanceTotal,
		PaymentMethod: domain.PaymentMethodETransfer,
		CreatedBy:     f.bobUserID,
	})
	if err != nil {
		t.Fatalf("CreateBalanceSettlement: %v", err)
	}
	events1, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	events2, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp2.ID, 50, 0)
	balMap1 := decodeChangesMap(t, events1[0].Changes)
	balMap2 := decodeChangesMap(t, events2[0].Changes)
	if events1[0].Action != domain.AuditActionSplitSettled || balMap1["settlement_id"] != stlBal.ID ||
		balMap1["settlement_mode"] != "balance_total" || int64(balMap1["settlement_total_minor"].(float64)) != 3750 ||
		int64(balMap1["amount_minor"].(float64)) != 2750 || int64(balMap1["split_settled_before_minor"].(float64)) != 1000 ||
		int64(balMap1["split_settled_after_minor"].(float64)) != 3750 || balMap1["is_fully_settled"] != true {
		t.Fatalf("unexpected balance settlement audit on exp1: %v", balMap1)
	}
	if events2[0].Action != domain.AuditActionSplitSettled || balMap2["settlement_id"] != stlBal.ID ||
		int64(balMap2["settlement_total_minor"].(float64)) != 3750 || int64(balMap2["amount_minor"].(float64)) != 1000 ||
		int64(balMap2["split_settled_before_minor"].(float64)) != 0 || int64(balMap2["split_settled_after_minor"].(float64)) != 1000 ||
		balMap2["is_fully_settled"] != true {
		t.Fatalf("unexpected balance settlement audit on exp2: %v", balMap2)
	}

	// 8. settlement_voided: Alice (NOT Bob who created stlBal!) voids stlBal
	if _, err := f.st.VoidSettlement(aliceCtx, stlBal.ID); err != nil {
		t.Fatalf("VoidSettlement stlBal: %v", err)
	}
	events1, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	events2, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp2.ID, 50, 0)
	if events1[0].Action != domain.AuditActionSettlementVoided || events1[0].ActorName != "Alice" || events1[0].AuthMethod != "session" {
		t.Fatalf("expected voided event by Alice (not creator Bob), got %+v", events1[0])
	}
	if events1[0].ActorUserID == nil || *events1[0].ActorUserID != f.aliceUserID {
		t.Fatalf("expected actor_user_id=Alice, got %v", events1[0].ActorUserID)
	}
	vMap1 := decodeChangesMap(t, events1[0].Changes)
	if vMap1["settlement_id"] != stlBal.ID || int64(vMap1["split_settled_before_minor"].(float64)) != 3750 ||
		int64(vMap1["split_settled_after_minor"].(float64)) != 1000 || int64(vMap1["amount_minor"].(float64)) != 2750 {
		t.Fatalf("unexpected voided changes on exp1: %v", vMap1)
	}
	vMap2 := decodeChangesMap(t, events2[0].Changes)
	if events2[0].Action != domain.AuditActionSettlementVoided || int64(vMap2["split_settled_before_minor"].(float64)) != 1000 ||
		int64(vMap2["split_settled_after_minor"].(float64)) != 0 || int64(vMap2["amount_minor"].(float64)) != 1000 {
		t.Fatalf("unexpected voided changes on exp2: %v", vMap2)
	}

	// Void the remaining expense_split settlement so exp1 can be deleted
	if _, err := f.st.VoidSettlement(aliceCtx, stlSplit.ID); err != nil {
		t.Fatalf("VoidSettlement stlSplit: %v", err)
	}

	// 9. deleted (single -> bulk: false), restored, idempotent restore (no duplicate!)
	if err := f.st.SoftDeleteExpense(aliceCtx, exp1.ID); err != nil {
		t.Fatalf("SoftDeleteExpense: %v", err)
	}
	events1, totalAfterDel, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if events1[0].Action != domain.AuditActionDeleted {
		t.Fatalf("expected deleted event, got %+v", events1[0])
	}
	delMap := decodeChangesMap(t, events1[0].Changes)
	if delMap["bulk"] != false || delMap["title"] != "Sushi Dinner" || int64(delMap["settle_amount_minor"].(float64)) != 15000 {
		t.Fatalf("unexpected single delete changes: %v", delMap)
	}

	if _, err := f.st.RestoreExpense(bobBearerCtx, exp1.ID); err != nil {
		t.Fatalf("RestoreExpense: %v", err)
	}
	events1, totalAfterRestore, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if totalAfterRestore != totalAfterDel+1 || events1[0].Action != domain.AuditActionRestored || events1[0].ActorName != "Bob" {
		t.Fatalf("expected restored event by Bob, got total=%d top=%+v", totalAfterRestore, events1[0])
	}
	restMap := decodeChangesMap(t, events1[0].Changes)
	if restMap["title"] != "Sushi Dinner" || restMap["settle_currency"] != "USD" {
		t.Fatalf("unexpected restore changes: %v", restMap)
	}

	// Idempotent restore on active expense must NOT create a duplicate event
	if _, err := f.st.RestoreExpense(bobBearerCtx, exp1.ID); err != nil {
		t.Fatalf("second RestoreExpense: %v", err)
	}
	_, totalAfterSecondRestore, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp1.ID, 50, 0)
	if totalAfterSecondRestore != totalAfterRestore {
		t.Fatalf("expected idempotent restore to record 0 new events, got %d -> %d", totalAfterRestore, totalAfterSecondRestore)
	}

	// 10. bulk deleted (bulk: true)
	if deletedCount, err := f.st.BulkSoftDeleteExpenses(aliceCtx, f.groupID, []string{exp1.ID, exp2.ID}); err != nil || deletedCount != 2 {
		t.Fatalf("BulkSoftDeleteExpenses: count=%d err=%v", deletedCount, err)
	}
	events2, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp2.ID, 50, 0)
	if events2[0].Action != domain.AuditActionDeleted {
		t.Fatalf("expected deleted event on exp2, got %+v", events2[0])
	}
	bulkDelMap := decodeChangesMap(t, events2[0].Changes)
	if bulkDelMap["bulk"] != true || bulkDelMap["title"] != "Taxi" {
		t.Fatalf("unexpected bulk delete changes: %v", bulkDelMap)
	}
}

func TestExpenseAuditRollbackProducesZeroEvents(t *testing.T) {
	f := setupAuditFixture(t)
	ctx := context.Background()
	aliceCtx := WithAuditActor(ctx, domain.AuditActor{UserID: f.aliceUserID, MemberID: f.aliceMemID, Name: "Alice"})

	exp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Hotel",
		PaidCurrency:      "USD",
		PaidAmountMinor:   10000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 10000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 5000},
			{MemberID: f.bobMemID, ShareMinor: 5000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense: %v", err)
	}

	// Settle Bob's split partially (2000 of 5000)
	amt := int64(2000)
	if _, _, err := f.st.CreateExpenseSplitSettlement(aliceCtx, CreateExpenseSplitSettlementInput{
		GroupID:       f.groupID,
		ExpenseID:     exp.ID,
		FromMemberID:  f.bobMemID,
		AmountMinor:   &amt,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     f.aliceUserID,
	}); err != nil {
		t.Fatalf("CreateExpenseSplitSettlement: %v", err)
	}

	_, countBefore, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if countBefore != 2 {
		t.Fatalf("expected 2 events before failed mutations, got %d", countBefore)
	}

	// Failed update (changing payer on settled expense -> ErrExpenseHasSettlements)
	_, err = f.st.UpdateExpense(aliceCtx, &domain.Expense{
		ID:                exp.ID,
		GroupID:           f.groupID,
		Title:             "Hotel Updated",
		PaidCurrency:      "USD",
		PaidAmountMinor:   10000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 10000,
		PaidByMemberID:    f.bobMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		Splits:            exp.Splits,
	})
	if !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements on update, got %v", err)
	}

	// Failed soft delete (has active settlements)
	if err := f.st.SoftDeleteExpense(aliceCtx, exp.ID); !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements on delete, got %v", err)
	}

	// Failed balance settlement (overpayment)
	_, err = f.st.CreateBalanceSettlement(aliceCtx, CreateBalanceSettlementInput{
		GroupID:       f.groupID,
		FromMemberID:  f.bobMemID,
		ToMemberID:    f.aliceMemID,
		Currency:      "USD",
		AmountMinor:   999999,
		Mode:          domain.SettlementModeBalanceTotal,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     f.aliceUserID,
	})
	if !errors.Is(err, ErrOverpayment) {
		t.Fatalf("expected ErrOverpayment, got %v", err)
	}

	_, countAfter, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if countAfter != countBefore {
		t.Fatalf("expected rolled-back mutations to record 0 audit events, got %d -> %d", countBefore, countAfter)
	}
}

func TestExpenseAuditOrderingTieBreakAndMemberLifecycle(t *testing.T) {
	f := setupAuditFixture(t)
	ctx := context.Background()

	// Carol joins the group without backfill, so she has zero expense/split/settlement participation.
	_, carolMem, _, err := f.st.JoinGroupAsNewMember(ctx, f.inviteToken, f.carolUserID, "Carol", false)
	if err != nil {
		t.Fatalf("join Carol: %v", err)
	}

	aliceCtx := WithAuditActor(ctx, domain.AuditActor{UserID: f.aliceUserID, MemberID: f.aliceMemID, Name: "Alice"})
	carolCtx := WithAuditActor(ctx, domain.AuditActor{UserID: f.carolUserID, MemberID: carolMem.ID, Name: "Carol"})

	// Alice creates an expense with a future CreatedAt timestamp, then Carol edits twice at "now"
	// (backward clock step relative to CreatedAt) to verify strict monotonic seq DESC ordering.
	futureTS := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	exp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Lunch",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		CreatedAt:         futureTS,
		UpdatedAt:         futureTS,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 1000},
			{MemberID: f.bobMemID, ShareMinor: 1000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense: %v", err)
	}

	// Carol edits the expense twice within the same second (and with created_at earlier than futureTS).
	exp.Title = "Lunch Edit 1"
	if _, err := f.st.UpdateExpense(carolCtx, exp); err != nil {
		t.Fatalf("UpdateExpense 1: %v", err)
	}
	exp.Title = "Lunch Edit 2"
	if _, err := f.st.UpdateExpense(carolCtx, exp); err != nil {
		t.Fatalf("UpdateExpense 2: %v", err)
	}

	events, total, err := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if err != nil || total != 3 {
		t.Fatalf("expected 3 events, got total=%d err=%v", total, err)
	}
	if !(events[0].Seq > events[1].Seq && events[1].Seq > events[2].Seq) {
		t.Fatalf("expected strictly descending seq, got %d, %d, %d", events[0].Seq, events[1].Seq, events[2].Seq)
	}
	if events[0].Action != domain.AuditActionUpdated || decodeChangesMap(t, events[0].Changes)["title"].(map[string]any)["to"] != "Lunch Edit 2" {
		t.Fatalf("expected newest (Edit 2) first even with backward clock step, got %+v", events[0])
	}
	if events[1].Action != domain.AuditActionUpdated || decodeChangesMap(t, events[1].Changes)["title"].(map[string]any)["to"] != "Lunch Edit 1" {
		t.Fatalf("expected Edit 1 second, got %+v", events[1])
	}
	if events[2].Action != domain.AuditActionCreated {
		t.Fatalf("expected created last, got %+v", events[2])
	}

	// Live display-name update reflects in actor_name on subsequent reads.
	if _, err := f.st.UpdateMember(ctx, f.groupID, carolMem.ID, "Carol Renamed"); err != nil {
		t.Fatalf("UpdateMember Carol: %v", err)
	}
	events, _, err = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListExpenseAuditEvents after rename: %v", err)
	}
	if events[0].ActorName != "Carol Renamed" {
		t.Fatalf("expected live display_name 'Carol Renamed', got %q", events[0].ActorName)
	}

	// RemoveMember MUST succeed even though Carol audited/edited Alice's expense (ON DELETE SET NULL).
	if err := f.st.RemoveMember(ctx, f.groupID, carolMem.ID); err != nil {
		t.Fatalf("RemoveMember Carol should succeed (ON DELETE SET NULL), got: %v", err)
	}

	// Hash chain MUST remain valid even after RemoveMember clears actor_member_id via ON DELETE SET NULL.
	valid, err := f.st.VerifyExpenseAuditChain(ctx, f.groupID, exp.ID)
	if err != nil || !valid {
		t.Fatalf("expected audit chain valid after RemoveMember, got valid=%v err=%v", valid, err)
	}

	events, _, err = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListExpenseAuditEvents after RemoveMember: %v", err)
	}
	if events[0].ActorMemberID != nil {
		t.Fatalf("expected actor_member_id to be NULL after RemoveMember, got %v", *events[0].ActorMemberID)
	}
	var snapshot string
	if err := f.st.DB().QueryRowContext(ctx, `SELECT actor_name_snapshot FROM expense_audit_events WHERE id = ?`, events[0].ID).Scan(&snapshot); err != nil {
		t.Fatalf("query actor_name_snapshot: %v", err)
	}
	if snapshot != "Carol" {
		t.Fatalf("expected preserved actor_name_snapshot='Carol', got %q", snapshot)
	}

	// Even if Carol's user account is also deleted (ON DELETE SET NULL), snapshot is returned as actor_name!
	if _, err := f.st.DB().ExecContext(ctx, `DELETE FROM users WHERE id = ?`, f.carolUserID); err != nil {
		t.Fatalf("delete Carol user: %v", err)
	}
	events, _, err = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListExpenseAuditEvents after deleting user: %v", err)
	}
	if events[0].ActorUserID != nil || events[0].ActorMemberID != nil {
		t.Fatalf("expected both actor FKs NULL, got user=%v member=%v", events[0].ActorUserID, events[0].ActorMemberID)
	}
	if events[0].ActorName != "Carol" {
		t.Fatalf("expected snapshot fallback 'Carol', got %q", events[0].ActorName)
	}
	valid, err = f.st.VerifyExpenseAuditChain(ctx, f.groupID, exp.ID)
	if err != nil || !valid {
		t.Fatalf("expected audit chain valid after user deletion, got valid=%v err=%v", valid, err)
	}

	// DeleteGroup cascades cleanly without FK violations.
	if err := f.st.DeleteGroup(ctx, f.groupID); err != nil {
		t.Fatalf("DeleteGroup with audit events failed: %v", err)
	}
	var remaining int
	if err := f.st.DB().QueryRowContext(ctx, `SELECT COUNT(1) FROM expense_audit_events WHERE group_id = ?`, f.groupID).Scan(&remaining); err != nil {
		t.Fatalf("count remaining audit events: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 remaining audit events after DeleteGroup, got %d", remaining)
	}
}

func TestExpenseAuditRemovedMemberAliasNeverLeaksUserName(t *testing.T) {
	f := setupAuditFixture(t)
	ctx := context.Background()

	// Register Jane Smith with distinct account name vs group alias "Mom".
	janeUserID := NewID("usr")
	if _, err := f.st.DB().ExecContext(
		ctx,
		`INSERT INTO users (id, name, email, password_hash) VALUES (?, 'Jane Smith', 'jane@example.com', 'hashed')`,
		janeUserID,
	); err != nil {
		t.Fatalf("insert Jane Smith: %v", err)
	}

	_, momMem, _, err := f.st.JoinGroupAsNewMember(ctx, f.inviteToken, janeUserID, "Mom", false)
	if err != nil {
		t.Fatalf("join Mom: %v", err)
	}

	aliceCtx := WithAuditActor(ctx, domain.AuditActor{UserID: f.aliceUserID, MemberID: f.aliceMemID, Name: "Alice"})
	momCtx := WithAuditActor(ctx, domain.AuditActor{UserID: janeUserID, MemberID: momMem.ID})

	exp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Groceries",
		PaidCurrency:      "USD",
		PaidAmountMinor:   5000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 5000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeSelectedMembers,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 2500},
			{MemberID: f.bobMemID, ShareMinor: 2500},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense: %v", err)
	}

	// Mom edits the expense (snapshot MUST capture "Mom", not "Jane Smith").
	exp.Title = "Organic Groceries"
	if _, err := f.st.UpdateExpense(momCtx, exp); err != nil {
		t.Fatalf("UpdateExpense by Mom: %v", err)
	}

	events, _, err := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if err != nil || events[0].ActorName != "Mom" {
		t.Fatalf("expected actor_name='Mom', got %q err=%v", events[0].ActorName, err)
	}

	// Rename member to "Mommy" -> live alias updates.
	if _, err := f.st.UpdateMember(ctx, f.groupID, momMem.ID, "Mommy"); err != nil {
		t.Fatalf("UpdateMember: %v", err)
	}
	events, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if events[0].ActorName != "Mommy" {
		t.Fatalf("expected live actor_name='Mommy', got %q", events[0].ActorName)
	}

	// Remove member -> actor_member_id becomes NULL; MUST fall back to snapshot "Mom" and NEVER leak "Jane Smith"!
	if err := f.st.RemoveMember(ctx, f.groupID, momMem.ID); err != nil {
		t.Fatalf("RemoveMember Mom: %v", err)
	}
	events, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if events[0].ActorMemberID != nil {
		t.Fatalf("expected nil actor_member_id after removal, got %v", *events[0].ActorMemberID)
	}
	if events[0].ActorName != "Mom" {
		t.Fatalf("expected removed member alias 'Mom' (never 'Jane Smith'), got %q", events[0].ActorName)
	}

	// Rejoin group under a new seat ("Jane") -> historical event still shows "Mom", new edit shows "Jane".
	_, newJaneMem, _, err := f.st.JoinGroupAsNewMember(ctx, f.inviteToken, janeUserID, "Jane", false)
	if err != nil {
		t.Fatalf("rejoin Jane: %v", err)
	}
	rejoinedCtx := WithAuditActor(ctx, domain.AuditActor{UserID: janeUserID, MemberID: newJaneMem.ID})
	exp.Title = "Farmers Market"
	if _, err := f.st.UpdateExpense(rejoinedCtx, exp); err != nil {
		t.Fatalf("UpdateExpense after rejoin: %v", err)
	}

	events, _, _ = f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if events[0].ActorName != "Jane" {
		t.Fatalf("expected new event actor_name='Jane', got %q", events[0].ActorName)
	}
	if events[1].ActorName != "Mom" {
		t.Fatalf("expected prior removed-seat event to remain 'Mom', got %q", events[1].ActorName)
	}
}

func TestExpenseAuditImmutabilityTriggerAndHashChainTamperDetection(t *testing.T) {
	f := setupAuditFixture(t)
	ctx := context.Background()
	aliceCtx := WithAuditActor(ctx, domain.AuditActor{UserID: f.aliceUserID, MemberID: f.aliceMemID, Name: "Alice"})

	exp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Flight",
		PaidCurrency:      "USD",
		PaidAmountMinor:   30000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 30000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 15000},
			{MemberID: f.bobMemID, ShareMinor: 15000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense: %v", err)
	}
	exp.Title = "Flight Edit 1"
	if _, err := f.st.UpdateExpense(aliceCtx, exp); err != nil {
		t.Fatalf("UpdateExpense 1: %v", err)
	}
	exp.Title = "Flight Edit 2"
	if _, err := f.st.UpdateExpense(aliceCtx, exp); err != nil {
		t.Fatalf("UpdateExpense 2: %v", err)
	}

	valid, err := f.st.VerifyExpenseAuditChain(ctx, f.groupID, exp.ID)
	if err != nil || !valid {
		t.Fatalf("expected authentic chain valid=true, got valid=%v err=%v", valid, err)
	}

	events, _, err := f.st.ListExpenseAuditEvents(ctx, f.groupID, exp.ID, 50, 0)
	if err != nil || len(events) != 3 {
		t.Fatalf("expected 3 events, got %d err=%v", len(events), err)
	}

	// Direct UPDATE on immutable fields MUST abort via trg_expense_audit_events_no_update.
	for _, stmt := range []struct {
		name string
		sql  string
		arg  any
	}{
		{"changes_json", `UPDATE expense_audit_events SET changes_json = '{}' WHERE id = ?`, events[0].ID},
		{"action", `UPDATE expense_audit_events SET action = 'created' WHERE id = ?`, events[0].ID},
		{"actor_name_snapshot", `UPDATE expense_audit_events SET actor_name_snapshot = 'Mallory' WHERE id = ?`, events[0].ID},
		{"created_at", `UPDATE expense_audit_events SET created_at = '2020-01-01T00:00:00Z' WHERE id = ?`, events[0].ID},
		{"event_hash", `UPDATE expense_audit_events SET event_hash = 'deadbeef' WHERE id = ?`, events[0].ID},
	} {
		if _, err := f.st.DB().ExecContext(ctx, stmt.sql, stmt.arg); err == nil {
			t.Fatalf("expected immutability trigger to reject UPDATE of %s", stmt.name)
		}
	}

	// Deleting a middle row breaks the prev_hash linkage -> VerifyExpenseAuditChain returns false.
	middleEventID := events[1].ID
	if _, err := f.st.DB().ExecContext(ctx, `DELETE FROM expense_audit_events WHERE id = ?`, middleEventID); err != nil {
		t.Fatalf("delete middle event: %v", err)
	}
	valid, err = f.st.VerifyExpenseAuditChain(ctx, f.groupID, exp.ID)
	if err != nil {
		t.Fatalf("VerifyExpenseAuditChain after middle deletion: %v", err)
	}
	if valid {
		t.Fatalf("expected VerifyExpenseAuditChain=false after deleting middle event")
	}

	// Create a second expense, drop the trigger to simulate offline DB tampering, corrupt changes_json,
	// and verify VerifyExpenseAuditChain catches the hash mismatch.
	exp2, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Train",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 1000},
			{MemberID: f.bobMemID, ShareMinor: 1000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense exp2: %v", err)
	}
	if _, err := f.st.DB().ExecContext(ctx, `DROP TRIGGER trg_expense_audit_events_no_update`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if _, err := f.st.DB().ExecContext(ctx, `UPDATE expense_audit_events SET changes_json = '{"title":"Tampered"}' WHERE expense_id = ?`, exp2.ID); err != nil {
		t.Fatalf("corrupt changes_json: %v", err)
	}
	valid, err = f.st.VerifyExpenseAuditChain(ctx, f.groupID, exp2.ID)
	if err != nil {
		t.Fatalf("VerifyExpenseAuditChain after corruption: %v", err)
	}
	if valid {
		t.Fatalf("expected VerifyExpenseAuditChain=false after corrupting changes_json")
	}
}

func TestExpenseAuditFXAndPercentageInputDiffsAndBulkRollback(t *testing.T) {
	f := setupAuditFixture(t)
	ctx := context.Background()
	aliceCtx := WithAuditActor(ctx, domain.AuditActor{UserID: f.aliceUserID, MemberID: f.aliceMemID, Name: "Alice"})

	// 1. FX expense creation & FX-only update (fx_source + fx_rate_micros change without changing amounts).
	fxManual := domain.FXSourceManual
	fxAuto := domain.FXSourceAuto
	rate1 := int64(740000)
	rate2 := int64(755000)
	in60 := int64(6000)
	in40 := int64(4000)

	fxExp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Montreal Coffee",
		PaidCurrency:      "CAD",
		PaidAmountMinor:   1000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 740,
		FXSource:          &fxManual,
		FXRateMicros:      &rate1,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypePercentage,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 444, InputValueMinor: &in60},
			{MemberID: f.bobMemID, ShareMinor: 296, InputValueMinor: &in40},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense fxExp: %v", err)
	}

	events, _, err := f.st.ListExpenseAuditEvents(ctx, f.groupID, fxExp.ID, 50, 0)
	if err != nil || len(events) != 1 {
		t.Fatalf("expected 1 created event, got %d err=%v", len(events), err)
	}
	createdMap := decodeChangesMap(t, events[0].Changes)
	if createdMap["fx_source"] != "manual" || int64(createdMap["fx_rate_micros"].(float64)) != 740000 {
		t.Fatalf("expected created snapshot to include fx_source & fx_rate_micros, got %v", createdMap)
	}
	createdSplits := createdMap["splits"].([]any)
	firstSplit := createdSplits[0].(map[string]any)
	if firstSplit["input_value"] == nil || int64(firstSplit["input_value"].(float64)) != 6000 {
		t.Fatalf("expected created split to include input_value=6000, got %v", firstSplit)
	}

	// Update ONLY fx_source and fx_rate_micros (amounts unchanged) -> must emit updated event with is_fx: true!
	fxExp.FXSource = &fxAuto
	fxExp.FXRateMicros = &rate2
	if _, err := f.st.UpdateExpense(aliceCtx, fxExp); err != nil {
		t.Fatalf("FX-only UpdateExpense: %v", err)
	}
	events, total, err := f.st.ListExpenseAuditEvents(ctx, f.groupID, fxExp.ID, 50, 0)
	if err != nil || total != 2 {
		t.Fatalf("expected FX-only update to emit audit event (total=2), got total=%d err=%v", total, err)
	}
	fxUpd := decodeChangesMap(t, events[0].Changes)
	if fxUpd["is_fx"] != true {
		t.Fatalf("expected is_fx=true on FX update, got %v", fxUpd)
	}
	fxSrcDiff := fxUpd["fx_source"].(map[string]any)
	fxRateDiff := fxUpd["fx_rate_micros"].(map[string]any)
	if fxSrcDiff["from"] != "manual" || fxSrcDiff["to"] != "auto" ||
		int64(fxRateDiff["from"].(float64)) != 740000 || int64(fxRateDiff["to"].(float64)) != 755000 {
		t.Fatalf("unexpected FX diff payload: %v", fxUpd)
	}

	// 2. Percentage-input-only update (60/40 -> 61/39 on a 2-cent expense where shares remain 1c / 1c).
	in61 := int64(6100)
	in39 := int64(3900)
	pctExp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Tiny Fee",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypePercentage,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 1, InputValueMinor: &in60},
			{MemberID: f.bobMemID, ShareMinor: 1, InputValueMinor: &in40},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense pctExp: %v", err)
	}

	pctExp.Splits = []domain.ExpenseSplit{
		{MemberID: f.aliceMemID, ShareMinor: 1, InputValueMinor: &in61},
		{MemberID: f.bobMemID, ShareMinor: 1, InputValueMinor: &in39},
	}
	if _, err := f.st.UpdateExpense(aliceCtx, pctExp); err != nil {
		t.Fatalf("percentage-input-only UpdateExpense: %v", err)
	}

	events, total, err = f.st.ListExpenseAuditEvents(ctx, f.groupID, pctExp.ID, 50, 0)
	if err != nil || total != 2 {
		t.Fatalf("expected percentage-input-only update to emit audit event (total=2), got total=%d err=%v", total, err)
	}
	pctUpd := decodeChangesMap(t, events[0].Changes)
	if pctUpd["split_type_current"] != "percentage" {
		t.Fatalf("expected split_type_current='percentage', got %v", pctUpd)
	}
	pctDiffs := pctUpd["splits"].([]any)
	if len(pctDiffs) != 2 {
		t.Fatalf("expected 2 split input diffs, got %v", pctDiffs)
	}
	alicePct := pctDiffs[0].(map[string]any)
	if int64(alicePct["from_input_value"].(float64)) != 6000 || int64(alicePct["to_input_value"].(float64)) != 6100 {
		t.Fatalf("unexpected Alice percentage input diff: %v", alicePct)
	}

	// 3. Bulk update failure on 2nd expense rolls back BOTH 1st expense mutation AND its audit event.
	unsettledExp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Unsettled Coffee",
		PaidCurrency:      "USD",
		PaidAmountMinor:   1000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 1000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 500},
			{MemberID: f.bobMemID, ShareMinor: 500},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense unsettledExp: %v", err)
	}
	settledExp, err := f.st.CreateExpense(aliceCtx, &domain.Expense{
		GroupID:           f.groupID,
		Title:             "Settled Coffee",
		PaidCurrency:      "USD",
		PaidAmountMinor:   1000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 1000,
		PaidByMemberID:    f.aliceMemID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-12-27",
		CreatedBy:         f.aliceUserID,
		Splits: []domain.ExpenseSplit{
			{MemberID: f.aliceMemID, ShareMinor: 500},
			{MemberID: f.bobMemID, ShareMinor: 500},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense settledExp: %v", err)
	}
	if _, _, err := f.st.CreateExpenseSplitSettlement(aliceCtx, CreateExpenseSplitSettlementInput{
		GroupID:       f.groupID,
		ExpenseID:     settledExp.ID,
		FromMemberID:  f.bobMemID,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     f.aliceUserID,
	}); err != nil {
		t.Fatalf("settle settledExp: %v", err)
	}

	bobPayer := f.bobMemID
	_, err = f.st.BulkUpdateExpenses(aliceCtx, f.groupID, BulkUpdateExpensePatch{
		ExpenseIDs:     []string{unsettledExp.ID, settledExp.ID},
		PaidByMemberID: &bobPayer,
	})
	if !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements on bulk update, got %v", err)
	}

	reloaded, err := f.st.GetExpense(ctx, unsettledExp.ID, false)
	if err != nil {
		t.Fatalf("reload unsettledExp: %v", err)
	}
	if reloaded.PaidByMemberID != f.aliceMemID {
		t.Fatalf("expected 1st expense payer rollback to Alice, got %s", reloaded.PaidByMemberID)
	}
	_, totalUnsettled, _ := f.st.ListExpenseAuditEvents(ctx, f.groupID, unsettledExp.ID, 50, 0)
	if totalUnsettled != 1 {
		t.Fatalf("expected 1st expense audit event to roll back (total=1), got %d", totalUnsettled)
	}
}
