package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

type groupTestEnv struct {
	st      *store.Store
	authSvc *auth.Service
	mux     *http.ServeMux
	handler http.Handler
}

type authedUser struct {
	user      *domain.User
	cookie    *http.Cookie
	csrfToken string
}

func newGroupTestEnv(t *testing.T, cfg config.Config) *groupTestEnv {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	authSvc := auth.NewService(st)
	mux := http.NewServeMux()
	NewAuthHandlers(authSvc, cfg).RegisterRoutes(mux, RequireAuth)
	NewGroupHandlers(st, cfg).RegisterRoutes(mux)

	return &groupTestEnv{
		st:      st,
		authSvc: authSvc,
		mux:     mux,
		handler: Authenticate(authSvc, mux),
	}
}

func (e *groupTestEnv) registerUser(t *testing.T, name, email, paymentMethod, paymentHandle string) authedUser {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodPost, "/api/v1/auth/register", map[string]any{
		"name":           name,
		"email":          email,
		"password":       "secret123",
		"payment_method": paymentMethod,
		"payment_handle": paymentHandle,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register %s failed (%d): %s", email, rec.Code, rec.Body.String())
	}

	var resp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal register response: %v", err)
	}
	cookie := findCookie(rec.Result().Cookies(), SessionCookieName)
	if cookie == nil {
		t.Fatalf("expected session cookie for %s", email)
	}
	return authedUser{
		user:      &resp.User,
		cookie:    cookie,
		csrfToken: resp.CSRFToken,
	}
}

func (u authedUser) headers(extra ...map[string]string) map[string]string {
	h := map[string]string{
		CSRFHeaderName: u.csrfToken,
	}
	for _, m := range extra {
		for k, v := range m {
			h[k] = v
		}
	}
	return h
}

