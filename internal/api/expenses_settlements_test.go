package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

type ledgerTestEnv struct {
	st      *store.Store
	authSvc *auth.Service
	mux     *http.ServeMux
	handler http.Handler
}

func newLedgerTestEnv(t *testing.T) *ledgerTestEnv {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	authSvc := auth.NewService(st)
	mux := http.NewServeMux()
	NewExpenseHandlers(st).RegisterRoutes(mux)
	NewSettlementHandlers(st).RegisterRoutes(mux)
	NewBalanceHandlers(st).RegisterRoutes(mux)
	RegisterOpenAPIRoutes(mux)

	return &ledgerTestEnv{
		st:      st,
		authSvc: authSvc,
		mux:     mux,
		handler: Authenticate(authSvc, mux),
	}
}

func (e *ledgerTestEnv) createUserWithToken(t *testing.T, name, email, payMethod, payHandle string, scopes []string) (*domain.User, string) {
	t.Helper()
	u, err := e.authSvc.CreateUser(t.Context(), name, email, "password123", payMethod, payHandle, "")
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	if len(scopes) == 0 {
		scopes = auth.AllScopes
	}
	tok, _, err := e.authSvc.CreateAPIToken(t.Context(), u.ID, name+"-token", scopes)
	if err != nil {
		t.Fatalf("create token for %s: %v", email, err)
	}
	return u, tok
}

func (e *ledgerTestEnv) seedGroup(t *testing.T, name, defaultCurrency string, simplifyDebts bool, createdBy string) string {
	return e.seedGroupWithCurrencies(t, name, defaultCurrency, []string{defaultCurrency}, simplifyDebts, createdBy)
}

func (e *ledgerTestEnv) seedGroupWithCurrencies(t *testing.T, name, defaultCurrency string, currencies []string, simplifyDebts bool, createdBy string) string {
	t.Helper()
	groupID := store.NewID("grp")
	inviteToken := store.NewID("inv")
	simp := 0
	if simplifyDebts {
		simp = 1
	}
	curJSON, err := json.Marshal(currencies)
	if err != nil {
		t.Fatalf("marshal currencies: %v", err)
	}
	_, err = e.st.DB().ExecContext(
		t.Context(),
		`INSERT INTO groups (id, name, default_currency, available_currencies, default_split_type, simplify_debts, invite_token, created_by, created_at)
		 VALUES (?, ?, ?, ?, 'equal', ?, ?, ?, ?)`,
		groupID,
		name,
		defaultCurrency,
		string(curJSON),
		simp,
		inviteToken,
		createdBy,
		time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		t.Fatalf("seed group %s: %v", name, err)
	}
	return groupID
}

func (e *ledgerTestEnv) seedMember(t *testing.T, groupID string, userID *string, displayName, role string) string {
	t.Helper()
	memberID := store.NewID("mem")
	var uid any
	var claimedAt any
	if userID != nil {
		uid = *userID
		claimedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := e.st.DB().ExecContext(
		t.Context(),
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, joined_at, claimed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		memberID,
		groupID,
		uid,
		displayName,
		role,
		time.Now().UTC().Format(time.RFC3339),
		claimedAt,
	)
	if err != nil {
		t.Fatalf("seed member %s: %v", displayName, err)
	}
	return memberID
}

func authHeaders(tok string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + tok}
}

