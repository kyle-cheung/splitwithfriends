package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
)

type failingMockExtractor struct {
	err error
}

func (f failingMockExtractor) ProviderName() string { return "failing-mock" }

func (f failingMockExtractor) Extract(_ context.Context, _ []byte, _ string) (*receipt.RawExtraction, error) {
	return nil, f.err
}

func TestHardeningB1_F01_PatchItemizedPayerRecompilesSplits(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f01@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob-f01@example.com", "", "")

	g := env.createGroup(t, alice, "Dinner F01", "USD", []string{"Bob"})
	var aliceMemID, bobMemID string
	for _, m := range g.Members {
		if m.UserID != nil && *m.UserID == alice.user.ID {
			aliceMemID = m.ID
		} else if m.DisplayName == "Bob" {
			bobMemID = m.ID
		}
	}

	// Bob joins via group invite claiming his seat so he is a full group member.
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/invites", nil, nil, alice.cookie)
	if invRec.Code != http.StatusOK {
		t.Fatalf("get invite failed (%d): %s", invRec.Code, invRec.Body.String())
	}
	var inv inviteResponse
	if err := json.Unmarshal(invRec.Body.Bytes(), &inv); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": bobMemID,
	}, bob.headers(), bob.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	// Create itemized expense with Alice as payer and unclaimed $30 item (defaults to payer Alice).
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses/itemized", map[string]any{
		"title":             "Sushi",
		"paid_currency":     "USD",
		"settle_currency":   "USD",
		"paid_by_member_id": aliceMemID,
		"items": []map[string]any{
			{"description": "Omakase", "quantity": 1, "amount_minor": 3000},
		},
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create itemized failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var created itemizedDetailResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode itemized: %v", err)
	}

	// PATCH /api/v1/expenses/{id} changing payer from Alice to Bob.
	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+created.Expense.ID, map[string]any{
		"paid_by_member_id": bobMemID,
	}, alice.headers(), alice.cookie)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch payer failed (%d): %s", patchRec.Code, patchRec.Body.String())
	}
	var patched expenseResponse
	if err := json.Unmarshal(patchRec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode patched expense: %v", err)
	}
	if patched.PaidByMemberID != bobMemID {
		t.Fatalf("expected payer=%s, got %s", bobMemID, patched.PaidByMemberID)
	}

	var aliceShare, bobShare int64
	for _, sp := range patched.Splits {
		switch sp.MemberID {
		case aliceMemID:
			aliceShare = sp.ShareMinor
		case bobMemID:
			bobShare = sp.ShareMinor
		}
	}
	if aliceShare != 0 {
		t.Fatalf("expected old payer Alice to owe 0 after payer switch, got %d", aliceShare)
	}
	if bobShare != 3000 {
		t.Fatalf("expected new payer Bob to hold unclaimed 3000 share, got %d", bobShare)
	}
}