func TestGroupsCRUDCurrenciesAndPlaceholders(t *testing.T) {
	env := newGroupTestEnv(t, config.Config{BaseURL: "https://split.example.com"})
	alice := env.registerUser(t, "Alice", "alice@example.com", "etransfer", "alice@bank.ca")
	bob := env.registerUser(t, "Bob", "bob@example.com", "venmo", "@bob")

	// 1. Create group with VND/CAD/USD, lowercase + duplicate currencies, and initial placeholders.
	createPayload := map[string]any{
		"name":                 "Vietnam & Canada Trip",
		"default_currency":     "cad",
		"available_currencies": []string{"vnd", "CAD", "usd", "vnd"},
		"default_split_type":   "equal",
		"initial_members":      []string{"Bob Placeholder", "  ", "Charlie Placeholder"},
	}
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", createPayload, alice.headers(map[string]string{
		IdempotencyKeyHeader: "grp-create-1",
	}), alice.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var created groupDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created group: %v", err)
	}
	if created.Name != "Vietnam & Canada Trip" {
		t.Fatalf("unexpected group name %q", created.Name)
	}
	if created.DefaultCurrency != "CAD" {
		t.Fatalf("expected default_currency CAD, got %q", created.DefaultCurrency)
	}
	wantCurs := []string{"VND", "CAD", "USD"}
	if len(created.AvailableCurrencies) != len(wantCurs) {
		t.Fatalf("expected available_currencies %v, got %v", wantCurs, created.AvailableCurrencies)
	}
	for i, c := range wantCurs {
		if created.AvailableCurrencies[i] != c {
			t.Fatalf("available_currencies[%d] = %q, want %q", i, created.AvailableCurrencies[i], c)
		}
	}
	if strings.Contains(rec.Body.String(), "invite_token") {
		t.Fatalf("POST /groups must not expose invite_token: %s", rec.Body.String())
	}
	if len(created.Members) != 3 {
		t.Fatalf("expected 3 members (owner + 2 placeholders), got %d", len(created.Members))
	}
	owner := created.Members[0]
	if owner.Role != domain.MemberRoleOwner || owner.UserID == nil || *owner.UserID != alice.user.ID {
		t.Fatalf("unexpected owner member: %+v", owner)
	}
	if owner.PaymentMethod != "etransfer" || owner.PaymentHandle != "alice@bank.ca" {
		t.Fatalf("expected owner payment info via LEFT JOIN users, got %q / %q", owner.PaymentMethod, owner.PaymentHandle)
	}
	if created.Members[1].UserID != nil || created.Members[1].ClaimedAt != nil || created.Members[1].PaymentMethod != "" {
		t.Fatalf("expected unclaimed placeholder with empty payment info: %+v", created.Members[1])
	}

	// Invalid currency rejected with 400.
	badCur := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Bad Currency",
		"default_currency": "BTC",
	}, alice.headers(), alice.cookie)
	if badCur.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid currency, got %d: %s", badCur.Code, badCur.Body.String())
	}

	// 2. Default currency automatically included in available_currencies when omitted; emoji set, exposed on invite preview, cleared on PATCH, and validated.
	rec2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":                 "Tokyo",
		"emoji":                " 🗼 ",
		"default_currency":     "JPY",
		"available_currencies": []string{"USD"},
	}, alice.headers(), alice.cookie)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var group2 groupDTO
	if err := json.Unmarshal(rec2.Body.Bytes(), &group2); err != nil {
		t.Fatalf("unmarshal group2: %v", err)
	}
	if len(group2.AvailableCurrencies) != 2 || group2.AvailableCurrencies[0] != "JPY" || group2.AvailableCurrencies[1] != "USD" {
		t.Fatalf("expected default_currency JPY prepended to available_currencies, got %v", group2.AvailableCurrencies)
	}
	if group2.Emoji != "🗼" {
		t.Fatalf("expected trimmed emoji 🗼, got %q", group2.Emoji)
	}
	inv2Rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group2.ID+"/invites", nil, nil, alice.cookie)
	var inv2 inviteResponse
	_ = json.Unmarshal(inv2Rec.Body.Bytes(), &inv2)
	prev2Rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+inv2.InviteToken, nil, nil)
	var prev2 invitePreviewResponse
	_ = json.Unmarshal(prev2Rec.Body.Bytes(), &prev2)
	if prev2Rec.Code != http.StatusOK || prev2.Emoji != "🗼" {
		t.Fatalf("invite preview emoji = %q (status %d), want 🗼", prev2.Emoji, prev2Rec.Code)
	}
	clearEmojiRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+group2.ID, map[string]any{"emoji": ""}, alice.headers(), alice.cookie)
	var clearedEmoji groupDTO
	_ = json.Unmarshal(clearEmojiRec.Body.Bytes(), &clearedEmoji)
	if clearEmojiRec.Code != http.StatusOK || clearedEmoji.Emoji != "" {
		t.Fatalf("expected cleared emoji, got status=%d emoji=%q", clearEmojiRec.Code, clearedEmoji.Emoji)
	}
	badEmoji := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{"name": "Bad Emoji", "emoji": "🗼\n"}, alice.headers(), alice.cookie)
	if badEmoji.Code != http.StatusBadRequest || decodeErrorEnvelope(t, badEmoji).Error.Code != "VALIDATION_ERROR" {
		t.Fatalf("expected 400 VALIDATION_ERROR for invalid emoji, got %d %s", badEmoji.Code, badEmoji.Body.String())
	}

	// 3. List groups returns both groups for Alice and zero for Bob.
	listAlice := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups", nil, nil, alice.cookie)
	if listAlice.Code != http.StatusOK {
		t.Fatalf("list groups failed (%d): %s", listAlice.Code, listAlice.Body.String())
	}
	var listResp struct {
		Groups []groupDTO `json:"groups"`
	}
	if err := json.Unmarshal(listAlice.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list groups: %v", err)
	}
	if len(listResp.Groups) != 2 {
		t.Fatalf("expected 2 groups for Alice, got %d", len(listResp.Groups))
	}

	listBob := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups", nil, nil, bob.cookie)
	if listBob.Code != http.StatusOK {
		t.Fatalf("list groups for bob failed (%d)", listBob.Code)
	}
	var bobListResp struct {
		Groups []groupDTO `json:"groups"`
	}
	if err := json.Unmarshal(listBob.Body.Bytes(), &bobListResp); err != nil {
		t.Fatalf("unmarshal bob list: %v", err)
	}
	if len(bobListResp.Groups) != 0 {
		t.Fatalf("expected 0 groups for Bob, got %d", len(bobListResp.Groups))
	}

	// 4. PATCH group updates settings and ensures default_currency stays in available_currencies.
	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+created.ID, map[string]any{
		"name":                 "Vietnam 2026",
		"default_currency":     "VND",
		"available_currencies": []string{"CAD", "USD"},
		"default_split_type":   "percentage",
	}, alice.headers(), alice.cookie)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch group failed (%d): %s", patchRec.Code, patchRec.Body.String())
	}
	var patched groupDTO
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("unmarshal patched group: %v", err)
	}
	if patched.Name != "Vietnam 2026" || patched.DefaultCurrency != "VND" || patched.DefaultSplitType != domain.SplitTypePercentage {
		t.Fatalf("unexpected patched group: %+v", patched)
	}
	if len(patched.AvailableCurrencies) != 3 || patched.AvailableCurrencies[0] != "VND" {
		t.Fatalf("expected VND included in available_currencies, got %v", patched.AvailableCurrencies)
	}

	// 5. Non-member Bob is rejected on group/member/invite routes with 403.
	nonMemberCases := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/groups/" + created.ID, nil},
		{http.MethodPatch, "/api/v1/groups/" + created.ID, map[string]any{"name": "Hack"}},
		{http.MethodDelete, "/api/v1/groups/" + created.ID, nil},
		{http.MethodGet, "/api/v1/groups/" + created.ID + "/members", nil},
		{http.MethodPost, "/api/v1/groups/" + created.ID + "/members", map[string]any{"display_name": "Intruder"}},
		{http.MethodPatch, "/api/v1/groups/" + created.ID + "/members/" + created.Members[1].ID, map[string]any{"display_name": "Hack"}},
		{http.MethodDelete, "/api/v1/groups/" + created.ID + "/members/" + created.Members[1].ID, nil},
		{http.MethodGet, "/api/v1/groups/" + created.ID + "/invites", nil},
		{http.MethodPost, "/api/v1/groups/" + created.ID + "/invites/rotate", nil},
	}
	for _, tc := range nonMemberCases {
		r := doJSONReq(t, env.handler, tc.method, tc.path, tc.body, bob.headers(), bob.cookie)
		if r.Code != http.StatusForbidden {
			t.Fatalf("non-member %s %s: expected 403, got %d (%s)", tc.method, tc.path, r.Code, r.Body.String())
		}
	}

	// Non-existent group returns 404.
	missingRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/grp_doesnotexist", nil, nil, alice.cookie)
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent group, got %d", missingRec.Code)
	}

	// 6. Member management: add placeholder, update name, remove unused placeholder, refuse member with activity.
	addRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+created.ID+"/members", map[string]any{
		"display_name": "Dana",
	}, alice.headers(), alice.cookie)
	if addRec.Code != http.StatusCreated {
		t.Fatalf("add placeholder failed (%d): %s", addRec.Code, addRec.Body.String())
	}
	var dana groupMemberDTO
	if err := json.Unmarshal(addRec.Body.Bytes(), &dana); err != nil {
		t.Fatalf("unmarshal dana: %v", err)
	}
	if dana.DisplayName != "Dana" || dana.UserID != nil || dana.PaymentMethod != "" {
		t.Fatalf("unexpected placeholder member: %+v", dana)
	}

	updRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+created.ID+"/members/"+dana.ID, map[string]any{
		"display_name": "Dana Updated",
	}, alice.headers(), alice.cookie)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update member failed (%d): %s", updRec.Code, updRec.Body.String())
	}
	var danaUpdated groupMemberDTO
	if err := json.Unmarshal(updRec.Body.Bytes(), &danaUpdated); err != nil {
		t.Fatalf("unmarshal danaUpdated: %v", err)
	}
	if danaUpdated.DisplayName != "Dana Updated" {
		t.Fatalf("expected Dana Updated, got %q", danaUpdated.DisplayName)
	}

	// Remove unused placeholder succeeds with 204.
	delUnused := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/groups/"+created.ID+"/members/"+dana.ID, nil, alice.headers(), alice.cookie)
	if delUnused.Code != http.StatusNoContent {
		t.Fatalf("expected 204 removing unused placeholder, got %d: %s", delUnused.Code, delUnused.Body.String())
	}

	// Insert an active expense involving Charlie Placeholder and verify DELETE returns 409 MEMBER_HAS_ACTIVITY.
	charliePlaceholderID := created.Members[2].ID
	seedExpense(t, env.st, seedExpenseInput{
		id:          "exp_active_1",
		groupID:     created.ID,
		title:       "Pho Dinner",
		currency:    "VND",
		amountMinor: 200000,
		paidBy:      owner.ID,
		splitType:   domain.SplitTypeEqual,
		splitScope:  domain.SplitScopeAllGroup,
		createdBy:   alice.user.ID,
		splits: []seedSplitInput{
			{memberID: owner.ID, shareMinor: 100000},
			{memberID: charliePlaceholderID, shareMinor: 100000},
		},
	})

	delBusy := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/groups/"+created.ID+"/members/"+charliePlaceholderID, nil, alice.headers(), alice.cookie)
	if delBusy.Code != http.StatusConflict {
		t.Fatalf("expected 409 removing member with expense activity, got %d: %s", delBusy.Code, delBusy.Body.String())
	}
	if envErr := decodeErrorEnvelope(t, delBusy); envErr.Error.Code != "MEMBER_HAS_ACTIVITY" {
		t.Fatalf("expected MEMBER_HAS_ACTIVITY, got %q", envErr.Error.Code)
	}

	// Verify GET group populates total_spend_by_currency cleanly.
	getAfterExp := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+created.ID, nil, nil, alice.cookie)
	if getAfterExp.Code != http.StatusOK {
		t.Fatalf("get group failed (%d)", getAfterExp.Code)
	}
	var gotGroup groupDTO
	if err := json.Unmarshal(getAfterExp.Body.Bytes(), &gotGroup); err != nil {
		t.Fatalf("unmarshal gotGroup: %v", err)
	}
	if gotGroup.TotalSpendByCurrency["VND"] != 200000 {
		t.Fatalf("expected VND total spend 200000, got %v", gotGroup.TotalSpendByCurrency)
	}

	// Owner can delete group cleanly even with existing expenses.
	delGroup := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/groups/"+created.ID, nil, alice.headers(), alice.cookie)
	if delGroup.Code != http.StatusNoContent {
		t.Fatalf("expected 204 deleting group with expenses, got %d: %s", delGroup.Code, delGroup.Body.String())
	}
	getDeleted := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+created.ID, nil, nil, alice.cookie)
	if getDeleted.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after group deletion, got %d", getDeleted.Code)
	}
}

