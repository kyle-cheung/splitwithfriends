package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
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

func (e *ledgerTestEnv) seedGroup(t *testing.T, name, defaultCurrency string, createdBy string) string {
	return e.seedGroupWithCurrencies(t, name, defaultCurrency, []string{defaultCurrency}, createdBy)
}

func (e *ledgerTestEnv) seedGroupWithCurrencies(t *testing.T, name, defaultCurrency string, currencies []string, createdBy string) string {
	t.Helper()
	groupID := store.NewID("grp")
	inviteToken := store.NewID("inv")
	curJSON, err := json.Marshal(currencies)
	if err != nil {
		t.Fatalf("marshal currencies: %v", err)
	}
	_, err = e.st.DB().ExecContext(
		t.Context(),
		`INSERT INTO groups (id, name, default_currency, available_currencies, default_split_type, invite_token, created_by, created_at)
		 VALUES (?, ?, ?, ?, 'equal', ?, ?, ?)`,
		groupID,
		name,
		defaultCurrency,
		string(curJSON),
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

	groupID := env.seedGroupWithCurrencies(t, "Vietnam Trip", "CAD", []string{"CAD", "VND", "USD"}, alice.ID)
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

	groupID := env.seedGroupWithCurrencies(t, "Road Trip", "USD", []string{"USD", "CAD", "GBP"}, alice.ID)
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

	// Including the FX expense rejects the whole batch: EUR->CAD becoming GBP->CAD needs an amount or rate.
	rejectedRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+groupID+"/expenses/bulk", map[string]any{
		"expense_ids":       []string{e1.ID, e2.ID},
		"paid_currency":     "GBP",
		"paid_by_member_id": bobMem,
		"split_type":        "equal",
	}, authHeaders(aliceTok))
	if rejectedRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bulk update with an FX expense, got %d: %s", rejectedRec.Code, rejectedRec.Body.String())
	}
	for _, before := range []expenseResponse{e1, e2} {
		rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+before.ID, nil, authHeaders(aliceTok))
		var after expenseResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
			t.Fatalf("decode expense: %v", err)
		}
		if !reflect.DeepEqual(after, before) {
			t.Fatalf("rejected bulk update changed %s:\n got %+v\nwant %+v", before.Title, after, before)
		}
	}

	// Bulk update currency -> GBP, payer -> bobMem, split_type -> equal.
	bulkRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+groupID+"/expenses/bulk", map[string]any{
		"expense_ids":       []string{e1.ID},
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
	if len(bulkResp.Expenses) != 1 {
		t.Fatalf("expected 1 updated expense, got %d", len(bulkResp.Expenses))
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

func TestSettlementsIdempotencyDoubleVoidAndListFilter(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "etransfer", "alice@bank.ca", auth.AllScopes)
	bob, bobTok := env.createUserWithToken(t, "Bob", "bob@example.com", "venmo", "@bob", auth.AllScopes)
	carol, _ := env.createUserWithToken(t, "Carol", "carol@example.com", "", "", auth.AllScopes)

	groupID := env.seedGroup(t, "Ski Weekend", "CAD", alice.ID)
	aliceMem := env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	bobMem := env.seedMember(t, groupID, &bob.ID, "Bob", "member")
	carolMem := env.seedMember(t, groupID, &carol.ID, "Carol", "member")

	r1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses", map[string]any{
		"title": "Cabin Deposit", "paid_currency": "CAD", "paid_amount_minor": 9000,
		"paid_by_member_id": aliceMem, "split_type": "equal", "expense_date": "2026-01-01",
	}, authHeaders(aliceTok))
	var exp1 expenseResponse
	_ = json.Unmarshal(r1.Body.Bytes(), &exp1)

	// POST /settlements honors Idempotency-Key replay.
	stlHeaders := map[string]string{"Authorization": "Bearer " + bobTok, IdempotencyKeyHeader: "stl-exp1-bob"}
	stlBody := map[string]any{"expense_id": exp1.ID, "from_member_id": bobMem, "payment_method": "etransfer"}
	stlRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", stlBody, stlHeaders)
	if stlRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for expense payment, got %d: %s", stlRec.Code, stlRec.Body.String())
	}
	var stl1 settlementResponse
	_ = json.Unmarshal(stlRec.Body.Bytes(), &stl1)
	replayRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", stlBody, stlHeaders)
	var stlReplay settlementResponse
	_ = json.Unmarshal(replayRec.Body.Bytes(), &stlReplay)
	if replayRec.Code != http.StatusCreated || replayRec.Header().Get(IdempotentReplayHeader) != "true" || stlReplay.ID != stl1.ID {
		t.Fatalf("expected idempotent replay of %s, got status=%d header=%q id=%s", stl1.ID, replayRec.Code, replayRec.Header().Get(IdempotentReplayHeader), stlReplay.ID)
	}

	// Create and void Carol's settlement; double-void returns 409 ALREADY_VOIDED.
	lumpRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/settlements", map[string]any{
		"from_member_id": carolMem, "to_member_id": aliceMem, "currency": "CAD", "amount_minor": 3000, "payment_method": "venmo",
	}, authHeaders(aliceTok))
	var stlLump settlementResponse
	_ = json.Unmarshal(lumpRec.Body.Bytes(), &stlLump)
	if voidRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/settlements/"+stlLump.ID+"/void", nil, authHeaders(aliceTok)); voidRec.Code != http.StatusOK {
		t.Fatalf("expected 200 voiding settlement, got %d: %s", voidRec.Code, voidRec.Body.String())
	}
	dupVoid := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/settlements/"+stlLump.ID+"/void", nil, authHeaders(aliceTok))
	if dupVoid.Code != http.StatusConflict || decodeErrorEnvelope(t, dupVoid).Error.Code != "ALREADY_VOIDED" {
		t.Fatalf("expected 409 ALREADY_VOIDED, got %d: %s", dupVoid.Code, dupVoid.Body.String())
	}

	// GET /groups/{id}/settlements excludes voided rows.
	listStlRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/settlements", nil, authHeaders(aliceTok))
	var listStl struct {
		Settlements []settlementResponse `json:"settlements"`
	}
	_ = json.Unmarshal(listStlRec.Body.Bytes(), &listStl)
	if len(listStl.Settlements) != 1 || listStl.Settlements[0].ID != stl1.ID {
		t.Fatalf("expected only non-voided stl1, got %+v", listStl.Settlements)
	}
}