func TestHardeningB1_F03_F04_F07_AccessScopeReleaseSeatAndErrors(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f04@example.com", "venmo", "@alice")
	dave := env.registerUser(t, "Dave", "dave-f04@example.com", "", "")
	eve := env.registerUser(t, "Eve", "eve-f04@example.com", "", "")

	g := env.createGroup(t, alice, "Ski Trip", "USD", []string{"Josh", "Charlie"})
	var aliceMemID, joshMemID, charlieMemID string
	for _, m := range g.Members {
		if m.AccessScope != "group" {
			t.Fatalf("expected group member access_scope=group, got %q on %+v", m.AccessScope, m)
		}
		switch m.DisplayName {
		case "Alice":
			aliceMemID = m.ID
		case "Josh":
			joshMemID = m.ID
		case "Charlie":
			charlieMemID = m.ID
		}
	}

	// Give Josh activity on Expense 1 so Josh cannot be claimed via share link on Expense 2.
	exp1Rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses", map[string]any{
		"title":             "Lift Tickets",
		"paid_currency":     "USD",
		"paid_amount_minor": 2000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"participant_ids":   []string{aliceMemID, joshMemID},
	}, alice.headers(), alice.cookie)
	if exp1Rec.Code != http.StatusCreated {
		t.Fatalf("create exp1 failed (%d): %s", exp1Rec.Code, exp1Rec.Body.String())
	}

	// Create itemized Expense 2 and generate a share link.
	exp2Rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses/itemized", map[string]any{
		"title":             "Apres Ski",
		"paid_currency":     "USD",
		"paid_by_member_id": aliceMemID,
		"items": []map[string]any{
			{"description": "Fondue", "quantity": 1, "amount_minor": 4000, "member_ids": []string{charlieMemID}},
			{"description": "Cocoa", "quantity": 1, "amount_minor": 1000},
		},
	}, alice.headers(), alice.cookie)
	if exp2Rec.Code != http.StatusCreated {
		t.Fatalf("create exp2 failed (%d): %s", exp2Rec.Code, exp2Rec.Body.String())
	}
	var exp2 itemizedDetailResponse
	if err := json.Unmarshal(exp2Rec.Body.Bytes(), &exp2); err != nil {
		t.Fatalf("decode exp2: %v", err)
	}
	linkRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp2.Expense.ID+"/share-link", nil, alice.headers(), alice.cookie)
	if linkRec.Code != http.StatusOK {
		t.Fatalf("share-link failed (%d): %s", linkRec.Code, linkRec.Body.String())
	}
	var link shareLinkResponse
	_ = json.Unmarshal(linkRec.Body.Bytes(), &link)

	// F04: Dave tries to claim Josh (who has activity on exp1) via share link -> 409 SEAT_REQUIRES_GROUP_INVITE.
	claimJoshRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+link.ShareToken+"/join", map[string]any{
		"member_id": joshMemID,
	}, dave.headers(), dave.cookie)
	if claimJoshRec.Code != http.StatusConflict || !strings.Contains(claimJoshRec.Body.String(), "SEAT_REQUIRES_GROUP_INVITE") {
		t.Fatalf("expected 409 SEAT_REQUIRES_GROUP_INVITE, got %d: %s", claimJoshRec.Code, claimJoshRec.Body.String())
	}

	// Dave joins Expense 2 as a new expense_only guest.
	daveJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+link.ShareToken+"/join", map[string]any{
		"display_name": "Dave Guest",
	}, dave.headers(), dave.cookie)
	if daveJoinRec.Code != http.StatusOK {
		t.Fatalf("dave guest join failed (%d): %s", daveJoinRec.Code, daveJoinRec.Body.String())
	}
	var daveJoined sharedExpenseResponse
	_ = json.Unmarshal(daveJoinRec.Body.Bytes(), &daveJoined)
	daveMemID := *daveJoined.ViewerMemberID

	// F03: GET /api/v1/groups/{id}/members exposes access_scope="expense_only" on Dave.
	listMemRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/members", nil, nil, alice.cookie)
	if listMemRec.Code != http.StatusOK {
		t.Fatalf("list members failed (%d): %s", listMemRec.Code, listMemRec.Body.String())
	}
	var listMem struct {
		Members []groupMemberDTO `json:"members"`
	}
	_ = json.Unmarshal(listMemRec.Body.Bytes(), &listMem)
	foundDaveScope := ""
	for _, m := range listMem.Members {
		if m.ID == daveMemID {
			foundDaveScope = m.AccessScope
		}
	}
	if foundDaveScope != "expense_only" {
		t.Fatalf("expected Dave access_scope=expense_only, got %q", foundDaveScope)
	}

	// F27: Promoting an expense_only guest to owner returns 400 VALIDATION_ERROR.
	promoteRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+g.ID+"/members/"+daveMemID, map[string]any{
		"role": "owner",
	}, alice.headers(), alice.cookie)
	if promoteRec.Code != http.StatusBadRequest || !strings.Contains(promoteRec.Body.String(), "VALIDATION_ERROR") {
		t.Fatalf("expected 400 VALIDATION_ERROR when promoting expense_only guest, got %d: %s", promoteRec.Code, promoteRec.Body.String())
	}

	// F07: GET /api/v1/join/{inviteToken} for expense_only guest Dave returns already_member=false + existing_guest_member_id.
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/invites", nil, nil, alice.cookie)
	var inv inviteResponse
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)

	davePreviewRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+inv.InviteToken, nil, nil, dave.cookie)
	if davePreviewRec.Code != http.StatusOK {
		t.Fatalf("dave invite preview failed (%d): %s", davePreviewRec.Code, davePreviewRec.Body.String())
	}
	var davePreview invitePreviewResponse
	_ = json.Unmarshal(davePreviewRec.Body.Bytes(), &davePreview)
	if davePreview.AlreadyMember {
		t.Fatalf("expected already_member=false for expense_only guest Dave")
	}
	if davePreview.ExistingGuestMemberID == nil || *davePreview.ExistingGuestMemberID != daveMemID {
		t.Fatalf("expected existing_guest_member_id=%s, got %v", daveMemID, davePreview.ExistingGuestMemberID)
	}

	// Full member Alice still sees already_member=true and no existing_guest_member_id.
	alicePreviewRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+inv.InviteToken, nil, nil, alice.cookie)
	var alicePreview invitePreviewResponse
	_ = json.Unmarshal(alicePreviewRec.Body.Bytes(), &alicePreview)
	if !alicePreview.AlreadyMember || alicePreview.ExistingGuestMemberID != nil {
		t.Fatalf("expected already_member=true and nil guest id for Alice, got %+v", alicePreview)
	}

	// F07 merge conflict: Dave claims Cocoa on exp2 (same expense where Charlie already has Fondue),
	// then Dave tries to upgrade via group invite claiming Charlie -> 409 SEAT_MERGE_CONFLICT.
	on := true
	claimRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+exp2.Expense.ID+"/items/"+exp2.Items[1].ID+"/claims", map[string]any{
		"member_id": daveMemID,
		"on":        on,
	}, dave.headers(), dave.cookie)
	if claimRec.Code != http.StatusOK {
		t.Fatalf("dave claim cocoa failed (%d): %s", claimRec.Code, claimRec.Body.String())
	}
	mergeConflictRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": charlieMemID,
	}, dave.headers(), dave.cookie)
	if mergeConflictRec.Code != http.StatusConflict || !strings.Contains(mergeConflictRec.Body.String(), "SEAT_MERGE_CONFLICT") {
		t.Fatalf("expected 409 SEAT_MERGE_CONFLICT, got %d: %s", mergeConflictRec.Code, mergeConflictRec.Body.String())
	}

	// R06: Release seat endpoint requires manage:groups for Bearer tokens.
	writeOnlyTok := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses})
	releaseForbidden := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+daveMemID+"/release", nil, map[string]string{
		"Authorization": "Bearer " + writeOnlyTok,
	})
	if releaseForbidden.Code != http.StatusForbidden || !strings.Contains(releaseForbidden.Body.String(), "INSUFFICIENT_SCOPE") {
		t.Fatalf("expected 403 INSUFFICIENT_SCOPE on release without manage:groups, got %d: %s", releaseForbidden.Code, releaseForbidden.Body.String())
	}

	// Eve (non-member) cannot release seat.
	releaseOutsider := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+daveMemID+"/release", nil, eve.headers(), eve.cookie)
	if releaseOutsider.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider release, got %d", releaseOutsider.Code)
	}

	// Alice releases Dave's seat -> 200 with released=true and Dave unclaimed in members list.
	releaseOK := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+daveMemID+"/release", nil, alice.headers(), alice.cookie)
	if releaseOK.Code != http.StatusOK {
		t.Fatalf("release seat failed (%d): %s", releaseOK.Code, releaseOK.Body.String())
	}
	var releaseResp struct {
		Released bool             `json:"released"`
		Members  []groupMemberDTO `json:"members"`
	}
	if err := json.Unmarshal(releaseOK.Body.Bytes(), &releaseResp); err != nil {
		t.Fatalf("decode release resp: %v", err)
	}
	if !releaseResp.Released {
		t.Fatalf("expected released=true")
	}
	for _, m := range releaseResp.Members {
		if m.ID == daveMemID && m.UserID != nil {
			t.Fatalf("expected Dave seat unclaimed after release, got user_id=%v", *m.UserID)
		}
	}
}

