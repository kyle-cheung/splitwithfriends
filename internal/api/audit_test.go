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

func TestExpenseAuditHistoryAPILifecycleSecurityAndPagination(t *testing.T) {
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
	eve := newE2EClient(t, srv.URL)
	anon := newE2EClient(t, srv.URL)

	aliceUserID := alice.signup("Alice", "alice@audit.test", "password123", "venmo", "@alice")
	bobUserID := bob.signup("Bob", "bob@audit.test", "password123", "etransfer", "bob@audit.test")
	eveUserID := eve.signup("Eve", "eve@audit.test", "password123", "", "")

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

	// 3. Bob settles exp1 split via Bearer token.
	resp, raw = bobBearer.do(http.MethodPost, "/api/v1/groups/"+group1.ID+"/settlements", map[string]any{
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

	// 4. Alice voids Bob's settlement via session (actor MUST be Alice, auth_method=session).
	resp, raw = alice.do(http.MethodPost, "/api/v1/settlements/"+stl1.ID+"/void", nil, nil)
	assertStatus(t, "void stl1 via session", resp, raw, http.StatusOK)

	// 5. Alice soft-deletes exp1 via session.
	resp, raw = alice.do(http.MethodDelete, "/api/v1/expenses/"+exp1.ID, nil, nil)
	assertStatus(t, "delete exp1 via session", resp, raw, http.StatusNoContent)

	// Soft-deleted expense MUST still return history (including deleted event) to group members!
	historyPath := "/api/v1/groups/" + group1.ID + "/expenses/" + exp1.ID + "/history"
	resp, raw = bobBearer.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "get deleted expense history via bearer", resp, raw, http.StatusOK)
	var delHist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &delHist)
	if delHist.ExpenseID != exp1.ID || delHist.GroupID != group1.ID || delHist.Total != 5 {
		t.Fatalf("expected 5 events on deleted exp1, got total=%d len=%d", delHist.Total, len(delHist.Events))
	}
	if delHist.Events[0].Action != domain.AuditActionDeleted || delHist.Events[0].AuthMethod != "session" {
		t.Fatalf("expected newest event on deleted exp1 to be deleted/session, got %+v", delHist.Events[0])
	}

	// 6. Bob restores exp1 via Bearer token.
	resp, raw = bobBearer.do(http.MethodPost, "/api/v1/expenses/"+exp1.ID+"/restore", nil, nil)
	assertStatus(t, "restore exp1 via bearer", resp, raw, http.StatusOK)

	// Verify full exp1 timeline (6 events, newest first) and auth_method + actor attribution.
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
				if m["payment_method"] != nil {
					foundPayMethod = true
				}
			}
		}
		if !foundNote || !foundPayMethod {
			t.Fatalf("%s expected full settlement metadata (note & payment_method)", clientPair.name)
		}
	}

	// --- Auth & IDOR enforcement ---
	resp, raw = anon.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "unauthenticated gets 401", resp, raw, http.StatusUnauthorized)
	assertErrorCode(t, "unauthenticated code", raw, "UNAUTHORIZED")

	resp, raw = eve.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "non-member gets 403", resp, raw, http.StatusForbidden)
	assertErrorCode(t, "non-member code", raw, "FORBIDDEN")

	// Even an expense_only guest member is blocked from group expense history with 403 FORBIDDEN.
	if _, err := st.DB().Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope) VALUES (?, ?, ?, 'Eve Guest', 'member', 'expense_only')`,
		"mem_eve_guest", group1.ID, eveUserID,
	); err != nil {
		t.Fatalf("seed expense_only guest: %v", err)
	}
	resp, raw = eve.do(http.MethodGet, historyPath, nil, nil)
	assertStatus(t, "expense_only guest gets 403", resp, raw, http.StatusForbidden)
	assertErrorCode(t, "expense_only guest code", raw, "FORBIDDEN")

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
	resp, raw = alice.do(http.MethodGet, historyPath+"?limit=2&offset=2", nil, nil)
	assertStatus(t, "paginated history", resp, raw, http.StatusOK)
	var pageHist apiAuditHistoryResponse
	mustUnmarshal(t, raw, &pageHist)
	if pageHist.Total != 6 || pageHist.Limit != 2 || pageHist.Offset != 2 || len(pageHist.Events) != 2 || !pageHist.HasMore || pageHist.NextBeforeSeq == nil {
		t.Fatalf("unexpected pagination response: %+v", pageHist)
	}
	if pageHist.Events[0].ID != fullHist.Events[2].ID || pageHist.Events[1].ID != fullHist.Events[3].ID {
		t.Fatalf("pagination slice mismatch")
	}

	// Cursor pagination with before_seq while NEW events are inserted concurrently:
	// Walk all 6 pre-existing events using before_seq without skips or duplicates!
	resp, raw = alice.do(http.MethodGet, historyPath+"?limit=3", nil, nil)
	assertStatus(t, "cursor page 1", resp, raw, http.StatusOK)
	var cursorP1 apiAuditHistoryResponse
	mustUnmarshal(t, raw, &cursorP1)
	if len(cursorP1.Events) != 3 || !cursorP1.HasMore || cursorP1.NextBeforeSeq == nil {
		t.Fatalf("unexpected cursor page 1: %+v", cursorP1)
	}

	// Insert 2 brand-new events concurrently while paginating backward!
	resp, raw = alice.do(http.MethodPatch, "/api/v1/expenses/"+exp1.ID, map[string]any{"title": "Concurrent Edit 1"}, nil)
	assertStatus(t, "concurrent edit 1", resp, raw, http.StatusOK)
	resp, raw = alice.do(http.MethodPatch, "/api/v1/expenses/"+exp1.ID, map[string]any{"title": "Concurrent Edit 2"}, nil)
	assertStatus(t, "concurrent edit 2", resp, raw, http.StatusOK)

	// Continue cursor pagination from cursorP1.NextBeforeSeq: must seamlessly walk the remaining 3 original events.
	collectedIDs := make([]string, 0, len(fullHist.Events))
	for _, ev := range cursorP1.Events {
		collectedIDs = append(collectedIDs, ev.ID)
	}
	nextCursor := cursorP1.NextBeforeSeq
	for nextCursor != nil {
		resp, raw = alice.do(http.MethodGet, fmt.Sprintf("%s?limit=3&before_seq=%d", historyPath, *nextCursor), nil, nil)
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
	if emptyPage.Total != 8 || len(emptyPage.Events) != 0 || emptyPage.HasMore || emptyPage.NextBeforeSeq != nil {
		t.Fatalf("expected empty page with total=8 has_more=false, got %+v", emptyPage)
	}

	for _, badQuery := range []string{"limit=0", "limit=-1", "limit=201", "limit=abc", "offset=-1", "offset=xyz", "before_seq=0", "before_seq=-5", "before_seq=abc"} {
		resp, raw = alice.do(http.MethodGet, historyPath+"?"+badQuery, nil, nil)
		assertStatus(t, "invalid query "+badQuery, resp, raw, http.StatusBadRequest)
		assertErrorCode(t, "invalid query code "+badQuery, raw, "VALIDATION_ERROR")
	}
}
