package api

import (
	"encoding/json"
	"math"
	"net/http"
	"sync"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

func TestIntegrity_RejectOverpaymentAndAlreadySettledOnBalanceSettlements(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "venmo", "@alice", auth.AllScopes)
	bob, bobTok := env.createUserWithToken(t, "Bob", "bob@example.com", "venmo", "@bob", auth.AllScopes)
	carol, carolTok := env.createUserWithToken(t, "Carol", "carol@example.com", "venmo", "@carol", auth.AllScopes)

	groupID := env.seedGroupWithCurrencies(t, "Overpay Group", "USD", []string{"USD", "CAD"}, alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	bobMem := env.seedMember(t, groupID, &bob.ID, "Bob", "member")
	carolMem := env.seedMember(t, groupID, &carol.ID, "Carol", "member")

	// Alice pays $50 exclusively for Bob; Bob pays $50 exclusively for Carol.
	// Direct transfers: Bob->Alice $50, Carol->Bob $50.
	// Simplified transfer: Carol->Alice $50.
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Dinner",
		"paid_currency":     "USD",
		"paid_amount_minor": 5000,
		"paid_by_member_id": aliceMem,
		"split_type":        "exact",
		"splits":            []map[string]any{{"member_id": bobMem, "share_minor": 5000}},
	}, authHeaders(aliceTok))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create dinner failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Tickets",
		"paid_currency":     "USD",
		"paid_amount_minor": 5000,
		"paid_by_member_id": bobMem,
		"split_type":        "exact",
		"splits":            []map[string]any{{"member_id": carolMem, "share_minor": 5000}},
	}, authHeaders(bobTok))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create tickets failed: %d %s", rec.Code, rec.Body.String())
	}

	// 1. Overpayment on suggested transfer Carol->Alice (5001 > 5000) -> 409 OVERPAYMENT.
	overRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": carolMem,
		"to_member_id":   aliceMem,
		"currency":       "USD",
		"amount_minor":   5001,
		"payment_method": "venmo",
	}, authHeaders(carolTok))
	if overRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 OVERPAYMENT, got %d: %s", overRec.Code, overRec.Body.String())
	}
	overErr := decodeErrorEnvelope(t, overRec)
	if overErr.Error.Code != "OVERPAYMENT" {
		t.Fatalf("expected code OVERPAYMENT, got %+v", overErr)
	}
	if overErr.Error.Details["max_allowed_minor"] != float64(5000) || overErr.Error.Details["requested_minor"] != float64(5001) {
		t.Fatalf("unexpected OVERPAYMENT details: %+v", overErr.Error.Details)
	}

	// 2. Bob is owed as much as he owes, so he has nothing to settle up -> 409 ALREADY_SETTLED.
	bobRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": bobMem,
		"to_member_id":   aliceMem,
		"currency":       "USD",
		"amount_minor":   5000,
		"payment_method": "cash",
	}, authHeaders(bobTok))
	if bobRec.Code != http.StatusConflict || decodeErrorEnvelope(t, bobRec).Error.Code != "ALREADY_SETTLED" {
		t.Fatalf("expected 409 ALREADY_SETTLED for a member who is square, got %d: %s", bobRec.Code, bobRec.Body.String())
	}

	// 3. Reversed direction Alice->Carol (owes nothing) -> 409 ALREADY_SETTLED.
	revRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": aliceMem,
		"to_member_id":   carolMem,
		"currency":       "USD",
		"amount_minor":   100,
		"payment_method": "cash",
	}, authHeaders(aliceTok))
	if revRec.Code != http.StatusConflict || decodeErrorEnvelope(t, revRec).Error.Code != "ALREADY_SETTLED" {
		t.Fatalf("expected 409 ALREADY_SETTLED on reversed direction, got %d: %s", revRec.Code, revRec.Body.String())
	}

	// 4. Currency with no debt (CAD) -> 409 ALREADY_SETTLED.
	cadRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": carolMem,
		"to_member_id":   aliceMem,
		"currency":       "CAD",
		"amount_minor":   100,
		"payment_method": "cash",
	}, authHeaders(carolTok))
	if cadRec.Code != http.StatusConflict || decodeErrorEnvelope(t, cadRec).Error.Code != "ALREADY_SETTLED" {
		t.Fatalf("expected 409 ALREADY_SETTLED for currency with no balance, got %d: %s", cadRec.Code, cadRec.Body.String())
	}

	// 5. Settle the exact $50 Carol->Alice -> 201 Created, then repeat -> 409 ALREADY_SETTLED.
	okRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": carolMem,
		"to_member_id":   aliceMem,
		"currency":       "USD",
		"amount_minor":   5000,
		"payment_method": "venmo",
	}, authHeaders(carolTok))
	if okRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for exact settlement, got %d: %s", okRec.Code, okRec.Body.String())
	}

	repeatRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": carolMem,
		"to_member_id":   aliceMem,
		"currency":       "USD",
		"amount_minor":   100,
		"payment_method": "venmo",
	}, authHeaders(carolTok))
	if repeatRec.Code != http.StatusConflict || decodeErrorEnvelope(t, repeatRec).Error.Code != "ALREADY_SETTLED" {
		t.Fatalf("expected 409 ALREADY_SETTLED after full settlement, got %d: %s", repeatRec.Code, repeatRec.Body.String())
	}
}