func TestHardeningB1_F16_F17_IdempotencyConcurrencyAndReceiptReplayGuard(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f16@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob-f16@example.com", "", "")

	g := env.createGroup(t, alice, "Idem Group", "USD", []string{"Bob"})
	var aliceMemID, bobMemID string
	for _, m := range g.Members {
		if m.UserID != nil && *m.UserID == alice.user.ID {
			aliceMemID = m.ID
		} else if m.DisplayName == "Bob" {
			bobMemID = m.ID
		}
	}

	// F16: 8 concurrent POST /api/v1/groups/{id}/expenses with identical Idempotency-Key -> only 1 expense created!
	const workers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	ids := make([]string, workers)
	codes := make([]int, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			headers := alice.headers()
			headers[IdempotencyKeyHeader] = "concurrent-idem-key-1"
			rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses", map[string]any{
				"title":             "Concurrent Coffee",
				"paid_currency":     "USD",
				"paid_amount_minor": 1200,
				"paid_by_member_id": aliceMemID,
				"split_type":        "equal",
			}, headers, alice.cookie)
			codes[idx] = rec.Code
			var exp expenseResponse
			_ = json.Unmarshal(rec.Body.Bytes(), &exp)
			ids[idx] = exp.ID
		}(i)
	}
	close(start)
	wg.Wait()

	firstID := ids[0]
	if firstID == "" {
		t.Fatalf("expected non-empty expense id, codes=%v", codes)
	}
	for i := 0; i < workers; i++ {
		if codes[i] != http.StatusCreated {
			t.Fatalf("worker %d got status %d, want 201", i, codes[i])
		}
		if ids[i] != firstID {
			t.Fatalf("worker %d got duplicate expense id %s != %s", i, ids[i], firstID)
		}
	}

	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/expenses", nil, nil, alice.cookie)
	var listResp struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Expenses) != 1 {
		t.Fatalf("expected exactly 1 expense committed for concurrent idem key, got %d", len(listResp.Expenses))
	}

	// F17: Bob joins group, creates a receipt-first expense with Idempotency-Key, then Bob's seat is released.
	// Replaying /api/v1/receipts/create-expense MUST return 403 FORBIDDEN!
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/invites", nil, nil, alice.cookie)
	var inv inviteResponse
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": bobMemID,
	}, bob.headers(), bob.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	bobHeaders := bob.headers()
	bobHeaders[IdempotencyKeyHeader] = "receipt-replay-key-1"
	rcpCreate := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"group_id":           g.ID,
		"title":              "Team Lunch",
		"currency":           "USD",
		"create_share_token": true,
		"items": []map[string]any{
			{"description": "Sandwich", "quantity": 1, "amount_minor": 1500},
		},
	}, bobHeaders, bob.cookie)
	if rcpCreate.Code != http.StatusCreated {
		t.Fatalf("bob receipt create failed (%d): %s", rcpCreate.Code, rcpCreate.Body.String())
	}

	// Alice releases Bob's seat so Bob is no longer a full member of g.
	relRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+bobMemID+"/release", nil, alice.headers(), alice.cookie)
	if relRec.Code != http.StatusOK {
		t.Fatalf("release bob seat failed (%d): %s", relRec.Code, relRec.Body.String())
	}

	// Bob replays the same Idempotency-Key -> MUST be rejected with 403 FORBIDDEN!
	replayRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"group_id": g.ID,
		"title":    "Team Lunch",
		"currency": "USD",
		"items": []map[string]any{
			{"description": "Sandwich", "quantity": 1, "amount_minor": 1500},
		},
	}, bobHeaders, bob.cookie)
	if replayRec.Code != http.StatusForbidden {
		t.Fatalf("SECURITY VIOLATION: removed member replayed /receipts/create-expense and got %d: %s", replayRec.Code, replayRec.Body.String())
	}
}