func TestExpensesCRUDFormatsValidationAndFilters(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "venmo", "@alice", auth.AllScopes)
	bob, bobTok := env.createUserWithToken(t, "Bob", "bob@example.com", "etransfer", "bob@bank.ca", auth.AllScopes)
	outsider, outsiderTok := env.createUserWithToken(t, "Eve", "eve@example.com", "", "", auth.AllScopes)
	_ = outsider

	groupID := env.seedGroupWithCurrencies(t, "Vietnam Trip", "CAD", []string{"CAD", "VND", "USD"}, true, alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	bobMem := env.seedMember(t, groupID, &bob.ID, "Bob", "member")
	carolMem := env.seedMember(t, groupID, nil, "Carol", "member")

	// Non-member receives 403 FORBIDDEN; unknown group receives 404 NOT_FOUND.
	rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/expenses", nil, authHeaders(outsiderTok))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/grp_missing/expenses", nil, authHeaders(aliceTok))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown group, got %d: %s", rec.Code, rec.Body.String())
	}

	// 1. Equal split using defaults (paid_currency -> CAD, paid_by -> Alice, all_group -> 3 members, idempotent).
	idemHeaders := map[string]string{
		"Authorization":      "Bearer " + aliceTok,
		IdempotencyKeyHeader: "exp-create-1",
	}
	rec = doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Airport Taxi",
		"paid_amount_minor": 10000, // CA$100.00 across 3 -> 3334, 3333, 3333
		"expense_date":      "2026-02-01",
	}, idemHeaders)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating equal expense, got %d: %s", rec.Code, rec.Body.String())
	}
	var equalExp expenseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &equalExp); err != nil {
		t.Fatalf("unmarshal equal expense: %v", err)
	}
	if equalExp.PaidCurrency != "CAD" || equalExp.SettleCurrency != "CAD" || equalExp.PaidByMemberID != aliceMem || equalExp.SplitScope != domain.SplitScopeAllGroup {
		t.Fatalf("unexpected defaults on equal expense: %+v", equalExp)
	}
	if len(equalExp.Splits) != 3 {
		t.Fatalf("expected 3 splits, got %d", len(equalExp.Splits))
	}
	var sumShares int64
	for _, sp := range equalExp.Splits {
		sumShares += sp.ShareMinor
		if sp.MemberName == "" {
			t.Fatalf("expected member_name populated on split: %+v", sp)
		}
	}
	if sumShares != 10000 {
		t.Fatalf("expected equal splits sum 10000, got %d", sumShares)
	}

	// Idempotent replay returns exact same expense without creating duplicate.
	replayRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Airport Taxi",
		"paid_amount_minor": 10000,
	}, idemHeaders)
	if replayRec.Code != http.StatusCreated || replayRec.Header().Get(IdempotentReplayHeader) != "true" {
		t.Fatalf("expected replayed 201, got %d replay=%q", replayRec.Code, replayRec.Header().Get(IdempotentReplayHeader))
	}

	// 2. VND 0-decimal Exact split.
	rec = doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Pho Dinner",
		"paid_currency":     "VND",
		"paid_amount_minor": 250000,
		"paid_by_member_id": bobMem,
		"split_type":        "exact",
		"expense_date":      "2026-02-03",
		"splits": []map[string]any{
			{"member_id": aliceMem, "share_minor": 100000},
			{"member_id": bobMem, "share_minor": 90000},
			{"member_id": carolMem, "share_minor": 60000},
		},
	}, authHeaders(bobTok))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for VND exact expense, got %d: %s", rec.Code, rec.Body.String())
	}
	var vndExp expenseResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &vndExp)
	if vndExp.PaidCurrency != "VND" || vndExp.SettleAmountMinor != 250000 {
		t.Fatalf("unexpected VND expense: %+v", vndExp)
	}

	// Exact sum mismatch returns 400 SPLIT_SUM_MISMATCH with details.
	badExact := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Bad Exact",
		"paid_currency":     "USD",
		"paid_amount_minor": 5000,
		"split_type":        "exact",
		"splits": []map[string]any{
			{"member_id": aliceMem, "share_minor": 2000},
			{"member_id": bobMem, "share_minor": 2000},
		},
	}, authHeaders(aliceTok))
	if badExact.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on exact mismatch, got %d", badExact.Code)
	}
	errEnv := decodeErrorEnvelope(t, badExact)
	if errEnv.Error.Code != "SPLIT_SUM_MISMATCH" || errEnv.Error.Details["diff_minor"] == nil {
		t.Fatalf("expected SPLIT_SUM_MISMATCH with diff_minor, got %+v", errEnv)
	}

	// 3. Percentage split with manual FX (paid USD -> settle CAD).
	fxRate := int64(1380000)
	rec = doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":               "Hotel Booking",
		"paid_currency":       "USD",
		"paid_amount_minor":   10000,
		"settle_currency":     "CAD",
		"settle_amount_minor": 13800,
		"fx_rate_micros":      fxRate,
		"fx_source":           "manual",
		"paid_by_member_id":   aliceMem,
		"split_type":          "percentage",
		"expense_date":        "2026-02-05",
		"splits": []map[string]any{
			{"member_id": aliceMem, "input_value_minor": 5000},
			{"member_id": bobMem, "input_value_minor": 5000},
		},
	}, authHeaders(aliceTok))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for FX percentage expense, got %d: %s", rec.Code, rec.Body.String())
	}
	var fxExp expenseResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &fxExp)
	if fxExp.PaidCurrency != "USD" || fxExp.SettleCurrency != "CAD" || fxExp.SettleAmountMinor != 13800 || fxExp.SplitScope != domain.SplitScopeSelectedMembers {
		t.Fatalf("unexpected FX expense: %+v", fxExp)
	}
	if fxExp.Splits[0].ShareMinor != 6900 || fxExp.Splits[1].ShareMinor != 6900 {
		t.Fatalf("expected 6900/6900 percentage shares, got %+v", fxExp.Splits)
	}

	// Percentage mismatch returns 400 PERCENTAGE_SUM_MISMATCH.
	badPct := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Bad Pct",
		"paid_currency":     "CAD",
		"paid_amount_minor": 1000,
		"split_type":        "percentage",
		"splits": []map[string]any{
			{"member_id": aliceMem, "input_value_minor": 4000},
			{"member_id": bobMem, "input_value_minor": 4000},
		},
	}, authHeaders(aliceTok))
	if badPct.Code != http.StatusBadRequest || decodeErrorEnvelope(t, badPct).Error.Code != "PERCENTAGE_SUM_MISMATCH" {
		t.Fatalf("expected 400 PERCENTAGE_SUM_MISMATCH, got %d %s", badPct.Code, badPct.Body.String())
	}

	// List filters: currency, q, paid_by, date range.
	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/expenses?currency=VND&q=pho", nil, authHeaders(aliceTok))
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing expenses, got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Expenses) != 1 || listResp.Expenses[0].ID != vndExp.ID {
		t.Fatalf("expected only Pho Dinner, got %+v", listResp.Expenses)
	}

	// GET single expense, PATCH title/amount, DELETE soft-delete, POST restore.
	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+equalExp.ID, map[string]any{
		"title":             "Airport Express Taxi",
		"paid_amount_minor": 9000,
	}, authHeaders(aliceTok))
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 patching expense, got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var patched expenseResponse
	_ = json.Unmarshal(patchRec.Body.Bytes(), &patched)
	if patched.Title != "Airport Express Taxi" || patched.SettleAmountMinor != 9000 || patched.Splits[0].ShareMinor != 3000 {
		t.Fatalf("unexpected patched expense: %+v", patched)
	}

	delRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+vndExp.ID, nil, authHeaders(aliceTok))
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 deleting expense, got %d: %s", delRec.Code, delRec.Body.String())
	}
	getDeleted := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+vndExp.ID, nil, authHeaders(aliceTok))
	if getDeleted.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for deleted expense, got %d", getDeleted.Code)
	}

	restoreRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+vndExp.ID+"/restore", nil, authHeaders(aliceTok))
	if restoreRec.Code != http.StatusOK {
		t.Fatalf("expected 200 restoring expense, got %d: %s", restoreRec.Code, restoreRec.Body.String())
	}
	getRestored := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+vndExp.ID, nil, authHeaders(aliceTok))
	if getRestored.Code != http.StatusOK {
		t.Fatalf("expected 200 after restore, got %d", getRestored.Code)
	}
}