func TestInvitePreviewRotationAndClaimSeat(t *testing.T) {
	env := newGroupTestEnv(t, config.Config{BaseURL: "https://split.example.com"})
	alice := env.registerUser(t, "Alice", "alice@example.com", "etransfer", "alice@bank.ca")
	bob := env.registerUser(t, "Bob", "bob@example.com", "venmo", "@bob-pay")
	charlie := env.registerUser(t, "Charlie", "charlie@example.com", "zelle", "charlie@zelle.me")

	// Create group with 1 placeholder seat ("Bob Seat").
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":                 "Ski Cabin",
		"default_currency":     "USD",
		"available_currencies": []string{"USD", "CAD"},
		"initial_members":      []string{"Bob Seat"},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d): %s", rec.Code, rec.Body.String())
	}
	var grp groupDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &grp); err != nil {
		t.Fatalf("unmarshal group: %v", err)
	}
	bobSeatID := grp.Members[1].ID

	// GET /invites returns token and full URL.
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, nil, alice.cookie)
	if invRec.Code != http.StatusOK {
		t.Fatalf("get invite failed (%d): %s", invRec.Code, invRec.Body.String())
	}
	var inv inviteResponse
	if err := json.Unmarshal(invRec.Body.Bytes(), &inv); err != nil {
		t.Fatalf("unmarshal invite: %v", err)
	}
	if inv.GroupID != grp.ID || len(inv.InviteToken) < 20 {
		t.Fatalf("unexpected invite response: %+v", inv)
	}
	if inv.InviteURL != "https://split.example.com/join/"+inv.InviteToken {
		t.Fatalf("unexpected invite URL %q", inv.InviteURL)
	}

	// Rotate invite token (with idempotency key).
	rotRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/invites/rotate", nil, alice.headers(map[string]string{
		IdempotencyKeyHeader: "rot-1",
	}), alice.cookie)
	if rotRec.Code != http.StatusOK {
		t.Fatalf("rotate invite failed (%d): %s", rotRec.Code, rotRec.Body.String())
	}
	var rotated inviteResponse
	if err := json.Unmarshal(rotRec.Body.Bytes(), &rotated); err != nil {
		t.Fatalf("unmarshal rotated: %v", err)
	}
	if rotated.InviteToken == "" || rotated.InviteToken == inv.InviteToken {
		t.Fatalf("expected rotated token to differ from old token %q", inv.InviteToken)
	}

	// Old token MUST fail on preview and join!
	oldPreview := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+inv.InviteToken, nil, nil)
	if oldPreview.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for rotated-out token preview, got %d", oldPreview.Code)
	}
	oldJoin := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": bobSeatID,
	}, bob.headers(), bob.cookie)
	if oldJoin.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for rotated-out token join, got %d", oldJoin.Code)
	}

	// Public unauthenticated preview works with new token.
	pubPreview := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+rotated.InviteToken, nil, nil)
	if pubPreview.Code != http.StatusOK {
		t.Fatalf("public preview failed (%d): %s", pubPreview.Code, pubPreview.Body.String())
	}
	var prev invitePreviewResponse
	if err := json.Unmarshal(pubPreview.Body.Bytes(), &prev); err != nil {
		t.Fatalf("unmarshal preview: %v", err)
	}
	if prev.GroupID != grp.ID || prev.GroupName != "Ski Cabin" || prev.MemberCount != 2 || prev.AlreadyMember {
		t.Fatalf("unexpected public preview: %+v", prev)
	}
	if len(prev.UnclaimedMembers) != 1 || prev.UnclaimedMembers[0].ID != bobSeatID {
		t.Fatalf("expected 1 unclaimed seat %s, got %+v", bobSeatID, prev.UnclaimedMembers)
	}

	// Authenticated preview for Alice shows already_member=true and current_member_id.
	alicePreview := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+rotated.InviteToken, nil, nil, alice.cookie)
	if alicePreview.Code != http.StatusOK {
		t.Fatalf("alice preview failed (%d)", alicePreview.Code)
	}
	var alicePrev invitePreviewResponse
	if err := json.Unmarshal(alicePreview.Body.Bytes(), &alicePrev); err != nil {
		t.Fatalf("unmarshal alice preview: %v", err)
	}
	if !alicePrev.AlreadyMember || alicePrev.CurrentMemberID != grp.Members[0].ID {
		t.Fatalf("expected already_member=true with owner member ID, got %+v", alicePrev)
	}

	// Bob claims the placeholder seat.
	claimRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+rotated.InviteToken, map[string]any{
		"claim_member_id": bobSeatID,
	}, bob.headers(), bob.cookie)
	if claimRec.Code != http.StatusOK {
		t.Fatalf("bob claim seat failed (%d): %s", claimRec.Code, claimRec.Body.String())
	}
	var claimed joinGroupResponse
	if err := json.Unmarshal(claimRec.Body.Bytes(), &claimed); err != nil {
		t.Fatalf("unmarshal claim response: %v", err)
	}
	if claimed.Member.ID != bobSeatID || claimed.Member.UserID == nil || *claimed.Member.UserID != bob.user.ID {
		t.Fatalf("unexpected claimed member: %+v", claimed.Member)
	}
	if claimed.Member.ClaimedAt == nil {
		t.Fatalf("expected claimed_at to be populated")
	}
	if claimed.Member.PaymentMethod != "venmo" || claimed.Member.PaymentHandle != "@bob-pay" {
		t.Fatalf("expected Bob's payment info via LEFT JOIN users, got %q / %q", claimed.Member.PaymentMethod, claimed.Member.PaymentHandle)
	}
	if claimed.BackfilledExpenseCount != 0 {
		t.Fatalf("expected 0 backfilled expenses on claim seat, got %d", claimed.BackfilledExpenseCount)
	}

	// Charlie attempting to double-claim the SAME seat MUST be rejected with 409 SEAT_ALREADY_CLAIMED!
	doubleClaim := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+rotated.InviteToken, map[string]any{
		"claim_member_id": bobSeatID,
	}, charlie.headers(), charlie.cookie)
	if doubleClaim.Code != http.StatusConflict {
		t.Fatalf("expected 409 on double-claim, got %d: %s", doubleClaim.Code, doubleClaim.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, doubleClaim); errEnv.Error.Code != "SEAT_ALREADY_CLAIMED" {
		t.Fatalf("expected SEAT_ALREADY_CLAIMED, got %q", errEnv.Error.Code)
	}

	// Bob attempting to join again MUST be rejected with 409 ALREADY_MEMBER!
	rejoinBob := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+rotated.InviteToken, map[string]any{
		"display_name": "Bob Again",
	}, bob.headers(), bob.cookie)
	if rejoinBob.Code != http.StatusConflict {
		t.Fatalf("expected 409 for already member, got %d: %s", rejoinBob.Code, rejoinBob.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, rejoinBob); errEnv.Error.Code != "ALREADY_MEMBER" {
		t.Fatalf("expected ALREADY_MEMBER, got %q", errEnv.Error.Code)
	}

	// Non-owner Bob cannot delete the group (403).
	bobDelete := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/groups/"+grp.ID, nil, bob.headers(), bob.cookie)
	if bobDelete.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when non-owner tries to delete group, got %d", bobDelete.Code)
	}
}

