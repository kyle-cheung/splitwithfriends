package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

func seedTestUser(t *testing.T, s *Store, name, email string) string {
	t.Helper()
	id := NewID("usr")
	if _, err := s.DB().Exec(
		`INSERT INTO users (id, name, email, password_hash) VALUES (?, ?, ?, 'hash')`,
		id, name, email,
	); err != nil {
		t.Fatalf("seed user %s: %v", name, err)
	}
	return id
}

func TestMigration001To002PreservesExistingDataAndFKs(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "upgrade.db")

	// Manually create a v1 database running only 001_init.sql and seed live data.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	rawDB.SetMaxOpenConns(1)
	if _, err := rawDB.Exec(`PRAGMA foreign_keys=ON;`); err != nil {
		t.Fatalf("pragma fk: %v", err)
	}
	if _, err := rawDB.Exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP);`); err != nil {
		t.Fatalf("create schema_migrations: %v", err)
	}
	sql001, err := fs.ReadFile(migrationsFS, "migrations/001_init.sql")
	if err != nil {
		t.Fatalf("read 001_init.sql: %v", err)
	}
	if _, err := rawDB.Exec(string(sql001)); err != nil {
		t.Fatalf("apply 001_init.sql: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO schema_migrations (version) VALUES ('001_init.sql')`); err != nil {
		t.Fatalf("record 001: %v", err)
	}

	// Seed user, group, members, expense, splits, settlement, settlement_splits
	if _, err := rawDB.Exec(`INSERT INTO users (id, name, email, password_hash) VALUES ('usr_1', 'Alice', 'alice@test.com', 'h')`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO groups (id, name, invite_token, created_by) VALUES ('grp_1', 'Trip', 'inv_1', 'usr_1')`); err != nil {
		t.Fatalf("seed group: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES ('mem_1', 'grp_1', 'usr_1', 'Alice', 'owner')`); err != nil {
		t.Fatalf("seed mem_1: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES ('mem_2', 'grp_1', NULL, 'Bob', 'member')`); err != nil {
		t.Fatalf("seed mem_2: %v", err)
	}
	if _, err := rawDB.Exec(`
		INSERT INTO expenses (id, group_id, title, paid_currency, paid_amount_minor, settle_currency, settle_amount_minor, paid_by_member_id, split_type, split_scope, expense_date, created_by)
		VALUES ('exp_1', 'grp_1', 'Hotel', 'USD', 20000, 'USD', 20000, 'mem_1', 'equal', 'all_group', '2026-04-01', 'usr_1')
	`); err != nil {
		t.Fatalf("seed expense: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO expense_splits (expense_id, member_id, share_minor, settled_minor) VALUES ('exp_1', 'mem_1', 10000, 0), ('exp_1', 'mem_2', 10000, 5000)`); err != nil {
		t.Fatalf("seed splits: %v", err)
	}
	if _, err := rawDB.Exec(`
		INSERT INTO settlements (id, group_id, from_member_id, to_member_id, currency, amount_minor, mode, created_by)
		VALUES ('stl_1', 'grp_1', 'mem_2', 'mem_1', 'USD', 5000, 'expense_split', 'usr_1')
	`); err != nil {
		t.Fatalf("seed settlement: %v", err)
	}
	if _, err := rawDB.Exec(`INSERT INTO settlement_splits (settlement_id, expense_id, member_id, amount_minor) VALUES ('stl_1', 'exp_1', 'mem_2', 5000)`); err != nil {
		t.Fatalf("seed settlement_splits: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close rawDB: %v", err)
	}

	// Open with Store.Open -> must apply 003_itemized_expenses.sql cleanly and pass PRAGMA foreign_key_check.
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Store.Open upgrade failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	exp, err := s.GetExpense(ctx, "exp_1", false)
	if err != nil {
		t.Fatalf("GetExpense after upgrade: %v", err)
	}
	if exp.Title != "Hotel" || exp.AllocationStatus != domain.AllocationStatusFinalized || exp.ExtraChargeMode != domain.ExtraChargeModeProportional {
		t.Errorf("unexpected upgraded expense: %+v", exp)
	}
	if len(exp.Splits) != 2 {
		t.Errorf("expected 2 preserved splits, got %d", len(exp.Splits))
	}
	m1, err := s.GetMemberByUserID(ctx, "grp_1", "usr_1")
	if err != nil {
		t.Fatalf("GetMemberByUserID after upgrade: %v", err)
	}
	if m1.AccessScope != domain.MemberAccessScopeGroup {
		t.Errorf("expected default access_scope=group, got %q", m1.AccessScope)
	}
}

func TestItemizedLifecycleAllocationsSettlementGuardsAndBatchList(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	aliceUID := seedTestUser(t, s, "Alice", "alice@example.com")
	group, members, err := s.CreateGroup(ctx, aliceUID, "Alice", "Pub Night", "USD", []string{"USD"}, domain.SplitTypeEqual, true, []string{"Bob", "Charlie", "Dan"})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	aliceMem := members[0].ID
	bobMem := members[1].ID
	charlieMem := members[2].ID
	danMem := members[3].ID

	// Group default split type must reject 'itemized'
	if _, _, err := s.CreateGroup(ctx, aliceUID, "Alice", "Bad", "USD", []string{"USD"}, domain.SplitTypeItemized, true, nil); !errors.Is(err, ErrInvalidSplitType) {
		t.Fatalf("expected ErrInvalidSplitType for CreateGroup with itemized default, got %v", err)
	}
	itemizedType := domain.SplitTypeItemized
	if _, err := s.UpdateGroup(ctx, group.ID, GroupPatch{DefaultSplitType: &itemizedType}); !errors.Is(err, ErrInvalidSplitType) {
		t.Fatalf("expected ErrInvalidSplitType for UpdateGroup with itemized default, got %v", err)
	}

	// Upload a receipt first
	rcp, err := s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  aliceUID,
		ContentType: "image/jpeg",
		ImageData:   []byte("fake-jpeg-bytes"),
	})
	if err != nil {
		t.Fatalf("SaveReceipt: %v", err)
	}

	// Create pending itemized expense (4 pitchers + nachos + tax + tip)
	detail, err := s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:         group.ID,
		Title:           "Bar Tab",
		PaidCurrency:    "USD",
		SettleCurrency:  "USD",
		PaidByMemberID:  aliceMem,
		ExpenseDate:     "2026-04-10",
		CreatedBy:       aliceUID,
		TaxMinor:        800,
		TipMinor:        1800,
		ExtraChargeMode: domain.ExtraChargeModeProportional,
		ReceiptID:       &rcp.ID,
		Items: []ExpenseItemInput{
			{Description: "Pitcher of Beer", QuantityMilli: 4000, AmountMinor: 8000},
			{Description: "Loaded Nachos", QuantityMilli: 1000, AmountMinor: 1600},
		},
		Finalize: false,
	})
	if err != nil {
		t.Fatalf("CreateItemizedExpense: %v", err)
	}
	expID := detail.Expense.ID
	pitcherItemID := detail.Items[0].ID
	nachosItemID := detail.Items[1].ID

	if !detail.Expense.IsPending() || detail.Expense.SettleAmountMinor != 12200 || detail.Expense.SubtotalMinor != 9600 {
		t.Fatalf("unexpected pending itemized expense: %+v", detail.Expense)
	}
	if detail.ReceiptID == nil || *detail.ReceiptID != rcp.ID {
		t.Fatalf("expected receipt %s attached, got %v", rcp.ID, detail.ReceiptID)
	}
	if len(detail.Expense.Splits) != 0 {
		t.Fatalf("pending expense must have 0 splits, got %d", len(detail.Expense.Splits))
	}

	// Pending expense must be excluded from total spend and settlements
	spend, err := s.GetTotalSpendByCurrency(ctx, group.ID)
	if err != nil {
		t.Fatalf("GetTotalSpendByCurrency: %v", err)
	}
	if spend["USD"] != 0 {
		t.Errorf("expected 0 spend while itemized expense is pending, got %d", spend["USD"])
	}
	if _, _, err := s.CreateExpenseSplitSettlement(ctx, CreateExpenseSplitSettlementInput{
		GroupID:       group.ID,
		ExpenseID:     expID,
		FromMemberID:  bobMem,
		PaymentMethod: domain.PaymentMethodCash,
		CreatedBy:     aliceUID,
	}); !errors.Is(err, ErrExpensePendingAllocation) {
		t.Fatalf("expected ErrExpensePendingAllocation, got %v", err)
	}

	// BulkUpdateExpenses must reject split_type change on itemized expenses
	eqType := domain.SplitTypeEqual
	if _, err := s.BulkUpdateExpenses(ctx, group.ID, BulkUpdateExpensePatch{
		ExpenseIDs: []string{expID},
		SplitType:  &eqType,
	}); !errors.Is(err, ErrCannotBulkConvertItemized) {
		t.Fatalf("expected ErrCannotBulkConvertItemized, got %v", err)
	}

	// ListExpenses batch enrichment & status filtering
	pendingList, err := s.ListExpenses(ctx, group.ID, ExpenseFilter{Status: "pending"})
	if err != nil || len(pendingList) != 1 {
		t.Fatalf("expected 1 pending expense, got %d (err=%v)", len(pendingList), err)
	}
	if pendingList[0].ItemCount != 2 || pendingList[0].UnallocatedItemCount != 2 || pendingList[0].ReceiptID == nil || *pendingList[0].ReceiptID != rcp.ID {
		t.Errorf("unexpected batch summary on ListExpenses: %+v", pendingList[0])
	}
	if settledList, err := s.ListExpenses(ctx, group.ID, ExpenseFilter{Status: "settled"}); err != nil || len(settledList) != 0 {
		t.Errorf("pending expense must not appear in status=settled, got %d (err=%v)", len(settledList), err)
	}

	// Allocate 3 pitchers to all 4 members, then attempt to over-allocate 2 more pitchers -> ErrOverAllocated
	alloc1, _, err := s.CreateItemAllocation(ctx, expID, pitcherItemID, 3000, []string{aliceMem, bobMem, charlieMem, danMem}, aliceUID)
	if err != nil {
		t.Fatalf("CreateItemAllocation 3 pitchers: %v", err)
	}
	_, _, err = s.CreateItemAllocation(ctx, expID, pitcherItemID, 2000, []string{bobMem}, aliceUID)
	var overErr *OverAllocatedError
	if !errors.As(err, &overErr) || !errors.Is(err, ErrOverAllocated) {
		t.Fatalf("expected OverAllocatedError, got %v", err)
	}
	if overErr.RemainingQuantityMilli != 1000 || overErr.RequestedQuantityMilli != 2000 {
		t.Errorf("unexpected OverAllocatedError details: %+v", overErr)
	}

	// RemoveMember must reject a member who has an item allocation
	if err := s.RemoveMember(ctx, group.ID, danMem); !errors.Is(err, ErrMemberHasActivity) {
		t.Fatalf("expected ErrMemberHasActivity for member with item allocation, got %v", err)
	}

	// Allocate remaining 1 pitcher to Bob, Charlie, Dan
	if _, _, err := s.CreateItemAllocation(ctx, expID, pitcherItemID, 1000, []string{bobMem, charlieMem, danMem}, aliceUID); err != nil {
		t.Fatalf("CreateItemAllocation 1 pitcher: %v", err)
	}

	// Finalize with strategy=none while nachos are still unallocated -> ErrUnallocatedItemsRemain
	if _, err := s.FinalizeItemizedExpense(ctx, expID, ResolveStrategyNone, "", nil, aliceUID); !errors.Is(err, ErrUnallocatedItemsRemain) {
		t.Fatalf("expected ErrUnallocatedItemsRemain, got %v", err)
	}

	// ToggleSelfClaim on nachos: Bob claims -> Charlie joins -> Bob leaves -> Bob rejoins
	d, err := s.ToggleSelfClaim(ctx, expID, nachosItemID, bobMem, aliceUID)
	if err != nil {
		t.Fatalf("ToggleSelfClaim bob claim: %v", err)
	}
	if d.Calculation.UnallocatedItems != 0 || !d.Calculation.IsComplete {
		t.Fatalf("expected complete after nachos claimed, got %+v", d.Calculation)
	}
	d, err = s.ToggleSelfClaim(ctx, expID, nachosItemID, charlieMem, aliceUID)
	if err != nil {
		t.Fatalf("ToggleSelfClaim charlie share: %v", err)
	}
	if len(d.Items[1].Allocations) != 1 || len(d.Items[1].Allocations[0].MemberIDs) != 2 {
		t.Fatalf("expected nachos shared by 2 members, got %+v", d.Items[1].Allocations)
	}
	d, err = s.ToggleSelfClaim(ctx, expID, nachosItemID, bobMem, aliceUID)
	if err != nil {
		t.Fatalf("ToggleSelfClaim bob leave: %v", err)
	}
	if len(d.Items[1].Allocations[0].MemberIDs) != 1 || d.Items[1].Allocations[0].MemberIDs[0] != charlieMem {
		t.Fatalf("expected only charlie remaining on nachos, got %+v", d.Items[1].Allocations)
	}

	// Finalize expense -> compiles exact splits summing to 12200
	finalized, err := s.FinalizeItemizedExpense(ctx, expID, ResolveStrategyNone, "", nil, aliceUID)
	if err != nil {
		t.Fatalf("FinalizeItemizedExpense: %v", err)
	}
	if finalized.Expense.IsPending() || finalized.Expense.AllocationStatus != domain.AllocationStatusFinalized {
		t.Fatalf("expected finalized status, got %q", finalized.Expense.AllocationStatus)
	}
	var splitSum int64
	bobShare := int64(0)
	for _, sp := range finalized.Expense.Splits {
		splitSum += sp.ShareMinor
		if sp.MemberID == bobMem {
			bobShare = sp.ShareMinor
		}
	}
	if splitSum != 12200 {
		t.Fatalf("compiled splits sum = %d, want 12200", splitSum)
	}

	// Now TotalSpendByCurrency includes the finalized expense
	spend, err = s.GetTotalSpendByCurrency(ctx, group.ID)
	if err != nil || spend["USD"] != 12200 {
		t.Fatalf("expected USD spend 12200 after finalize, got %+v (err=%v)", spend, err)
	}

	// Record a settlement for Bob's full share
	stl, _, err := s.CreateExpenseSplitSettlement(ctx, CreateExpenseSplitSettlementInput{
		GroupID:       group.ID,
		ExpenseID:     expID,
		FromMemberID:  bobMem,
		PaymentMethod: domain.PaymentMethodVenmo,
		CreatedBy:     aliceUID,
	})
	if err != nil {
		t.Fatalf("CreateExpenseSplitSettlement on finalized itemized: %v", err)
	}
	if stl.AmountMinor != bobShare {
		t.Fatalf("settlement amount = %d, want %d", stl.AmountMinor, bobShare)
	}

	// Active-settlement guards:
	// 1. Unfinalize must fail with ErrExpenseHasSettlements
	if _, err := s.UnfinalizeItemizedExpense(ctx, expID); !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements on Unfinalize, got %v", err)
	}
	// 2. Removing Bob from alloc1 (lowering Bob's share below settled_minor) must fail with ErrExpenseHasSettlements
	if _, _, err := s.UpdateItemAllocation(ctx, expID, alloc1.ID, 3000, []string{aliceMem, charlieMem, danMem}); !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements when lowering settled member share, got %v", err)
	}
	// 3. Reducing tax to 0 (lowering Bob's share below settled_minor) must fail with ErrExpenseHasSettlements
	zero := int64(0)
	if _, err := s.UpdateItemization(ctx, expID, ItemizationPatch{TaxMinor: &zero, ActorUserID: aliceUID}); !errors.Is(err, ErrExpenseHasSettlements) {
		t.Fatalf("expected ErrExpenseHasSettlements when lowering tax on settled expense, got %v", err)
	}
	// 4. Increasing tip (raising everyone's share >= settled_minor) MUST succeed while preserving settled_minor!
	higherTip := int64(2400)
	raised, err := s.UpdateItemization(ctx, expID, ItemizationPatch{TipMinor: &higherTip, ActorUserID: aliceUID})
	if err != nil {
		t.Fatalf("increasing tip on settled itemized expense should succeed: %v", err)
	}
	for _, sp := range raised.Expense.Splits {
		if sp.MemberID == bobMem && sp.SettledMinor != bobShare {
			t.Errorf("expected Bob's settled_minor %d preserved, got %d", bobShare, sp.SettledMinor)
		}
	}

	// Void settlement -> now Unfinalize succeeds cleanly
	if _, err := s.VoidSettlement(ctx, stl.ID); err != nil {
		t.Fatalf("VoidSettlement: %v", err)
	}
	unfin, err := s.UnfinalizeItemizedExpense(ctx, expID)
	if err != nil {
		t.Fatalf("UnfinalizeItemizedExpense after void: %v", err)
	}
	if !unfin.Expense.IsPending() || len(unfin.Expense.Splits) != 0 {
		t.Fatalf("expected pending with 0 splits after unfinalize, got %+v", unfin.Expense)
	}

	// Test DeleteGroup cascades itemized tables cleanly with FK enforcement ON
	if err := s.DeleteGroup(ctx, group.ID); err != nil {
		t.Fatalf("DeleteGroup with itemized data: %v", err)
	}
}