func TestBalancesCrossGroupSearchAndDigest(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, aliceTok := env.createUserWithToken(t, "Alice", "alice@example.com", "etransfer", "alice@pay.ca", auth.AllScopes)
	bob, bobTok := env.createUserWithToken(t, "Bob", "bob@example.com", "venmo", "@bob-pay", auth.AllScopes)
	carol, _ := env.createUserWithToken(t, "Carol", "carol@example.com", "zelle", "carol@zelle.com", auth.AllScopes)
	dave, daveTok := env.createUserWithToken(t, "Dave", "dave@example.com", "", "", auth.AllScopes)

	// Group 1: A->B->C chain where Bob owes Alice $30 and Carol owes Bob $30 -> Carol owes Alice $30.
	g1 := env.seedGroup(t, "Tokyo Trip", "USD", alice.ID)
	g1Alice := env.seedMember(t, g1, &alice.ID, "Alice", "owner")
	g1Bob := env.seedMember(t, g1, &bob.ID, "Bob", "member")
	g1Carol := env.seedMember(t, g1, &carol.ID, "Carol", "member")
	_ = env.seedMember(t, g1, nil, "Unclaimed Friend", "member") // placeholder seat for digest check

	// Alice pays $30 exclusively for Bob (older expense).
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

	// 1. Check GET /api/v1/groups/{id}/balances.
	balRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g1+"/balances", nil, authHeaders(aliceTok))
	if balRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on balances, got %d: %s", balRec.Code, balRec.Body.String())
	}
	var bal groupBalancesResponse
	if err := json.Unmarshal(balRec.Body.Bytes(), &bal); err != nil {
		t.Fatalf("unmarshal balances: %v", err)
	}
	if len(bal.Currencies) != 1 {
		t.Fatalf("unexpected balances header: %+v", bal)
	}
	usd := bal.Currencies[0]
	if usd.Currency != "USD" || usd.TotalSpendMinor != 6000 {
		t.Fatalf("unexpected USD spend: %+v", usd)
	}
	if len(usd.Transfers) != 1 || usd.Transfers[0].FromMemberID != g1Carol || usd.Transfers[0].ToMemberID != g1Alice || usd.Transfers[0].AmountMinor != 3000 {
		t.Fatalf("expected 1 transfer Carol->Alice 3000, got %+v", usd.Transfers)
	}
	if usd.Transfers[0].ToPaymentMethod != "etransfer" || usd.Transfers[0].ToPaymentHandle != "alice@pay.ca" {
		t.Fatalf("expected recipient payment info on transfer, got %+v", usd.Transfers[0])
	}
	// 2. Group 2 (Housemates) with Alice & Bob in CAD, plus Group 3 (Dave only - must NOT leak to Alice!).
	g2 := env.seedGroup(t, "Housemates", "CAD", alice.ID)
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

	g3 := env.seedGroup(t, "Secret Dave Group", "USD", dave.ID)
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

	// Cross-group search for Alice covers Tokyo Trip and Housemates, never Dave's group.
	searchGroups := func(query string) map[string]bool {
		t.Helper()
		rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/balances/search"+query, nil, authHeaders(aliceTok))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on balance search, got %d: %s", rec.Code, rec.Body.String())
		}
		var resp balanceSearchResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal balance search: %v", err)
		}
		seen := map[string]bool{}
		for _, item := range resp.Items {
			seen[item.GroupID] = true
		}
		return seen
	}
	if got := searchGroups(""); len(got) != 2 || !got[g1] || !got[g2] {
		t.Fatalf("expected balance search to return exactly g1 and g2, got %v", got)
	}
	// Bob is square in Tokyo Trip, so filtering by him only finds Housemates.
	if got := searchGroups("?member=bob"); len(got) != 1 || !got[g2] {
		t.Fatalf("expected balance search for bob to return only g2, got %v", got)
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
}

func TestScopeEnforcementOnExpensesSettlementsAndBalances(t *testing.T) {
	env := newLedgerTestEnv(t)

	alice, readOnlyTok := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", []string{auth.ScopeReadGroups})
	g1 := env.seedGroup(t, "Scope Group", "USD", alice.ID)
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
	groupID := env.seedGroupWithCurrencies(t, "Trip", "JPY", []string{"JPY", "KRW", "USD", "KWD"}, alice.ID)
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

func TestIntegrity_RejectAmountAboveMaxAmountMinor(t *testing.T) {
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
