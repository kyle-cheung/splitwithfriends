package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
)

func (e *itemizedTestEnv) getInviteToken(t *testing.T, u testSessionUser, groupID string) string {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/invites", nil, nil, u.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("get invite failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resp inviteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode invite response: %v", err)
	}
	return resp.InviteToken
}

func (e *itemizedTestEnv) createAPIToken(t *testing.T, u testSessionUser, name string, scopes []string) string {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   name,
		"scopes": scopes,
	}, u.headers(), u.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create api token failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Plaintext string `json:"plaintext"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	return resp.Plaintext
}

func (e *itemizedTestEnv) getGroup(t *testing.T, u testSessionUser, groupID string) groupDTO {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodGet, "/api/v1/groups/"+groupID, nil, nil, u.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /groups/%s failed (%d): %s", groupID, rec.Code, rec.Body.String())
	}
	var g groupDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
		t.Fatalf("decode group: %v", err)
	}
	return g
}

func (e *itemizedTestEnv) listGroups(t *testing.T, u testSessionUser) []groupDTO {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodGet, "/api/v1/groups", nil, nil, u.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /groups failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Groups []groupDTO `json:"groups"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode groups: %v", err)
	}
	return resp.Groups
}

func TestGroupArchive_PersonalIsolationAndUnarchiveOverride(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 5<<20)
	alice := env.registerUser(t, "Alice", "alice@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob@example.com", "", "")

	grp := env.createGroup(t, alice, "Ski Weekend", "USD", nil)
	if grp.Status != domain.GroupStatusActive {
		t.Fatalf("created group status = %q, want active", grp.Status)
	}
	if !grp.LastActivityAt.Equal(grp.CreatedAt) {
		t.Fatalf("created group last_activity_at = %v, want created_at %v", grp.LastActivityAt, grp.CreatedAt)
	}

	inviteToken := env.getInviteToken(t, alice, grp.ID)
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inviteToken, map[string]any{}, bob.headers(), bob.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	// Alice archives the group.
	archRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{
		"archived": true,
	}, alice.headers(), alice.cookie)
	if archRec.Code != http.StatusOK {
		t.Fatalf("alice archive failed (%d): %s", archRec.Code, archRec.Body.String())
	}
	var aliceArchived groupDTO
	if err := json.Unmarshal(archRec.Body.Bytes(), &aliceArchived); err != nil {
		t.Fatalf("decode alice archived group: %v", err)
	}
	if aliceArchived.Status != domain.GroupStatusArchived {
		t.Fatalf("PUT archive returned status = %q, want archived", aliceArchived.Status)
	}

	// Alice sees archived on both GET /groups and GET /groups/{id}; Bob still sees active on both.
	if got := env.getGroup(t, alice, grp.ID).Status; got != domain.GroupStatusArchived {
		t.Fatalf("alice GET /groups/{id} status = %q, want archived", got)
	}
	aliceList := env.listGroups(t, alice)
	if len(aliceList) != 1 || aliceList[0].Status != domain.GroupStatusArchived {
		t.Fatalf("alice GET /groups status = %+v, want archived", aliceList)
	}

	if got := env.getGroup(t, bob, grp.ID).Status; got != domain.GroupStatusActive {
		t.Fatalf("bob GET /groups/{id} status = %q, want active (alice's choice must not affect bob)", got)
	}
	bobList := env.listGroups(t, bob)
	if len(bobList) != 1 || bobList[0].Status != domain.GroupStatusActive {
		t.Fatalf("bob GET /groups status = %+v, want active", bobList)
	}

	// Age the group and memberships past 45 days so Bob auto-archives.
	oldTime := time.Now().UTC().Add(-60 * 24 * time.Hour).Truncate(time.Second).Format(time.RFC3339)
	if _, err := env.st.DB().Exec(`UPDATE groups SET created_at = ? WHERE id = ?`, oldTime, grp.ID); err != nil {
		t.Fatalf("backdate group: %v", err)
	}
	if _, err := env.st.DB().Exec(`UPDATE group_members SET joined_at = ?, claimed_at = ? WHERE group_id = ?`, oldTime, oldTime, grp.ID); err != nil {
		t.Fatalf("backdate members: %v", err)
	}

	if got := env.getGroup(t, bob, grp.ID).Status; got != domain.GroupStatusArchived {
		t.Fatalf("quiet >45d group status for bob = %q, want archived", got)
	}

	// Bob explicitly unarchives (non-owner member is allowed!) and override persists even though >45d quiet.
	unarchRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{
		"archived": false,
	}, bob.headers(), bob.cookie)
	if unarchRec.Code != http.StatusOK {
		t.Fatalf("bob unarchive failed (%d): %s", unarchRec.Code, unarchRec.Body.String())
	}
	var bobUnarchived groupDTO
	if err := json.Unmarshal(unarchRec.Body.Bytes(), &bobUnarchived); err != nil {
		t.Fatalf("decode bob unarchived group: %v", err)
	}
	if bobUnarchived.Status != domain.GroupStatusActive {
		t.Fatalf("PUT unarchive returned status = %q, want active", bobUnarchived.Status)
	}

	if got := env.getGroup(t, bob, grp.ID).Status; got != domain.GroupStatusActive {
		t.Fatalf("bob GET /groups/{id} after unarchive = %q, want active", got)
	}
	if got := env.listGroups(t, bob)[0].Status; got != domain.GroupStatusActive {
		t.Fatalf("bob GET /groups after unarchive = %q, want active", got)
	}
	// Alice is still archived.
	if got := env.getGroup(t, alice, grp.ID).Status; got != domain.GroupStatusArchived {
		t.Fatalf("alice GET /groups/{id} = %q, want archived", got)
	}
}