func TestBulkUpdateAndBulkDeleteExpenses(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", auth.AllScopes)
	bob, _ := env.createUserWithToken(t, "Bob", "bob@example.com", "", "", auth.AllScopes)

	groupID := env.seedGroupWithCurrencies(t, "Road Trip", "USD", []string{"USD", "CAD", "GBP"}, true, alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	bobMem := env.seedMember(t, groupID, &bob.ID, "Bob", "member")

	// Create 2 expenses: one non-FX (USD->USD), one manual FX (EUR->CAD).
	r1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Gas",
		"paid_currency":     "USD",
		"paid_amount_minor": 4000,
		"paid_by_member_id": aliceMem,
		"split_type":        "exact",
		"splits": []map[string]any{
			{"member_id": aliceMem, "share_minor": 1000},
			{"member_id": bobMem, "share_minor": 3000},
		},
	}, authHeaders(aliceTok))
	var e1 expenseResponse
	_ = json.Unmarshal(r1.Body.Bytes(), &e1)

	r2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":               "Toll FX",
		"paid_currency":       "EUR",
		"paid_amount_minor":   2000,
		"settle_currency":     "CAD",
		"settle_amount_minor": 3000,
		"fx_source":           "manual",
		"paid_by_member_id":   aliceMem,
		"split_type":          "equal",
	}, authHeaders(aliceTok))
	var e2 expenseResponse
	_ = json.Unmarshal(r2.Body.Bytes(), &e2)

	// Bulk update currency -> GBP, payer -> bobMem, split_type -> equal.
	bulkRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+groupID+"/expenses/bulk", map[string]any{
		"expense_ids":       []string{e1.ID, e2.ID},
		"paid_currency":     "GBP",
		"paid_by_member_id": bobMem,
		"split_type":        "equal",
	}, authHeaders(aliceTok))
	if bulkRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on bulk update, got %d: %s", bulkRec.Code, bulkRec.Body.String())
	}
	var bulkResp struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(bulkRec.Body.Bytes(), &bulkResp)
	if len(bulkResp.Expenses) != 2 {
		t.Fatalf("expected 2 updated expenses, got %d", len(bulkResp.Expenses))
	}
	byID := map[string]expenseResponse{}
	for _, e := range bulkResp.Expenses {
		byID[e.ID] = e
	}
	// Non-FX expense synced settle_currency to GBP and reset to equal (2000/2000).
	if byID[e1.ID].PaidCurrency != "GBP" || byID[e1.ID].SettleCurrency != "GBP" || byID[e1.ID].PaidByMemberID != bobMem || byID[e1.ID].SplitType != domain.SplitTypeEqual {
		t.Fatalf("unexpected bulk-updated non-FX expense: %+v", byID[e1.ID])
	}
	if byID[e1.ID].Splits[0].ShareMinor != 2000 || byID[e1.ID].Splits[1].ShareMinor != 2000 {
		t.Fatalf("expected equal splits 2000/2000 after bulk reset, got %+v", byID[e1.ID].Splits)
	}
	// Manual FX expense updated paid_currency to GBP while preserving settle_currency CAD!
	if byID[e2.ID].PaidCurrency != "GBP" || byID[e2.ID].SettleCurrency != "CAD" || byID[e2.ID].PaidByMemberID != bobMem {
		t.Fatalf("expected manual FX expense to keep settle_currency CAD, got %+v", byID[e2.ID])
	}

	// Bulk delete both expenses.
	delRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/groups/"+groupID+"/expenses/bulk", map[string]any{
		"expense_ids": []string{e1.ID, e2.ID},
	}, authHeaders(aliceTok))
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on bulk delete, got %d: %s", delRec.Code, delRec.Body.String())
	}
	var delResp struct {
		DeletedCount int64 `json:"deleted_count"`
	}
	_ = json.Unmarshal(delRec.Body.Bytes(), &delResp)
	if delResp.DeletedCount != 2 {
		t.Fatalf("expected deleted_count=2, got %d", delResp.DeletedCount)
	}

	// List should now be empty.
	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/expenses", nil, authHeaders(aliceTok))
	var listResp struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Expenses) != 0 {
		t.Fatalf("expected 0 active expenses after bulk delete, got %d", len(listResp.Expenses))
	}
}