func TestHardeningB1_F18_SetItemClaimsAll(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f18@example.com", "", "")
	dave := env.registerUser(t, "Dave", "dave-f18@example.com", "", "")

	g := env.createGroup(t, alice, "Pizza Night", "USD", []string{"Bob"})
	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses/itemized", map[string]any{
		"title":         "Pizzeria",
		"paid_currency": "USD",
		"items": []map[string]any{
			{"description": "Large Pie", "quantity": 1, "amount_minor": 3000},
		},
	}, alice.headers(), alice.cookie)
	if expRec.Code != http.StatusCreated {
		t.Fatalf("create itemized failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	var detail itemizedDetailResponse
	_ = json.Unmarshal(expRec.Body.Bytes(), &detail)

	// Dave joins as expense_only guest via share link.
	linkRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+detail.Expense.ID+"/share-link", nil, alice.headers(), alice.cookie)
	var link shareLinkResponse
	_ = json.Unmarshal(linkRec.Body.Bytes(), &link)
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+link.ShareToken+"/join", map[string]any{
		"display_name": "Dave",
	}, dave.headers(), dave.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("dave join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	// Guest Dave cannot use {"all": true} -> 403 FORBIDDEN.
	guestAllRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+detail.Expense.ID+"/items/"+detail.Items[0].ID+"/claims", map[string]any{
		"all": true,
	}, dave.headers(), dave.cookie)
	if guestAllRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for guest all:true claim, got %d: %s", guestAllRec.Code, guestAllRec.Body.String())
	}

	// Organizer Alice calls {"all": true} -> server assigns all 3 active eligible members (Alice, Bob, Dave).
	allRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+detail.Expense.ID+"/items/"+detail.Items[0].ID+"/claims", map[string]any{
		"all": true,
	}, alice.headers(), alice.cookie)
	if allRec.Code != http.StatusOK {
		t.Fatalf("organizer all:true failed (%d): %s", allRec.Code, allRec.Body.String())
	}
	var updated itemizedDetailResponse
	_ = json.Unmarshal(allRec.Body.Bytes(), &updated)
	if len(updated.Items[0].Claims) != 3 {
		t.Fatalf("expected 3 claims after all:true, got %d", len(updated.Items[0].Claims))
	}
}