func TestGroupArchive_AuthorizationValidationAndBearerScopes(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 5<<20)
	alice := env.registerUser(t, "Alice", "alice@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob@example.com", "", "")
	charlie := env.registerUser(t, "Charlie", "charlie@example.com", "", "")
	guest := env.registerUser(t, "Guest", "guest@example.com", "", "")

	grp := env.createGroup(t, alice, "Dinner", "USD", nil)
	aliceMemID := grp.Members[0].ID

	// Bob joins as full member.
	inviteToken := env.getInviteToken(t, alice, grp.ID)
	if rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inviteToken, map[string]any{}, bob.headers(), bob.cookie); rec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Create an itemized expense and share link so guest can join as expense_only.
	itemizedRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses/itemized", map[string]any{
		"title":             "Pizza",
		"paid_by_member_id": aliceMemID,
		"expense_date":      "2026-03-01",
		"items": []map[string]any{
			{"description": "Margherita", "quantity": 1, "amount_minor": 2000, "member_ids": []string{aliceMemID}},
		},
	}, alice.headers(), alice.cookie)
	if itemizedRec.Code != http.StatusCreated {
		t.Fatalf("create itemized failed (%d): %s", itemizedRec.Code, itemizedRec.Body.String())
	}
	var itemizedResp itemizedDetailResponse
	if err := json.Unmarshal(itemizedRec.Body.Bytes(), &itemizedResp); err != nil {
		t.Fatalf("decode itemized: %v", err)
	}

	shareRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+itemizedResp.Expense.ID+"/share-link", map[string]any{}, alice.headers(), alice.cookie)
	if shareRec.Code != http.StatusOK {
		t.Fatalf("create share link failed (%d): %s", shareRec.Code, shareRec.Body.String())
	}
	var shareResp struct {
		ShareToken string `json:"share_token"`
	}
	if err := json.Unmarshal(shareRec.Body.Bytes(), &shareResp); err != nil {
		t.Fatalf("decode share link: %v", err)
	}

	guestJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareResp.ShareToken+"/join", map[string]any{
		"display_name": "Guest",
	}, guest.headers(), guest.cookie)
	if guestJoinRec.Code != http.StatusOK {
		t.Fatalf("guest shared join failed (%d): %s", guestJoinRec.Code, guestJoinRec.Body.String())
	}

	// Non-member Charlie is refused with 403.
	rec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": true}, charlie.headers(), charlie.cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-member archive status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}

	// expense_only guest is refused with 403.
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": true}, guest.headers(), guest.cookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expense_only guest archive status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}

	// Unknown group returns 404.
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/grp_does_not_exist/archive", map[string]any{"archived": true}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown group archive status = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}

	// Missing archived field returns 400 VALIDATION_ERROR.
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing archived status = %d, want 400", rec.Code)
	}
	var errEnv ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if errEnv.Error.Code != "VALIDATION_ERROR" {
		t.Fatalf("missing archived code = %q, want VALIDATION_ERROR", errEnv.Error.Code)
	}

	// Null archived field returns 400 VALIDATION_ERROR.
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": nil}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("null archived status = %d, want 400", rec.Code)
	}
	errEnv = ErrorEnvelope{}
	if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil {
		t.Fatalf("decode null error envelope: %v", err)
	}
	if errEnv.Error.Code != "VALIDATION_ERROR" {
		t.Fatalf("null archived code = %q, want VALIDATION_ERROR", errEnv.Error.Code)
	}

	// Invalid JSON returns 400 INVALID_JSON.
	req := httptest.NewRequest(http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", bytes.NewBufferString("{not-json"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(CSRFHeaderName, alice.csrfToken)
	req.AddCookie(alice.cookie)
	rawRec := httptest.NewRecorder()
	env.handler.ServeHTTP(rawRec, req)
	if rawRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json status = %d, want 400", rawRec.Code)
	}

	// Bearer token with read:groups only is refused (403 INSUFFICIENT_SCOPE).
	readOnlyTok := env.createAPIToken(t, bob, "read-only", []string{auth.ScopeReadGroups})
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": true}, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read-only bearer archive status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	errEnv = ErrorEnvelope{}
	if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil {
		t.Fatalf("decode scope error: %v", err)
	}
	if errEnv.Error.Code != "INSUFFICIENT_SCOPE" {
		t.Fatalf("read-only bearer code = %q, want INSUFFICIENT_SCOPE", errEnv.Error.Code)
	}

	// Bearer token with manage:groups succeeds (200 OK).
	manageTok := env.createAPIToken(t, bob, "manage-groups", []string{auth.ScopeManageGroups})
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": true}, map[string]string{
		"Authorization": "Bearer " + manageTok,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("manage:groups bearer archive status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var updated groupDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode bearer archive response: %v", err)
	}
	if updated.Status != domain.GroupStatusArchived {
		t.Fatalf("bearer archive returned status = %q, want archived", updated.Status)
	}
}

