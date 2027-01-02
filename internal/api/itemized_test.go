package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

type itemizedTestEnv struct {
	st      *store.Store
	authSvc *auth.Service
	handler http.Handler
}

func newItemizedTestEnv(t *testing.T, extractor receipt.Extractor, maxUploadBytes int64) *itemizedTestEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "itemized_test.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Config{
		AppEnv:                "test",
		BaseURL:               "https://split.example.com",
		ReceiptMaxUploadBytes: maxUploadBytes,
	}
	svc := receipt.NewService(extractor, maxUploadBytes)
	return &itemizedTestEnv{
		st:      st,
		authSvc: auth.NewService(st),
		handler: NewRouterWithReceiptService(st, cfg, nil, svc),
	}
}

type testSessionUser struct {
	user      domain.User
	cookie    *http.Cookie
	csrfToken string
}

func (u testSessionUser) headers() map[string]string {
	return map[string]string{CSRFHeaderName: u.csrfToken}
}

// seedLegacyShareGuest recreates a bill-only (expense_only) guest the way share links made them
// before claiming on a bill link joined the group. Share links no longer create these seats, but
// existing ones stay until the guest joins again. claimMemberID picks an unclaimed seat to take
// over; empty creates a new seat called name. Returns the guest's member ID.
func seedLegacyShareGuest(t *testing.T, st *store.Store, groupID, expenseID, userID, claimMemberID, name string) string {
	t.Helper()
	ctx := context.Background()
	memberID := claimMemberID
	if memberID != "" {
		res, err := st.DB().ExecContext(ctx,
			`UPDATE group_members SET user_id = ?, claimed_at = CURRENT_TIMESTAMP, access_scope = 'expense_only'
			 WHERE id = ? AND group_id = ? AND user_id IS NULL`,
			userID, memberID, groupID)
		if err != nil {
			t.Fatalf("seed legacy guest on seat: %v", err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("seed legacy guest: seat %s is not an unclaimed placeholder", memberID)
		}
	} else {
		memberID = store.NewID("mem")
		if _, err := st.DB().ExecContext(ctx,
			`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, claimed_at)
			 VALUES (?, ?, ?, ?, 'member', 'expense_only', CURRENT_TIMESTAMP)`,
			memberID, groupID, userID, name); err != nil {
			t.Fatalf("seed legacy guest seat: %v", err)
		}
	}
	if _, err := st.DB().ExecContext(ctx,
		`INSERT INTO expense_share_grants (expense_id, member_id) VALUES (?, ?)`, expenseID, memberID); err != nil {
		t.Fatalf("seed legacy guest grant: %v", err)
	}
	return memberID
}

func (e *itemizedTestEnv) registerUser(t *testing.T, name, email, paymentMethod, paymentHandle string) testSessionUser {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name":           name,
		"email":          email,
		"password":       "password123",
		"payment_method": paymentMethod,
		"payment_handle": paymentHandle,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("signup %s failed (%d): %s", email, rec.Code, rec.Body.String())
	}
	var resp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode signup %s: %v", email, err)
	}
	cookie := findCookie(rec.Result().Cookies(), SessionCookieName)
	if cookie == nil {
		t.Fatalf("missing session cookie for %s", email)
	}
	return testSessionUser{
		user:      resp.User,
		cookie:    cookie,
		csrfToken: resp.CSRFToken,
	}
}

func (e *itemizedTestEnv) createGroup(t *testing.T, owner testSessionUser, name, currency string, initialMembers []string) groupDTO {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodPost, "/api/v1/groups", map[string]any{
		"name":             name,
		"default_currency": currency,
		"initial_members":  initialMembers,
	}, owner.headers(), owner.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group failed (%d): %s", rec.Code, rec.Body.String())
	}
	var g groupDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &g); err != nil {
		t.Fatalf("decode group: %v", err)
	}
	return g
}