func TestHardeningB1_F23_RejectPaidAmountPatchOnItemized(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f23@example.com", "", "")
	g := env.createGroup(t, alice, "Brunch", "USD", nil)

	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses/itemized", map[string]any{
		"title":         "Pancakes",
		"paid_currency": "USD",
		"items": []map[string]any{
			{"description": "Stack", "quantity": 1, "amount_minor": 1500},
		},
	}, alice.headers(), alice.cookie)
	if expRec.Code != http.StatusCreated {
		t.Fatalf("create itemized failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	var detail itemizedDetailResponse
	_ = json.Unmarshal(expRec.Body.Bytes(), &detail)

	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+detail.Expense.ID, map[string]any{
		"paid_amount_minor": 9999,
	}, alice.headers(), alice.cookie)
	if patchRec.Code != http.StatusBadRequest || !strings.Contains(patchRec.Body.String(), "VALIDATION_ERROR") {
		t.Fatalf("expected 400 VALIDATION_ERROR when patching paid_amount_minor on itemized expense, got %d: %s", patchRec.Code, patchRec.Body.String())
	}
}

func TestHardeningB1_F24_ProviderErrorSanitized(t *testing.T) {
	secretErr := fmt.Errorf("%w: gemini HTTP 429: quota exceeded for AIzaSySecretKey987654321 at https://generativelanguage.googleapis.com/v1beta/models?key=AIzaSySecretKey987654321 Bearer sk-live-secret-token-xyz", receipt.ErrProviderFailed)
	env := newItemizedTestEnv(t, failingMockExtractor{err: secretErr}, 5*1024*1024)
	alice := env.registerUser(t, "Alice", "alice-f24@example.com", "", "")

	var logBuf bytes.Buffer
	origLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	rec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "receipt.png", makeTestPNGBytes(t), nil, alice.headers(), alice.cookie)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway, got %d: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	for _, secret := range []string{"AIzaSySecretKey987654321", "sk-live-secret-token-xyz", "generativelanguage.googleapis.com", "quota exceeded"} {
		if strings.Contains(body, secret) {
			t.Fatalf("SECURITY VIOLATION: response leaked upstream secret/detail %q in %s", secret, body)
		}
	}
	if !strings.Contains(body, "Receipt scanning rate limit reached") {
		t.Fatalf("expected clean static 429 message, got %s", body)
	}

	logText := logBuf.String()
	for _, secret := range []string{"AIzaSySecretKey987654321", "sk-live-secret-token-xyz", "generativelanguage.googleapis.com"} {
		if strings.Contains(logText, secret) {
			t.Fatalf("SECURITY VIOLATION: server log leaked secret/URL %q in %s", secret, logText)
		}
	}

	// Verify 503 classification returns static unavailable message.
	env503 := newItemizedTestEnv(t, failingMockExtractor{err: fmt.Errorf("%w: openai HTTP 503: upstream down", receipt.ErrProviderFailed)}, 5*1024*1024)
	alice2 := env503.registerUser(t, "Alice2", "alice2-f24@example.com", "", "")
	rec503 := doMultipartUpload(t, env503.handler, "/api/v1/receipts/scan", "image", "receipt.png", makeTestPNGBytes(t), nil, alice2.headers(), alice2.cookie)
	if rec503.Code != http.StatusBadGateway || !strings.Contains(rec503.Body.String(), "temporarily unavailable") {
		t.Fatalf("expected clean static 503 unavailable message, got %d: %s", rec503.Code, rec503.Body.String())
	}
}

func TestHardeningB1_F20_PerUserDailyScanLimiter(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	lim := newUserDailyRateLimiter(2, 24*time.Hour)
	lim.nowFunc = func() time.Time { return now }

	if ok, _ := lim.allow("u1"); !ok {
		t.Fatalf("expected 1st scan allowed")
	}
	if ok, _ := lim.allow("u1"); !ok {
		t.Fatalf("expected 2nd scan allowed")
	}
	if ok, retry := lim.allow("u1"); ok || retry <= 0 {
		t.Fatalf("expected 3rd scan rejected with positive retryAfter, got ok=%v retry=%v", ok, retry)
	}
	if ok, _ := lim.allow("u2"); !ok {
		t.Fatalf("expected independent user u2 allowed")
	}
	now = now.Add(24 * time.Hour)
	if ok, _ := lim.allow("u1"); !ok {
		t.Fatalf("expected u1 allowed after 24h window reset")
	}
}