func TestGroupArchive_CreateJoinAndReceiptCreateIncludeStatusAndLastActivity(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 5<<20)
	alice := env.registerUser(t, "Alice", "alice@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob@example.com", "", "")

	// 1. POST /api/v1/groups
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Create Check",
		"default_currency": "USD",
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var createdRaw map[string]any
	if err := json.Unmarshal(createRec.Body.Bytes(), &createdRaw); err != nil {
		t.Fatalf("decode created raw: %v", err)
	}
	if createdRaw["status"] != "active" {
		t.Fatalf("POST /groups status = %v, want active", createdRaw["status"])
	}
	if createdRaw["last_activity_at"] == nil || createdRaw["last_activity_at"] == "" {
		t.Fatalf("POST /groups missing last_activity_at: %v", createdRaw)
	}
	groupID := createdRaw["id"].(string)

	// 2. PATCH /api/v1/groups/{id}
	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+groupID, map[string]any{
		"name": "Create Check Renamed",
	}, alice.headers(), alice.cookie)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch group failed (%d): %s", patchRec.Code, patchRec.Body.String())
	}
	var patched groupDTO
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode patched: %v", err)
	}
	if patched.Status != domain.GroupStatusActive || patched.LastActivityAt.IsZero() {
		t.Fatalf("PATCH /groups/{id} missing status/last_activity_at: %+v", patched)
	}

	// 3. POST /api/v1/join/{token}
	inviteToken := env.getInviteToken(t, alice, groupID)
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inviteToken, map[string]any{}, bob.headers(), bob.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}
	var joinResp joinGroupResponse
	if err := json.Unmarshal(joinRec.Body.Bytes(), &joinResp); err != nil {
		t.Fatalf("decode join response: %v", err)
	}
	if joinResp.Group.Status != domain.GroupStatusActive {
		t.Fatalf("POST /join/{token} group.status = %q, want active", joinResp.Group.Status)
	}
	if joinResp.Group.LastActivityAt.IsZero() {
		t.Fatalf("POST /join/{token} group.last_activity_at is zero")
	}

	// 4. POST /api/v1/receipts/create-expense (receipt-first, creating a new group)
	receiptNewGrpRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"group_name":      "Brunch Receipt",
		"initial_members": []string{"Sam"},
		"title":           "Sunday Brunch",
		"currency":        "USD",
		"expense_date":    "2026-03-10",
		"items": []map[string]any{
			{"description": "Pancakes", "quantity": 1, "amount_minor": 1600},
		},
	}, alice.headers(), alice.cookie)
	if receiptNewGrpRec.Code != http.StatusCreated {
		t.Fatalf("receipt-first create-expense failed (%d): %s", receiptNewGrpRec.Code, receiptNewGrpRec.Body.String())
	}
	var receiptNewResp createReceiptFirstExpenseResponse
	if err := json.Unmarshal(receiptNewGrpRec.Body.Bytes(), &receiptNewResp); err != nil {
		t.Fatalf("decode receipt-first response: %v", err)
	}
	if receiptNewResp.Group.Status != domain.GroupStatusActive {
		t.Fatalf("POST /receipts/create-expense (new group) status = %q, want active", receiptNewResp.Group.Status)
	}
	if receiptNewResp.Group.LastActivityAt.IsZero() {
		t.Fatalf("POST /receipts/create-expense (new group) last_activity_at is zero")
	}

	// 5. POST /api/v1/receipts/create-expense (into existing group)
	receiptExistingRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"group_id":     groupID,
		"title":        "Coffee Run",
		"currency":     "USD",
		"expense_date": "2026-03-11",
		"items": []map[string]any{
			{"description": "Latte", "quantity": 1, "amount_minor": 600},
		},
	}, alice.headers(), alice.cookie)
	if receiptExistingRec.Code != http.StatusCreated {
		t.Fatalf("receipt create-expense (existing group) failed (%d): %s", receiptExistingRec.Code, receiptExistingRec.Body.String())
	}
	var receiptExistingResp createReceiptFirstExpenseResponse
	if err := json.Unmarshal(receiptExistingRec.Body.Bytes(), &receiptExistingResp); err != nil {
		t.Fatalf("decode receipt existing response: %v", err)
	}
	if receiptExistingResp.Group.Status != domain.GroupStatusActive {
		t.Fatalf("POST /receipts/create-expense (existing group) status = %q, want active", receiptExistingResp.Group.Status)
	}
	if receiptExistingResp.Group.LastActivityAt.IsZero() {
		t.Fatalf("POST /receipts/create-expense (existing group) last_activity_at is zero")
	}
}