func TestJoinAsNewMemberWithHistoricalBackfill(t *testing.T) {
	env := newGroupTestEnv(t, config.Config{BaseURL: ""})
	alice := env.registerUser(t, "Alice", "alice@example.com", "etransfer", "alice@bank.ca")
	bob := env.registerUser(t, "Bob", "bob@example.com", "venmo", "@bob")
	charlie := env.registerUser(t, "Charlie", "charlie@example.com", "cashapp", "$charlie")
	dana := env.registerUser(t, "Dana", "dana@example.com", "", "")

	// Create group and have Bob join first.
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":                 "Road Trip",
		"default_currency":     "USD",
		"available_currencies": []string{"USD", "VND"},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d)", rec.Code)
	}
	var grp groupDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &grp); err != nil {
		t.Fatalf("unmarshal group: %v", err)
	}
	aliceMemberID := grp.Members[0].ID

	// Verify invite URL falls back to request Host/Scheme when cfg.BaseURL is empty.
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, map[string]string{
		"X-Forwarded-Proto": "https",
	}, alice.cookie)
	if invRec.Code != http.StatusOK {
		t.Fatalf("get invite failed (%d)", invRec.Code)
	}
	var inv inviteResponse
	if err := json.Unmarshal(invRec.Body.Bytes(), &inv); err != nil {
		t.Fatalf("unmarshal invite: %v", err)
	}
	if !strings.HasPrefix(inv.InviteURL, "https://example.com/join/") || inv.BackfillEligibleExpenseCount != 0 {
		t.Fatalf("expected https://example.com/join/... with 0 eligible expenses, got %+v", inv)
	}

	// Bob joins normally (no expenses yet).
	bobJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{}, bob.headers(), bob.cookie)
	if bobJoinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", bobJoinRec.Code, bobJoinRec.Body.String())
	}
	var bobJoined joinGroupResponse
	if err := json.Unmarshal(bobJoinRec.Body.Bytes(), &bobJoined); err != nil {
		t.Fatalf("unmarshal bob join: %v", err)
	}
	bobMemberID := bobJoined.Member.ID

	// Seed 6 expenses with varied eligibility:
	// E1: Eligible — equal + all_group, unsettled non-payer.
	seedExpense(t, env.st, seedExpenseInput{
		id:          "exp_eligible_1",
		groupID:     grp.ID,
		title:       "Gas",
		currency:    "USD",
		amountMinor: 3000,
		paidBy:      aliceMemberID,
		splitType:   domain.SplitTypeEqual,
		splitScope:  domain.SplitScopeAllGroup,
		createdBy:   alice.user.ID,
		splits: []seedSplitInput{
			{memberID: aliceMemberID, shareMinor: 1500},
			{memberID: bobMemberID, shareMinor: 1500},
		},
	})

	// E2: Eligible — equal + all_group with odd remainder (1000 minor across 3 -> 334, 333, 333).
	seedExpense(t, env.st, seedExpenseInput{
		id:          "exp_eligible_2",
		groupID:     grp.ID,
		title:       "Snacks",
		currency:    "USD",
		amountMinor: 1000,
		paidBy:      bobMemberID,
		splitType:   domain.SplitTypeEqual,
		splitScope:  domain.SplitScopeAllGroup,
		createdBy:   bob.user.ID,
		splits: []seedSplitInput{
			{memberID: aliceMemberID, shareMinor: 500},
			{memberID: bobMemberID, shareMinor: 500},
		},
	})

	// E3: NOT eligible — non-payer (Bob) already settled 1000 minor.
	seedExpense(t, env.st, seedExpenseInput{
		id:          "exp_settled_nonpayer",
		groupID:     grp.ID,
		title:       "Settled Hotel",
		currency:    "USD",
		amountMinor: 2000,
		paidBy:      aliceMemberID,
		splitType:   domain.SplitTypeEqual,
		splitScope:  domain.SplitScopeAllGroup,
		createdBy:   alice.user.ID,
		splits: []seedSplitInput{
			{memberID: aliceMemberID, shareMinor: 1000},
			{memberID: bobMemberID, shareMinor: 1000, paidMinor: 1000},
		},
	})

	// E4: NOT eligible — exact split.
	seedExpense(t, env.st, seedExpenseInput{
		id:          "exp_exact",
		groupID:     grp.ID,
		title:       "Exact Tickets",
		currency:    "USD",
		amountMinor: 5000,
		paidBy:      aliceMemberID,
		splitType:   domain.SplitTypeExact,
		splitScope:  domain.SplitScopeAllGroup,
		createdBy:   alice.user.ID,
		splits: []seedSplitInput{
			{memberID: aliceMemberID, shareMinor: 3000},
			{memberID: bobMemberID, shareMinor: 2000},
		},
	})

	// E5: NOT eligible — selected_members scope.
	seedExpense(t, env.st, seedExpenseInput{
		id:          "exp_selected",
		groupID:     grp.ID,
		title:       "Coffee for Two",
		currency:    "USD",
		amountMinor: 1200,
		paidBy:      aliceMemberID,
		splitType:   domain.SplitTypeEqual,
		splitScope:  domain.SplitScopeSelectedMembers,
		createdBy:   alice.user.ID,
		splits: []seedSplitInput{
			{memberID: aliceMemberID, shareMinor: 600},
			{memberID: bobMemberID, shareMinor: 600},
		},
	})

	// E6: NOT eligible — soft-deleted.
	seedExpense(t, env.st, seedExpenseInput{
		id:          "exp_deleted",
		groupID:     grp.ID,
		title:       "Deleted Expense",
		currency:    "USD",
		amountMinor: 4000,
		paidBy:      aliceMemberID,
		splitType:   domain.SplitTypeEqual,
		splitScope:  domain.SplitScopeAllGroup,
		createdBy:   alice.user.ID,
		deleted:     true,
		splits: []seedSplitInput{
			{memberID: aliceMemberID, shareMinor: 2000},
			{memberID: bobMemberID, shareMinor: 2000},
		},
	})

	// GET /invites, POST /invites/rotate, and invite preview MUST all report 2 backfill-eligible expenses.
	invAfterRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, nil, alice.cookie)
	var invAfter inviteResponse
	if err := json.Unmarshal(invAfterRec.Body.Bytes(), &invAfter); err != nil || invAfterRec.Code != http.StatusOK || invAfter.BackfillEligibleExpenseCount != 2 {
		t.Fatalf("GET /invites expected 2 backfill-eligible, got status=%d resp=%+v", invAfterRec.Code, invAfter)
	}
	rotRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/invites/rotate", nil, alice.headers(), alice.cookie)
	var rot inviteResponse
	if err := json.Unmarshal(rotRec.Body.Bytes(), &rot); err != nil || rotRec.Code != http.StatusOK || rot.BackfillEligibleExpenseCount != 2 {
		t.Fatalf("POST /invites/rotate expected 2 backfill-eligible, got status=%d resp=%+v", rotRec.Code, rot)
	}
	inv = rot

	previewRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+inv.InviteToken, nil, nil, charlie.cookie)
	if previewRec.Code != http.StatusOK {
		t.Fatalf("preview failed (%d): %s", previewRec.Code, previewRec.Body.String())
	}
	var preview invitePreviewResponse
	if err := json.Unmarshal(previewRec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("unmarshal preview: %v", err)
	}
	if preview.BackfillEligibleExpenseCount != 2 || preview.BackfillEligibleCount != 2 {
		t.Fatalf("expected 2 backfill eligible expenses, got %+v", preview)
	}

	// Adding a placeholder member WITHOUT backfill (omitted or false) leaves existing splits untouched.
	for _, payload := range []map[string]any{
		{"display_name": "Guest Omitted"},
		{"display_name": "Guest False", "backfill_historical": false},
	} {
		noBfRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/members", payload, alice.headers(), alice.cookie)
		var noBf addMemberResponse
		if noBfRec.Code != http.StatusCreated || json.Unmarshal(noBfRec.Body.Bytes(), &noBf) != nil || noBf.BackfilledExpenseCount != 0 || noBf.UserID != nil {
			t.Fatalf("add placeholder without backfill: status=%d resp=%+v", noBfRec.Code, noBf)
		}
	}
	if got := loadSplitsForTest(t, env.st, "exp_eligible_1"); len(got) != 2 {
		t.Fatalf("expected exp_eligible_1 to remain at 2 splits, got %d", len(got))
	}

	// Charlie joins WITH add_to_historical_equal_expenses=true (frontend payload name).
	charlieJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"display_name":                     "Charlie C.",
		"add_to_historical_equal_expenses": true,
	}, charlie.headers(), charlie.cookie)
	if charlieJoinRec.Code != http.StatusOK {
		t.Fatalf("charlie join failed (%d): %s", charlieJoinRec.Code, charlieJoinRec.Body.String())
	}
	var charlieJoined joinGroupResponse
	if err := json.Unmarshal(charlieJoinRec.Body.Bytes(), &charlieJoined); err != nil {
		t.Fatalf("unmarshal charlie join: %v", err)
	}
	if charlieJoined.BackfilledExpenseCount != 2 {
		t.Fatalf("expected backfilled_expense_count=2, got %d", charlieJoined.BackfilledExpenseCount)
	}
	charlieMemberID := charlieJoined.Member.ID

	// Verify E1 splits: 3 members, 1000 each.
	e1Splits := loadSplitsForTest(t, env.st, "exp_eligible_1")
	if len(e1Splits) != 3 {
		t.Fatalf("expected 3 splits on exp_eligible_1, got %d", len(e1Splits))
	}
	var e1Sum int64
	for _, sp := range e1Splits {
		e1Sum += sp.ShareMinor
		if sp.ShareMinor != 1000 {
			t.Fatalf("expected 1000 share on exp_eligible_1 for %s, got %d", sp.MemberID, sp.ShareMinor)
		}
	}
	if e1Sum != 3000 {
		t.Fatalf("expected exp_eligible_1 sum 3000, got %d", e1Sum)
	}

	// Verify E2 splits: 3 members summing exactly to 1000 (334, 333, 333).
	e2Splits := loadSplitsForTest(t, env.st, "exp_eligible_2")
	if len(e2Splits) != 3 {
		t.Fatalf("expected 3 splits on exp_eligible_2, got %d", len(e2Splits))
	}
	var e2Sum int64
	foundCharlie := false
	for _, sp := range e2Splits {
		e2Sum += sp.ShareMinor
		if sp.ShareMinor != 333 && sp.ShareMinor != 334 {
			t.Fatalf("unexpected share %d on exp_eligible_2", sp.ShareMinor)
		}
		if sp.MemberID == charlieMemberID {
			foundCharlie = true
		}
	}
	if e2Sum != 1000 || !foundCharlie {
		t.Fatalf("expected exp_eligible_2 sum 1000 including Charlie, sum=%d foundCharlie=%v", e2Sum, foundCharlie)
	}

	// Verify E3 (settled), E4 (exact), E5 (selected_members), and E6 (deleted) were NOT touched!
	for _, untouchedID := range []string{"exp_settled_nonpayer", "exp_exact", "exp_selected", "exp_deleted"} {
		sps := loadSplitsForTest(t, env.st, untouchedID)
		if len(sps) != 2 {
			t.Fatalf("expected %s to remain untouched with 2 splits, got %d", untouchedID, len(sps))
		}
		for _, sp := range sps {
			if sp.MemberID == charlieMemberID {
				t.Fatalf("expected Charlie NOT to be added to %s", untouchedID)
			}
		}
	}

	// Dana joins with backfill_historical=false (and no display_name -> defaults to user.Name "Dana").
	danaJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"backfill_historical": false,
	}, dana.headers(), dana.cookie)
	if danaJoinRec.Code != http.StatusOK {
		t.Fatalf("dana join failed (%d): %s", danaJoinRec.Code, danaJoinRec.Body.String())
	}
	var danaJoined joinGroupResponse
	if err := json.Unmarshal(danaJoinRec.Body.Bytes(), &danaJoined); err != nil {
		t.Fatalf("unmarshal dana join: %v", err)
	}
	if danaJoined.Member.DisplayName != "Dana" || danaJoined.BackfilledExpenseCount != 0 {
		t.Fatalf("unexpected dana join response: %+v", danaJoined)
	}
	if got := loadSplitsForTest(t, env.st, "exp_eligible_1"); len(got) != 3 {
		t.Fatalf("expected exp_eligible_1 to still have 3 splits after Dana joined without backfill, got %d", len(got))
	}

	// Adding placeholder members WITH backfill_historical=true and add_to_historical_equal_expenses=true backfills ONLY the 2 eligible expenses.
	for i, payload := range []map[string]any{
		{"display_name": "Placeholder Eve", "backfill_historical": true},
		{"display_name": "Placeholder Frank", "add_to_historical_equal_expenses": true},
	} {
		phRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/members", payload, alice.headers(), alice.cookie)
		var ph addMemberResponse
		if phRec.Code != http.StatusCreated || json.Unmarshal(phRec.Body.Bytes(), &ph) != nil || ph.BackfilledExpenseCount != 2 || ph.UserID != nil {
			t.Fatalf("add placeholder with backfill[%d]: status=%d resp=%+v", i, phRec.Code, ph)
		}
		e1After := loadSplitsForTest(t, env.st, "exp_eligible_1")
		if len(e1After) != 4+i {
			t.Fatalf("expected %d splits on exp_eligible_1 after placeholder[%d], got %d", 4+i, i, len(e1After))
		}
		var sum int64
		for _, sp := range e1After {
			sum += sp.ShareMinor
		}
		if sum != 3000 {
			t.Fatalf("expected exact sum conservation 3000, got %d", sum)
		}
	}
	for _, untouchedID := range []string{"exp_settled_nonpayer", "exp_exact", "exp_selected", "exp_deleted"} {
		if sps := loadSplitsForTest(t, env.st, untouchedID); len(sps) != 2 {
			t.Fatalf("expected %s to remain at 2 splits after placeholder backfill, got %d", untouchedID, len(sps))
		}
	}
}