func TestIntegrity_ChainSettleUpClearsBalancesAndSearch(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "venmo", "@alice", auth.AllScopes)
	bob, bobTok := env.createUserWithToken(t, "Bob", "bob@example.com", "venmo", "@bob", auth.AllScopes)
	carol, carolTok := env.createUserWithToken(t, "Carol", "carol@example.com", "venmo", "@carol", auth.AllScopes)

	// Chain: A (Alice) owes B (Bob) $100, B owes C (Carol) $100.
	groupID := env.seedGroup(t, "Simplify Chain", "USD", alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	bobMem := env.seedMember(t, groupID, &bob.ID, "Bob", "member")
	carolMem := env.seedMember(t, groupID, &carol.ID, "Carol", "member")

	// Exp 1: Bob pays $100 for Alice.
	r1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Hotel",
		"paid_currency":     "USD",
		"paid_amount_minor": 10000,
		"paid_by_member_id": bobMem,
		"split_type":        "exact",
		"splits":            []map[string]any{{"member_id": aliceMem, "share_minor": 10000}},
	}, authHeaders(bobTok))
	if r1.Code != http.StatusCreated {
		t.Fatalf("create exp1 failed: %d %s", r1.Code, r1.Body.String())
	}
	var exp1 expenseResponse
	_ = json.Unmarshal(r1.Body.Bytes(), &exp1)

	// Exp 2: Carol pays $100 for Bob.
	r2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Flight",
		"paid_currency":     "USD",
		"paid_amount_minor": 10000,
		"paid_by_member_id": carolMem,
		"split_type":        "exact",
		"splits":            []map[string]any{{"member_id": bobMem, "share_minor": 10000}},
	}, authHeaders(carolTok))
	if r2.Code != http.StatusCreated {
		t.Fatalf("create exp2 failed: %d %s", r2.Code, r2.Body.String())
	}
	var exp2 expenseResponse
	_ = json.Unmarshal(r2.Body.Bytes(), &exp2)

	// Alice pays Carol $100 to settle the whole chain.
	stlRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": aliceMem,
		"to_member_id":   carolMem,
		"currency":       "USD",
		"amount_minor":   10000,
		"payment_method": "venmo",
	}, authHeaders(aliceTok))
	if stlRec.Code != http.StatusCreated {
		t.Fatalf("A->C settlement failed: %d %s", stlRec.Code, stlRec.Body.String())
	}

	// Nobody has anything left to settle up, so a second payment between any pair is refused.
	for _, pair := range []struct{ from, to, tok string }{
		{aliceMem, bobMem, aliceTok},
		{bobMem, carolMem, bobTok},
		{aliceMem, carolMem, aliceTok},
	} {
		rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
			"from_member_id": pair.from,
			"to_member_id":   pair.to,
			"currency":       "USD",
			"amount_minor":   10000,
			"payment_method": "cash",
		}, authHeaders(pair.tok))
		if rec.Code != http.StatusConflict || decodeErrorEnvelope(t, rec).Error.Code != "ALREADY_SETTLED" {
			t.Fatalf("expected 409 ALREADY_SETTLED after the chain is settled, got %d: %s", rec.Code, rec.Body.String())
		}
	}

	// /balances/search must NOT tell agents to chase Alice or Bob!
	searchRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/balances/search", nil, authHeaders(aliceTok))
	if searchRec.Code != http.StatusOK {
		t.Fatalf("search balances failed: %d %s", searchRec.Code, searchRec.Body.String())
	}
	var searchResp balanceSearchResponse
	_ = json.Unmarshal(searchRec.Body.Bytes(), &searchResp)
	if len(searchResp.Items) != 0 {
		t.Fatalf("expected empty search results after settling up, got %+v", searchResp.Items)
	}

	// /groups/{id}/balances must show 0 transfers.
	balRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/balances", nil, authHeaders(aliceTok))
	var balResp groupBalancesResponse
	_ = json.Unmarshal(balRec.Body.Bytes(), &balResp)
	if len(balResp.Currencies) != 1 || len(balResp.Currencies[0].Transfers) != 0 {
		t.Fatalf("expected 0 transfers after settling up, got %+v", balResp)
	}

	// A new debt between other members only shows that pair: Dave now owes Bob $50.
	dave, _ := env.createUserWithToken(t, "Dave", "dave@example.com", "", "", auth.AllScopes)
	daveMem := env.seedMember(t, groupID, &dave.ID, "Dave", "member")
	r3 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Snacks",
		"paid_currency":     "USD",
		"paid_amount_minor": 5000,
		"paid_by_member_id": bobMem,
		"split_type":        "exact",
		"splits":            []map[string]any{{"member_id": daveMem, "share_minor": 5000}},
	}, authHeaders(bobTok))
	if r3.Code != http.StatusCreated {
		t.Fatalf("create exp3 failed: %d %s", r3.Code, r3.Body.String())
	}

	searchAfterD := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/balances/search", nil, authHeaders(aliceTok))
	var searchAfterDResp balanceSearchResponse
	_ = json.Unmarshal(searchAfterD.Body.Bytes(), &searchAfterDResp)
	if len(searchAfterDResp.Items) != 1 || searchAfterDResp.Items[0].FromMemberID != daveMem {
		t.Fatalf("expected only Dave->Bob in search, got %+v", searchAfterDResp.Items)
	}
}