func assertNoArchivedKeyInMembers(t *testing.T, label string, members any) {
	t.Helper()
	list, ok := members.([]any)
	if !ok {
		t.Fatalf("%s: expected members array, got %T", label, members)
	}
	if len(list) == 0 {
		t.Fatalf("%s: expected at least one member", label)
	}
	for i, raw := range list {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("%s: member[%d] is %T, want object", label, i, raw)
		}
		if _, exists := m["archived"]; exists {
			t.Fatalf("%s: member[%d] leaked 'archived' field: %v", label, i, m)
		}
	}
}

func TestGroupArchive_MemberDTOsNeverExposeArchived(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 5<<20)
	alice := env.registerUser(t, "Alice", "alice@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob@example.com", "", "")

	grp := env.createGroup(t, alice, "Privacy Check", "USD", nil)
	aliceMemID := grp.Members[0].ID

	inviteToken := env.getInviteToken(t, alice, grp.ID)
	if rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inviteToken, map[string]any{}, bob.headers(), bob.cookie); rec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Alice archives; Bob explicitly unarchives so both 1 and 0 exist in DB.
	putRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": true}, alice.headers(), alice.cookie)
	if putRec.Code != http.StatusOK {
		t.Fatalf("alice archive failed: %d", putRec.Code)
	}
	if rec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": false}, bob.headers(), bob.cookie); rec.Code != http.StatusOK {
		t.Fatalf("bob unarchive failed: %d", rec.Code)
	}

	// Check PUT /groups/{id}/archive response members
	var putRaw map[string]any
	if err := json.Unmarshal(putRec.Body.Bytes(), &putRaw); err != nil {
		t.Fatalf("decode put raw: %v", err)
	}
	assertNoArchivedKeyInMembers(t, "PUT /groups/{id}/archive", putRaw["members"])

	// Check GET /groups response members
	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups", nil, nil, bob.cookie)
	var listRaw map[string]any
	if err := json.Unmarshal(listRec.Body.Bytes(), &listRaw); err != nil {
		t.Fatalf("decode list raw: %v", err)
	}
	groups := listRaw["groups"].([]any)
	assertNoArchivedKeyInMembers(t, "GET /groups", groups[0].(map[string]any)["members"])

	// Check GET /groups/{id} response members
	getRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID, nil, nil, bob.cookie)
	var getRaw map[string]any
	if err := json.Unmarshal(getRec.Body.Bytes(), &getRaw); err != nil {
		t.Fatalf("decode get raw: %v", err)
	}
	assertNoArchivedKeyInMembers(t, "GET /groups/{id}", getRaw["members"])

	// Check GET /groups/{id}/members response
	memRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/members", nil, nil, bob.cookie)
	var memRaw map[string]any
	if err := json.Unmarshal(memRec.Body.Bytes(), &memRaw); err != nil {
		t.Fatalf("decode members raw: %v", err)
	}
	assertNoArchivedKeyInMembers(t, "GET /groups/{id}/members", memRaw["members"])

	// Check itemized expense response members
	itemRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses/itemized", map[string]any{
		"title":             "Sushi",
		"paid_by_member_id": aliceMemID,
		"expense_date":      "2026-03-01",
		"items": []map[string]any{
			{"description": "Roll", "quantity": 1, "amount_minor": 1200, "member_ids": []string{aliceMemID}},
		},
	}, alice.headers(), alice.cookie)
	if itemRec.Code != http.StatusCreated {
		t.Fatalf("create itemized failed (%d): %s", itemRec.Code, itemRec.Body.String())
	}
	var itemRaw map[string]any
	if err := json.Unmarshal(itemRec.Body.Bytes(), &itemRaw); err != nil {
		t.Fatalf("decode itemized raw: %v", err)
	}
	assertNoArchivedKeyInMembers(t, "POST /groups/{id}/expenses/itemized", itemRaw["members"])
}