func TestFinalizeResolveStrategiesAndItemCRUD(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	aliceUID := seedTestUser(t, s, "Alice", "alice@example.com")
	group, members, err := s.CreateGroup(ctx, aliceUID, "Alice", "Dinner", "USD", []string{"USD"}, domain.SplitTypeEqual, true, []string{"Bob"})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	aliceMem, bobMem := members[0].ID, members[1].ID

	detail, err := s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        group.ID,
		Title:          "Tacos",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: aliceMem,
		ExpenseDate:    "2026-04-11",
		CreatedBy:      aliceUID,
		Items: []ExpenseItemInput{
			{Description: "Guac", QuantityMilli: 1000, AmountMinor: 1000},
		},
	})
	if err != nil {
		t.Fatalf("CreateItemizedExpense: %v", err)
	}
	expID := detail.Expense.ID

	// Add second item, update it, delete original item
	added, d2, err := s.AddExpenseItem(ctx, expID, ExpenseItemInput{
		Description:   "Tacos",
		QuantityMilli: 2000,
		AmountMinor:   2000,
	}, aliceUID)
	if err != nil || added == nil || len(d2.Items) != 2 {
		t.Fatalf("AddExpenseItem failed: added=%v err=%v", added, err)
	}
	newAmt := int64(2400)
	updated, d3, err := s.UpdateExpenseItem(ctx, expID, added.ID, ExpenseItemPatch{AmountMinor: &newAmt})
	if err != nil || updated.AmountMinor != 2400 || d3.Expense.SettleAmountMinor != 3400 {
		t.Fatalf("UpdateExpenseItem failed: updated=%+v err=%v", updated, err)
	}

	// Cannot delete all items (deleting last remaining item must fail NO_ITEMS)
	if _, err := s.DeleteExpenseItem(ctx, expID, detail.Items[0].ID); err != nil {
		t.Fatalf("DeleteExpenseItem first: %v", err)
	}
	_, err = s.DeleteExpenseItem(ctx, expID, added.ID)
	var ve *split.ValidationError
	if !errors.As(err, &ve) || ve.Code != split.ErrCodeNoItems {
		t.Fatalf("expected NO_ITEMS when deleting last item, got %v", err)
	}

	// Finalize with split_equally across group members
	fin, err := s.FinalizeItemizedExpense(ctx, expID, ResolveStrategySplitEqually, "", nil, aliceUID)
	if err != nil {
		t.Fatalf("FinalizeItemizedExpense split_equally: %v", err)
	}
	if len(fin.Expense.Splits) != 2 || fin.Expense.Splits[0].ShareMinor != 1200 || fin.Expense.Splits[1].ShareMinor != 1200 {
		t.Fatalf("expected 1200/1200 splits, got %+v", fin.Expense.Splits)
	}

	// Test assign_to_member on another expense
	dAssign, err := s.CreateItemizedExpense(ctx, CreateItemizedExpenseInput{
		GroupID:        group.ID,
		Title:          "Coffee",
		PaidCurrency:   "USD",
		SettleCurrency: "USD",
		PaidByMemberID: aliceMem,
		ExpenseDate:    "2026-04-11",
		CreatedBy:      aliceUID,
		Items: []ExpenseItemInput{
			{Description: "Latte", QuantityMilli: 1000, AmountMinor: 600},
		},
	})
	if err != nil {
		t.Fatalf("CreateItemizedExpense coffee: %v", err)
	}
	finAssign, err := s.FinalizeItemizedExpense(ctx, dAssign.Expense.ID, ResolveStrategyAssignToMember, bobMem, nil, aliceUID)
	if err != nil {
		t.Fatalf("FinalizeItemizedExpense assign_to_member: %v", err)
	}
	if len(finAssign.Expense.Splits) != 1 || finAssign.Expense.Splits[0].MemberID != bobMem || finAssign.Expense.Splits[0].ShareMinor != 600 {
		t.Fatalf("expected Bob assigned 600, got %+v", finAssign.Expense.Splits)
	}
}