func TestIntegrity_OverflowGuardAndMaxAmountMinor(t *testing.T) {
	// 1. Domain ParseAmountToMinor boundary check.
	if got, err := domain.ParseAmountToMinor("1000000000000000", "VND"); err != nil || got != domain.MaxAmountMinor {
		t.Fatalf("expected MaxAmountMinor accepted, got %d err=%v", got, err)
	}
	if _, err := domain.ParseAmountToMinor("1000000000000001", "VND"); err == nil {
		t.Fatalf("expected ErrAmountOverflow above MaxAmountMinor")
	}

	// 2. Split ledger saturating arithmetic & math.MinInt64 negation guard.
	members := []domain.GroupMember{{ID: "alice"}, {ID: "bob"}}
	huge := int64(math.MaxInt64 - 5)
	expenses := []domain.Expense{
		{
			ID:                "e1",
			SettleCurrency:    "USD",
			SettleAmountMinor: huge,
			PaidByMemberID:    "alice",
			Splits:            []domain.ExpenseSplit{{ExpenseID: "e1", MemberID: "bob", ShareMinor: huge}},
		},
		{
			ID:                "e2",
			SettleCurrency:    "USD",
			SettleAmountMinor: huge,
			PaidByMemberID:    "alice",
			Splits:            []domain.ExpenseSplit{{ExpenseID: "e2", MemberID: "bob", ShareMinor: huge}},
		},
	}
	summary := split.ComputeGroupBalances(members, expenses, nil)["USD"]
	if summary.TotalSpendMinor != math.MaxInt64 {
		t.Fatalf("expected TotalSpendMinor saturated at MaxInt64, got %d", summary.TotalSpendMinor)
	}
	if summary.NetByMember["alice"] != math.MaxInt64 {
		t.Fatalf("expected alice net saturated at MaxInt64, got %d", summary.NetByMember["alice"])
	}
	if summary.NetByMember["bob"] != math.MinInt64 {
		t.Fatalf("expected bob net saturated at MinInt64, got %d", summary.NetByMember["bob"])
	}
	if len(summary.Transfers) != 1 || summary.Transfers[0].AmountMinor != math.MaxInt64 {
		t.Fatalf("expected positive saturated transfer without MinInt64 wrap, got %+v", summary.Transfers)
	}

	// 3. API rejects amounts > MaxAmountMinor on create and update with 400 INVALID_AMOUNT.
	env := newLedgerTestEnv(t)
	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", auth.AllScopes)
	groupID := env.seedGroup(t, "Limits", "USD", alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")

	overCreate := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Trillionaire Dinner",
		"paid_currency":     "USD",
		"paid_amount_minor": domain.MaxAmountMinor + 1,
		"paid_by_member_id": aliceMem,
	}, authHeaders(aliceTok))
	if overCreate.Code != http.StatusBadRequest || decodeErrorEnvelope(t, overCreate).Error.Code != "INVALID_AMOUNT" {
		t.Fatalf("expected 400 INVALID_AMOUNT on create > MaxAmountMinor, got %d: %s", overCreate.Code, overCreate.Body.String())
	}

	okCreate := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Valid Expense",
		"paid_currency":     "USD",
		"paid_amount_minor": 1000,
		"paid_by_member_id": aliceMem,
	}, authHeaders(aliceTok))
	if okCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid expense, got %d: %s", okCreate.Code, okCreate.Body.String())
	}
	var exp expenseResponse
	_ = json.Unmarshal(okCreate.Body.Bytes(), &exp)

	overPatch := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+exp.ID, map[string]any{
		"paid_amount_minor": domain.MaxAmountMinor + 1,
	}, authHeaders(aliceTok))
	if overPatch.Code != http.StatusBadRequest || decodeErrorEnvelope(t, overPatch).Error.Code != "INVALID_AMOUNT" {
		t.Fatalf("expected 400 INVALID_AMOUNT on patch > MaxAmountMinor, got %d: %s", overPatch.Code, overPatch.Body.String())
	}
}