func TestGroupArchive_NewExpenseRevivesQuietGroupUnlessExplicitlyArchived(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 5<<20)
	alice := env.registerUser(t, "Alice", "alice@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob@example.com", "", "")

	grp := env.createGroup(t, alice, "Monthly Rent", "USD", nil)
	aliceMemID := grp.Members[0].ID

	inviteToken := env.getInviteToken(t, alice, grp.ID)
	if rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inviteToken, map[string]any{}, bob.headers(), bob.cookie); rec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Alice explicitly archives; Bob makes no choice (archived remains NULL).
	if rec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/groups/"+grp.ID+"/archive", map[string]any{"archived": true}, alice.headers(), alice.cookie); rec.Code != http.StatusOK {
		t.Fatalf("alice archive failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Backdate group and memberships >45 days so the group is quiet and auto-archived for Bob too.
	oldTime := time.Now().UTC().Add(-60 * 24 * time.Hour).Truncate(time.Second)
	oldTimeStr := oldTime.Format(time.RFC3339)
	if _, err := env.st.DB().Exec(`UPDATE groups SET created_at = ? WHERE id = ?`, oldTimeStr, grp.ID); err != nil {
		t.Fatalf("backdate group: %v", err)
	}
	if _, err := env.st.DB().Exec(`UPDATE group_members SET joined_at = ?, claimed_at = ? WHERE group_id = ?`, oldTimeStr, oldTimeStr, grp.ID); err != nil {
		t.Fatalf("backdate members: %v", err)
	}

	if got := env.getGroup(t, bob, grp.ID).Status; got != domain.GroupStatusArchived {
		t.Fatalf("quiet group status for bob = %q, want archived", got)
	}
	if got := env.getGroup(t, alice, grp.ID).Status; got != domain.GroupStatusArchived {
		t.Fatalf("explicitly archived group status for alice = %q, want archived", got)
	}

	// Adding a new expense brings the group back to active for Bob (choice == nil),
	// while Alice (explicitly archived) stays archived!
	beforeExpense := time.Now().UTC().Add(-2 * time.Second)
	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
		"title":             "April Rent",
		"paid_currency":     "USD",
		"paid_amount_minor": 200000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"split_scope":       "all_group",
		"expense_date":      "2026-04-01",
	}, bob.headers(), bob.cookie)
	if expRec.Code != http.StatusCreated {
		t.Fatalf("create expense failed (%d): %s", expRec.Code, expRec.Body.String())
	}

	bobAfter := env.getGroup(t, bob, grp.ID)
	if bobAfter.Status != domain.GroupStatusActive {
		t.Fatalf("bob status after new expense = %q, want active", bobAfter.Status)
	}
	if bobAfter.LastActivityAt.Before(beforeExpense) {
		t.Fatalf("bob last_activity_at = %v, want >= %v", bobAfter.LastActivityAt, beforeExpense)
	}

	aliceAfter := env.getGroup(t, alice, grp.ID)
	if aliceAfter.Status != domain.GroupStatusArchived {
		t.Fatalf("alice status after new expense = %q, want archived (explicit archive must stand)", aliceAfter.Status)
	}
	if aliceAfter.LastActivityAt.Before(beforeExpense) {
		t.Fatalf("alice last_activity_at = %v, want >= %v", aliceAfter.LastActivityAt, beforeExpense)
	}
}