func TestSettlementsExpenseSplitBalanceTotalFIFOAndVoidRollback(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "etransfer", "alice@bank.ca", auth.AllScopes)
	bob, bobTok := env.createUserWithToken(t, "Bob", "bob@example.com", "venmo", "@bob", auth.AllScopes)
	carol, _ := env.createUserWithToken(t, "Carol", "carol@example.com", "", "", auth.AllScopes)

	groupID := env.seedGroup(t, "Ski Weekend", "CAD", true, alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	bobMem := env.seedMember(t, groupID, &bob.ID, "Bob", "member")
	carolMem := env.seedMember(t, groupID, &carol.ID, "Carol", "member")

	// Expense 1 (2026-01-01): Alice pays $90 split equally ($30 each).
	r1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Cabin Deposit",
		"paid_currency":     "CAD",
		"paid_amount_minor": 9000,
		"paid_by_member_id": aliceMem,
		"split_type":        "equal",
		"expense_date":      "2026-01-01",
	}, authHeaders(aliceTok))
	var exp1 expenseResponse
	_ = json.Unmarshal(r1.Body.Bytes(), &exp1)

	// Single-transaction settle up: Bob settles ONLY his $30 share of Expense 1.
	stlRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"mode":           "expense_split",
		"expense_id":     exp1.ID,
		"from_member_id": bobMem,
		"payment_method": "etransfer",
		"note":           "Cabin split",
	}, map[string]string{
		"Authorization":      "Bearer " + bobTok,
		IdempotencyKeyHeader: "stl-exp1-bob",
	})
	if stlRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for expense_split settlement, got %d: %s", stlRec.Code, stlRec.Body.String())
	}
	var stl1 settlementResponse
	_ = json.Unmarshal(stlRec.Body.Bytes(), &stl1)
	if stl1.AmountMinor != 3000 || stl1.ToMemberID != aliceMem || stl1.Currency != "CAD" || len(stl1.Allocations) != 1 || len(stl1.Splits) != 1 {
		t.Fatalf("unexpected expense_split settlement: %+v", stl1)
	}

	// Verify Bob's split is settled while Carol's split remains unsettled!
	getExp1 := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+exp1.ID, nil, authHeaders(aliceTok))
	var exp1After expenseResponse
	_ = json.Unmarshal(getExp1.Body.Bytes(), &exp1After)
	for _, sp := range exp1After.Splits {
		if sp.MemberID == bobMem {
			if sp.SettledMinor != 3000 || sp.SettledAt == nil {
				t.Fatalf("expected Bob split settled_minor=3000 and settled_at set, got %+v", sp)
			}
		}
		if sp.MemberID == carolMem {
			if sp.SettledMinor != 0 || sp.SettledAt != nil {
				t.Fatalf("expected Carol split still unsettled, got %+v", sp)
			}
		}
	}

	// Double-settling Bob's share must fail with 409 ALREADY_SETTLED.
	dupStl := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"mode":           "expense_split",
		"expense_id":     exp1.ID,
		"from_member_id": bobMem,
		"payment_method": "cash",
	}, authHeaders(bobTok))
	if dupStl.Code != http.StatusConflict || decodeErrorEnvelope(t, dupStl).Error.Code != "ALREADY_SETTLED" {
		t.Fatalf("expected 409 ALREADY_SETTLED on double settle, got %d: %s", dupStl.Code, dupStl.Body.String())
	}

	// Now create Expense 2 (2026-01-05): Alice pays $60 split equally ($20 each).
	r2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title":             "Lift Tickets",
		"paid_currency":     "CAD",
		"paid_amount_minor": 6000,
		"paid_by_member_id": aliceMem,
		"split_type":        "equal",
		"expense_date":      "2026-01-05",
	}, authHeaders(aliceTok))
	var exp2 expenseResponse
	_ = json.Unmarshal(r2.Body.Bytes(), &exp2)

	// Carol owes Alice $30 (exp1, Jan 1) + $20 (exp2, Jan 5) = $50 total.
	// Carol makes a partial lump-sum settlement of $40 -> FIFO should allocate $30 to exp1 (full) and $10 to exp2 (partial)!
	fifoRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"mode":           "partial",
		"from_member_id": carolMem,
		"to_member_id":   aliceMem,
		"currency":       "CAD",
		"amount_minor":   4000,
		"payment_method": "venmo",
	}, authHeaders(aliceTok))
	if fifoRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for FIFO settlement, got %d: %s", fifoRec.Code, fifoRec.Body.String())
	}
	var stlFIFO settlementResponse
	_ = json.Unmarshal(fifoRec.Body.Bytes(), &stlFIFO)
	if len(stlFIFO.Allocations) != 2 {
		t.Fatalf("expected 2 FIFO allocations, got %+v", stlFIFO.Allocations)
	}
	allocMap := map[string]int64{}
	for _, a := range stlFIFO.Allocations {
		allocMap[a.ExpenseID] = a.AmountMinor
	}
	if allocMap[exp1.ID] != 3000 || allocMap[exp2.ID] != 1000 {
		t.Fatalf("expected FIFO allocation exp1=3000 exp2=1000, got %+v", allocMap)
	}

	// Expense 1 should now be completely settled (status=settled includes exp1, status=unsettled excludes exp1).
	settledListRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/expenses?status=settled", nil, authHeaders(aliceTok))
	var settledList struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(settledListRec.Body.Bytes(), &settledList)
	if len(settledList.Expenses) != 1 || settledList.Expenses[0].ID != exp1.ID {
		t.Fatalf("expected only exp1 settled, got %+v", settledList.Expenses)
	}

	// Void the FIFO settlement -> Carol's settled_minor on exp1 and exp2 must roll back to 0 and settled_at cleared!
	voidRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/settlements/"+stlFIFO.ID+"/void", nil, authHeaders(aliceTok))
	if voidRec.Code != http.StatusOK {
		t.Fatalf("expected 200 voiding settlement, got %d: %s", voidRec.Code, voidRec.Body.String())
	}
	var voided settlementResponse
	_ = json.Unmarshal(voidRec.Body.Bytes(), &voided)
	if voided.VoidedAt == nil {
		t.Fatalf("expected voided_at populated after void: %+v", voided)
	}

	// Double-void returns 409 ALREADY_VOIDED.
	dupVoid := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/settlements/"+stlFIFO.ID+"/void", nil, authHeaders(aliceTok))
	if dupVoid.Code != http.StatusConflict || decodeErrorEnvelope(t, dupVoid).Error.Code != "ALREADY_VOIDED" {
		t.Fatalf("expected 409 ALREADY_VOIDED, got %d: %s", dupVoid.Code, dupVoid.Body.String())
	}

	// Check exp1 and exp2 rolled back cleanly for Carol while Bob's settlement on exp1 remains intact.
	checkExp1 := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+exp1.ID, nil, authHeaders(aliceTok))
	var e1Rolled expenseResponse
	_ = json.Unmarshal(checkExp1.Body.Bytes(), &e1Rolled)
	for _, sp := range e1Rolled.Splits {
		if sp.MemberID == carolMem && (sp.SettledMinor != 0 || sp.SettledAt != nil) {
			t.Fatalf("expected Carol exp1 split rolled back to 0, got %+v", sp)
		}
		if sp.MemberID == bobMem && sp.SettledMinor != 3000 {
			t.Fatalf("expected Bob exp1 split untouched at 3000, got %+v", sp)
		}
	}

	checkExp2 := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+exp2.ID, nil, authHeaders(aliceTok))
	var e2Rolled expenseResponse
	_ = json.Unmarshal(checkExp2.Body.Bytes(), &e2Rolled)
	for _, sp := range e2Rolled.Splits {
		if sp.MemberID == carolMem && (sp.SettledMinor != 0 || sp.SettledAt != nil) {
			t.Fatalf("expected Carol exp2 split rolled back to 0, got %+v", sp)
		}
	}

	// Non-voided list should only return stl1.
	listStlRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/settlements", nil, authHeaders(aliceTok))
	var listStl struct {
		Settlements []settlementResponse `json:"settlements"`
	}
	_ = json.Unmarshal(listStlRec.Body.Bytes(), &listStl)
	if len(listStl.Settlements) != 1 || listStl.Settlements[0].ID != stl1.ID {
		t.Fatalf("expected only non-voided stl1, got %+v", listStl.Settlements)
	}
}