func TestIntegrity_EnforceGroupAvailableCurrencies(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", auth.AllScopes)
	groupID := env.seedGroupWithCurrencies(t, "VND Only Group", "VND", []string{"VND"}, alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")

	// 1. Standard USD expense in VND-only group -> 400 CURRENCY_NOT_ALLOWED.
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "USD Coffee",
		"paid_currency":     "USD",
		"paid_amount_minor": 500,
		"paid_by_member_id": aliceMem,
	}, authHeaders(aliceTok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 CURRENCY_NOT_ALLOWED, got %d: %s", rec.Code, rec.Body.String())
	}
	errEnv := decodeErrorEnvelope(t, rec)
	if errEnv.Error.Code != "CURRENCY_NOT_ALLOWED" || errEnv.Error.Details["currency"] != "USD" {
		t.Fatalf("unexpected CURRENCY_NOT_ALLOWED error: %+v", errEnv)
	}

	// 2. Manual FX USD -> VND IS allowed (paid_currency valid ISO, settle_currency in available_currencies).
	fxRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":               "USD Card Converted to VND",
		"paid_currency":       "USD",
		"paid_amount_minor":   1000,
		"settle_currency":     "VND",
		"settle_amount_minor": 250000,
		"fx_source":           "manual",
		"paid_by_member_id":   aliceMem,
	}, authHeaders(aliceTok))
	if fxRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for manual FX settling in allowed VND, got %d: %s", fxRec.Code, fxRec.Body.String())
	}

	// 3. Manual FX VND -> USD is rejected (settle_currency not in available_currencies).
	badFX := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":               "Bad Settle Currency",
		"paid_currency":       "VND",
		"paid_amount_minor":   250000,
		"settle_currency":     "USD",
		"settle_amount_minor": 1000,
		"fx_source":           "manual",
		"paid_by_member_id":   aliceMem,
	}, authHeaders(aliceTok))
	if badFX.Code != http.StatusBadRequest || decodeErrorEnvelope(t, badFX).Error.Code != "CURRENCY_NOT_ALLOWED" {
		t.Fatalf("expected 400 CURRENCY_NOT_ALLOWED on disallowed settle_currency, got %d: %s", badFX.Code, badFX.Body.String())
	}

	// 4. Create valid VND expense, then PATCH and Bulk PATCH to USD -> both 400 CURRENCY_NOT_ALLOWED.
	okRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Pho",
		"paid_currency":     "VND",
		"paid_amount_minor": 80000,
		"paid_by_member_id": aliceMem,
	}, authHeaders(aliceTok))
	if okRec.Code != http.StatusCreated {
		t.Fatalf("create valid VND expense failed: %d %s", okRec.Code, okRec.Body.String())
	}
	var vndExp expenseResponse
	_ = json.Unmarshal(okRec.Body.Bytes(), &vndExp)

	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+vndExp.ID, map[string]any{
		"paid_currency": "USD",
	}, authHeaders(aliceTok))
	if patchRec.Code != http.StatusBadRequest || decodeErrorEnvelope(t, patchRec).Error.Code != "CURRENCY_NOT_ALLOWED" {
		t.Fatalf("expected 400 CURRENCY_NOT_ALLOWED on PATCH to USD, got %d: %s", patchRec.Code, patchRec.Body.String())
	}

	bulkRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+groupID+"/expenses/bulk", map[string]any{
		"expense_ids":   []string{vndExp.ID},
		"paid_currency": "USD",
	}, authHeaders(aliceTok))
	if bulkRec.Code != http.StatusBadRequest || decodeErrorEnvelope(t, bulkRec).Error.Code != "CURRENCY_NOT_ALLOWED" {
		t.Fatalf("expected 400 CURRENCY_NOT_ALLOWED on bulk PATCH to USD, got %d: %s", bulkRec.Code, bulkRec.Body.String())
	}
}

