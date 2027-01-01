package api

import (
	"encoding/json"
	"net/http"
	"strings"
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
	if strings.Contains(archRec.Body.String(), `"archived":`) {
		t.Fatalf("PUT archive leaked member 'archived' field: %s", archRec.Body.String())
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

	// New expense revives the quiet group for Bob (no explicit choice), while Alice's explicit archive stands.
	beforeExpense := time.Now().UTC().Add(-2 * time.Second)
	if expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
		"title": "Lift Tickets", "paid_currency": "USD", "paid_amount_minor": 20000,
		"paid_by_member_id": grp.Members[0].ID, "split_type": "equal", "split_scope": "all_group", "expense_date": "2026-04-01",
	}, bob.headers(), bob.cookie); expRec.Code != http.StatusCreated {
		t.Fatalf("create expense failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	if bobRevived := env.getGroup(t, bob, grp.ID); bobRevived.Status != domain.GroupStatusActive || bobRevived.LastActivityAt.Before(beforeExpense) {
		t.Fatalf("bob after new expense: status=%q last_activity=%v", bobRevived.Status, bobRevived.LastActivityAt)
	}
	if aliceAfter := env.getGroup(t, alice, grp.ID); aliceAfter.Status != domain.GroupStatusArchived || aliceAfter.LastActivityAt.Before(beforeExpense) {
		t.Fatalf("alice after new expense: status=%q last_activity=%v", aliceAfter.Status, aliceAfter.LastActivityAt)
	}

	// Backdate the expense too so the group goes quiet again, then verify Bob's explicit unarchive overrides quietness.
	if _, err := env.st.DB().Exec(`UPDATE expenses SET created_at = ?, updated_at = ? WHERE group_id = ?`, oldTime, oldTime, grp.ID); err != nil {
		t.Fatalf("backdate expenses: %v", err)
	}
	if got := env.getGroup(t, bob, grp.ID).Status; got != domain.GroupStatusArchived {
		t.Fatalf("re-aged group status for bob = %q, want archived", got)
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

	// Bob joins as full member.
	inviteToken := env.getInviteToken(t, alice, grp.ID)
	if rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inviteToken, map[string]any{}, bob.headers(), bob.cookie); rec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Seed an expense_only guest membership directly in the store.
	if _, err := env.st.DB().Exec(
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope) VALUES (?, ?, ?, 'Guest', 'member', 'expense_only')`,
		"mem_guest_archive", grp.ID, guest.user.ID,
	); err != nil {
		t.Fatalf("seed expense_only guest: %v", err)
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