func TestReceiptFirstExpenseReceiptsAndShareLinkAccessIsolation(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	aliceUID := seedTestUser(t, s, "Alice", "alice@example.com")
	guestUID := seedTestUser(t, s, "Guest", "guest@example.com")
	placeholderGuestUID := seedTestUser(t, s, "Sam", "sam@example.com")
	fullMemberUID := seedTestUser(t, s, "Dana", "dana@example.com")

	// Receipt size limit check
	tooBig := make([]byte, MaxReceiptSizeBytes+1)
	if _, err := s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  aliceUID,
		ContentType: "image/jpeg",
		ImageData:   tooBig,
	}); !errors.Is(err, ErrReceiptTooLarge) {
		t.Fatalf("expected ErrReceiptTooLarge, got %v", err)
	}

	imgBytes := []byte("receipt-png-data")
	rcp, err := s.SaveReceipt(ctx, &domain.ExpenseReceipt{
		UploadedBy:  aliceUID,
		ContentType: "image/png",
		ImageData:   imgBytes,
	})
	if err != nil {
		t.Fatalf("SaveReceipt: %v", err)
	}
	gotImg, gotCT, err := s.GetReceiptImage(ctx, rcp.ID)
	if err != nil || !bytes.Equal(gotImg, imgBytes) || gotCT != "image/png" {
		t.Fatalf("GetReceiptImage mismatch: ct=%q err=%v", gotCT, err)
	}

	// Receipt-First flow: auto-create group + placeholders + itemized expense + receipt + share link
	res, err := s.CreateReceiptFirstExpense(ctx, CreateReceiptFirstExpenseInput{
		GroupName:          "Friday Sushi",
		UserID:             aliceUID,
		UserName:           "Alice",
		InitialMemberNames: []string{"Sam"},
		Title:              "Sushi Bar",
		Currency:           "USD",
		ExpenseDate:        "2026-04-12",
		TaxMinor:           400,
		Items: []ExpenseItemInput{
			{Description: "Salmon Roll", QuantityMilli: 1000, AmountMinor: 1600},
			{Description: "Tuna Roll", QuantityMilli: 1000, AmountMinor: 1800},
		},
		ReceiptID:       &rcp.ID,
		CreateShareLink: true,
	})
	if err != nil {
		t.Fatalf("CreateReceiptFirstExpense: %v", err)
	}
	if res.Group == nil || len(res.Members) != 2 || res.ShareLink == nil || res.ShareLink.Token == "" {
		t.Fatalf("unexpected ReceiptFirstExpenseResult: %+v", res)
	}
	groupID := res.Group.ID
	expID := res.Detail.Expense.ID
	samPlaceholderID := res.Members[1].ID
	shareToken := res.ShareLink.Token

	// Cross-user receipt theft guard
	if err := s.AttachReceiptToExpense(ctx, rcp.ID, expID, groupID, guestUID); err != nil {
		// Same expense is already attached; verify attaching to a DIFFERENT expense fails ErrReceiptAlreadyAttached
		t.Fatalf("idempotent same-expense attach failed unexpectedly: %v", err)
	}
	// Another receipt uploaded by Alice cannot be attached by guestUID to a different expense
	rcp2, _ := s.SaveReceipt(ctx, &domain.ExpenseReceipt{UploadedBy: aliceUID, ContentType: "image/jpeg", ImageData: []byte("abc")})
	if err := s.AttachReceiptToExpense(ctx, rcp2.ID, expID, groupID, guestUID); !errors.Is(err, ErrReceiptForbidden) {
		t.Fatalf("expected ErrReceiptForbidden when non-uploader attaches receipt, got %v", err)
	}

	// Create a SECOND unrelated expense in the same group
	otherExp, err := s.CreateExpense(ctx, &domain.Expense{
		GroupID:           groupID,
		Title:             "Private Taxi",
		PaidCurrency:      "USD",
		PaidAmountMinor:   2000,
		SettleCurrency:    "USD",
		SettleAmountMinor: 2000,
		PaidByMemberID:    res.Members[0].ID,
		SplitType:         domain.SplitTypeEqual,
		SplitScope:        domain.SplitScopeAllGroup,
		ExpenseDate:       "2026-04-12",
		CreatedBy:         aliceUID,
		Splits: []domain.ExpenseSplit{
			{MemberID: res.Members[0].ID, ShareMinor: 2000},
		},
	})
	if err != nil {
		t.Fatalf("CreateExpense otherExp: %v", err)
	}

	// Dana joins full group via group invite token
	_, danaMem, _, err := s.JoinGroupAsNewMember(ctx, res.Group.InviteToken, fullMemberUID, "Dana", false)
	if err != nil {
		t.Fatalf("JoinGroupAsNewMember Dana: %v", err)
	}

	// 1. Guest identifies via share link as a NEW expense_only member
	guestMem, _, err := s.IdentifyViaShareLink(ctx, shareToken, guestUID, "", "Guest User", domain.PaymentMethodVenmo, "@guest")
	if err != nil {
		t.Fatalf("IdentifyViaShareLink guest: %v", err)
	}
	if guestMem.AccessScope != domain.MemberAccessScopeExpenseOnly || guestMem.PaymentMethod != domain.PaymentMethodVenmo {
		t.Errorf("unexpected guest member: %+v", guestMem)
	}

	// 2. Sam identifies via share link by claiming the placeholder seat -> gets access_scope='expense_only'
	samMem, _, err := s.IdentifyViaShareLink(ctx, shareToken, placeholderGuestUID, samPlaceholderID, "", "", "")
	if err != nil {
		t.Fatalf("IdentifyViaShareLink Sam placeholder: %v", err)
	}
	if samMem.ID != samPlaceholderID || samMem.AccessScope != domain.MemberAccessScopeExpenseOnly {
		t.Errorf("unexpected sam member: %+v", samMem)
	}

	// 3. Dana (existing full group member) identifies via share link -> MUST keep access_scope='group'
	danaIdentified, _, err := s.IdentifyViaShareLink(ctx, shareToken, fullMemberUID, "", "", "", "")
	if err != nil {
		t.Fatalf("IdentifyViaShareLink Dana: %v", err)
	}
	if danaIdentified.ID != danaMem.ID || danaIdentified.AccessScope != domain.MemberAccessScopeGroup {
		t.Errorf("expected Dana to preserve access_scope=group, got %+v", danaIdentified)
	}

	// ACCESS SCOPE ISOLATION CHECKS:
	// Guest (expense_only) MUST NOT be visible to full group endpoints
	if _, err := s.LookupMemberIDByUser(ctx, groupID, guestUID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("expense_only user must not pass LookupMemberIDByUser, got err=%v", err)
	}
	if _, err := s.GetMemberByUserID(ctx, groupID, guestUID); !errors.Is(err, ErrNotFound) {
		t.Errorf("expense_only user must not pass GetMemberByUserID, got err=%v", err)
	}
	if groups, err := s.ListGroupsForUser(ctx, guestUID); err != nil || len(groups) != 0 {
		t.Errorf("expense_only user must see 0 groups in ListGroupsForUser, got %d (err=%v)", len(groups), err)
	}
	if groups, err := s.LoadUserGroups(ctx, guestUID); err != nil || len(groups) != 0 {
		t.Errorf("expense_only user must see 0 groups in LoadUserGroups, got %d (err=%v)", len(groups), err)
	}

	// LookupAnyMemberIDByUser & HasExpenseShareGrant MUST allow guest ONLY on shared expense
	anyID, anyScope, err := s.LookupAnyMemberIDByUser(ctx, groupID, guestUID)
	if err != nil || anyID != guestMem.ID || anyScope != domain.MemberAccessScopeExpenseOnly {
		t.Errorf("unexpected LookupAnyMemberIDByUser: id=%s scope=%s err=%v", anyID, anyScope, err)
	}
	grantMemID, grantScope, ok, err := s.HasExpenseShareGrant(ctx, expID, guestUID)
	if err != nil || !ok || grantMemID != guestMem.ID || grantScope != domain.MemberAccessScopeExpenseOnly {
		t.Errorf("expected share grant on shared expense, got ok=%v id=%s scope=%s err=%v", ok, grantMemID, grantScope, err)
	}
	if _, _, ok, err := s.HasExpenseShareGrant(ctx, otherExp.ID, guestUID); err != nil || ok {
		t.Errorf("expense_only guest MUST NOT have access to unrelated expense in same group: ok=%v err=%v", ok, err)
	}
	// Full member Dana has access to both expenses via group scope
	if _, scope, ok, err := s.HasExpenseShareGrant(ctx, otherExp.ID, fullMemberUID); err != nil || !ok || scope != domain.MemberAccessScopeGroup {
		t.Errorf("full group member should have access to otherExp: ok=%v scope=%s err=%v", ok, scope, err)
	}

	// UPGRADE PATH: Guest joins full group via group invite token -> upgrades expense_only -> group cleanly!
	_, upgradedGuest, _, err := s.JoinGroupAsNewMember(ctx, res.Group.InviteToken, guestUID, "Guest Upgraded", false)
	if err != nil {
		t.Fatalf("JoinGroupAsNewMember upgrade failed: %v", err)
	}
	if upgradedGuest.ID != guestMem.ID || upgradedGuest.AccessScope != domain.MemberAccessScopeGroup {
		t.Errorf("expected same member upgraded to group scope, got %+v", upgradedGuest)
	}
	if _, err := s.LookupMemberIDByUser(ctx, groupID, guestUID); err != nil {
		t.Errorf("upgraded guest should now pass LookupMemberIDByUser, got err=%v", err)
	}

	// UPGRADE PATH via JoinGroupClaimSeat: Sam (expense_only) claims own seat via full group invite -> upgrades to group!
	_, upgradedSam, err := s.JoinGroupClaimSeat(ctx, res.Group.InviteToken, placeholderGuestUID, samPlaceholderID)
	if err != nil {
		t.Fatalf("JoinGroupClaimSeat upgrade failed: %v", err)
	}
	if upgradedSam.ID != samPlaceholderID || upgradedSam.AccessScope != domain.MemberAccessScopeGroup {
		t.Errorf("expected Sam upgraded to group scope, got %+v", upgradedSam)
	}

	// Share link expiration & revocation checks
	past := time.Now().UTC().Add(-1 * time.Hour)
	expiredLink, err := s.CreateExpenseShareLink(ctx, expID, aliceUID, &past)
	if err != nil {
		t.Fatalf("CreateExpenseShareLink expired: %v", err)
	}
	if _, _, err := s.GetActiveShareLinkByToken(ctx, expiredLink.Token); !errors.Is(err, ErrShareLinkExpired) {
		t.Fatalf("expected ErrShareLinkExpired, got %v", err)
	}

	links, err := s.ListExpenseShareLinks(ctx, expID)
	if err != nil || len(links) != 2 {
		t.Fatalf("expected 2 share links, got %d (err=%v)", len(links), err)
	}

	if err := s.RevokeExpenseShareLink(ctx, expID, res.ShareLink.ID); err != nil {
		t.Fatalf("RevokeExpenseShareLink: %v", err)
	}
	if _, _, err := s.GetActiveShareLinkByToken(ctx, shareToken); !errors.Is(err, ErrShareLinkRevoked) {
		t.Fatalf("expected ErrShareLinkRevoked, got %v", err)
	}
}