func TestHardeningB1_F25_R02_SharedExpensePrivacyAndNetPayable(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 5*1024*1024)
	alice := env.registerUser(t, "Alice", "alice-f25@example.com", "venmo", "@alice-payer-handle")
	bob := env.registerUser(t, "Bob", "bob-f25@example.com", "venmo", "@bob-private-handle")
	dave := env.registerUser(t, "Dave", "dave-f25@example.com", "", "")

	g := env.createGroup(t, alice, "Dinner F25", "USD", []string{"Bob", "Dave"})
	var bobMemID, daveMemID string
	for _, m := range g.Members {
		switch m.DisplayName {
		case "Bob":
			bobMemID = m.ID
		case "Dave":
			daveMemID = m.ID
		}
	}

	// Bob joins the group as a full member (with his private Venmo handle).
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/invites", nil, nil, alice.cookie)
	var inv inviteResponse
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)
	_ = doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": bobMemID,
	}, bob.headers(), bob.cookie)

	// Upload a receipt and create itemized expense linked to it.
	scanRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "bistro.png", makeTestPNGBytes(t), map[string]string{
		"group_id": g.ID,
	}, alice.headers(), alice.cookie)
	if scanRec.Code != http.StatusOK {
		t.Fatalf("scan failed (%d): %s", scanRec.Code, scanRec.Body.String())
	}
	var scanResp scanReceiptResponse
	_ = json.Unmarshal(scanRec.Body.Bytes(), &scanResp)

	rfRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"group_id":           g.ID,
		"title":              "Bistro Dinner",
		"currency":           "USD",
		"receipt_id":         scanResp.ReceiptID,
		"create_share_token": true,
		"items": []map[string]any{
			{"description": "Steak", "quantity": 1, "amount_minor": 2500},
			{"description": "Salad", "quantity": 1, "amount_minor": 1500},
		},
	}, alice.headers(), alice.cookie)
	if rfRec.Code != http.StatusCreated {
		t.Fatalf("create receipt expense failed (%d): %s", rfRec.Code, rfRec.Body.String())
	}
	var rfResp createReceiptFirstExpenseResponse
	_ = json.Unmarshal(rfRec.Body.Bytes(), &rfResp)

	// 1. Anonymous GET /api/v1/shared/{token} omits user_id, role, payment handles, receipt_id; returns claimable_member_ids.
	anonRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+rfResp.ShareToken, nil, nil)
	if anonRec.Code != http.StatusOK {
		t.Fatalf("anon shared preview failed (%d): %s", anonRec.Code, anonRec.Body.String())
	}
	anonBody := anonRec.Body.String()
	for _, forbidden := range []string{"@alice-payer-handle", "@bob-private-handle", alice.user.ID, bob.user.ID, scanResp.ReceiptID, "viewer_net_minor", "viewer_payable_minor"} {
		if strings.Contains(anonBody, forbidden) {
			t.Fatalf("SECURITY VIOLATION: anonymous shared preview leaked %q", forbidden)
		}
	}
	var anonRaw struct {
		Authenticated      bool             `json:"authenticated"`
		CanAccessReceipt   bool             `json:"can_access_receipt"`
		HasReceipt         bool             `json:"has_receipt"`
		ClaimableMemberIDs []string         `json:"claimable_member_ids"`
		Members            []map[string]any `json:"members"`
	}
	if err := json.Unmarshal(anonRec.Body.Bytes(), &anonRaw); err != nil {
		t.Fatalf("decode anon raw: %v", err)
	}
	if anonRaw.Authenticated || anonRaw.CanAccessReceipt || !anonRaw.HasReceipt {
		t.Fatalf("unexpected anon flags: %+v", anonRaw)
	}
	if len(anonRaw.ClaimableMemberIDs) != 1 || anonRaw.ClaimableMemberIDs[0] != daveMemID {
		t.Fatalf("expected claimable_member_ids=[%s], got %v", daveMemID, anonRaw.ClaimableMemberIDs)
	}
	for _, m := range anonRaw.Members {
		if _, has := m["user_id"]; has {
			t.Fatalf("anonymous member must omit user_id, got %+v", m)
		}
		if _, has := m["role"]; has {
			t.Fatalf("anonymous member must omit role, got %+v", m)
		}
	}

	// 2. Bearer token WITHOUT read:groups calling GET /api/v1/shared/{token} gets unpersonalized preview.
	aliceWriteOnlyTok := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses})
	bearerRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+rfResp.ShareToken, nil, map[string]string{
		"Authorization": "Bearer " + aliceWriteOnlyTok,
	})
	if bearerRec.Code != http.StatusOK {
		t.Fatalf("bearer shared preview failed (%d): %s", bearerRec.Code, bearerRec.Body.String())
	}
	var bearerResp sharedExpenseResponse
	_ = json.Unmarshal(bearerRec.Body.Bytes(), &bearerResp)
	if bearerResp.Authenticated || bearerResp.CanAccessReceipt || strings.Contains(bearerRec.Body.String(), "@alice-payer-handle") {
		t.Fatalf("expected unpersonalized preview for Bearer token lacking read:groups, got %+v", bearerResp)
	}

	// 3. Dave joins claiming placeholder Dave and claims Salad ($15.00), then fetches GET /api/v1/shared/{token}.
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+rfResp.ShareToken+"/join", map[string]any{
		"member_id": daveMemID,
	}, dave.headers(), dave.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("dave join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}
	on := true
	claimRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+rfResp.Detail.Expense.ID+"/items/"+rfResp.Detail.Items[1].ID+"/claims", map[string]any{
		"member_id": daveMemID,
		"on":        on,
	}, dave.headers(), dave.cookie)
	if claimRec.Code != http.StatusOK {
		t.Fatalf("dave claim failed (%d): %s", claimRec.Code, claimRec.Body.String())
	}

	daveRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+rfResp.ShareToken, nil, nil, dave.cookie)
	if daveRec.Code != http.StatusOK {
		t.Fatalf("dave shared preview failed (%d): %s", daveRec.Code, daveRec.Body.String())
	}
	if strings.Contains(daveRec.Body.String(), "@bob-private-handle") {
		t.Fatalf("SECURITY VIOLATION: unrelated member Bob's payment handle leaked in shared preview")
	}
	if !strings.Contains(daveRec.Body.String(), "@alice-payer-handle") {
		t.Fatalf("expected payer Alice's payment handle to be visible to granted guest Dave")
	}
	var daveResp sharedExpenseResponse
	if err := json.Unmarshal(daveRec.Body.Bytes(), &daveResp); err != nil {
		t.Fatalf("decode dave shared preview: %v", err)
	}
	if !daveResp.CanAccessReceipt || daveResp.ReceiptID == nil || *daveResp.ReceiptID != scanResp.ReceiptID {
		t.Fatalf("expected granted guest Dave to have can_access_receipt=true and receipt_id=%s, got %+v", scanResp.ReceiptID, daveResp)
	}
	if daveResp.ViewerPayableMinor == nil || *daveResp.ViewerPayableMinor != 1500 {
		t.Fatalf("expected viewer_payable_minor=1500, got %v", daveResp.ViewerPayableMinor)
	}
	if daveResp.ViewerNetMinor == nil || *daveResp.ViewerNetMinor != -1500 {
		t.Fatalf("expected viewer_net_minor=-1500, got %v", daveResp.ViewerNetMinor)
	}
	for _, m := range daveResp.Members {
		if m.ID != rfResp.Detail.Expense.PaidByMemberID && (m.PaymentMethod != "" || m.PaymentHandle != "") {
			t.Fatalf("non-payer member %s must never include payment info, got %+v", m.ID, m)
		}
	}
}