func TestBearerScopesOnGroupAndInviteRoutes(t *testing.T) {
	env := newGroupTestEnv(t, config.Config{BaseURL: "https://split.example.com"})
	alice := env.registerUser(t, "Alice", "alice@example.com", "", "")

	readOnlyTok, _, err := env.authSvc.CreateAPIToken(context.Background(), alice.user.ID, "reader", []string{auth.ScopeReadGroups})
	if err != nil {
		t.Fatalf("create read token: %v", err)
	}
	manageInvitesTok, _, err := env.authSvc.CreateAPIToken(context.Background(), alice.user.ID, "inviter", []string{auth.ScopeManageInvites})
	if err != nil {
		t.Fatalf("create invite token: %v", err)
	}
	expensesOnlyTok, _, err := env.authSvc.CreateAPIToken(context.Background(), alice.user.ID, "expenses", []string{auth.ScopeWriteExpenses})
	if err != nil {
		t.Fatalf("create expenses token: %v", err)
	}

	// Create a group using session.
	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Scoped Group",
		"default_currency": "USD",
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d)", rec.Code)
	}
	var grp groupDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &grp)

	// read:groups can GET groups, but CANNOT GET invites, POST groups, or rotate invites.
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups", nil, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	}); r.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /groups with read:groups, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	}); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 GET /invites with read:groups, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             "Blocked",
		"default_currency": "USD",
	}, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	}); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 POST /groups with read:groups, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/invites/rotate", nil, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	}); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 rotate with read:groups, got %d", r.Code)
	}

	// manage:invites can GET and rotate invites.
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, map[string]string{
		"Authorization": "Bearer " + manageInvitesTok,
	}); r.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /invites with manage:invites, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/invites/rotate", nil, map[string]string{
		"Authorization": "Bearer " + manageInvitesTok,
	}); r.Code != http.StatusOK {
		t.Fatalf("expected 200 rotate with manage:invites, got %d", r.Code)
	}

	// write:expenses cannot GET /invites (403 INSUFFICIENT_SCOPE).
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, map[string]string{
		"Authorization": "Bearer " + expensesOnlyTok,
	}); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 GET /invites with write:expenses only, got %d", r.Code)
	}
}