func TestBalancesSimplifyOnVsOffCrossGroupSearchDigestAndOpenAPI(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "etransfer", "alice@pay.ca", auth.AllScopes)
	bob, bobTok := env.createUserWithToken(t, "Bob", "bob@example.com", "venmo", "@bob-pay", auth.AllScopes)
	carol, _ := env.createUserWithToken(t, "Carol", "carol@example.com", "zelle", "carol@zelle.com", auth.AllScopes)
	dave, daveTok := env.createUserWithToken(t, "Dave", "dave@example.com", "", "", auth.AllScopes)

	// Group 1 (simplify_debts=true): A->B->C chain where Bob owes Alice $30 and Carol owes Bob $30 -> simplified: Carol owes Alice $30!
	g1 := env.seedGroup(t, "Tokyo Trip", "USD", true, alice.ID)
	g1Alice := env.seedMember(t, g1, &alice.ID, "Alice", "owner")
	g1Bob := env.seedMember(t, g1, &bob.ID, "Bob", "member")
	g1Carol := env.seedMember(t, g1, &carol.ID, "Carol", "member")
	_ = env.seedMember(t, g1, nil, "Unclaimed Friend", "member") // placeholder seat for digest check

	// Alice pays $30 exclusively for Bob (old date for age_days check).
	doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g1+"/expenses", map[string]any{
		"title":             "Shinkansen Ticket",
		"paid_currency":     "USD",
		"paid_amount_minor": 3000,
		"paid_by_member_id": g1Alice,
		"split_type":        "exact",
		"expense_date":      "2025-12-01",
		"splits": []map[string]any{
			{"member_id": g1Bob, "share_minor": 3000},
		},
	}, authHeaders(aliceTok))

	// Bob pays $30 exclusively for Carol.
	doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g1+"/expenses", map[string]any{
		"title":             "Sushi Bar",
		"paid_currency":     "USD",
		"paid_amount_minor": 3000,
		"paid_by_member_id": g1Bob,
		"split_type":        "exact",
		"expense_date":      "2026-01-10",
		"splits": []map[string]any{
			{"member_id": g1Carol, "share_minor": 3000},
		},
	}, authHeaders(bobTok))

	// 1. Check GET /api/v1/groups/{id}/balances with simplify_debts = ON.
	balOnRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g1+"/balances", nil, authHeaders(aliceTok))
	if balOnRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on balances, got %d: %s", balOnRec.Code, balOnRec.Body.String())
	}
	var balOn groupBalancesResponse
	if err := json.Unmarshal(balOnRec.Body.Bytes(), &balOn); err != nil {
		t.Fatalf("unmarshal balances: %v", err)
	}
	if !balOn.SimplifyDebts || len(balOn.Currencies) != 1 {
		t.Fatalf("unexpected balances header: %+v", balOn)
	}
	usd := balOn.Currencies[0]
	if usd.Currency != "USD" || usd.TotalSpendMinor != 6000 {
		t.Fatalf("unexpected USD spend: %+v", usd)
	}
	if len(usd.Transfers) != 1 || usd.Transfers[0].FromMemberID != g1Carol || usd.Transfers[0].ToMemberID != g1Alice || usd.Transfers[0].AmountMinor != 3000 {
		t.Fatalf("expected 1 simplified transfer Carol->Alice 3000, got %+v", usd.Transfers)
	}
	if usd.Transfers[0].ToPaymentMethod != "etransfer" || usd.Transfers[0].ToPaymentHandle != "alice@pay.ca" {
		t.Fatalf("expected recipient payment info on transfer, got %+v", usd.Transfers[0])
	}
	if len(usd.DirectTransfers) != 2 || len(usd.PairwiseTransfers) != 2 {
		t.Fatalf("expected 2 direct/pairwise transfers, got direct=%d pairwise=%d", len(usd.DirectTransfers), len(usd.PairwiseTransfers))
	}
	if len(usd.UnsettledSplits) != 2 {
		t.Fatalf("expected 2 itemized unsettled splits, got %+v", usd.UnsettledSplits)
	}

	// Flip simplify_debts = 0 directly in DB and verify `transfers` switches to the 2 direct transfers.
	if _, err := env.st.DB().Exec(`UPDATE groups SET simplify_debts = 0 WHERE id = ?`, g1); err != nil {
		t.Fatalf("disable simplify_debts: %v", err)
	}
	balOffRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g1+"/balances", nil, authHeaders(aliceTok))
	var balOff groupBalancesResponse
	_ = json.Unmarshal(balOffRec.Body.Bytes(), &balOff)
	if balOff.SimplifyDebts || len(balOff.Currencies[0].Transfers) != 2 || len(balOff.Currencies[0].SimplifiedTransfers) != 1 {
		t.Fatalf("expected simplify_debts=false to return 2 active transfers and 1 simplified, got %+v", balOff)
	}

	// 2. Group 2 (Housemates) with Alice & Bob in CAD, plus Group 3 (Dave only - must NOT leak to Alice!).
	g2 := env.seedGroup(t, "Housemates", "CAD", true, alice.ID)
	g2Alice := env.seedMember(t, g2, &alice.ID, "Alice", "owner")
	g2Bob := env.seedMember(t, g2, &bob.ID, "Bob", "member")
	doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g2+"/expenses", map[string]any{
		"title":             "Internet Bill",
		"paid_currency":     "CAD",
		"paid_amount_minor": 8000,
		"paid_by_member_id": g2Alice,
		"split_type":        "equal",
	}, authHeaders(aliceTok))
	_ = g2Bob

	g3 := env.seedGroup(t, "Secret Dave Group", "USD", true, dave.ID)
	g3Dave := env.seedMember(t, g3, &dave.ID, "Dave", "owner")
	g3Ghost := env.seedMember(t, g3, nil, "Ghost", "member")
	doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g3+"/expenses", map[string]any{
		"title":             "Secret Expense",
		"paid_currency":     "USD",
		"paid_amount_minor": 5000,
		"paid_by_member_id": g3Dave,
		"split_type":        "exact",
		"splits":            []map[string]any{{"member_id": g3Ghost, "share_minor": 5000}},
	}, authHeaders(daveTok))

	// Cross-group search for Alice across both Tokyo Trip and Housemates, filtered by member=bob.
	searchRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/balances/search?member=bob", nil, authHeaders(aliceTok))
	if searchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on balance search, got %d: %s", searchRec.Code, searchRec.Body.String())
	}
	var searchResp balanceSearchResponse
	if err := json.Unmarshal(searchRec.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("unmarshal balance search: %v", err)
	}
	seenGroups := map[string]bool{}
	for _, item := range searchResp.Items {
		seenGroups[item.GroupID] = true
		if item.GroupID == g3 {
			t.Fatalf("balance search leaked group Alice does not belong to!")
		}
	}
	if !seenGroups[g1] || !seenGroups[g2] {
		t.Fatalf("expected balance search for bob to return items from both g1 and g2, got %+v", searchResp.Items)
	}

	// Filter search by currency=CAD -> only Housemates.
	cadSearchRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/balances/search?currency=CAD", nil, authHeaders(aliceTok))
	var cadSearch balanceSearchResponse
	_ = json.Unmarshal(cadSearchRec.Body.Bytes(), &cadSearch)
	if len(cadSearch.Items) != 1 || cadSearch.Items[0].GroupID != g2 || cadSearch.Items[0].AmountMinor != 4000 {
		t.Fatalf("expected 1 CAD item in g2 for 4000, got %+v", cadSearch.Items)
	}

	// 3. Check GET /api/v1/groups/{id}/digest for g1.
	digestRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g1+"/digest", nil, authHeaders(aliceTok))
	if digestRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on group digest, got %d: %s", digestRec.Code, digestRec.Body.String())
	}
	var digest groupDigestResponse
	if err := json.Unmarshal(digestRec.Body.Bytes(), &digest); err != nil {
		t.Fatalf("unmarshal digest: %v", err)
	}
	if digest.GroupID != g1 || digest.GroupName != "Tokyo Trip" || len(digest.UnclaimedMembers) != 1 || digest.UnclaimedMembers[0].DisplayName != "Unclaimed Friend" {
		t.Fatalf("unexpected digest summary: %+v", digest)
	}
	if len(digest.OldestUnsettledExpenses) != 2 || digest.OldestUnsettledExpenses[0].Title != "Shinkansen Ticket" || digest.OldestUnsettledExpenses[0].AgeDays <= 0 {
		t.Fatalf("expected Shinkansen Ticket oldest with age_days > 0, got %+v", digest.OldestUnsettledExpenses)
	}

	// 4. Check public GET /api/v1/openapi.json (no auth header!).
	oaRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/openapi.json", nil, nil)
	if oaRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on public openapi.json, got %d: %s", oaRec.Code, oaRec.Body.String())
	}
	var oaDoc map[string]any
	if err := json.Unmarshal(oaRec.Body.Bytes(), &oaDoc); err != nil {
		t.Fatalf("openapi.json is not valid JSON: %v", err)
	}
	if oaDoc["openapi"] != "3.1.0" {
		t.Fatalf("expected openapi 3.1.0, got %v", oaDoc["openapi"])
	}
	paths, ok := oaDoc["paths"].(map[string]any)
	if !ok {
		t.Fatalf("expected paths object in openapi spec")
	}
	for _, requiredPath := range []string{
		"/api/v1/groups/{id}/expenses",
		"/api/v1/groups/{id}/expenses/bulk",
		"/api/v1/expenses/{id}",
		"/api/v1/expenses/{id}/restore",
		"/api/v1/groups/{id}/settlements",
		"/api/v1/settlements/{id}/void",
		"/api/v1/groups/{id}/balances",
		"/api/v1/balances/search",
		"/api/v1/groups/{id}/digest",
		"/api/v1/openapi.json",
	} {
		if _, exists := paths[requiredPath]; !exists {
			t.Fatalf("openapi spec missing expected path %q", requiredPath)
		}
	}
}