func TestHardeningB1_F26_ReceiptCreateExpenseScopeCheck(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f26@example.com", "", "")

	writeOnlyTok := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses})
	recDenied := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"title":      "New Group Receipt",
		"group_name": "Auto Group",
		"currency":   "USD",
		"items": []map[string]any{
			{"description": "Tacos", "quantity": 1, "amount_minor": 1200},
		},
	}, map[string]string{
		"Authorization":      "Bearer " + writeOnlyTok,
		IdempotencyKeyHeader: "scope-check-key-1",
	})
	if recDenied.Code != http.StatusForbidden || !strings.Contains(recDenied.Body.String(), "INSUFFICIENT_SCOPE") {
		t.Fatalf("expected 403 INSUFFICIENT_SCOPE when omitting group_id without manage:groups, got %d: %s", recDenied.Code, recDenied.Body.String())
	}

	fullTok := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses, auth.ScopeManageGroups})
	recOK := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", map[string]any{
		"title":      "New Group Receipt",
		"group_name": "Auto Group",
		"currency":   "USD",
		"items": []map[string]any{
			{"description": "Tacos", "quantity": 1, "amount_minor": 1200},
		},
	}, map[string]string{
		"Authorization": "Bearer " + fullTok,
	})
	if recOK.Code != http.StatusCreated {
		t.Fatalf("expected 201 with write:expenses + manage:groups, got %d: %s", recOK.Code, recOK.Body.String())
	}
}