func TestIntegrity_TransactionalPatchPreservesBackfilledSplitsAndReadOnlyBalanceSnapshots(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", auth.AllScopes)
	bob, _ := env.createUserWithToken(t, "Bob", "bob@example.com", "", "", auth.AllScopes)
	carol, _ := env.createUserWithToken(t, "Carol", "carol@example.com", "", "", auth.AllScopes)

	groupID := env.seedGroup(t, "Concurrent Group", "USD", alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	bobMem := env.seedMember(t, groupID, &bob.ID, "Bob", "member")

	// Create equal all_group expense ($60 -> $30 Alice, $30 Bob).
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Groceries",
		"paid_currency":     "USD",
		"paid_amount_minor": 6000,
		"paid_by_member_id": aliceMem,
		"split_type":        "equal",
		"split_scope":       "all_group",
	}, authHeaders(aliceTok))
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create expense failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var exp expenseResponse
	_ = json.Unmarshal(createRec.Body.Bytes(), &exp)

	// Simulate Carol joining and backfilling the expense to 3 equal splits ($20 each)
	// concurrently with title-only PATCHes and balance/search/digest reads.
	carolMem := env.seedMember(t, groupID, &carol.ID, "Carol", "member")

	var wg sync.WaitGroup
	wg.Add(3)

	// Writer 1: backfill splits to 3-way ($20 each) atomically in SQLite.
	go func() {
		defer wg.Done()
		tx, err := env.st.DB().Begin()
		if err != nil {
			t.Errorf("begin backfill tx: %v", err)
			return
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.Exec(`UPDATE expense_splits SET share_minor = 2000 WHERE expense_id = ?`, exp.ID); err != nil {
			t.Errorf("update existing splits: %v", err)
			return
		}
		if _, err := tx.Exec(
			`INSERT INTO expense_splits (expense_id, member_id, share_minor) VALUES (?, ?, 2000)`,
			exp.ID, carolMem,
		); err != nil {
			t.Errorf("insert carol split: %v", err)
			return
		}
		if err := tx.Commit(); err != nil {
			t.Errorf("commit backfill tx: %v", err)
		}
	}()

	// Writer 2: title-only PATCH (must load live splits inside tx and never clobber the 3-way backfill!).
	go func() {
		defer wg.Done()
		for range 5 {
			pRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+exp.ID, map[string]any{
				"title": "Groceries Updated",
			}, authHeaders(aliceTok))
			if pRec.Code != http.StatusOK {
				t.Errorf("title-only patch failed: %d %s", pRec.Code, pRec.Body.String())
				return
			}
		}
	}()

	// Reader: concurrent read-only snapshot reads on /balances, /balances/search, /digest.
	go func() {
		defer wg.Done()
		for range 5 {
			bRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/balances", nil, authHeaders(aliceTok))
			if bRec.Code != http.StatusOK {
				t.Errorf("GET /balances failed: %d %s", bRec.Code, bRec.Body.String())
				return
			}
			var bal groupBalancesResponse
			_ = json.Unmarshal(bRec.Body.Bytes(), &bal)
			for _, c := range bal.Currencies {
				var sum int64
				for _, mb := range c.MemberBalances {
					sum += mb.NetMinor
				}
				if sum != 0 {
					t.Errorf("non-zero sum in balance snapshot: %d (%+v)", sum, c.MemberBalances)
				}
			}

			sRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/balances/search", nil, authHeaders(aliceTok))
			if sRec.Code != http.StatusOK {
				t.Errorf("GET /balances/search failed: %d %s", sRec.Code, sRec.Body.String())
				return
			}

			dRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/digest", nil, authHeaders(aliceTok))
			if dRec.Code != http.StatusOK {
				t.Errorf("GET /digest failed: %d %s", dRec.Code, dRec.Body.String())
				return
			}
		}
	}()

	wg.Wait()

	// Final state must have the updated title AND all 3 backfilled splits intact!
	finalRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+exp.ID, nil, authHeaders(aliceTok))
	if finalRec.Code != http.StatusOK {
		t.Fatalf("GET final expense failed: %d %s", finalRec.Code, finalRec.Body.String())
	}
	var finalExp expenseResponse
	_ = json.Unmarshal(finalRec.Body.Bytes(), &finalExp)
	if finalExp.Title != "Groceries Updated" {
		t.Fatalf("expected title 'Groceries Updated', got %q", finalExp.Title)
	}
	if len(finalExp.Splits) != 3 {
		t.Fatalf("expected 3 preserved backfilled splits after concurrent title-only PATCH, got %+v", finalExp.Splits)
	}
	_ = bobMem
}