type seedSplitInput struct {
	memberID   string
	shareMinor int64
	paidMinor  int64 // what this member already paid toward the expense
}

type seedExpenseInput struct {
	id          string
	groupID     string
	title       string
	currency    string
	amountMinor int64
	paidBy      string
	splitType   domain.SplitType
	splitScope  domain.SplitScope
	createdBy   string
	deleted     bool
	splits      []seedSplitInput
}

func seedExpense(t *testing.T, st *store.Store, in seedExpenseInput) {
	t.Helper()
	var deletedAt any
	if in.deleted {
		deletedAt = "2026-01-02T00:00:00Z"
	}
	_, err := st.DB().Exec(
		`INSERT INTO expenses (
			id, group_id, title, paid_currency, paid_amount_minor,
			settle_currency, settle_amount_minor, paid_by_member_id,
			split_type, split_scope, expense_date, created_by, deleted_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '2026-01-01', ?, ?)`,
		in.id, in.groupID, in.title, in.currency, in.amountMinor,
		in.currency, in.amountMinor, in.paidBy,
		string(in.splitType), string(in.splitScope), in.createdBy, deletedAt,
	)
	if err != nil {
		t.Fatalf("seed expense %s: %v", in.id, err)
	}
	for _, sp := range in.splits {
		if _, err := st.DB().Exec(
			`INSERT INTO expense_splits (expense_id, member_id, share_minor) VALUES (?, ?, ?)`,
			in.id, sp.memberID, sp.shareMinor,
		); err != nil {
			t.Fatalf("seed expense split %s/%s: %v", in.id, sp.memberID, err)
		}
		if sp.paidMinor == 0 {
			continue
		}
		if _, err := st.DB().Exec(
			`INSERT INTO settlements (
				id, group_id, from_member_id, to_member_id, currency, amount_minor, expense_id, payment_method, created_by
			) VALUES (?, ?, ?, ?, ?, ?, ?, 'cash', ?)`,
			store.NewID("stl"), in.groupID, sp.memberID, in.paidBy, in.currency, sp.paidMinor, in.id, in.createdBy,
		); err != nil {
			t.Fatalf("seed payment %s/%s: %v", in.id, sp.memberID, err)
		}
	}
}

func loadSplitsForTest(t *testing.T, st *store.Store, expenseID string) []domain.ExpenseSplit {
	t.Helper()
	rows, err := st.DB().Query(
		`SELECT expense_id, member_id, share_minor
		 FROM expense_splits
		 WHERE expense_id = ?
		 ORDER BY member_id ASC`,
		expenseID,
	)
	if err != nil {
		t.Fatalf("query splits for %s: %v", expenseID, err)
	}
	defer rows.Close()

	var out []domain.ExpenseSplit
	for rows.Next() {
		var sp domain.ExpenseSplit
		if err := rows.Scan(&sp.ExpenseID, &sp.MemberID, &sp.ShareMinor); err != nil {
			t.Fatalf("scan split: %v", err)
		}
		out = append(out, sp)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows err: %v", err)
	}
	return out
}