func (e *itemizedTestEnv) createBearerToken(t *testing.T, u testSessionUser, scopes []string) string {
	t.Helper()
	rec := doJSONReq(t, e.handler, http.MethodPost, "/api/v1/tokens", map[string]any{
		"name":   "test-agent",
		"scopes": scopes,
	}, u.headers(), u.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token failed (%d): %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Plaintext string `json:"plaintext"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode token: %v", err)
	}
	return resp.Plaintext
}

func makeTestPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 240, G: 240, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func doMultipartUpload(
	t *testing.T,
	handler http.Handler,
	path string,
	fieldName, fileName string,
	fileBytes []byte,
	fields map[string]string,
	headers map[string]string,
	cookies ...*http.Cookie,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if fieldName != "" {
		part, err := writer.CreateFormFile(fieldName, fileName)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		if _, err := part.Write(fileBytes); err != nil {
			t.Fatalf("write form file: %v", err)
		}
	}
	for k, v := range fields {
		if err := writer.WriteField(k, v); err != nil {
			t.Fatalf("write form field %s: %v", k, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func memberIDByName(t *testing.T, members []groupMemberDTO, name string) string {
	t.Helper()
	for _, m := range members {
		if m.DisplayName == name {
			return m.ID
		}
	}
	t.Fatalf("member %q not found in %+v", name, members)
	return ""
}

func splitShareByMember(splits []expenseSplitResponse, memberID string) int64 {
	for _, sp := range splits {
		if sp.MemberID == memberID {
			return sp.ShareMinor
		}
	}
	return 0
}

func TestItemizedV2_LiveCreationBalancesAndImmediateSettlement(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice@example.com", "venmo", "@alice")
	group := env.createGroup(t, alice, "Dinner Crew", "USD", []string{"Bob", "Carol"})

	aliceID := memberIDByName(t, group.Members, "Alice")
	bobID := memberIDByName(t, group.Members, "Bob")
	carolID := memberIDByName(t, group.Members, "Carol")

	// Create live itemized expense with idempotency key.
	// Steak $30 (Bob), Pasta $20 (Carol), Bread $10 (unclaimed -> defaults to payer Alice).
	// Tax $6 (10% of $60 subtotal). Total = $66.
	// Bob gets floor(6600 * 3000 / 6000) = 3300 ($33).
	// Carol gets floor(6600 * 2000 / 6000) = 2200 ($22).
	// Alice absorbs unclaimed Bread + proportional tax = 6600 - 3300 - 2200 = 1100 ($11).
	idemHeaders := alice.headers()
	idemHeaders[IdempotencyKeyHeader] = "itemized-create-key-1"

	payload := map[string]any{
		"title":             "Steakhouse Dinner",
		"paid_by_member_id": aliceID,
		"expense_date":      "2026-03-10",
		"tax_minor":         600,
		"items": []map[string]any{
			{"description": "Steak", "quantity": 1, "amount_minor": 3000, "member_ids": []string{bobID}},
			{"description": "Pasta", "quantity": 0, "amount_minor": 2000, "member_ids": []string{carolID}}, // qty 0 defaults to 1
			{"description": "Bread", "quantity": 1, "amount_minor": 1000},                                  // unclaimed
		},
	}

	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses/itemized", payload, idemHeaders, alice.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create itemized failed (%d): %s", rec.Code, rec.Body.String())
	}
	var detail itemizedDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode itemized detail: %v", err)
	}

	if detail.Expense.SplitType != domain.SplitTypeItemized {
		t.Fatalf("expected split_type itemized, got %s", detail.Expense.SplitType)
	}
	if detail.Expense.SettleAmountMinor != 6600 {
		t.Fatalf("expected total 6600, got %d", detail.Expense.SettleAmountMinor)
	}
	if detail.Summary.UnclaimedMinor != 1000 {
		t.Fatalf("expected unclaimed_minor 1000, got %d", detail.Summary.UnclaimedMinor)
	}
	if detail.ViewerMemberID == nil || *detail.ViewerMemberID != aliceID {
		t.Fatalf("expected viewer_member_id %s, got %v", aliceID, detail.ViewerMemberID)
	}
	if !detail.CanAssignOthers {
		t.Fatalf("expected can_assign_others true for full group member")
	}
	if len(detail.Items) != 3 || detail.Items[1].Quantity != 1 {
		t.Fatalf("expected 3 items with default quantity 1, got %+v", detail.Items)
	}
	if got := splitShareByMember(detail.Expense.Splits, bobID); got != 3300 {
		t.Fatalf("expected Bob split 3300, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, carolID); got != 2200 {
		t.Fatalf("expected Carol split 2200, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, aliceID); got != 1100 {
		t.Fatalf("expected Alice split 1100, got %d", got)
	}

	// Idempotent replay returns exact same response with replay header.
	replayRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses/itemized", payload, idemHeaders, alice.cookie)
	if replayRec.Code != http.StatusCreated || replayRec.Header().Get(IdempotentReplayHeader) != "true" {
		t.Fatalf("expected 201 idempotent replay, got %d header=%q", replayRec.Code, replayRec.Header().Get(IdempotentReplayHeader))
	}

	// Balances reflect the itemized expense immediately (no finalize step!).
	balRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/balances", nil, nil, alice.cookie)
	if balRec.Code != http.StatusOK {
		t.Fatalf("get balances failed (%d): %s", balRec.Code, balRec.Body.String())
	}
	var balResp struct {
		Currencies []struct {
			Currency       string `json:"currency"`
			MemberBalances []struct {
				MemberID string `json:"member_id"`
				NetMinor int64  `json:"net_minor"`
			} `json:"member_balances"`
		} `json:"currencies"`
	}
	if err := json.Unmarshal(balRec.Body.Bytes(), &balResp); err != nil {
		t.Fatalf("decode balances: %v", err)
	}
	if len(balResp.Currencies) != 1 {
		t.Fatalf("expected 1 currency balance, got %d", len(balResp.Currencies))
	}
	netByMember := map[string]int64{}
	for _, mb := range balResp.Currencies[0].MemberBalances {
		netByMember[mb.MemberID] = mb.NetMinor
	}
	if netByMember[aliceID] != 5500 || netByMember[bobID] != -3300 || netByMember[carolID] != -2200 {
		t.Fatalf("unexpected immediate balances: %+v", netByMember)
	}

	// Settlement succeeds immediately without any finalize step.
	settleRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/settlements", map[string]any{
		"expense_id":     detail.Expense.ID,
		"from_member_id": bobID,
		"payment_method": "venmo",
	}, alice.headers(), alice.cookie)
	if settleRec.Code != http.StatusCreated {
		t.Fatalf("expected immediate settlement 201, got %d: %s", settleRec.Code, settleRec.Body.String())
	}

	// Itemized summary and expense splits both report the same paid_minor after Bob settles.
	afterSettleRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+detail.Expense.ID+"/itemized", nil, nil, alice.cookie)
	if afterSettleRec.Code != http.StatusOK {
		t.Fatalf("get itemized after settle (%d): %s", afterSettleRec.Code, afterSettleRec.Body.String())
	}
	var afterSettle itemizedDetailResponse
	if err := json.Unmarshal(afterSettleRec.Body.Bytes(), &afterSettle); err != nil {
		t.Fatalf("decode itemized after settle: %v", err)
	}
	var expPaid, sumPaid int64
	for _, sp := range afterSettle.Expense.Splits {
		if sp.MemberID == bobID {
			expPaid = sp.PaidMinor
		}
	}
	for _, sp := range afterSettle.Summary.Splits {
		if sp.MemberID == bobID {
			sumPaid = sp.PaidMinor
		}
	}
	if expPaid != 3300 || sumPaid != 3300 {
		t.Fatalf("expected Bob paid_minor=3300 in expense (%d) and summary (%d)", expPaid, sumPaid)
	}

	// Patching paid_amount_minor directly on an itemized expense is rejected.
	badPatchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+detail.Expense.ID, map[string]any{
		"paid_amount_minor": 9999,
	}, alice.headers(), alice.cookie)
	if badPatchRec.Code != http.StatusBadRequest || !strings.Contains(badPatchRec.Body.String(), "VALIDATION_ERROR") {
		t.Fatalf("expected 400 VALIDATION_ERROR when patching paid_amount_minor on itemized expense, got %d: %s", badPatchRec.Code, badPatchRec.Body.String())
	}
}

func TestItemizedV2_ClaimsModesPerUnitPitchersAndItemCRUD(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice@example.com", "venmo", "@alice")
	group := env.createGroup(t, alice, "Pub Night", "USD", []string{"Bob", "Carol"})

	aliceID := memberIDByName(t, group.Members, "Alice")
	bobID := memberIDByName(t, group.Members, "Bob")
	carolID := memberIDByName(t, group.Members, "Carol")

	// Create expense with 4 Pitchers ($40 total = $10 each) and Nachos ($15).
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses/itemized", map[string]any{
		"title":             "Pub Tab",
		"paid_by_member_id": aliceID,
		"items": []map[string]any{
			{"description": "Beer Pitcher", "quantity": 4, "unit_price_minor": 1000, "amount_minor": 4000},
			{"description": "Nachos", "quantity": 1, "amount_minor": 1500},
		},
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var detail itemizedDetailResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	expID := detail.Expense.ID
	pitcherID := detail.Items[0].ID
	nachosID := detail.Items[1].ID

	// 1. Per-unit toggle on Pitcher unit 1: Bob ($10).
	onTrue := true
	rec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+pitcherID+"/claims", map[string]any{
		"unit_index": 1,
		"member_id":  bobID,
		"on":         onTrue,
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("unit 1 bob toggle failed (%d): %s", rec.Code, rec.Body.String())
	}

	// 2. Batch member_ids on Nachos -> Alice, Bob, Carol ($5 each).
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+nachosID+"/claims", map[string]any{
		"member_ids": []string{aliceID, bobID, carolID},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("nachos batch failed (%d): %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	// Totals: Bob = 1000 (u1) + 500 = 1500, Carol = 500, Alice = 500 + 3000 unclaimed (u2-u4) = 3500.
	if got := splitShareByMember(detail.Expense.Splits, bobID); got != 1500 {
		t.Fatalf("expected Bob 1500, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, carolID); got != 500 {
		t.Fatalf("expected Carol 500, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, aliceID); got != 3500 {
		t.Fatalf("expected Alice 3500, got %d", got)
	}
	if detail.Summary.UnclaimedMinor != 3000 {
		t.Fatalf("expected unclaimed 3000 (units 2-4), got %d", detail.Summary.UnclaimedMinor)
	}

	// 3. Clear Nachos (explicit empty member_ids: []) -> unclaimed increases by 1500.
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+nachosID+"/claims", map[string]any{
		"member_ids": []string{},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("nachos clear failed (%d): %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Summary.UnclaimedMinor != 4500 {
		t.Fatalf("expected unclaimed 4500 after clearing Nachos, got %d", detail.Summary.UnclaimedMinor)
	}

	// Add item, update item, delete item, and PATCH expense extras.
	addRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expID+"/items", map[string]any{
		"description":  "Fries",
		"quantity":     1,
		"amount_minor": 500,
		"member_ids":   []string{bobID},
	}, alice.headers(), alice.cookie)
	if addRec.Code != http.StatusCreated {
		t.Fatalf("add item failed (%d): %s", addRec.Code, addRec.Body.String())
	}
	var addResp itemizedItemMutationResponse
	if err := json.Unmarshal(addRec.Body.Bytes(), &addResp); err != nil {
		t.Fatalf("decode add item: %v", err)
	}
	if addResp.Item == nil || addResp.Item.Description != "Fries" || addResp.Expense.SettleAmountMinor != 6000 ||
		addResp.Items[len(addResp.Items)-1].ID != addResp.Item.ID {
		t.Fatalf("unexpected add item response: %+v", addResp)
	}

	updRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+expID+"/items/"+addResp.Item.ID, map[string]any{
		"description":  "Truffle Fries",
		"amount_minor": 800,
	}, alice.headers(), alice.cookie)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update item failed (%d): %s", updRec.Code, updRec.Body.String())
	}
	var updResp itemizedItemMutationResponse
	if err := json.Unmarshal(updRec.Body.Bytes(), &updResp); err != nil {
		t.Fatalf("decode update item: %v", err)
	}
	if updResp.Item == nil || updResp.Item.Description != "Truffle Fries" || updResp.Expense.SettleAmountMinor != 6300 {
		t.Fatalf("unexpected update item response: %+v", updResp)
	}

	delRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+expID+"/items/"+addResp.Item.ID, nil, alice.headers(), alice.cookie)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete item failed (%d): %s", delRec.Code, delRec.Body.String())
	}

	patchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+expID+"/itemized", map[string]any{
		"title":     "Pub Tab Updated",
		"tip_minor": 550,
	}, alice.headers(), alice.cookie)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch itemized failed (%d): %s", patchRec.Code, patchRec.Body.String())
	}
	if err := json.Unmarshal(patchRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode patched detail: %v", err)
	}
	if detail.Expense.Title != "Pub Tab Updated" || detail.Expense.TipMinor != 550 || detail.Expense.SettleAmountMinor != 6050 {
		t.Fatalf("unexpected patched expense: %+v", detail.Expense)
	}

	removed := detail.Items[0]
	deleteFirst := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+expID+"/items/"+removed.ID, nil, alice.headers(), alice.cookie)
	if deleteFirst.Code != http.StatusOK {
		t.Fatalf("delete first item (%d): %s", deleteFirst.Code, deleteFirst.Body)
	}
	restoreFirst := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expID+"/items", map[string]any{
		"description":    removed.Description,
		"quantity":       removed.Quantity,
		"amount_minor":   removed.AmountMinor,
		"position":       removed.Position,
		"unit_claimants": split.BuildUnitClaimants(removed.Claims),
	}, alice.headers(), alice.cookie)
	if restoreFirst.Code != http.StatusCreated {
		t.Fatalf("restore first item (%d): %s", restoreFirst.Code, restoreFirst.Body)
	}
	var restored itemizedItemMutationResponse
	if err := json.Unmarshal(restoreFirst.Body.Bytes(), &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored.Items) != len(detail.Items) || restored.Item == nil ||
		restored.Items[0].ID != restored.Item.ID || restored.Item.Position != removed.Position ||
		!reflect.DeepEqual(split.BuildUnitClaimants(restored.Item.Claims), split.BuildUnitClaimants(removed.Claims)) {
		t.Fatalf("item did not return to the first position: %s", restoreFirst.Body)
	}
}

func TestItemizedV2_DurableShareLinkRotationAndTokenIsolation(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice@example.com", "venmo", "@alice")
	group := env.createGroup(t, alice, "Trip", "USD", []string{"Bob"})
	aliceID := memberIDByName(t, group.Members, "Alice")

	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses/itemized", map[string]any{
		"title":             "Sushi",
		"paid_by_member_id": aliceID,
		"items": []map[string]any{
			{"description": "Omakase", "quantity": 1, "amount_minor": 8000},
		},
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var detail itemizedDetailResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	expID := detail.Expense.ID

	// Lazy create with empty body.
	linkRec1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expID+"/share-link", nil, alice.headers(), alice.cookie)
	if linkRec1.Code != http.StatusOK {
		t.Fatalf("create share link failed (%d): %s", linkRec1.Code, linkRec1.Body.String())
	}
	var link1 shareLinkResponse
	if err := json.Unmarshal(linkRec1.Body.Bytes(), &link1); err != nil {
		t.Fatalf("decode share link: %v", err)
	}
	if link1.ShareToken == "" || link1.SharePath != "/e/"+link1.ShareToken || link1.ShareURL != "https://split.example.com/e/"+link1.ShareToken {
		t.Fatalf("unexpected share link response: %+v", link1)
	}

	// Second call without reset returns identical token.
	linkRec2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expID+"/share-link", map[string]any{}, alice.headers(), alice.cookie)
	if linkRec2.Code != http.StatusOK {
		t.Fatalf("get existing share link failed (%d): %s", linkRec2.Code, linkRec2.Body.String())
	}
	var link2 shareLinkResponse
	if err := json.Unmarshal(linkRec2.Body.Bytes(), &link2); err != nil {
		t.Fatalf("decode link2: %v", err)
	}
	if link2.ShareToken != link1.ShareToken {
		t.Fatalf("expected idempotent share token %q, got %q", link1.ShareToken, link2.ShareToken)
	}

	// Security invariant: share_token must NEVER appear in list expenses, get expense, or get itemized!
	for _, path := range []string{
		"/api/v1/groups/" + group.ID + "/expenses",
		"/api/v1/expenses/" + expID,
		"/api/v1/expenses/" + expID + "/itemized",
	} {
		rec := doJSONReq(t, env.handler, http.MethodGet, path, nil, nil, alice.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s failed (%d): %s", path, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), link1.ShareToken) {
			t.Fatalf("SECURITY VIOLATION: share_token leaked in GET %s", path)
		}
		if !strings.Contains(rec.Body.String(), `"has_share_token":true`) {
			t.Fatalf("expected has_share_token:true in GET %s, got: %s", path, rec.Body.String())
		}
	}

	// Rotate with reset=true: old token stops working (404), new token works (200).
	resetRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expID+"/share-link", map[string]any{"reset": true}, alice.headers(), alice.cookie)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset share link failed (%d): %s", resetRec.Code, resetRec.Body.String())
	}
	var link3 shareLinkResponse
	if err := json.Unmarshal(resetRec.Body.Bytes(), &link3); err != nil {
		t.Fatalf("decode link3: %v", err)
	}
	if link3.ShareToken == "" || link3.ShareToken == link1.ShareToken {
		t.Fatalf("expected rotated token different from %q, got %q", link1.ShareToken, link3.ShareToken)
	}

	oldPreview := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+link1.ShareToken, nil, nil)
	if oldPreview.Code != http.StatusNotFound {
		t.Fatalf("expected old share token to return 404, got %d: %s", oldPreview.Code, oldPreview.Body.String())
	}
	newPreview := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+link3.ShareToken, nil, nil)
	if newPreview.Code != http.StatusOK {
		t.Fatalf("expected rotated share token to return 200, got %d: %s", newPreview.Code, newPreview.Body.String())
	}
}

func TestItemizedV2_SharedPreviewJoinGuestIsolationAndReceipts(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 2*1024*1024)
	alice := env.registerUser(t, "Alice", "alice@example.com", "venmo", "@alice-secret-handle")
	dave := env.registerUser(t, "Dave", "dave@example.com", "cashapp", "$dave")
	eve := env.registerUser(t, "Eve", "eve@example.com", "", "")

	// 1. Scan receipt image.
	pngBytes := makeTestPNGBytes(t)
	scanRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "bistro.png", pngBytes, nil, alice.headers(), alice.cookie)
	if scanRec.Code != http.StatusOK {
		t.Fatalf("scan receipt failed (%d): %s", scanRec.Code, scanRec.Body.String())
	}
	var scanResp scanReceiptResponse
	if err := json.Unmarshal(scanRec.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan: %v", err)
	}
	if scanResp.ReceiptID == "" {
		t.Fatalf("expected non-empty receipt_id")
	}

	// 2. Receipt-first create-expense with legacy quantity_milli + create_share_token=true.
	qty2000 := int64(2000)
	qty500 := int64(500)
	rfPayload := map[string]any{
		"group_name":         "Bistro Night",
		"initial_members":    []string{"Placeholder Dave"},
		"title":              "Bistro 24",
		"currency":           "USD",
		"receipt_id":         scanResp.ReceiptID,
		"tax_minor":          380,
		"create_share_token": true,
		"items": []map[string]any{
			{"description": "Ramen", "quantity_milli": qty2000, "unit_price_minor": 1500, "amount_minor": 3000},
			{"description": "Gyoza", "quantity_milli": qty500, "amount_minor": 800},
		},
	}
	rfHeaders := alice.headers()
	rfHeaders[IdempotencyKeyHeader] = "receipt-first-v2-key"
	rfRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", rfPayload, rfHeaders, alice.cookie)
	if rfRec.Code != http.StatusCreated {
		t.Fatalf("receipt-first create failed (%d): %s", rfRec.Code, rfRec.Body.String())
	}
	var rfResp createReceiptFirstExpenseResponse
	if err := json.Unmarshal(rfRec.Body.Bytes(), &rfResp); err != nil {
		t.Fatalf("decode receipt-first: %v", err)
	}
	if !rfResp.CreatedGroup || rfResp.ShareToken == "" || rfResp.SharePath != "/e/"+rfResp.ShareToken {
		t.Fatalf("unexpected receipt-first response: %+v", rfResp)
	}
	if len(rfResp.Detail.Items) != 2 || rfResp.Detail.Items[0].Quantity != 2 || rfResp.Detail.Items[1].Quantity != 1 {
		t.Fatalf("expected quantity_milli 2000->2 and 500->1, got %+v", rfResp.Detail.Items)
	}
	if !rfResp.Detail.HasReceipt || rfResp.Detail.ReceiptID == nil || *rfResp.Detail.ReceiptID != scanResp.ReceiptID {
		t.Fatalf("expected linked receipt %s, got %+v", scanResp.ReceiptID, rfResp.Detail.ReceiptID)
	}

	groupID := rfResp.Group.ID
	expID := rfResp.Detail.Expense.ID
	ramenID := rfResp.Detail.Items[0].ID
	shareToken := rfResp.ShareToken
	aliceMemID := memberIDByName(t, rfResp.Members, "Alice")
	placeholderDaveID := memberIDByName(t, rfResp.Members, "Placeholder Dave")

	// Create a second expense in the same group to test expense_only isolation later.
	otherExpRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses/itemized", map[string]any{
		"title":             "Private Taxi",
		"paid_by_member_id": aliceMemID,
		"items":             []map[string]any{{"description": "Uber", "quantity": 1, "amount_minor": 2500}},
	}, alice.headers(), alice.cookie)
	if otherExpRec.Code != http.StatusCreated {
		t.Fatalf("create second expense failed (%d): %s", otherExpRec.Code, otherExpRec.Body.String())
	}
	var otherDetail itemizedDetailResponse
	if err := json.Unmarshal(otherExpRec.Body.Bytes(), &otherDetail); err != nil {
		t.Fatalf("decode other expense: %v", err)
	}

	// 3. Unauthenticated GET /api/v1/shared/{token} sanitizes payment handles, user_id, role, receipt_id, and viewer_*.
	anonRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+shareToken, nil, nil)
	if anonRec.Code != http.StatusOK {
		t.Fatalf("anon shared preview failed (%d): %s", anonRec.Code, anonRec.Body.String())
	}
	anonBody := anonRec.Body.String()
	for _, forbidden := range []string{"@alice-secret-handle", alice.user.ID, scanResp.ReceiptID, "viewer_net_minor", "viewer_payable_minor", otherDetail.Expense.ID, "Private Taxi"} {
		if strings.Contains(anonBody, forbidden) {
			t.Fatalf("SECURITY VIOLATION: anonymous shared preview leaked %q", forbidden)
		}
	}
	for _, path := range []string{"/api/v1/groups/" + groupID, "/api/v1/groups/" + groupID + "/expenses"} {
		if rec := doJSONReq(t, env.handler, http.MethodGet, path, nil, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected anonymous GET %s to be 401, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}
	var anonResp sharedExpenseResponse
	if err := json.Unmarshal(anonRec.Body.Bytes(), &anonResp); err != nil {
		t.Fatalf("decode anon shared: %v", err)
	}
	if anonResp.Authenticated || anonResp.IsGroupMember || anonResp.ViewerMemberID != nil || anonResp.CanAssignOthers || anonResp.CanAccessReceipt || !anonResp.HasReceipt {
		t.Fatalf("unexpected anon flags: %+v", anonResp)
	}
	if anonResp.GroupName != "Bistro Night" || len(anonResp.Members) != 2 {
		t.Fatalf("unexpected anon group/members: %+v", anonResp)
	}
	if len(anonResp.ClaimableMemberIDs) != 1 || anonResp.ClaimableMemberIDs[0] != placeholderDaveID {
		t.Fatalf("expected claimable_member_ids=[%s], got %v", placeholderDaveID, anonResp.ClaimableMemberIDs)
	}
	var anonRaw struct {
		Members []map[string]any `json:"members"`
	}
	_ = json.Unmarshal(anonRec.Body.Bytes(), &anonRaw)
	for _, m := range anonRaw.Members {
		if _, has := m["user_id"]; has {
			t.Fatalf("anonymous member must omit user_id, got %+v", m)
		}
		if _, has := m["role"]; has {
			t.Fatalf("anonymous member must omit role, got %+v", m)
		}
	}
	for _, m := range anonResp.Members {
		if m.PaymentMethod != "" || m.PaymentHandle != "" {
			t.Fatalf("expected sanitized payment fields on anon preview, got %+v", m)
		}
	}

	// Bearer token without read:groups gets an unpersonalized preview (no handle/receipt leak).
	aliceWriteOnlyTok := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses})
	bearerPreviewRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+shareToken, nil, map[string]string{
		"Authorization": "Bearer " + aliceWriteOnlyTok,
	})
	var bearerPreview sharedExpenseResponse
	_ = json.Unmarshal(bearerPreviewRec.Body.Bytes(), &bearerPreview)
	if bearerPreviewRec.Code != http.StatusOK || bearerPreview.Authenticated || bearerPreview.CanAccessReceipt || strings.Contains(bearerPreviewRec.Body.String(), "@alice-secret-handle") {
		t.Fatalf("expected unpersonalized preview for Bearer token lacking read:groups, got %d %+v", bearerPreviewRec.Code, bearerPreview)
	}

	// 4. Full group member GET /api/v1/shared/{token} sees full access + payment handles.
	alicePreviewRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+shareToken, nil, nil, alice.cookie)
	if alicePreviewRec.Code != http.StatusOK {
		t.Fatalf("alice shared preview failed (%d): %s", alicePreviewRec.Code, alicePreviewRec.Body.String())
	}
	var alicePreview sharedExpenseResponse
	if err := json.Unmarshal(alicePreviewRec.Body.Bytes(), &alicePreview); err != nil {
		t.Fatalf("decode alice shared: %v", err)
	}
	if !alicePreview.Authenticated || !alicePreview.IsGroupMember || !alicePreview.CanAssignOthers || alicePreview.ViewerMemberID == nil || *alicePreview.ViewerMemberID != aliceMemID {
		t.Fatalf("unexpected alice shared preview: %+v", alicePreview)
	}

	// 5. POST /api/v1/shared/{token}/join MUST reject Bearer tokens with 403 SESSION_REQUIRED!
	daveBearer := env.createBearerToken(t, dave, []string{auth.ScopeReadGroups, auth.ScopeWriteExpenses})
	bearerJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareToken+"/join", map[string]any{
		"member_id": placeholderDaveID,
	}, map[string]string{"Authorization": "Bearer " + daveBearer})
	if bearerJoinRec.Code != http.StatusForbidden || !strings.Contains(bearerJoinRec.Body.String(), "SESSION_REQUIRED") {
		t.Fatalf("expected 403 SESSION_REQUIRED for Bearer join, got %d: %s", bearerJoinRec.Code, bearerJoinRec.Body.String())
	}

	// 6. Dave is a bill-only guest on the placeholder seat from before bill links joined the group.
	seedLegacyShareGuest(t, env.st, groupID, expID, dave.user.ID, placeholderDaveID, "")
	daveJoinRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+shareToken, nil, nil, dave.cookie)
	if daveJoinRec.Code != http.StatusOK {
		t.Fatalf("dave shared preview failed (%d): %s", daveJoinRec.Code, daveJoinRec.Body.String())
	}
	var daveJoined sharedExpenseResponse
	if err := json.Unmarshal(daveJoinRec.Body.Bytes(), &daveJoined); err != nil {
		t.Fatalf("decode dave preview: %v", err)
	}
	if !daveJoined.Authenticated || daveJoined.IsGroupMember || daveJoined.CanAssignOthers {
		t.Fatalf("expected expense_only guest flags for Dave, got %+v", daveJoined)
	}
	if daveJoined.ViewerMemberID == nil || *daveJoined.ViewerMemberID != placeholderDaveID {
		t.Fatalf("expected Dave viewer_member_id=%s, got %v", placeholderDaveID, daveJoined.ViewerMemberID)
	}
	// Granted guest DOES see payer's payment handle so they can pay!
	if !strings.Contains(daveJoinRec.Body.String(), "@alice-secret-handle") {
		t.Fatalf("expected granted guest to see payer payment handle")
	}

	// Eve trying to claim Dave's already-claimed seat -> 409 SEAT_ALREADY_CLAIMED.
	eveClaimDupRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareToken+"/join", map[string]any{
		"member_id": placeholderDaveID,
	}, eve.headers(), eve.cookie)
	if eveClaimDupRec.Code != http.StatusConflict || !strings.Contains(eveClaimDupRec.Body.String(), "SEAT_ALREADY_CLAIMED") {
		t.Fatalf("expected 409 SEAT_ALREADY_CLAIMED, got %d: %s", eveClaimDupRec.Code, eveClaimDupRec.Body.String())
	}

	// Eve joins as someone new and becomes a full member of the group.
	eveJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareToken+"/join", map[string]any{
		"display_name": "Eve Guest",
	}, eve.headers(), eve.cookie)
	if eveJoinRec.Code != http.StatusOK {
		t.Fatalf("eve join as new member failed (%d): %s", eveJoinRec.Code, eveJoinRec.Body.String())
	}
	var eveJoined sharedExpenseResponse
	if err := json.Unmarshal(eveJoinRec.Body.Bytes(), &eveJoined); err != nil {
		t.Fatalf("decode eve join: %v", err)
	}
	if !eveJoined.IsGroupMember || !eveJoined.CanAssignOthers || eveJoined.ViewerMemberID == nil {
		t.Fatalf("expected Eve to be a full group member after joining, got %+v", eveJoined)
	}
	if rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+otherDetail.Expense.ID+"/itemized", nil, nil, eve.cookie); rec.Code != http.StatusOK {
		t.Fatalf("expected Eve to read the group's other expense, got %d: %s", rec.Code, rec.Body.String())
	}

	// 7. Dave CAN access GET /expenses/{id}/itemized and GET /receipts/{receiptId} (both /receipts/{id} and /receipts/{id}/image).
	daveDetailRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+expID+"/itemized", nil, nil, dave.cookie)
	if daveDetailRec.Code != http.StatusOK {
		t.Fatalf("expected guest Dave to read granted itemized expense, got %d: %s", daveDetailRec.Code, daveDetailRec.Body.String())
	}
	var daveDetail itemizedDetailResponse
	if err := json.Unmarshal(daveDetailRec.Body.Bytes(), &daveDetail); err != nil {
		t.Fatalf("decode dave detail: %v", err)
	}
	if daveDetail.CanAssignOthers || daveDetail.ViewerMemberID == nil || *daveDetail.ViewerMemberID != placeholderDaveID {
		t.Fatalf("unexpected dave detail permissions: %+v", daveDetail)
	}

	for _, rcpPath := range []string{"/api/v1/receipts/" + scanResp.ReceiptID, "/api/v1/receipts/" + scanResp.ReceiptID + "/image"} {
		rcpRec := doJSONReq(t, env.handler, http.MethodGet, rcpPath, nil, nil, dave.cookie)
		if rcpRec.Code != http.StatusOK || rcpRec.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("expected guest Dave to fetch receipt via %s, got %d (%s)", rcpPath, rcpRec.Code, rcpRec.Header().Get("Content-Type"))
		}
		if strings.HasSuffix(rcpPath, "/image") && rcpRec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("expected Cache-Control=private, no-store on %s, got %q", rcpPath, rcpRec.Header().Get("Cache-Control"))
		}
	}

	// 8. Dave CAN toggle his own claim on Ramen unit 1 (omitting member_id defaults to viewer.ID).
	onTrue := true
	daveSelfClaim := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+ramenID+"/claims", map[string]any{
		"unit_index": 1,
		"on":         onTrue,
	}, dave.headers(), dave.cookie)
	if daveSelfClaim.Code != http.StatusOK {
		t.Fatalf("expected Dave self-claim to succeed, got %d: %s", daveSelfClaim.Code, daveSelfClaim.Body.String())
	}

	// Granted guest GET /shared/{token} exposes receipt_id + viewer_payable/net_minor ($15 + 10% tax = $16.50).
	daveSharedRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+shareToken, nil, nil, dave.cookie)
	var daveShared sharedExpenseResponse
	if err := json.Unmarshal(daveSharedRec.Body.Bytes(), &daveShared); err != nil || daveSharedRec.Code != http.StatusOK {
		t.Fatalf("dave GET shared (%d): %s", daveSharedRec.Code, daveSharedRec.Body.String())
	}
	if !daveShared.CanAccessReceipt || daveShared.ReceiptID == nil || *daveShared.ReceiptID != scanResp.ReceiptID {
		t.Fatalf("expected granted guest receipt access, got %+v", daveShared)
	}
	if daveShared.ViewerPayableMinor == nil || *daveShared.ViewerPayableMinor != 1650 || daveShared.ViewerNetMinor == nil || *daveShared.ViewerNetMinor != -1650 {
		t.Fatalf("expected viewer payable=1650 net=-1650, got payable=%v net=%v", daveShared.ViewerPayableMinor, daveShared.ViewerNetMinor)
	}

	// 9. Dave CANNOT edit Alice's claims, use batch member_ids mode, or use {"all": true}!
	daveEditAlice := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+ramenID+"/claims", map[string]any{
		"member_id": aliceMemID,
		"on":        onTrue,
	}, dave.headers(), dave.cookie)
	if daveEditAlice.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when guest tries to edit Alice's claim, got %d: %s", daveEditAlice.Code, daveEditAlice.Body.String())
	}

	daveBatch := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+ramenID+"/claims", map[string]any{
		"member_ids": []string{placeholderDaveID},
	}, dave.headers(), dave.cookie)
	if daveBatch.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when guest uses batch member_ids mode, got %d: %s", daveBatch.Code, daveBatch.Body.String())
	}

	daveAll := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+ramenID+"/claims", map[string]any{
		"all": true,
	}, dave.headers(), dave.cookie)
	if daveAll.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when guest uses all:true, got %d: %s", daveAll.Code, daveAll.Body.String())
	}
	aliceAll := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+ramenID+"/claims", map[string]any{
		"all": true,
	}, alice.headers(), alice.cookie)
	if aliceAll.Code != http.StatusOK {
		t.Fatalf("expected organizer all:true to succeed, got %d: %s", aliceAll.Code, aliceAll.Body.String())
	}

	// 10. Dave is strictly isolated from other group expenses, full group routes, and owner edits!
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/expenses/" + otherDetail.Expense.ID + "/itemized", nil},
		{http.MethodGet, "/api/v1/groups/" + groupID + "/expenses", nil},
		{http.MethodPatch, "/api/v1/expenses/" + expID + "/itemized", map[string]any{"title": "Hacked"}},
		{http.MethodPost, "/api/v1/expenses/" + expID + "/items", map[string]any{"description": "Hacked", "quantity": 1, "amount_minor": 100}},
		{http.MethodPost, "/api/v1/expenses/" + expID + "/share-link", map[string]any{}},
	} {
		rec := doJSONReq(t, env.handler, tc.method, tc.path, tc.body, dave.headers(), dave.cookie)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 FORBIDDEN for guest Dave on %s %s, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Dave's GET /api/v1/groups must NOT include the expense_only group.
	daveGroupsRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups", nil, nil, dave.cookie)
	if daveGroupsRec.Code != http.StatusOK {
		t.Fatalf("dave list groups failed (%d): %s", daveGroupsRec.Code, daveGroupsRec.Body.String())
	}
	if strings.Contains(daveGroupsRec.Body.String(), groupID) {
		t.Fatalf("SECURITY VIOLATION: expense_only group leaked into GET /api/v1/groups for guest Dave")
	}

	// Unrelated user cannot fetch receipt image.
	outsider := env.registerUser(t, "Outsider", "outsider@example.com", "", "")
	outsiderRcp := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+scanResp.ReceiptID, nil, nil, outsider.cookie)
	if outsiderRcp.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider fetching receipt, got %d", outsiderRcp.Code)
	}

	// 11. Dave joins again (the page's "Go to group"): same seat, same figures, now a full member.
	var daveBefore sharedExpenseResponse
	_ = json.Unmarshal(doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+shareToken, nil, nil, dave.cookie).Body.Bytes(), &daveBefore)
	daveUpgradeRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareToken+"/join", nil, dave.headers(), dave.cookie)
	if daveUpgradeRec.Code != http.StatusOK {
		t.Fatalf("dave upgrade join failed (%d): %s", daveUpgradeRec.Code, daveUpgradeRec.Body.String())
	}
	var daveUpgraded sharedExpenseResponse
	if err := json.Unmarshal(daveUpgradeRec.Body.Bytes(), &daveUpgraded); err != nil {
		t.Fatalf("decode dave upgrade: %v", err)
	}
	if !daveUpgraded.IsGroupMember || daveUpgraded.ViewerMemberID == nil || *daveUpgraded.ViewerMemberID != placeholderDaveID {
		t.Fatalf("expected Dave upgraded in place on seat %s, got %+v", placeholderDaveID, daveUpgraded)
	}
	if daveBefore.ViewerNetMinor == nil || daveUpgraded.ViewerNetMinor == nil || *daveUpgraded.ViewerNetMinor != *daveBefore.ViewerNetMinor {
		t.Fatalf("expected Dave's net to be unchanged by the upgrade, before=%v after=%v", daveBefore.ViewerNetMinor, daveUpgraded.ViewerNetMinor)
	}
	if rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/expenses", nil, nil, dave.cookie); rec.Code != http.StatusOK {
		t.Fatalf("expected upgraded Dave to read the group, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestItemizedV2_GuestPayoutHandlesLimitedToPayer(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 2*1024*1024)
	alice := env.registerUser(t, "Alice", "alice@example.com", "venmo", "@alice-payer")
	bob := env.registerUser(t, "Bob", "bob@example.com", "zelle", "bob-private@example.com")
	charlie := env.registerUser(t, "Charlie", "charlie@example.com", "cashapp", "$charlie-guest")

	// Alice creates a group and invites Bob as a full group member.
	grp := env.createGroup(t, alice, "Dinner Club", "USD", nil)
	groupID := grp.ID
	aliceMemID := memberIDByName(t, grp.Members, "Alice")

	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+groupID+"/invites", nil, nil, alice.cookie)
	if invRec.Code != http.StatusOK {
		t.Fatalf("get invite link failed (%d): %s", invRec.Code, invRec.Body.String())
	}
	var invResp struct {
		InviteToken string `json:"invite_token"`
	}
	if err := json.Unmarshal(invRec.Body.Bytes(), &invResp); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	bobJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+invResp.InviteToken, map[string]any{
		"display_name": "Bob",
	}, bob.headers(), bob.cookie)
	if bobJoinRec.Code != http.StatusOK {
		t.Fatalf("bob join group failed (%d): %s", bobJoinRec.Code, bobJoinRec.Body.String())
	}

	// Alice creates an itemized expense (she is payer; Bob is NOT on the bill) and generates a share link.
	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+groupID+"/expenses/itemized", map[string]any{
		"title":             "Sushi Night",
		"paid_by_member_id": aliceMemID,
		"items":             []map[string]any{{"description": "Omakase", "quantity": 1, "amount_minor": 6000}},
	}, alice.headers(), alice.cookie)
	if expRec.Code != http.StatusCreated {
		t.Fatalf("create itemized expense failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	var expDetail itemizedDetailResponse
	if err := json.Unmarshal(expRec.Body.Bytes(), &expDetail); err != nil {
		t.Fatalf("decode expense: %v", err)
	}
	expID := expDetail.Expense.ID
	itemID := expDetail.Items[0].ID

	shareRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expID+"/share-link", map[string]any{}, alice.headers(), alice.cookie)
	if shareRec.Code != http.StatusOK {
		t.Fatalf("create share link failed (%d): %s", shareRec.Code, shareRec.Body.String())
	}
	var shareResp shareLinkResponse
	if err := json.Unmarshal(shareRec.Body.Bytes(), &shareResp); err != nil {
		t.Fatalf("decode share link: %v", err)
	}

	// Charlie is a bill-only guest from before bill links joined the group.
	guestID := seedLegacyShareGuest(t, env.st, groupID, expID, charlie.user.ID, "", "Charlie")

	// 1. Guest GET /expenses/{id}/itemized must expose payer's handle ONLY (never Bob's or other members').
	guestDetailRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+expID+"/itemized", nil, nil, charlie.cookie)
	if guestDetailRec.Code != http.StatusOK {
		t.Fatalf("charlie GET itemized failed (%d): %s", guestDetailRec.Code, guestDetailRec.Body.String())
	}
	if !strings.Contains(guestDetailRec.Body.String(), "@alice-payer") {
		t.Fatalf("expected guest itemized response to include payer handle @alice-payer")
	}
	if strings.Contains(guestDetailRec.Body.String(), "bob-private@example.com") {
		t.Fatalf("SECURITY VIOLATION: guest GET /itemized leaked non-payer Bob's payout handle: %s", guestDetailRec.Body.String())
	}

	// 2. Guest PUT /expenses/{id}/items/{itemId}/claims must also keep non-payer handles blank.
	onTrue := true
	guestClaimRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+itemID+"/claims", map[string]any{
		"unit_index": 1,
		"on":         onTrue,
	}, charlie.headers(), charlie.cookie)
	if guestClaimRec.Code != http.StatusOK {
		t.Fatalf("charlie PUT claims failed (%d): %s", guestClaimRec.Code, guestClaimRec.Body.String())
	}
	if !strings.Contains(guestClaimRec.Body.String(), "@alice-payer") {
		t.Fatalf("expected guest claims response to include payer handle @alice-payer")
	}
	if strings.Contains(guestClaimRec.Body.String(), "bob-private@example.com") {
		t.Fatalf("SECURITY VIOLATION: guest PUT /claims leaked non-payer Bob's payout handle: %s", guestClaimRec.Body.String())
	}

	// 3. Full group member Alice still sees Bob's payout handle.
	aliceDetailRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+expID+"/itemized", nil, nil, alice.cookie)
	if aliceDetailRec.Code != http.StatusOK {
		t.Fatalf("alice GET itemized failed (%d): %s", aliceDetailRec.Code, aliceDetailRec.Body.String())
	}
	if !strings.Contains(aliceDetailRec.Body.String(), "bob-private@example.com") {
		t.Fatalf("expected full group member Alice to still see Bob's payout handle")
	}

	var aliceDetail itemizedDetailResponse
	if err := json.Unmarshal(aliceDetailRec.Body.Bytes(), &aliceDetail); err != nil {
		t.Fatal(err)
	}
	var bobID string
	for _, member := range aliceDetail.Members {
		if member.DisplayName == "Bob" {
			bobID = member.ID
		}
	}
	if bobID == "" {
		t.Fatal("Bob missing from itemized detail")
	}
	path := "/api/v1/expenses/" + expID + "/claims"
	assignBob := map[string]any{"items": []map[string]any{{"item_id": itemID, "member_ids": []string{bobID}}}}
	asOwner := doJSONReq(t, env.handler, http.MethodPut, path, assignBob, alice.headers(), alice.cookie)
	if asOwner.Code != http.StatusOK {
		t.Fatalf("owner batch (%d): %s", asOwner.Code, asOwner.Body)
	}
	headers := charlie.headers()
	headers[IdempotencyKeyHeader] = "charlie-add-claim"
	claimSelf := map[string]any{"items": []map[string]any{{"item_id": itemID, "member_id": guestID, "on": true}}}
	added := doJSONReq(t, env.handler, http.MethodPut, path, claimSelf, headers, charlie.cookie)
	if added.Code != http.StatusOK || !strings.Contains(added.Body.String(), "@alice-payer") ||
		strings.Contains(added.Body.String(), "bob-private@example.com") {
		t.Fatalf("guest batch (%d): %s", added.Code, added.Body)
	}
	touchBob := map[string]any{"items": []map[string]any{
		{"item_id": itemID, "member_id": guestID, "on": false},
		{"item_id": itemID, "member_id": bobID, "on": false},
	}}
	denied := doJSONReq(t, env.handler, http.MethodPut, path, touchBob, charlie.headers(), charlie.cookie)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("guest edit of another member (%d): %s", denied.Code, denied.Body)
	}
	current, err := env.st.GetItemizedExpenseDetail(context.Background(), expID)
	if err != nil {
		t.Fatal(err)
	}
	for _, memberID := range []string{bobID, guestID} {
		if !slices.ContainsFunc(current.Items[0].Claims, func(claim domain.ExpenseItemClaim) bool {
			return claim.MemberID == memberID
		}) {
			t.Fatalf("batch lost %s claim: %+v", memberID, current.Items[0].Claims)
		}
	}

	reset := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+expID+"/share-link", map[string]any{"reset": true}, alice.headers(), alice.cookie)
	if reset.Code != http.StatusOK {
		t.Fatalf("reset share link (%d): %s", reset.Code, reset.Body)
	}
	revoked := doJSONReq(t, env.handler, http.MethodPut, path, claimSelf, headers, charlie.cookie)
	if revoked.Code != http.StatusForbidden || revoked.Header().Get(IdempotentReplayHeader) != "" {
		t.Fatalf("revoked guest replay (%d): %s", revoked.Code, revoked.Body)
	}
}

func TestItemizedV2_BatchClaims(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 1024)
	owner := env.registerUser(t, "Alice", "alice@example.com", "", "")
	group := env.createGroup(t, owner, "Dinner", "USD", []string{"Bob"})
	ownerID := memberIDByName(t, group.Members, "Alice")
	bobID := memberIDByName(t, group.Members, "Bob")
	created := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses/itemized", map[string]any{
		"title":             "Dinner",
		"paid_by_member_id": ownerID,
		"items": []map[string]any{
			{"description": "Burger", "quantity": 2, "amount_minor": 2000},
			{"description": "Fries", "quantity": 1, "amount_minor": 500},
		},
	}, owner.headers(), owner.cookie)
	if created.Code != http.StatusCreated {
		t.Fatalf("create itemized expense (%d): %s", created.Code, created.Body)
	}
	var detail itemizedDetailResponse
	if err := json.Unmarshal(created.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	expensePath := "/api/v1/expenses/" + detail.Expense.ID
	burgerID, friesID := detail.Items[0].ID, detail.Items[1].ID
	ops := []map[string]any{
		{"item_id": burgerID, "member_ids": []string{bobID}},
		{"item_id": burgerID, "unit_index": 2, "member_ids": []string{ownerID}},
		{"item_id": friesID, "unit_index": 2, "member_ids": []string{ownerID}},
	}
	body := map[string]any{"items": ops}
	bad := doJSONReq(t, env.handler, http.MethodPut, expensePath+"/claims", body, owner.headers(), owner.cookie)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "INVALID_UNIT_INDEX") {
		t.Fatalf("invalid batch (%d): %s", bad.Code, bad.Body)
	}
	mixed := doJSONReq(t, env.handler, http.MethodPut, expensePath+"/claims", map[string]any{"items": []map[string]any{
		{"item_id": burgerID, "member_ids": []string{}, "member_id": ownerID, "on": true},
	}}, owner.headers(), owner.cookie)
	if mixed.Code != http.StatusBadRequest {
		t.Fatalf("mixed claim modes (%d): %s", mixed.Code, mixed.Body)
	}
	unchanged, err := env.st.GetItemizedExpenseDetail(context.Background(), detail.Expense.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, item := range unchanged.Items {
		if !slices.Equal(item.Claims, detail.Items[i].Claims) {
			t.Fatalf("invalid batch changed item %s claims: %+v", item.Description, item.Claims)
		}
	}

	delete(ops[2], "unit_index")
	headers := owner.headers()
	headers[IdempotencyKeyHeader] = "dinner-claims"
	saved := doJSONReq(t, env.handler, http.MethodPut, expensePath+"/claims", body, headers, owner.cookie)
	if saved.Code != http.StatusOK {
		t.Fatalf("save batch (%d): %s", saved.Code, saved.Body)
	}
	replay := doJSONReq(t, env.handler, http.MethodPut, expensePath+"/claims", body, headers, owner.cookie)
	if replay.Code != saved.Code || replay.Header().Get(IdempotentReplayHeader) != "true" || replay.Body.String() != saved.Body.String() {
		t.Fatalf("retry batch (%d): %s", replay.Code, replay.Body)
	}
	noop := doJSONReq(t, env.handler, http.MethodPut, expensePath+"/claims", body, owner.headers(), owner.cookie)
	if noop.Code != http.StatusOK {
		t.Fatalf("no-op batch (%d): %s", noop.Code, noop.Body)
	}

	history := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/expenses/"+detail.Expense.ID+"/history", nil, nil, owner.cookie)
	var response struct {
		Events []struct {
			Action  string
			Changes struct {
				ItemClaims []struct {
					ItemID      string `json:"item_id"`
					Description string
					Before      map[int][]string
					After       map[int][]string
				} `json:"item_claims"`
			}
		}
	}
	if history.Code != http.StatusOK {
		t.Fatalf("read history (%d): %s", history.Code, history.Body)
	}
	if err := json.Unmarshal(history.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Events) != 2 || response.Events[0].Action != domain.AuditActionUpdated {
		t.Fatalf("expected creation and one update in history: %s", history.Body)
	}
	changes := response.Events[0].Changes.ItemClaims
	if len(changes) != 2 ||
		changes[0].ItemID != burgerID || changes[0].Description != "Burger" || len(changes[0].Before) != 0 ||
		!reflect.DeepEqual(changes[0].After, map[int][]string{1: {bobID}, 2: {ownerID}}) ||
		changes[1].ItemID != friesID || changes[1].Description != "Fries" || len(changes[1].Before) != 0 ||
		!reflect.DeepEqual(changes[1].After, map[int][]string{1: {ownerID}}) {
		t.Fatalf("unexpected item changes: %+v", changes)
	}
}

func TestItemizedV2_ExpenseListFlagsUnclaimedZeroCostUnits(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 1024)
	owner := env.registerUser(t, "Alice", "alice@example.com", "", "")
	group := env.createGroup(t, owner, "Dinner", "USD", nil)
	memberID := memberIDByName(t, group.Members, "Alice")
	expensesPath := "/api/v1/groups/" + group.ID + "/expenses"
	created := doJSONReq(t, env.handler, http.MethodPost, expensesPath+"/itemized", map[string]any{
		"title":             "Dinner",
		"paid_by_member_id": memberID,
		"items": []map[string]any{
			{"description": "Two slices", "quantity": 2, "amount_minor": 1, "unit_claimants": map[int][]string{1: {memberID}}},
			{"description": "Complimentary sauce", "quantity": 1, "amount_minor": 0},
		},
	}, owner.headers(), owner.cookie)
	if created.Code != http.StatusCreated {
		t.Fatalf("create itemized expense (%d): %s", created.Code, created.Body)
	}
	var detail itemizedDetailResponse
	if err := json.Unmarshal(created.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	claimsPath := "/api/v1/expenses/" + detail.Expense.ID + "/claims"
	save := func(ops ...map[string]any) {
		t.Helper()
		rec := doJSONReq(t, env.handler, http.MethodPut, claimsPath, map[string]any{"items": ops}, owner.headers(), owner.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("save batch (%d): %s", rec.Code, rec.Body)
		}
	}
	checkList := func(count int) {
		t.Helper()
		rec := doJSONReq(t, env.handler, http.MethodGet, expensesPath, nil, nil, owner.cookie)
		var response struct{ Expenses []expenseResponse }
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK || len(response.Expenses) != 1 {
			t.Fatalf("list expenses (%d): %s", rec.Code, rec.Body)
		}
		expense := response.Expenses[0]
		if expense.UnclaimedItemCount != count || expense.UnclaimedMinor != 0 {
			t.Fatalf("expected %d unclaimed items and zero unclaimed total: %s", count, rec.Body)
		}
	}

	checkList(2)
	slicesID, sauceID := detail.Items[0].ID, detail.Items[1].ID
	save(map[string]any{"item_id": slicesID, "all": true})
	checkList(1) // A complimentary item remains unclaimed.
	save(
		map[string]any{"item_id": slicesID, "unit_index": 2, "member_id": memberID, "on": false},
		map[string]any{"item_id": sauceID, "member_id": memberID, "on": true},
	)
	checkList(1) // The unclaimed second slice rounds to zero cents.
	save(map[string]any{"item_id": slicesID, "unit_index": 2, "member_id": memberID, "on": true})
	checkList(0)
}

func TestItemizedV2_ReceiptScanErrorCases(t *testing.T) {
	// Unconfigured provider -> 503 RECEIPT_SCAN_UNAVAILABLE.
	unconfEnv := newItemizedTestEnv(t, nil, 1024*1024)
	u := unconfEnv.registerUser(t, "Alice", "alice@example.com", "", "")
	pngBytes := makeTestPNGBytes(t)
	rec := doMultipartUpload(t, unconfEnv.handler, "/api/v1/receipts/scan", "image", "r.png", pngBytes, nil, u.headers(), u.cookie)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when scan provider is unconfigured, got %d: %s", rec.Code, rec.Body.String())
	}

	// Invalid image -> 400 INVALID_IMAGE; oversized -> 413 BODY_TOO_LARGE.
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 256)
	u2 := env.registerUser(t, "Bob", "bob@example.com", "", "")

	badRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "bad.txt", []byte("not-an-image"), nil, u2.headers(), u2.cookie)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 INVALID_IMAGE, got %d: %s", badRec.Code, badRec.Body.String())
	}

	bigRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "big.png", bytes.Repeat([]byte{0x89}, 1024), nil, u2.headers(), u2.cookie)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 BODY_TOO_LARGE, got %d: %s", bigRec.Code, bigRec.Body.String())
	}
}

type failingMockExtractor struct {
	err error
}

func (f failingMockExtractor) ProviderName() string { return "failing-mock" }

func (f failingMockExtractor) Extract(_ context.Context, _ []byte, _ string) (*receipt.RawExtraction, error) {
	return nil, f.err
}

func TestHardeningB1_F03_F04_F07_AccessScopeReleaseSeatAndErrors(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-f04@example.com", "venmo", "@alice")
	dave := env.registerUser(t, "Dave", "dave-f04@example.com", "", "")
	eve := env.registerUser(t, "Eve", "eve-f04@example.com", "", "")
	frank := env.registerUser(t, "Frank", "frank-f04@example.com", "", "")

	g := env.createGroup(t, alice, "Ski Trip", "USD", []string{"Josh", "Charlie"})
	aliceMemID := memberIDByName(t, g.Members, "Alice")
	joshMemID := memberIDByName(t, g.Members, "Josh")
	charlieMemID := memberIDByName(t, g.Members, "Charlie")

	// Give Josh activity on Expense 1; his seat can still be claimed via the share link on Expense 2.
	exp1Rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses", map[string]any{
		"title": "Lift Tickets", "paid_currency": "USD", "paid_amount_minor": 2000,
		"paid_by_member_id": aliceMemID, "split_type": "equal", "participant_ids": []string{aliceMemID, joshMemID},
	}, alice.headers(), alice.cookie)
	if exp1Rec.Code != http.StatusCreated {
		t.Fatalf("create exp1 failed (%d): %s", exp1Rec.Code, exp1Rec.Body.String())
	}

	exp2Rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/expenses/itemized", map[string]any{
		"title": "Apres Ski", "paid_currency": "USD", "paid_by_member_id": aliceMemID,
		"items": []map[string]any{
			{"description": "Fondue", "quantity": 1, "amount_minor": 4000, "member_ids": []string{charlieMemID}},
			{"description": "Cocoa", "quantity": 1, "amount_minor": 1000},
		},
	}, alice.headers(), alice.cookie)
	var exp2 itemizedDetailResponse
	_ = json.Unmarshal(exp2Rec.Body.Bytes(), &exp2)
	linkRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp2.Expense.ID+"/share-link", nil, alice.headers(), alice.cookie)
	var link shareLinkResponse
	_ = json.Unmarshal(linkRec.Body.Bytes(), &link)

	// F04: Claiming Josh (active on exp1) via the share link makes Frank a full member on Josh's seat.
	claimJoshRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+link.ShareToken+"/join", map[string]any{
		"member_id": joshMemID,
	}, frank.headers(), frank.cookie)
	var frankJoined sharedExpenseResponse
	_ = json.Unmarshal(claimJoshRec.Body.Bytes(), &frankJoined)
	if claimJoshRec.Code != http.StatusOK || !frankJoined.IsGroupMember || frankJoined.ViewerMemberID == nil || *frankJoined.ViewerMemberID != joshMemID {
		t.Fatalf("expected Frank to claim Josh as a full member, got %d: %s", claimJoshRec.Code, claimJoshRec.Body.String())
	}

	// Dave is a bill-only guest from before bill links joined the group.
	daveMemID := seedLegacyShareGuest(t, env.st, g.ID, exp2.Expense.ID, dave.user.ID, "", "Dave Guest")

	// F27: Promoting an expense_only guest to owner returns 400 VALIDATION_ERROR.
	promoteRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+g.ID+"/members/"+daveMemID, map[string]any{
		"role": "owner",
	}, alice.headers(), alice.cookie)
	if promoteRec.Code != http.StatusBadRequest || !strings.Contains(promoteRec.Body.String(), "VALIDATION_ERROR") {
		t.Fatalf("expected 400 VALIDATION_ERROR when promoting expense_only guest, got %d: %s", promoteRec.Code, promoteRec.Body.String())
	}

	// F07: GET /join/{token} for expense_only guest returns already_member=false + existing_guest_member_id.
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+g.ID+"/invites", nil, nil, alice.cookie)
	var inv inviteResponse
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)
	davePreviewRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/join/"+inv.InviteToken, nil, nil, dave.cookie)
	var davePreview invitePreviewResponse
	_ = json.Unmarshal(davePreviewRec.Body.Bytes(), &davePreview)
	if davePreview.AlreadyMember || davePreview.ExistingGuestMemberID == nil || *davePreview.ExistingGuestMemberID != daveMemID {
		t.Fatalf("expected already_member=false and existing_guest_member_id=%s, got %+v", daveMemID, davePreview)
	}

	// F07 merge conflict: Dave claims Cocoa on exp2 (where Charlie has Fondue), then claims Charlie on group invite -> 409 SEAT_MERGE_CONFLICT.
	on := true
	_ = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+exp2.Expense.ID+"/items/"+exp2.Items[1].ID+"/claims", map[string]any{
		"member_id": daveMemID, "on": on,
	}, dave.headers(), dave.cookie)
	mergeConflictRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": charlieMemID,
	}, dave.headers(), dave.cookie)
	if mergeConflictRec.Code != http.StatusConflict || !strings.Contains(mergeConflictRec.Body.String(), "SEAT_MERGE_CONFLICT") {
		t.Fatalf("expected 409 SEAT_MERGE_CONFLICT, got %d: %s", mergeConflictRec.Code, mergeConflictRec.Body.String())
	}

	// R06: Release seat requires manage:groups scope, rejects outsiders, and succeeds for owner.
	writeOnlyTok := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses})
	releaseForbidden := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+daveMemID+"/release", nil, map[string]string{
		"Authorization": "Bearer " + writeOnlyTok,
	})
	if releaseForbidden.Code != http.StatusForbidden || !strings.Contains(releaseForbidden.Body.String(), "INSUFFICIENT_SCOPE") {
		t.Fatalf("expected 403 INSUFFICIENT_SCOPE on release, got %d: %s", releaseForbidden.Code, releaseForbidden.Body.String())
	}
	releaseOutsider := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+daveMemID+"/release", nil, eve.headers(), eve.cookie)
	if releaseOutsider.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider release, got %d", releaseOutsider.Code)
	}
	releaseOK := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+g.ID+"/members/"+daveMemID+"/release", nil, alice.headers(), alice.cookie)
	if releaseOK.Code != http.StatusOK {
		t.Fatalf("release seat failed (%d): %s", releaseOK.Code, releaseOK.Body.String())
	}
	var releaseResp struct {
		Released bool             `json:"released"`
		Members  []groupMemberDTO `json:"members"`
	}
	_ = json.Unmarshal(releaseOK.Body.Bytes(), &releaseResp)
	if !releaseResp.Released {
		t.Fatalf("expected released=true")
	}
	for _, m := range releaseResp.Members {
		if m.ID == daveMemID && m.UserID != nil {
			t.Fatalf("expected Dave seat unclaimed after release, got user_id=%v", *m.UserID)
		}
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

	env503 := newItemizedTestEnv(t, failingMockExtractor{err: fmt.Errorf("%w: openai HTTP 503: upstream down", receipt.ErrProviderFailed)}, 5*1024*1024)
	alice2 := env503.registerUser(t, "Alice2", "alice2-f24@example.com", "", "")
	rec503 := doMultipartUpload(t, env503.handler, "/api/v1/receipts/scan", "image", "receipt.png", makeTestPNGBytes(t), nil, alice2.headers(), alice2.cookie)
	if rec503.Code != http.StatusBadGateway || !strings.Contains(rec503.Body.String(), "temporarily unavailable") {
		t.Fatalf("expected clean static 503 unavailable message, got %d: %s", rec503.Code, rec503.Body.String())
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

// A bill link lets people into the group, so a Bearer token needs manage:invites (as for an
// invite link) on top of write:expenses to get one. The check runs before any write or replay.
func TestShareLinkTokensRequireManageInvites(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice-share-scope@example.com", "", "")
	grp := env.createGroup(t, alice, "Scope Group", "USD", nil)
	receiptBody := func(share bool) map[string]any {
		return map[string]any{
			"group_id":           grp.ID,
			"title":              "Tacos",
			"currency":           "USD",
			"create_share_token": share,
			"items":              []map[string]any{{"description": "Taco", "quantity": 1, "amount_minor": 1200}},
		}
	}
	bearer := func(tok, key string) map[string]string {
		h := map[string]string{"Authorization": "Bearer " + tok}
		if key != "" {
			h[IdempotencyKeyHeader] = key
		}
		return h
	}
	wantManageInvites := func(name string, rec *httptest.ResponseRecorder) {
		t.Helper()
		var env ErrorEnvelope
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if rec.Code != http.StatusForbidden || env.Error.Code != "INSUFFICIENT_SCOPE" || env.Error.Details["required_scope"] != auth.ScopeManageInvites {
			t.Fatalf("%s: expected 403 INSUFFICIENT_SCOPE for manage:invites, got %d: %s", name, rec.Code, rec.Body.String())
		}
	}
	expenseCount := func() int {
		rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/expenses", nil, nil, alice.cookie)
		var list struct {
			Expenses []expenseResponse `json:"expenses"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &list)
		return len(list.Expenses)
	}

	// A session mints a link with an Idempotency-Key; write:expenses alone can't replay it.
	sessionHeaders := alice.headers()
	sessionHeaders[IdempotencyKeyHeader] = "share-scope-replay"
	if rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", receiptBody(true), sessionHeaders, alice.cookie); rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"share_token"`) {
		t.Fatalf("session create with share token: %d %s", rec.Code, rec.Body.String())
	}
	writeOnly := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses})
	wantManageInvites("replay", doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", receiptBody(true), bearer(writeOnly, "share-scope-replay")))

	// No expense is written when the scope is missing.
	wantManageInvites("create with share token", doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", receiptBody(true), bearer(writeOnly, "")))
	if got := expenseCount(); got != 1 {
		t.Fatalf("expected the refused create to write nothing, got %d expenses", got)
	}

	// Without create_share_token, write:expenses is enough.
	plain := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", receiptBody(false), bearer(writeOnly, ""))
	if plain.Code != http.StatusCreated || strings.Contains(plain.Body.String(), `"share_token"`) {
		t.Fatalf("expected 201 without a share token, got %d: %s", plain.Code, plain.Body.String())
	}
	var created createReceiptFirstExpenseResponse
	_ = json.Unmarshal(plain.Body.Bytes(), &created)
	shareLink := "/api/v1/expenses/" + created.Detail.Expense.ID + "/share-link"
	wantManageInvites("share-link", doJSONReq(t, env.handler, http.MethodPost, shareLink, map[string]any{}, bearer(writeOnly, "")))

	withInvites := env.createBearerToken(t, alice, []string{auth.ScopeWriteExpenses, auth.ScopeManageInvites})

	// The refusal is not cached: after fixing its token, an agent can retry with the same key.
	wantManageInvites("keyed create", doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", receiptBody(true), bearer(writeOnly, "share-scope-retry")))
	retry := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", receiptBody(true), bearer(withInvites, "share-scope-retry"))
	if retry.Code != http.StatusCreated || retry.Header().Get(IdempotentReplayHeader) != "" || !strings.Contains(retry.Body.String(), `"share_token"`) {
		t.Fatalf("expected the same-key retry with manage:invites to create the expense, got %d: %s", retry.Code, retry.Body.String())
	}

	if rec := doJSONReq(t, env.handler, http.MethodPost, shareLink, map[string]any{}, bearer(withInvites, "")); rec.Code != http.StatusOK {
		t.Fatalf("expected share-link with manage:invites to succeed, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", receiptBody(true), bearer(withInvites, "")); rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"share_token"`) {
		t.Fatalf("expected create with share token and manage:invites to succeed, got %d: %s", rec.Code, rec.Body.String())
	}
}

type countingMockExtractor struct {
	inner receipt.Extractor
	calls atomic.Int64
}

func (c *countingMockExtractor) ProviderName() string {
	return c.inner.ProviderName()
}

func (c *countingMockExtractor) Extract(ctx context.Context, imageBytes []byte, contentType string) (*receipt.RawExtraction, error) {
	c.calls.Add(1)
	return c.inner.Extract(ctx, imageBytes, contentType)
}

func TestReceiptRawUploadAndOnDemandExtract(t *testing.T) {
	pngBytes := makeTestPNGBytes(t)

	// 1. Raw upload works when AI provider is unconfigured (nil extractor) and rejects invalid/oversized payloads.
	unconfEnv := newItemizedTestEnv(t, nil, 512)
	aliceUnconf := unconfEnv.registerUser(t, "Alice", "alice-raw-unconf@example.com", "", "")
	upRec := doMultipartUpload(t, unconfEnv.handler, "/api/v1/receipts", "image", "r.png", pngBytes, nil, aliceUnconf.headers(), aliceUnconf.cookie)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 from raw upload with nil extractor, got %d: %s", upRec.Code, upRec.Body.String())
	}
	var upResp uploadReceiptResponse
	if err := json.Unmarshal(upRec.Body.Bytes(), &upResp); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if upResp.ReceiptID == "" || upResp.ImageURL != "/api/v1/receipts/"+upResp.ReceiptID+"/image" {
		t.Fatalf("unexpected upload response: %+v", upResp)
	}

	// Unconfigured extract returns 503 RECEIPT_SCAN_UNAVAILABLE.
	extractUnconf := doJSONReq(t, unconfEnv.handler, http.MethodPost, "/api/v1/receipts/"+upResp.ReceiptID+"/extract", nil, aliceUnconf.headers(), aliceUnconf.cookie)
	if extractUnconf.Code != http.StatusServiceUnavailable || !strings.Contains(extractUnconf.Body.String(), "RECEIPT_SCAN_UNAVAILABLE") {
		t.Fatalf("expected 503 RECEIPT_SCAN_UNAVAILABLE, got %d: %s", extractUnconf.Code, extractUnconf.Body.String())
	}

	badRec := doMultipartUpload(t, unconfEnv.handler, "/api/v1/receipts", "image", "bad.txt", []byte("not-an-image"), nil, aliceUnconf.headers(), aliceUnconf.cookie)
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), "INVALID_IMAGE") {
		t.Fatalf("expected 400 INVALID_IMAGE, got %d: %s", badRec.Code, badRec.Body.String())
	}
	bigRec := doMultipartUpload(t, unconfEnv.handler, "/api/v1/receipts", "image", "big.png", bytes.Repeat([]byte{0x89}, 1024), nil, aliceUnconf.headers(), aliceUnconf.cookie)
	if bigRec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(bigRec.Body.String(), "BODY_TOO_LARGE") {
		t.Fatalf("expected 413 BODY_TOO_LARGE, got %d: %s", bigRec.Code, bigRec.Body.String())
	}

	// 2. Raw uploads do NOT consume AI scan quota; on-demand extract caches extraction_json and enforces authz.
	st, err := store.Open(filepath.Join(t.TempDir(), "extract_quota_test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	countingExt := &countingMockExtractor{inner: receipt.NewMockExtractor()}
	cfg := config.Config{
		AppEnv:                "test",
		BaseURL:               "https://split.example.com",
		ReceiptMaxUploadBytes: 2 * 1024 * 1024,
		ReceiptUserDailyLimit: 1, // Strict 1 AI extraction per user per day
	}
	env := &itemizedTestEnv{
		st:      st,
		authSvc: auth.NewService(st),
		handler: NewRouterWithReceiptService(st, cfg, nil, receipt.NewService(countingExt, cfg.ReceiptMaxUploadBytes)),
	}

	alice := env.registerUser(t, "Alice", "alice-ext@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob-ext@example.com", "", "")
	guest := env.registerUser(t, "Guest", "guest-ext@example.com", "", "")
	outsider := env.registerUser(t, "Outsider", "outsider-ext@example.com", "", "")

	grp := env.createGroup(t, alice, "Tokyo Trip", "JPY", []string{"Guest Seat"})
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, nil, alice.cookie)
	var inv struct {
		InviteToken string `json:"invite_token"`
	}
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)
	if joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{"display_name": "Bob"}, bob.headers(), bob.cookie); joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	// Two raw uploads succeed despite ReceiptUserDailyLimit=1 (raw upload consumes 0 AI quota).
	raw1Rec := doMultipartUpload(t, env.handler, "/api/v1/receipts", "image", "r1.png", pngBytes, nil, alice.headers(), alice.cookie)
	raw2Rec := doMultipartUpload(t, env.handler, "/api/v1/receipts", "image", "r2.png", pngBytes, nil, alice.headers(), alice.cookie)
	if raw1Rec.Code != http.StatusCreated || raw2Rec.Code != http.StatusCreated {
		t.Fatalf("expected both raw uploads to succeed without hitting AI quota, got %d and %d", raw1Rec.Code, raw2Rec.Code)
	}
	var raw1, raw2 uploadReceiptResponse
	_ = json.Unmarshal(raw1Rec.Body.Bytes(), &raw1)
	_ = json.Unmarshal(raw2Rec.Body.Bytes(), &raw2)

	// Unattached raw upload is uploader-only for both image download and extract.
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+raw1.ReceiptID+"/image", nil, nil, alice.cookie); r.Code != http.StatusOK {
		t.Fatalf("uploader expected 200 on unattached receipt image, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+raw1.ReceiptID+"/image", nil, nil, bob.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("same-group non-uploader expected 403 on unattached receipt image, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+raw1.ReceiptID+"/extract", nil, bob.headers(), bob.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("non-uploader expected 403 on unattached receipt extract, got %d", r.Code)
	}

	// First extract (with empty body) succeeds and calls extractor exactly once.
	ext1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+raw1.ReceiptID+"/extract", nil, alice.headers(), alice.cookie)
	if ext1.Code != http.StatusOK {
		t.Fatalf("first extract failed (%d): %s", ext1.Code, ext1.Body.String())
	}
	if countingExt.calls.Load() != 1 {
		t.Fatalf("expected 1 extractor call, got %d", countingExt.calls.Load())
	}
	var extResp1 scanReceiptResponse
	_ = json.Unmarshal(ext1.Body.Bytes(), &extResp1)
	if extResp1.ReceiptID != raw1.ReceiptID || extResp1.Extraction == nil || extResp1.Extraction.Merchant == "" {
		t.Fatalf("unexpected extract response: %+v", extResp1)
	}

	// Second extract on raw1 hits cache: returns 200, does NOT call extractor again, and does NOT trigger 429 quota limit.
	ext1Cached := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+raw1.ReceiptID+"/extract", map[string]any{"currency": "CAD"}, alice.headers(), alice.cookie)
	if ext1Cached.Code != http.StatusOK {
		t.Fatalf("cached extract expected 200 despite daily limit=1, got %d: %s", ext1Cached.Code, ext1Cached.Body.String())
	}
	if countingExt.calls.Load() != 1 {
		t.Fatalf("expected cached extract not to invoke AI provider, got %d calls", countingExt.calls.Load())
	}

	// Extracting a different uncached receipt (raw2) by Alice hits Alice's daily quota (1/day -> 429).
	ext2Limited := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+raw2.ReceiptID+"/extract", nil, alice.headers(), alice.cookie)
	if ext2Limited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 RATE_LIMITED on second uncached extract for Alice, got %d: %s", ext2Limited.Code, ext2Limited.Body.String())
	}

	// Attach raw2 to an itemized expense and share it with an expense_only guest.
	itemExpRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses/itemized", map[string]any{
		"title":      "Izakaya",
		"receipt_id": raw2.ReceiptID,
		"items": []map[string]any{
			{"description": "Yakitori", "quantity": 1, "amount_minor": 1500},
		},
	}, alice.headers(), alice.cookie)
	if itemExpRec.Code != http.StatusCreated {
		t.Fatalf("create itemized with raw2 failed (%d): %s", itemExpRec.Code, itemExpRec.Body.String())
	}
	var itemDetail itemizedDetailResponse
	_ = json.Unmarshal(itemExpRec.Body.Bytes(), &itemDetail)
	shareRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+itemDetail.Expense.ID+"/share-link", map[string]any{}, alice.headers(), alice.cookie)
	var shareResp struct {
		ShareToken string `json:"share_token"`
	}
	_ = json.Unmarshal(shareRec.Body.Bytes(), &shareResp)
	guestSeatID := memberIDByName(t, grp.Members, "Guest Seat")
	seedLegacyShareGuest(t, env.st, grp.ID, itemDetail.Expense.ID, guest.user.ID, guestSeatID, "")

	// Expense-only guest and outsider are BOTH forbidden from triggering AI extract on attached raw2.
	if r := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+raw2.ReceiptID+"/extract", nil, guest.headers(), guest.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for expense_only guest triggering extract, got %d: %s", r.Code, r.Body.String())
	}
	if r := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+raw2.ReceiptID+"/extract", nil, outsider.headers(), outsider.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider triggering extract, got %d: %s", r.Code, r.Body.String())
	}
	if countingExt.calls.Load() != 1 {
		t.Fatalf("unauthorized extract attempts must not call AI provider, got %d calls", countingExt.calls.Load())
	}

	// Full group member Bob CAN extract attached raw2 (and uses his own fresh quota).
	bobExt := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+raw2.ReceiptID+"/extract", nil, bob.headers(), bob.cookie)
	if bobExt.Code != http.StatusOK {
		t.Fatalf("full group member Bob expected 200 on attached receipt extract, got %d: %s", bobExt.Code, bobExt.Body.String())
	}
	if countingExt.calls.Load() != 2 {
		t.Fatalf("expected 2 total extractor calls, got %d", countingExt.calls.Load())
	}
}

func TestAllSplitTypesExpenseReceiptAttachReplaceRemoveAndAuthz(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 2*1024*1024)
	pngBytes := makeTestPNGBytes(t)

	alice := env.registerUser(t, "Alice", "alice-all@example.com", "", "")
	bob := env.registerUser(t, "Bob", "bob-all@example.com", "", "")
	guest := env.registerUser(t, "Guest", "guest-all@example.com", "", "")
	outsider := env.registerUser(t, "Outsider", "outsider-all@example.com", "", "")

	grp := env.createGroup(t, alice, "Road Trip", "USD", nil)
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, nil, alice.cookie)
	var inv struct {
		InviteToken string `json:"invite_token"`
	}
	_ = json.Unmarshal(invRec.Body.Bytes(), &inv)
	if joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{"display_name": "Bob"}, bob.headers(), bob.cookie); joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	grpGetRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID, nil, nil, alice.cookie)
	var fullGrp groupDTO
	_ = json.Unmarshal(grpGetRec.Body.Bytes(), &fullGrp)
	aliceMemID := memberIDByName(t, fullGrp.Members, "Alice")
	bobMemID := memberIDByName(t, fullGrp.Members, "Bob")

	uploadFor := func(u testSessionUser) string {
		t.Helper()
		rec := doMultipartUpload(t, env.handler, "/api/v1/receipts", "image", "r.png", pngBytes, nil, u.headers(), u.cookie)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload receipt failed (%d): %s", rec.Code, rec.Body.String())
		}
		var resp uploadReceiptResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return resp.ReceiptID
	}

	// 1. Attach receipts during POST /groups/{id}/expenses for equal, exact, and percentage split types.
	equalRcp := uploadFor(alice)
	exactRcp := uploadFor(alice)
	pctRcp := uploadFor(alice)

	createCases := []struct {
		name    string
		payload map[string]any
		rcpID   string
	}{
		{
			name: "equal",
			payload: map[string]any{
				"title":             "Gas Station",
				"paid_amount_minor": 4000,
				"split_type":        "equal",
				"receipt_id":        equalRcp,
			},
			rcpID: equalRcp,
		},
		{
			name: "exact",
			payload: map[string]any{
				"title":             "Snacks",
				"paid_amount_minor": 3000,
				"split_type":        "exact",
				"receipt_id":        exactRcp,
				"splits": []map[string]any{
					{"member_id": aliceMemID, "input_value_minor": 1000},
					{"member_id": bobMemID, "input_value_minor": 2000},
				},
			},
			rcpID: exactRcp,
		},
		{
			name: "percentage",
			payload: map[string]any{
				"title":             "Hotel",
				"paid_amount_minor": 10000,
				"split_type":        "percentage",
				"receipt_id":        pctRcp,
				"splits": []map[string]any{
					{"member_id": aliceMemID, "input_value_minor": 6000},
					{"member_id": bobMemID, "input_value_minor": 4000},
				},
			},
			rcpID: pctRcp,
		},
	}

	createdByType := make(map[string]expenseResponse, len(createCases))
	for _, tc := range createCases {
		rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", tc.payload, alice.headers(), alice.cookie)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s expense with receipt failed (%d): %s", tc.name, rec.Code, rec.Body.String())
		}
		var exp expenseResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &exp)
		if exp.ReceiptID == nil || *exp.ReceiptID != tc.rcpID {
			t.Fatalf("%s create response expected receipt_id=%s, got %v", tc.name, tc.rcpID, exp.ReceiptID)
		}
		createdByType[tc.name] = exp

		// Verify GET /expenses/{id} emits receipt_id.
		getRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+exp.ID, nil, nil, bob.cookie)
		if getRec.Code != http.StatusOK {
			t.Fatalf("get %s expense failed (%d): %s", tc.name, getRec.Code, getRec.Body.String())
		}
		var got expenseResponse
		_ = json.Unmarshal(getRec.Body.Bytes(), &got)
		if got.ReceiptID == nil || *got.ReceiptID != tc.rcpID {
			t.Fatalf("%s GET /expenses/{id} expected receipt_id=%s, got %v", tc.name, tc.rcpID, got.ReceiptID)
		}
	}

	// Verify GET /groups/{id}/expenses and GET /groups/{id}/snapshot emit receipt_id for all non-itemized expenses.
	listRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/expenses", nil, nil, alice.cookie)
	var listResp struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	listByID := make(map[string]expenseResponse)
	for _, e := range listResp.Expenses {
		listByID[e.ID] = e
	}
	for _, tc := range createCases {
		id := createdByType[tc.name].ID
		if listByID[id].ReceiptID == nil || *listByID[id].ReceiptID != tc.rcpID {
			t.Fatalf("list expenses missing receipt_id for %s: %+v", tc.name, listByID[id])
		}
	}

	snapRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/snapshot", nil, nil, alice.cookie)
	if snapRec.Code != http.StatusOK {
		t.Fatalf("snapshot failed (%d): %s", snapRec.Code, snapRec.Body.String())
	}
	var snapResp struct {
		Expenses []expenseResponse `json:"expenses"`
	}
	_ = json.Unmarshal(snapRec.Body.Bytes(), &snapResp)
	snapByID := make(map[string]expenseResponse)
	for _, e := range snapResp.Expenses {
		snapByID[e.ID] = e
	}
	for _, tc := range createCases {
		id := createdByType[tc.name].ID
		if snapByID[id].ReceiptID == nil || *snapByID[id].ReceiptID != tc.rcpID {
			t.Fatalf("snapshot missing receipt_id for %s: %+v", tc.name, snapByID[id])
		}
	}

	// Reject cross-expense theft (409), another user's receipt (403), and missing receipt (404) on POST /expenses.
	bobRcp := uploadFor(bob)
	for _, errCase := range []struct {
		name     string
		rcpID    string
		wantCode int
		wantErr  string
	}{
		{"already_attached", equalRcp, http.StatusConflict, "RECEIPT_ALREADY_ATTACHED"},
		{"other_users_receipt", bobRcp, http.StatusForbidden, "FORBIDDEN"},
		{"not_found", "rcp_does_not_exist", http.StatusNotFound, "RECEIPT_NOT_FOUND"},
	} {
		rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
			"title":             "Bad Receipt " + errCase.name,
			"paid_amount_minor": 1000,
			"split_type":        "equal",
			"receipt_id":        errCase.rcpID,
		}, alice.headers(), alice.cookie)
		if rec.Code != errCase.wantCode || !strings.Contains(rec.Body.String(), errCase.wantErr) {
			t.Fatalf("%s: expected %d %s, got %d: %s", errCase.name, errCase.wantCode, errCase.wantErr, rec.Code, rec.Body.String())
		}
	}

	// 2. PUT & DELETE /api/v1/expenses/{id}/receipt: attach, replace, remove, audit history, untouched balances, authz.
	plainRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
		"title":             "Tolls",
		"paid_amount_minor": 2000,
		"split_type":        "equal",
	}, alice.headers(), alice.cookie)
	if plainRec.Code != http.StatusCreated {
		t.Fatalf("create plain expense failed (%d): %s", plainRec.Code, plainRec.Body.String())
	}
	var plainExp expenseResponse
	_ = json.Unmarshal(plainRec.Body.Bytes(), &plainExp)

	balancesBefore := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", nil, nil, alice.cookie).Body.String()

	// Empty receipt_id -> 400.
	if r := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+plainExp.ID+"/receipt", map[string]any{"receipt_id": "   "}, alice.headers(), alice.cookie); r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for blank receipt_id, got %d", r.Code)
	}
	// Cross-expense theft -> 409, another user's receipt -> 403.
	if r := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+plainExp.ID+"/receipt", map[string]any{"receipt_id": equalRcp}, alice.headers(), alice.cookie); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on PUT cross-expense receipt, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+plainExp.ID+"/receipt", map[string]any{"receipt_id": bobRcp}, alice.headers(), alice.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on PUT another user's receipt, got %d", r.Code)
	}

	rcpA := uploadFor(alice)
	rcpB := uploadFor(alice)

	putAdd := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+plainExp.ID+"/receipt", map[string]any{"receipt_id": rcpA}, alice.headers(), alice.cookie)
	if putAdd.Code != http.StatusOK {
		t.Fatalf("PUT add receipt failed (%d): %s", putAdd.Code, putAdd.Body.String())
	}
	var afterAdd expenseResponse
	_ = json.Unmarshal(putAdd.Body.Bytes(), &afterAdd)
	if afterAdd.ReceiptID == nil || *afterAdd.ReceiptID != rcpA {
		t.Fatalf("expected receipt_id=%s after PUT add, got %v", rcpA, afterAdd.ReceiptID)
	}

	putReplace := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+plainExp.ID+"/receipt", map[string]any{"receipt_id": rcpB}, alice.headers(), alice.cookie)
	if putReplace.Code != http.StatusOK {
		t.Fatalf("PUT replace receipt failed (%d): %s", putReplace.Code, putReplace.Body.String())
	}
	var afterReplace expenseResponse
	_ = json.Unmarshal(putReplace.Body.Bytes(), &afterReplace)
	if afterReplace.ReceiptID == nil || *afterReplace.ReceiptID != rcpB {
		t.Fatalf("expected receipt_id=%s after PUT replace, got %v", rcpB, afterReplace.ReceiptID)
	}

	delRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+plainExp.ID+"/receipt", nil, bob.headers(), bob.cookie)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE receipt by group member Bob failed (%d): %s", delRec.Code, delRec.Body.String())
	}
	var afterDel expenseResponse
	_ = json.Unmarshal(delRec.Body.Bytes(), &afterDel)
	if afterDel.ReceiptID != nil {
		t.Fatalf("expected nil receipt_id after DELETE, got %v", *afterDel.ReceiptID)
	}
	if !reflect.DeepEqual(plainExp.Splits, afterDel.Splits) {
		t.Fatalf("expected splits unchanged by receipt attach/replace/delete: before=%+v after=%+v", plainExp.Splits, afterDel.Splits)
	}
	balancesAfter := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", nil, nil, alice.cookie).Body.String()
	if balancesBefore != balancesAfter {
		t.Fatalf("expected group balances unchanged by receipt mutations")
	}

	// Verify audit history has added, replaced, removed and never leaks receipt IDs.
	histRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+grp.ID+"/expenses/"+plainExp.ID+"/history", nil, nil, alice.cookie)
	if histRec.Code != http.StatusOK {
		t.Fatalf("get history failed (%d): %s", histRec.Code, histRec.Body.String())
	}
	if strings.Contains(histRec.Body.String(), rcpA) || strings.Contains(histRec.Body.String(), rcpB) {
		t.Fatalf("audit history must never leak receipt IDs: %s", histRec.Body.String())
	}
	var histResp struct {
		Events []domain.ExpenseAuditEvent `json:"events"`
	}
	_ = json.Unmarshal(histRec.Body.Bytes(), &histResp)
	if len(histResp.Events) != 4 {
		t.Fatalf("expected 4 history events, got %d", len(histResp.Events))
	}
	for i, want := range []string{"removed", "replaced", "added"} {
		var ch map[string]any
		_ = json.Unmarshal(histResp.Events[i].Changes, &ch)
		if histResp.Events[i].Action != domain.AuditActionUpdated || ch["receipt"] != want {
			t.Fatalf("history event %d got action=%s changes=%s, want updated receipt=%s", i, histResp.Events[i].Action, string(histResp.Events[i].Changes), want)
		}
	}

	// 3. Create shared itemized expense to verify guest and outsider are rejected on PUT/DELETE receipt,
	//    and to test tightened GetReceiptImage authorization.
	itemRcp := uploadFor(alice)
	itemRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses/itemized", map[string]any{
		"title":      "Dinner",
		"receipt_id": itemRcp,
		"items":      []map[string]any{{"description": "Pasta", "quantity": 1, "amount_minor": 2000}},
	}, alice.headers(), alice.cookie)
	var itemDetail itemizedDetailResponse
	_ = json.Unmarshal(itemRec.Body.Bytes(), &itemDetail)
	shareRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+itemDetail.Expense.ID+"/share-link", map[string]any{}, alice.headers(), alice.cookie)
	var share struct {
		ShareToken string `json:"share_token"`
	}
	_ = json.Unmarshal(shareRec.Body.Bytes(), &share)
	seedLegacyShareGuest(t, env.st, grp.ID, itemDetail.Expense.ID, guest.user.ID, "", "Guest")

	guestRcp := uploadFor(guest)
	outsiderRcp := uploadFor(outsider)
	for _, tc := range []struct {
		name   string
		method string
		body   any
		user   testSessionUser
	}{
		{"guest_put", http.MethodPut, map[string]any{"receipt_id": guestRcp}, guest},
		{"guest_delete", http.MethodDelete, nil, guest},
		{"outsider_put", http.MethodPut, map[string]any{"receipt_id": outsiderRcp}, outsider},
		{"outsider_delete", http.MethodDelete, nil, outsider},
	} {
		rec := doJSONReq(t, env.handler, tc.method, "/api/v1/expenses/"+itemDetail.Expense.ID+"/receipt", tc.body, tc.user.headers(), tc.user.cookie)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403 FORBIDDEN, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// 4. Tightened GetReceiptImage authorization:
	// (a) Unattached scanned receipt with group_id is STILL uploader-only (other group members get 403).
	scanDraftRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "draft.png", pngBytes, map[string]string{"group_id": grp.ID}, alice.headers(), alice.cookie)
	if scanDraftRec.Code != http.StatusOK {
		t.Fatalf("scan draft failed (%d): %s", scanDraftRec.Code, scanDraftRec.Body.String())
	}
	var scanDraft scanReceiptResponse
	_ = json.Unmarshal(scanDraftRec.Body.Bytes(), &scanDraft)
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+scanDraft.ReceiptID+"/image", nil, nil, alice.cookie); r.Code != http.StatusOK {
		t.Fatalf("uploader expected 200 on unattached scanned draft, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+scanDraft.ReceiptID+"/image", nil, nil, bob.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("other group member expected 403 on unattached scanned draft, got %d", r.Code)
	}

	// (b) Attached receipt is readable by group member and granted guest, but NOT after soft-delete (even for uploader!).
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+itemRcp+"/image", nil, nil, bob.cookie); r.Code != http.StatusOK {
		t.Fatalf("group member expected 200 on attached receipt, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+itemRcp+"/image", nil, nil, guest.cookie); r.Code != http.StatusOK {
		t.Fatalf("granted guest expected 200 on attached receipt, got %d", r.Code)
	}
	if r := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+itemDetail.Expense.ID, nil, alice.headers(), alice.cookie); r.Code != http.StatusNoContent {
		t.Fatalf("soft-delete expense failed (%d): %s", r.Code, r.Body.String())
	}
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+itemRcp+"/image", nil, nil, alice.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 even for original uploader after expense soft-delete, got %d", r.Code)
	}

	// (c) Attached receipt is NOT readable by original uploader after uploader is removed from the group.
	bobAttachedRcp := uploadFor(bob)
	bobExpRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
		"title":             "Bob Parking",
		"paid_amount_minor": 1200,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"splits":            []map[string]any{{"member_id": aliceMemID}},
		"receipt_id":        bobAttachedRcp,
	}, bob.headers(), bob.cookie)
	if bobExpRec.Code != http.StatusCreated {
		t.Fatalf("create bobExp failed (%d): %s", bobExpRec.Code, bobExpRec.Body.String())
	}
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+bobAttachedRcp+"/image", nil, nil, bob.cookie); r.Code != http.StatusOK {
		t.Fatalf("bob expected 200 while still a group member, got %d", r.Code)
	}
	// Remove Bob from the group (via seat release or member removal; release unclaims Bob's user_id).
	if r := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/members/"+bobMemID+"/release", nil, alice.headers(), alice.cookie); r.Code != http.StatusOK {
		t.Fatalf("release Bob seat failed (%d): %s", r.Code, r.Body.String())
	}
	if r := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+bobAttachedRcp+"/image", nil, nil, bob.cookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for removed member even though he uploaded the attached receipt, got %d", r.Code)
	}
}

type staticRawExtractor struct {
	raw   *receipt.RawExtraction
	calls atomic.Int32
}

func (s *staticRawExtractor) ProviderName() string { return "mock" }
func (s *staticRawExtractor) Extract(_ context.Context, _ []byte, _ string) (*receipt.RawExtraction, error) {
	s.calls.Add(1)
	cp := *s.raw
	return &cp, nil
}

func TestReceiptReviewHardeningInvariants(t *testing.T) {
	ext := &staticRawExtractor{
		raw: &receipt.RawExtraction{
			Merchant:   "Bistro",
			Currency:   "", // ambiguous currency -> depends on fallback currency precision
			Subtotal:   "12.50",
			Total:      "12.50",
			Confidence: receipt.ConfidenceHigh,
			Items: []receipt.RawLineItem{
				{Description: "Latte", Quantity: "1", TotalPrice: "12.50"},
			},
		},
	}
	env := newItemizedTestEnv(t, ext, 2*1024*1024)
	alice := env.registerUser(t, "Alice", "alice-hardening@example.com", "", "")
	grp := env.createGroup(t, alice, "Hardening Group", "USD", nil)

	// 1. Server-side JPEG EXIF (APP1) stripping on POST /api/v1/receipts.
	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	baseJPEG := jpegBuf.Bytes()
	// Inject a synthetic APP1 (0xFFE1) EXIF payload right after SOI (0xFFD8).
	exifPayload := []byte("Exif\x00\x00SECRET_GPS_COORDS")
	app1Seg := make([]byte, 4+len(exifPayload))
	app1Seg[0], app1Seg[1] = 0xFF, 0xE1
	app1Seg[2], app1Seg[3] = byte((len(exifPayload)+2)>>8), byte((len(exifPayload)+2)&0xFF)
	copy(app1Seg[4:], exifPayload)
	jpegWithExif := append(append([]byte{}, baseJPEG[:2]...), app1Seg...)
	jpegWithExif = append(jpegWithExif, baseJPEG[2:]...)

	upRec := doMultipartUpload(t, env.handler, "/api/v1/receipts", "image", "exif.jpg", jpegWithExif, nil, alice.headers(), alice.cookie)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload jpeg with exif failed (%d): %s", upRec.Code, upRec.Body.String())
	}
	var upResp uploadReceiptResponse
	_ = json.Unmarshal(upRec.Body.Bytes(), &upResp)

	imgRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/receipts/"+upResp.ReceiptID+"/image", nil, nil, alice.cookie)
	if imgRec.Code != http.StatusOK {
		t.Fatalf("download uploaded jpeg failed (%d)", imgRec.Code)
	}
	if bytes.Contains(imgRec.Body.Bytes(), []byte("SECRET_GPS_COORDS")) {
		t.Fatalf("expected server to strip JPEG APP1 EXIF metadata on upload")
	}

	// 2. Cached extraction re-reconciles raw extraction using current fallback currency (JPY -> USD) without a second AI call.
	jpyExtRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+upResp.ReceiptID+"/extract", map[string]any{"currency": "JPY"}, alice.headers(), alice.cookie)
	if jpyExtRec.Code != http.StatusOK {
		t.Fatalf("JPY extract failed (%d): %s", jpyExtRec.Code, jpyExtRec.Body.String())
	}
	usdExtRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/"+upResp.ReceiptID+"/extract", map[string]any{"currency": "USD"}, alice.headers(), alice.cookie)
	if usdExtRec.Code != http.StatusOK {
		t.Fatalf("USD cached extract failed (%d): %s", usdExtRec.Code, usdExtRec.Body.String())
	}
	if ext.calls.Load() != 1 {
		t.Fatalf("expected cached extract to reuse raw extraction without a second AI call, got %d calls", ext.calls.Load())
	}
	var usdResp scanReceiptResponse
	_ = json.Unmarshal(usdExtRec.Body.Bytes(), &usdResp)
	if usdResp.Extraction == nil || usdResp.Extraction.Currency != "USD" || len(usdResp.Extraction.Items) != 1 || usdResp.Extraction.Items[0].AmountMinor != 1250 {
		t.Fatalf("expected USD re-reconciled amount 1250 minor units, got %+v", usdResp.Extraction)
	}

	// 3. Optimistic lock (expected_receipt_id) prevents stale PUT / DELETE Undo from clobbering a newer receipt.
	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
		"title":             "Coffee",
		"paid_amount_minor": 1250,
		"split_type":        "equal",
	}, alice.headers(), alice.cookie)
	if expRec.Code != http.StatusCreated {
		t.Fatalf("create expense failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	var exp expenseResponse
	_ = json.Unmarshal(expRec.Body.Bytes(), &exp)

	pngBytes := makeTestPNGBytes(t)
	up2Rec := doMultipartUpload(t, env.handler, "/api/v1/receipts", "image", "r2.png", pngBytes, nil, alice.headers(), alice.cookie)
	var up2 uploadReceiptResponse
	_ = json.Unmarshal(up2Rec.Body.Bytes(), &up2)

	// Attach receipt 1 expecting empty slot ("") -> 200.
	put1 := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+exp.ID+"/receipt", map[string]any{
		"receipt_id":          upResp.ReceiptID,
		"expected_receipt_id": "",
	}, alice.headers(), alice.cookie)
	if put1.Code != http.StatusOK {
		t.Fatalf("initial PUT expected 200, got %d: %s", put1.Code, put1.Body.String())
	}
	// Stale PUT still expecting "" -> 409 RECEIPT_CONFLICT.
	stalePut := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+exp.ID+"/receipt", map[string]any{
		"receipt_id":          up2.ReceiptID,
		"expected_receipt_id": "",
	}, alice.headers(), alice.cookie)
	if stalePut.Code != http.StatusConflict {
		t.Fatalf("stale PUT expected 409 RECEIPT_CONFLICT, got %d: %s", stalePut.Code, stalePut.Body.String())
	}
	// Replace receipt 1 with receipt 2 expecting receipt 1 -> 200.
	put2 := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+exp.ID+"/receipt", map[string]any{
		"receipt_id":          up2.ReceiptID,
		"expected_receipt_id": upResp.ReceiptID,
	}, alice.headers(), alice.cookie)
	if put2.Code != http.StatusOK {
		t.Fatalf("replace PUT expected 200, got %d: %s", put2.Code, put2.Body.String())
	}
	// Stale DELETE Undo expecting receipt 1 -> 409 RECEIPT_CONFLICT (must preserve receipt 2!).
	staleDel := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+exp.ID+"/receipt?expected_receipt_id="+upResp.ReceiptID, nil, alice.headers(), alice.cookie)
	if staleDel.Code != http.StatusConflict {
		t.Fatalf("stale DELETE expected 409 RECEIPT_CONFLICT, got %d: %s", staleDel.Code, staleDel.Body.String())
	}
	// Verify receipt 2 is still attached.
	getExp := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+exp.ID, nil, nil, alice.cookie)
	var afterStaleDel expenseResponse
	_ = json.Unmarshal(getExp.Body.Bytes(), &afterStaleDel)
	if afterStaleDel.ReceiptID == nil || *afterStaleDel.ReceiptID != up2.ReceiptID {
		t.Fatalf("expected receipt 2 (%s) preserved after stale DELETE, got %v", up2.ReceiptID, afterStaleDel.ReceiptID)
	}
}