func TestScopeEnforcementOnExpensesSettlementsAndBalances(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, readOnlyTok := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", []string{auth.ScopeReadGroups})
	g1 := env.seedGroup(t, "Scope Group", "USD", true, alice.ID)
	env.seedMember(t, g1, &alice.ID, "Alice", "owner")

	// read:groups token can list expenses.
	rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g1+"/expenses", nil, authHeaders(readOnlyTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with read:groups, got %d", rec.Code)
	}

	// read:groups token cannot create expense (needs write:expenses).
	rec = doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g1+"/expenses", map[string]any{
		"title":             "Coffee",
		"paid_amount_minor": 500,
	}, authHeaders(readOnlyTok))
	if rec.Code != http.StatusForbidden || decodeErrorEnvelope(t, rec).Error.Details["required_scope"] != auth.ScopeWriteExpenses {
		t.Fatalf("expected 403 INSUFFICIENT_SCOPE write:expenses, got %d %s", rec.Code, rec.Body.String())
	}

	// read:groups token cannot read balances (needs read:balances).
	rec = doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g1+"/balances", nil, authHeaders(readOnlyTok))
	if rec.Code != http.StatusForbidden || decodeErrorEnvelope(t, rec).Error.Details["required_scope"] != auth.ScopeReadBalances {
		t.Fatalf("expected 403 INSUFFICIENT_SCOPE read:balances, got %d %s", rec.Code, rec.Body.String())
	}

	// read:groups token cannot create settlement (needs write:settlements).
	rec = doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g1+"/settlements", map[string]any{}, authHeaders(readOnlyTok))
	if rec.Code != http.StatusForbidden || decodeErrorEnvelope(t, rec).Error.Details["required_scope"] != auth.ScopeWriteSettlements {
		t.Fatalf("expected 403 INSUFFICIENT_SCOPE write:settlements, got %d %s", rec.Code, rec.Body.String())
	}
}

