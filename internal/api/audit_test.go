package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/api"
	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

type apiAuditHistoryResponse struct {
	ExpenseID     string                     `json:"expense_id"`
	GroupID       string                     `json:"group_id"`
	Events        []domain.ExpenseAuditEvent `json:"events"`
	Total         int                        `json:"total"`
	Limit         int                        `json:"limit"`
	Offset        int                        `json:"offset"`
	HasMore       bool                       `json:"has_more"`
	NextBeforeSeq *int64                     `json:"next_before_seq"`
}

func decodeAuditChanges(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal audit changes %s: %v", string(raw), err)
	}
	return m
}

func TestExpenseAuditHistoryAPILifecycleSecurityPaginationAndOpenAPI(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{AppEnv: "test", FXDisabled: true}
	srv := httptest.NewServer(api.NewRouter(st, cfg, nil))
	t.Cleanup(srv.Close)

	alice := newE2EClient(t, srv.URL)
	bob := newE2EClient(t, srv.URL)
	carol := newE2EClient(t, srv.URL)
	eve := newE2EClient(t, srv.URL)
	anon := newE2EClient(t, srv.URL)

	aliceUserID := alice.signup("Alice", "alice@audit.test", "password123", "venmo", "@alice")
	bobUserID := bob.signup("Bob", "bob@audit.test", "password123", "etransfer", "bob@audit.test")
	carolUserID := carol.signup("Carol", "carol@audit.test", "password123", "", "")
	_ = eve.signup("Eve", "eve@audit.test", "password123", "", "")

	// Bob creates a full-scope Bearer token AND a no-read:groups Bearer token.
	resp, raw := bob.do(http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   "bob-agent",
		"scopes": auth.AllScopes,
	}, nil)
	assertStatus(t, "create bob full token", resp, raw, http.StatusCreated)
	var fullTokResp struct {
		Plaintext string `json:"plaintext"`
	}
	mustUnmarshal(t, raw, &fullTokResp)
	bobBearer := newBearerClient(t, srv.URL, fullTokResp.Plaintext)

	resp, raw = bob.do(http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   "bob-balances-only",
		"scopes": []string{auth.ScopeReadBalances},
	}, nil)
	assertStatus(t, "create bob limited token", resp, raw, http.StatusCreated)
	var limitedTokResp struct {
		Plaintext string `json:"plaintext"`
	}
	mustUnmarshal(t, raw, &limitedTokResp)
	bobNoReadGroups := newBearerClient(t, srv.URL, limitedTokResp.Plaintext)

	resp, raw = bob.do(http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   "bob-read-groups-only",
		"scopes": []string{auth.ScopeReadGroups},
	}, nil)
	assertStatus(t, "create bob read:groups only token", resp, raw, http.StatusCreated)
	var readGroupsOnlyTokResp struct {
		Plaintext string `json:"plaintext"`
	}
	mustUnmarshal(t, raw, &readGroupsOnlyTokResp)
	bobReadGroupsOnly := newBearerClient(t, srv.URL, readGroupsOnlyTokResp.Plaintext)

	// Alice creates Group 1 and Group 2 (for cross-group IDOR check).
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups", map[string]any{
		"name":                 "Tokyo Trip",
		"default_currency":     "USD",
		"available_currencies": []string{"USD", "JPY"},
	}, nil)
	assertStatus(t, "create group 1", resp, raw, http.StatusCreated)
	var group1 struct {
		ID      string `json:"id"`
		Members []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"members"`
	}
	mustUnmarshal(t, raw, &group1)
	aliceMemID := group1.Members[0].ID

	resp, raw = alice.do(http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Other Group",
		"default_currency": "USD",
	}, nil)
	assertStatus(t, "create group 2", resp, raw, http.StatusCreated)
	var group2 struct {
		ID string `json:"id"`
	}
	mustUnmarshal(t, raw, &group2)

	// Fetch Group 1 invite token; Bob joins without backfill.
	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+group1.ID+"/invites", nil, nil)
	assertStatus(t, "get invite", resp, raw, http.StatusOK)
	var invResp struct {
		InviteToken string `json:"invite_token"`
	}
	mustUnmarshal(t, raw, &invResp)

	resp, raw = bob.do(http.MethodPost, "/api/v1/join/"+invResp.InviteToken, map[string]any{
		"display_name": "Bob",
	}, nil)
	assertStatus(t, "bob join group 1", resp, raw, http.StatusOK)
	var bobJoinResp struct {
		Member struct {
			ID string `json:"id"`
		} `json:"member"`
	}
	mustUnmarshal(t, raw, &bobJoinResp)
	bobMemID := bobJoinResp.Member.ID

	// 1. Alice creates Expense 1 via session (auth_method=session).
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+group1.ID+"/expenses", map[string]any{
		"title":             "Ramen",
		"paid_currency":     "USD",
		"paid_amount_minor": 12000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"split_scope":       "all_group",
		"expense_date":      "2026-12-27",
	}, nil)
	assertStatus(t, "create exp1", resp, raw, http.StatusCreated)
	var exp1 struct {
		ID string `json:"id"`
	}
	mustUnmarshal(t, raw, &exp1)

	// 2. Bob updates Expense 1 via Bearer token (auth_method=bearer).
	resp, raw = bobBearer.do(http.MethodPatch, "/api/v1/expenses/"+exp1.ID, map[string]any{
		"title":             "Tonkotsu Ramen",
		"paid_amount_minor": 16000,
		"split_type":        "exact",
		"splits": []map[string]any{
			{"member_id": aliceMemID, "share_minor": 10000},
			{"member_id": bobMemID, "share_minor": 6000},
		},
	}, nil)
	assertStatus(t, "patch exp1 via bearer", resp, raw, http.StatusOK)

	// Create Expense 2 via Bearer token as well.
	resp, raw = bobBearer.do(http.MethodPost, "/api/v1/groups/"+group1.ID+"/expenses", map[string]any{
		"title":             "Subway Cards",
		"paid_currency":     "USD",
		"paid_amount_minor": 4000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"split_scope":       "all_group",
		"expense_date":      "2026-12-28",
	}, nil)
	assertStatus(t, "create exp2 via bearer", resp, raw, http.StatusCreated)
	var exp2 struct {
		ID string `json:"id"`
	}
	mustUnmarshal(t, raw, &exp2)

	// 3. Alice bulk-updates exp1 & exp2 to equal via session (exp1 changes, exp2 unchanged).
	resp, raw = alice.do(http.MethodPatch, "/api/v1/groups/"+group1.ID+"/expenses/bulk", map[string]any{
		"expense_ids": []string{exp1.ID, exp2.ID},
		"split_type":  "equal",
	}, nil)
	assertStatus(t, "bulk update via session", resp, raw, http.StatusOK)

	// 4. Alice adds placeholder member Dave with backfill via session.
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+group1.ID+"/members", map[string]any{
		"display_name":                     "Dave",
		"add_to_historical_equal_expenses": true,
	}, nil)
	assertStatus(t, "add placeholder with backfill", resp, raw, http.StatusCreated)

	// 5. Carol joins via invite with backfill via session.
	resp, raw = carol.do(http.MethodPost, "/api/v1/join/"+invResp.InviteToken, map[string]any{
		"display_name":                     "Carol",
		"add_to_historical_equal_expenses": true,
	}, nil)
	assertStatus(t, "carol join with backfill", resp, raw, http.StatusOK)

	// 6. Bob settles exp1 split via Bearer token.
	resp, raw = bobBearer.do(http.MethodPost, "/api/v1/groups/"+group1.ID+"/settlements", map[string]any{
		"mode":           "expense_split",
		"expense_id":     exp1.ID,
		"from_member_id": bobMemID,
		"amount_minor":   2000,
		"payment_method": "venmo",
		"note":           "partial via api",
	}, nil)
	assertStatus(t, "settle exp1 split via bearer", resp, raw, http.StatusCreated)
	var stl1 struct {
		ID string `json:"id"`
	}
	mustUnmarshal(t, raw, &stl1)

	// 7. Alice voids Bob's settlement via session (actor MUST be Alice, auth_method=session).
	resp, raw = alice.do(http.MethodPost, "/api/v1/settlements/"+stl1.ID+"/void", nil, nil)
	assertStatus(t, "void stl1 via session", resp, raw, http.StatusOK)

	// 8. Bob settles balance_total via Bearer token (allocates across exp1 + exp2: 4000 + 1000 = 5000).
	resp, raw = bobBearer.do(http.MethodPost, "/api/v1/groups/"+group1.ID+"/settlements", map[string]any{
		"mode":           "balance_total",
		"from_member_id": bobMemID,
		"to_member_id":   aliceMemID,
		"currency":       "USD",
		"amount_minor":   5000,
		"payment_method": "etransfer",
	}, nil)
	assertStatus(t, "balance settle via bearer", resp, raw, http.StatusCreated)
	var stlBal struct {
		ID string `json:"id"`
	}
	mustUnmarshal(t, raw, &stlBal)

	// Void balance settlement so exp1 and exp2 can be deleted.
	resp, raw = alice.do(http.MethodDelete, "/api/v1/settlements/"+stlBal.ID, nil, nil)
	assertStatus(t, "void balance settlement via DELETE", resp, raw, http.StatusOK)

	// 9. Alice soft-deletes exp1 via session.
	resp, raw = alice.do(http.MethodDelete, "/api/v1/expenses/"+exp1.ID, nil, nil)
	assertStatus(t, "delete exp1 via session", resp, raw, http.StatusNoContent)

	// Soft-deleted expense MUST still return history (including deleted event) to group members!
	historyPath := "/api/v1/groups/" + group1.ID + "/expenses/" + exp1.ID + "/history"
	resp, raw = bobBearer.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "get deleted expense history via bearer", resp, raw, http.StatusOK)
	var delHist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &delHist)
	if delHist.ExpenseID != exp1.ID || delHist.GroupID != group1.ID || delHist.Total != 10 {
		t.Fatalf("expected 10 events on deleted exp1, got total=%d len=%d", delHist.Total, len(delHist.Events))
	}
	if delHist.Events[0].Action != domain.AuditActionDeleted || delHist.Events[0].AuthMethod != "session" {
		t.Fatalf("expected newest event on deleted exp1 to be deleted/session, got %+v", delHist.Events[0])
	}

	// 10. Bob restores exp1 via Bearer token.
	resp, raw = bobBearer.do(http.MethodPost, "/api/v1/expenses/"+exp1.ID+"/restore", nil, nil)
	assertStatus(t, "restore exp1 via bearer", resp, raw, http.StatusOK)

	// 11. Alice bulk-deletes exp2 via session.
	resp, raw = alice.do(http.MethodDelete, "/api/v1/groups/"+group1.ID+"/expenses/bulk", map[string]any{
		"expense_ids": []string{exp2.ID},
	}, nil)
	assertStatus(t, "bulk delete exp2 via session", resp, raw, http.StatusOK)

	// Verify full exp1 timeline (11 events, newest first) and auth_method + actor attribution.
	resp, raw = alice.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "get full exp1 history via session", resp, raw, http.StatusOK)
	var fullHist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &fullHist)

	wantActions := []struct {
		action     string
		authMethod string
		userID     string
	}{
		{domain.AuditActionRestored, "bearer", bobUserID},
		{domain.AuditActionDeleted, "session", aliceUserID},
		{domain.AuditActionSettlementVoided, "session", aliceUserID},
		{domain.AuditActionSplitSettled, "bearer", bobUserID},
		{domain.AuditActionSettlementVoided, "session", aliceUserID},
		{domain.AuditActionSplitSettled, "bearer", bobUserID},
		{domain.AuditActionBackfilled, "session", carolUserID},
		{domain.AuditActionBackfilled, "session", aliceUserID},
		{domain.AuditActionBulkUpdated, "session", aliceUserID},
		{domain.AuditActionUpdated, "bearer", bobUserID},
		{domain.AuditActionCreated, "session", aliceUserID},
	}
	if fullHist.Total != len(wantActions) || len(fullHist.Events) != len(wantActions) {
		t.Fatalf("expected %d events, got total=%d len=%d", len(wantActions), fullHist.Total, len(fullHist.Events))
	}
	for i, want := range wantActions {
		ev := fullHist.Events[i]
		if ev.Action != want.action || ev.AuthMethod != want.authMethod {
			t.Fatalf("event[%d]: want action=%s auth=%s, got action=%s auth=%s", i, want.action, want.authMethod, ev.Action, ev.AuthMethod)
		}
		if ev.ActorUserID == nil || *ev.ActorUserID != want.userID {
			t.Fatalf("event[%d] (%s): want actor_user_id=%s, got %v", i, ev.Action, want.userID, ev.ActorUserID)
		}
	}

	// Verify exp2 bulk delete event has bulk: true.
	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+group1.ID+"/expenses/"+exp2.ID+"/history", nil, nil)
	assertStatus(t, "get exp2 history", resp, raw, http.StatusOK)
	var exp2Hist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &exp2Hist)
	if exp2Hist.Events[0].Action != domain.AuditActionDeleted || decodeAuditChanges(t, exp2Hist.Events[0].Changes)["bulk"] != true {
		t.Fatalf("expected bulk:true deleted event on exp2, got %+v", exp2Hist.Events[0])
	}

	// --- Scope enforcement & settlement metadata redaction ---
	resp, raw = bobNoReadGroups.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "token without read:groups gets 403", resp, raw, http.StatusForbidden)
	assertErrorCode(t, "insufficient scope code", raw, "INSUFFICIENT_SCOPE")

	// Bearer token with ONLY read:groups (lacking read:balances) gets redacted settlement metadata.
	resp, raw = bobReadGroupsOnly.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "read:groups-only token gets 200 with redacted settlement metadata", resp, raw, http.StatusOK)
	var redactedHist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &redactedHist)
	checkedSettledRedacted := false
	checkedVoidedRedacted := false
	for _, ev := range redactedHist.Events {
		if ev.Action == domain.AuditActionSplitSettled {
			m := decodeAuditChanges(t, ev.Changes)
			if _, has := m["note"]; has {
				t.Fatalf("expected note redacted for read:groups-only bearer token, got %v", m)
			}
			if _, has := m["payment_method"]; has {
				t.Fatalf("expected payment_method redacted for read:groups-only bearer token, got %v", m)
			}
			if _, has := m["settlement_total_minor"]; has {
				t.Fatalf("expected settlement_total_minor redacted for read:groups-only bearer token, got %v", m)
			}
			if m["settlement_id"] == nil || m["amount_minor"] == nil {
				t.Fatalf("expected core settlement fields retained, got %v", m)
			}
			checkedSettledRedacted = true
		}
		if ev.Action == domain.AuditActionSettlementVoided {
			m := decodeAuditChanges(t, ev.Changes)
			if _, has := m["payment_method"]; has {
				t.Fatalf("expected payment_method redacted on settlement_voided, got %v", m)
			}
			if _, has := m["settlement_total_minor"]; has {
				t.Fatalf("expected settlement_total_minor redacted on settlement_voided, got %v", m)
			}
			checkedVoidedRedacted = true
		}
	}
	if !checkedSettledRedacted || !checkedVoidedRedacted {
		t.Fatalf("did not verify both split_settled and settlement_voided redaction")
	}

	// Bearer token WITH read:groups + read:balances AND browser session keep full settlement metadata.
	for _, clientPair := range []struct {
		name   string
		client *e2eClient
	}{
		{"bearer with read:balances", bobBearer},
		{"browser session", alice},
	} {
		resp, raw = clientPair.client.do(http.MethodGet, historyPath, nil, nil)
		assertStatus(t, clientPair.name+" gets full metadata", resp, raw, http.StatusOK)
		var unredacted apiAuditHistoryResponse
		mustUnmarshal(t, raw, &unredacted)
		foundNote := false
		foundPayMethod := false
		for _, ev := range unredacted.Events {
			if ev.Action == domain.AuditActionSplitSettled {
				m := decodeAuditChanges(t, ev.Changes)
				if m["note"] == "partial via api" {
					foundNote = true
				}
				if m["payment_method"] != nil && m["settlement_total_minor"] != nil {
					foundPayMethod = true
				}
			}
		}
		if !foundNote || !foundPayMethod {
			t.Fatalf("%s expected full settlement metadata (note & payment_method & settlement_total_minor)", clientPair.name)
		}
	}

	// --- Auth & IDOR enforcement ---
	resp, raw = anon.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "unauthenticated gets 401", resp, raw, http.StatusUnauthorized)
	assertErrorCode(t, "unauthenticated code", raw, "UNAUTHORIZED")

	resp, raw = eve.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "non-member gets 403", resp, raw, http.StatusForbidden)
	assertErrorCode(t, "non-member code", raw, "FORBIDDEN")

	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/grp_missing/expenses/"+exp1.ID+"/history", nil, nil)
	assertStatus(t, "missing group gets 404", resp, raw, http.StatusNotFound)
	assertErrorCode(t, "missing group code", raw, "NOT_FOUND")

	// Cross-group mismatch: Alice is a member of group2, but exp1 belongs to group1 -> 404 NOT_FOUND.
	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+group2.ID+"/expenses/"+exp1.ID+"/history", nil, nil)
	assertStatus(t, "cross-group mismatch gets 404", resp, raw, http.StatusNotFound)
	assertErrorCode(t, "cross-group mismatch code", raw, "NOT_FOUND")

	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+group1.ID+"/expenses/exp_missing/history", nil, nil)
	assertStatus(t, "missing expense gets 404", resp, raw, http.StatusNotFound)
	assertErrorCode(t, "missing expense code", raw, "NOT_FOUND")

	// --- Pagination, cursor stability under concurrent writes, & validation ---
	resp, raw = alice.do(http.MethodGet, historyPath+"?limit=3&offset=2", nil, nil)
	assertStatus(t, "paginated history", resp, raw, http.StatusOK)
	var pageHist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &pageHist)
	if pageHist.Total != 11 || pageHist.Limit != 3 || pageHist.Offset != 2 || len(pageHist.Events) != 3 || !pageHist.HasMore || pageHist.NextBeforeSeq == nil {
		t.Fatalf("unexpected pagination response: %+v", pageHist)
	}
	if pageHist.Events[0].ID != fullHist.Events[2].ID || pageHist.Events[2].ID != fullHist.Events[4].ID {
		t.Fatalf("pagination slice mismatch")
	}

	// Cursor pagination with before_seq while NEW events are inserted concurrently:
	// Walk all 11 pre-existing events using before_seq without skips or duplicates!
	resp, raw = alice.do(http.MethodGet, historyPath+"?limit=4", nil, nil)
	assertStatus(t, "cursor page 1", resp, raw, http.StatusOK)
	var cursorP1 apiAuditHistoryResponse
	mustUnmarshal(t, raw, &cursorP1)
	if len(cursorP1.Events) != 4 || !cursorP1.HasMore || cursorP1.NextBeforeSeq == nil {
		t.Fatalf("unexpected cursor page 1: %+v", cursorP1)
	}

	// Insert 2 brand-new events concurrently while paginating backward!
	resp, raw = alice.do(http.MethodPatch, "/api/v1/expenses/"+exp1.ID, map[string]any{"title": "Concurrent Edit 1"}, nil)
	assertStatus(t, "concurrent edit 1", resp, raw, http.StatusOK)
	resp, raw = alice.do(http.MethodPatch, "/api/v1/expenses/"+exp1.ID, map[string]any{"title": "Concurrent Edit 2"}, nil)
	assertStatus(t, "concurrent edit 2", resp, raw, http.StatusOK)

	// Continue cursor pagination from cursorP1.NextBeforeSeq: must seamlessly walk the remaining 7 original events.
	collectedIDs := make([]string, 0, 11)
	for _, ev := range cursorP1.Events {
		collectedIDs = append(collectedIDs, ev.ID)
	}
	nextCursor := cursorP1.NextBeforeSeq
	for nextCursor != nil {
		resp, raw = alice.do(http.MethodGet, fmt.Sprintf("%s?limit=4&before_seq=%d", historyPath, *nextCursor), nil, nil)
		assertStatus(t, "cursor next page", resp, raw, http.StatusOK)
		var page apiAuditHistoryResponse
		mustUnmarshal(t, raw, &page)
		for _, ev := range page.Events {
			collectedIDs = append(collectedIDs, ev.ID)
		}
		if page.HasMore && page.NextBeforeSeq == nil {
			t.Fatalf("expected non-nil next_before_seq when has_more=true")
		}
		if !page.HasMore && page.NextBeforeSeq != nil {
			t.Fatalf("expected nil next_before_seq when has_more=false")
		}
		nextCursor = page.NextBeforeSeq
	}
	if len(collectedIDs) != len(fullHist.Events) {
		t.Fatalf("cursor walk under concurrent inserts: want %d events, got %d", len(fullHist.Events), len(collectedIDs))
	}
	for i := range fullHist.Events {
		if collectedIDs[i] != fullHist.Events[i].ID {
			t.Fatalf("cursor walk mismatch at index %d: want %s, got %s", i, fullHist.Events[i].ID, collectedIDs[i])
		}
	}

	resp, raw = alice.do(http.MethodGet, historyPath+"?limit=5&offset=100", nil, nil)
	assertStatus(t, "offset past end returns empty array", resp, raw, http.StatusOK)
	var emptyPage apiAuditHistoryResponse
	mustUnmarshal(t, raw, &emptyPage)
	if emptyPage.Total != 13 || len(emptyPage.Events) != 0 || emptyPage.HasMore || emptyPage.NextBeforeSeq != nil {
		t.Fatalf("expected empty page with total=13 has_more=false, got %+v", emptyPage)
	}

	for _, badQuery := range []string{"limit=0", "limit=-1", "limit=201", "limit=abc", "offset=-1", "offset=xyz", "before_seq=0", "before_seq=-5", "before_seq=abc"} {
		resp, raw = alice.do(http.MethodGet, historyPath+"?"+badQuery, nil, nil)
		assertStatus(t, "invalid query "+badQuery, resp, raw, http.StatusBadRequest)
		assertErrorCode(t, "invalid query code "+badQuery, raw, "VALIDATION_ERROR")
	}

	// --- OpenAPI spec includes the hardened endpoint and schemas ---
	resp, raw = anon.do(http.MethodGet, "/api/v1/openapi.json", nil, nil)
	assertStatus(t, "get openapi spec", resp, raw, http.StatusOK)
	var spec map[string]any
	mustUnmarshal(t, raw, &spec)
	paths := spec["paths"].(map[string]any)
	histPathObj, ok := paths["/api/v1/groups/{id}/expenses/{expenseId}/history"].(map[string]any)
	if !ok || histPathObj["get"] == nil {
		t.Fatalf("expected OpenAPI paths to document GET /api/v1/groups/{id}/expenses/{expenseId}/history")
	}
	getOp := histPathObj["get"].(map[string]any)
	responses := getOp["responses"].(map[string]any)
	if responses["401"] == nil {
		t.Fatalf("expected OpenAPI history operation to document 401 response")
	}
	foundBeforeSeqParam := false
	for _, rawParam := range getOp["parameters"].([]any) {
		pm := rawParam.(map[string]any)
		if pm["name"] == "before_seq" {
			foundBeforeSeqParam = true
		}
	}
	if !foundBeforeSeqParam {
		t.Fatalf("expected OpenAPI history operation to document before_seq query parameter")
	}
	schemas := spec["components"].(map[string]any)["schemas"].(map[string]any)
	eventSchema, ok := schemas["ExpenseAuditEvent"].(map[string]any)
	if !ok || eventSchema["required"] == nil {
		t.Fatalf("expected OpenAPI ExpenseAuditEvent schema with required fields")
	}
	histRespSchema, ok := schemas["ExpenseHistoryResponse"].(map[string]any)
	if !ok || histRespSchema["required"] == nil {
		t.Fatalf("expected OpenAPI ExpenseHistoryResponse schema with required fields")
	}
}

func TestAPIExpenseHistoryItemizedAndExpenseOnlyScope(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{AppEnv: "test", FXDisabled: true}
	srv := httptest.NewServer(api.NewRouter(st, cfg, nil))
	t.Cleanup(srv.Close)

	alice := newE2EClient(t, srv.URL)
	guest := newE2EClient(t, srv.URL)

	_ = alice.signup("Alice", "alice-it-hist@example.com", "password123", "", "")
	_ = guest.signup("Guest", "guest-it-hist@example.com", "password123", "", "")

	resp, raw := alice.do(http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Itemized Audit Trip",
		"default_currency": "USD",
	}, nil)
	assertStatus(t, "create group", resp, raw, http.StatusCreated)
	var grp struct {
		ID      string `json:"id"`
		Members []struct {
			ID string `json:"id"`
		} `json:"members"`
	}
	mustUnmarshal(t, raw, &grp)
	aliceMemberID := grp.Members[0].ID

	// Create a normal expense in the group.
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
		"title":             "Hotel",
		"paid_currency":     "USD",
		"paid_amount_minor": 10000,
		"paid_by_member_id": aliceMemberID,
		"split_type":        "equal",
		"expense_date":      "2026-12-21",
	}, nil)
	assertStatus(t, "create regular expense", resp, raw, http.StatusCreated)
	var regExp struct {
		ID string `json:"id"`
	}
	mustUnmarshal(t, raw, &regExp)

	// Create an itemized expense and verify it records a created audit event.
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses/itemized", map[string]any{
		"title":             "Izakaya",
		"paid_currency":     "USD",
		"paid_by_member_id": aliceMemberID,
		"expense_date":      "2026-12-22",
		"items": []map[string]any{
			{"description": "Ramen", "quantity": 1, "amount_minor": 2400},
		},
	}, nil)
	assertStatus(t, "create itemized expense", resp, raw, http.StatusCreated)
	var itemDetail struct {
		Expense struct {
			ID string `json:"id"`
		} `json:"expense"`
	}
	mustUnmarshal(t, raw, &itemDetail)
	itemExpID := itemDetail.Expense.ID

	// Update itemized expense title and verify updated audit event + valid hash chain.
	resp, raw = alice.do(http.MethodPatch, "/api/v1/expenses/"+itemExpID+"/itemized", map[string]any{
		"title": "Izakaya Night",
	}, nil)
	assertStatus(t, "update itemized expense", resp, raw, http.StatusOK)

	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+grp.ID+"/expenses/"+itemExpID+"/history", nil, nil)
	assertStatus(t, "alice reads itemized history", resp, raw, http.StatusOK)
	var hist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &hist)
	if hist.Total != 2 || len(hist.Events) != 2 {
		t.Fatalf("expected 2 itemized audit events (updated, created), got %+v", hist)
	}
	if hist.Events[0].Action != "updated" || hist.Events[1].Action != "created" {
		t.Fatalf("unexpected itemized audit actions: %+v", hist.Events)
	}
	if hist.Events[0].ActorName != "Alice" || hist.Events[1].ActorName != "Alice" {
		t.Fatalf("expected Alice actor on itemized events, got %+v", hist.Events)
	}
	valid, err := st.VerifyExpenseAuditChain(t.Context(), grp.ID, itemExpID)
	if err != nil || !valid {
		t.Fatalf("expected valid hash chain on itemized expense, valid=%v err=%v", valid, err)
	}

	// Share the itemized expense and join as an expense_only guest.
	resp, raw = alice.do(http.MethodPost, "/api/v1/expenses/"+itemExpID+"/share-link", map[string]any{}, nil)
	assertStatus(t, "create share link", resp, raw, http.StatusOK)
	var shareResp struct {
		ShareToken string `json:"share_token"`
	}
	mustUnmarshal(t, raw, &shareResp)

	resp, raw = guest.do(http.MethodPost, "/api/v1/shared/"+shareResp.ShareToken+"/join", map[string]any{
		"display_name": "Guest",
	}, nil)
	assertStatus(t, "guest joins shared expense as expense_only", resp, raw, http.StatusOK)

	// expense_only guest MUST get 403 FORBIDDEN on group expense history (both shared and unrelated expenses).
	resp, raw = guest.do(http.MethodGet, "/api/v1/groups/"+grp.ID+"/expenses/"+itemExpID+"/history", nil, nil)
	assertStatus(t, "expense_only guest blocked from shared expense history", resp, raw, http.StatusForbidden)
	assertErrorCode(t, "expense_only guest forbidden code", raw, "FORBIDDEN")

	resp, raw = guest.do(http.MethodGet, "/api/v1/groups/"+grp.ID+"/expenses/"+regExp.ID+"/history", nil, nil)
	assertStatus(t, "expense_only guest blocked from unrelated expense history", resp, raw, http.StatusForbidden)
	assertErrorCode(t, "expense_only guest unrelated forbidden code", raw, "FORBIDDEN")
}