func TestHardeningB1_F29_RedactLogPathNormalizationAndCase(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"//e/secret123", "/e/[redacted]"},
		{"/E/secret123", "/e/[redacted]"},
		{"//E/secret123/extra", "/e/[redacted]/extra"},
		{"//API/V1/SHARED/secret123/join", "/api/v1/shared/[redacted]/join"},
		{"/JOIN/secret123", "/join/[redacted]"},
		{"//api/v1/join/secret123", "/api/v1/join/[redacted]"},
	}
	for _, tc := range cases {
		if got := redactLogPath(tc.in); got != tc.want {
			t.Errorf("redactLogPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if strings.Contains(redactLogPath(tc.in), "secret123") {
			t.Errorf("redactLogPath(%q) leaked secret token", tc.in)
		}
	}
}

func TestHardeningB1_R13_ExactIntegerFXConversion(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-r13@example.com", "", "")

	recG := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":                 "FX Trip",
		"default_currency":     "USD",
		"available_currencies": []string{"USD", "EUR"},
		"initial_members":      []string{"Bob"},
	}, alice.headers(), alice.cookie)
	if recG.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d): %s", recG.Code, recG.Body.String())
	}
	var g groupDTO
	_ = json.Unmarshal(recG.Body.Bytes(), &g)
	aliceMemID := g.Members[0].ID

	// 100 EUR minor @ 1.005000 (1_005_000 micros) = exact 100.5 -> half-up rounds to 101 USD minor.
	// Float64 (100 * (1005000.0 / 1e6)) produces 100.49999999999999 and rounds down to 100!
	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses", map[string]any{
		"title":             "Exact FX Standard",
		"paid_currency":     "EUR",
		"paid_amount_minor": 100,
		"settle_currency":   "USD",
		"fx_rate_micros":    1005000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
	}, alice.headers(), alice.cookie)
	if expRec.Code != http.StatusCreated {
		t.Fatalf("create standard FX expense failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	var stdExp expenseResponse
	_ = json.Unmarshal(expRec.Body.Bytes(), &stdExp)
	if stdExp.SettleAmountMinor != 101 {
		t.Fatalf("expected exact half-up settle_amount_minor=101, got %d", stdExp.SettleAmountMinor)
	}

	// Same exact check for itemized expense creation!
	itemRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses/itemized", map[string]any{
		"title":             "Exact FX Itemized",
		"paid_currency":     "EUR",
		"settle_currency":   "USD",
		"fx_rate_micros":    1005000,
		"paid_by_member_id": aliceMemID,
		"items": []map[string]any{
			{"description": "Espresso", "quantity": 1, "amount_minor": 100},
		},
	}, alice.headers(), alice.cookie)
	if itemRec.Code != http.StatusCreated {
		t.Fatalf("create itemized FX expense failed (%d): %s", itemRec.Code, itemRec.Body.String())
	}
	var itemExp itemizedDetailResponse
	_ = json.Unmarshal(itemRec.Body.Bytes(), &itemExp)
	if itemExp.Expense.SettleAmountMinor != 101 {
		t.Fatalf("expected exact half-up itemized settle_amount_minor=101, got %d", itemExp.Expense.SettleAmountMinor)
	}
}

func TestHardeningB1_R26_ReceiptImageCacheControlNoStore(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 5*1024*1024)
	alice := env.registerUser(t, "Alice", "alice-r26@example.com", "", "")

	scanRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "latte.png", makeTestPNGBytes(t), nil, alice.headers(), alice.cookie)
	if scanRec.Code != http.StatusOK {
		t.Fatalf("scan failed (%d): %s", scanRec.Code, scanRec.Body.String())
	}
	var scanResp scanReceiptResponse
	_ = json.Unmarshal(scanRec.Body.Bytes(), &scanResp)

	imgRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+scanResp.ReceiptID+"/image", nil, nil, alice.cookie)
	if imgRec.Code != http.StatusOK {
		t.Fatalf("get receipt image failed (%d): %s", imgRec.Code, imgRec.Body.String())
	}
	if got := imgRec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("expected Cache-Control=private, no-store, got %q", got)
	}
}