// Bulk currency changes keep the stored minor-unit integers, so they must not cross
// currencies with different decimal places (1000 JPY would silently become 1.000 KWD).
func TestBulkUpdateRejectsCurrencyPrecisionChange(t *testing.T) {
	env := newLedgerTestEnv(t)
	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", auth.AllScopes)
	groupID := env.seedGroupWithCurrencies(t, "Trip", "JPY", []string{"JPY", "KRW", "USD", "KWD"}, true, alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")

	create := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title": "Ramen", "paid_currency": "JPY", "paid_amount_minor": 1000,
		"paid_by_member_id": aliceMem, "split_type": "equal",
	}, authHeaders(aliceTok))
	var exp expenseResponse
	_ = json.Unmarshal(create.Body.Bytes(), &exp)

	for _, target := range []string{"KWD", "USD"} {
		rec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+groupID+"/expenses/bulk", map[string]any{
			"expense_ids": []string{exp.ID}, "paid_currency": target,
		}, authHeaders(aliceTok))
		if rec.Code != http.StatusConflict || decodeErrorEnvelope(t, rec).Error.Code != "CURRENCY_PRECISION_MISMATCH" {
			t.Fatalf("bulk JPY -> %s: expected 409 CURRENCY_PRECISION_MISMATCH, got %d: %s", target, rec.Code, rec.Body.String())
		}
	}

	// Same precision (JPY -> KRW, both 0 decimals) is still allowed.
	rec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+groupID+"/expenses/bulk", map[string]any{
		"expense_ids": []string{exp.ID}, "paid_currency": "KRW",
	}, authHeaders(aliceTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk JPY -> KRW: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
