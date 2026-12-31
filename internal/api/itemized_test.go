package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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

	// Deleted v1 routes must NOT exist.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/expenses/" + detail.Expense.ID + "/finalize"},
		{http.MethodPost, "/api/v1/expenses/" + detail.Expense.ID + "/unfinalize"},
		{http.MethodGet, "/api/v1/expenses/" + detail.Expense.ID + "/itemization"},
		{http.MethodPost, "/api/v1/expenses/" + detail.Expense.ID + "/share-links"},
		{http.MethodGet, "/api/v1/claim/sometoken"},
	} {
		v1Rec := doJSONReq(t, env.handler, tc.method, tc.path, map[string]any{}, alice.headers(), alice.cookie)
		if v1Rec.Code != http.StatusNotFound && v1Rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected deleted v1 route %s %s to return 404/405, got %d: %s", tc.method, tc.path, v1Rec.Code, v1Rec.Body.String())
		}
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

	// Per-unit claims on 4 Pitchers:
	// Unit 1: Alice + Bob ($5 each)
	// Unit 2: Bob + Carol ($5 each)
	// Unit 3: Carol ($10)
	// Unit 4: unclaimed ($10 -> payer Alice absorbs)
	rec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+pitcherID+"/claims", map[string]any{
		"unit_index": 1,
		"member_ids": []string{aliceID, bobID},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("unit 1 batch claim failed (%d): %s", rec.Code, rec.Body.String())
	}

	onTrue := true
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+pitcherID+"/claims", map[string]any{
		"unit_index": 2,
		"member_id":  bobID,
		"on":         onTrue,
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("unit 2 bob claim failed (%d): %s", rec.Code, rec.Body.String())
	}
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+pitcherID+"/claims", map[string]any{
		"unit_index": 2,
		"member_id":  carolID,
		"on":         onTrue,
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("unit 2 carol claim failed (%d): %s", rec.Code, rec.Body.String())
	}
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+pitcherID+"/claims", map[string]any{
		"unit_index": 3,
		"member_id":  carolID,
		"on":         onTrue,
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("unit 3 carol claim failed (%d): %s", rec.Code, rec.Body.String())
	}

	// Nachos: Batch "All" -> Alice, Bob, Carol ($5 each).
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+nachosID+"/claims", map[string]any{
		"member_ids": []string{aliceID, bobID, carolID},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("nachos All failed (%d): %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	// Totals so far:
	// Bob: 500 (u1) + 500 (u2) + 500 (nachos) = 1500
	// Carol: 500 (u2) + 1000 (u3) + 500 (nachos) = 2000
	// Alice: 500 (u1) + 1000 (u4 unclaimed) + 500 (nachos) = 2000
	if got := splitShareByMember(detail.Expense.Splits, bobID); got != 1500 {
		t.Fatalf("expected Bob 1500, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, carolID); got != 2000 {
		t.Fatalf("expected Carol 2000, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, aliceID); got != 2000 {
		t.Fatalf("expected Alice 2000, got %d", got)
	}
	if detail.Summary.UnclaimedMinor != 1000 {
		t.Fatalf("expected unclaimed 1000 (unit 4), got %d", detail.Summary.UnclaimedMinor)
	}

	// Batch "All except Bob" on Nachos -> Alice & Carol ($7.50 each).
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+nachosID+"/claims", map[string]any{
		"member_ids": []string{aliceID, carolID},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("nachos all-except-bob failed (%d): %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if got := splitShareByMember(detail.Expense.Splits, bobID); got != 1000 {
		t.Fatalf("expected Bob 1000, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, carolID); got != 2250 {
		t.Fatalf("expected Carol 2250, got %d", got)
	}

	// Batch "Clear" on Nachos (explicit empty member_ids: []) -> unclaimed increases by 1500.
	rec = doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+nachosID+"/claims", map[string]any{
		"member_ids": []string{},
	}, alice.headers(), alice.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("nachos clear failed (%d): %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Summary.UnclaimedMinor != 2500 {
		t.Fatalf("expected unclaimed 2500 after clearing Nachos, got %d", detail.Summary.UnclaimedMinor)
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

func TestItemizedV2_SettlementGuardAndSettlementStability(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	alice := env.registerUser(t, "Alice", "alice@example.com", "venmo", "@alice")
	group := env.createGroup(t, alice, "Lunch", "USD", []string{"Bob", "Carol"})

	aliceID := memberIDByName(t, group.Members, "Alice")
	bobID := memberIDByName(t, group.Members, "Bob")
	carolID := memberIDByName(t, group.Members, "Carol")

	// Item 1: Burger $20 (Bob), Item 2: Salad $20 (unclaimed), Tax $4 -> Total $44.
	// Bob's share = floor(4400 * 2000 / 4000) = 2200.
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses/itemized", map[string]any{
		"title":             "Cafe Lunch",
		"paid_by_member_id": aliceID,
		"tax_minor":         400,
		"items": []map[string]any{
			{"description": "Burger", "quantity": 1, "amount_minor": 2000, "member_ids": []string{bobID}},
			{"description": "Salad", "quantity": 1, "amount_minor": 2000},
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
	burgerID := detail.Items[0].ID
	saladID := detail.Items[1].ID

	// Bob settles his $22 share.
	settleRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/settlements", map[string]any{
		"expense_id":     expID,
		"from_member_id": bobID,
		"payment_method": "venmo",
	}, alice.headers(), alice.cookie)
	if settleRec.Code != http.StatusCreated {
		t.Fatalf("settle bob failed (%d): %s", settleRec.Code, settleRec.Body.String())
	}
	// Settlement stability: Carol claims unclaimed Salad -> MUST SUCCEED and leave Bob's $22 share undisturbed!
	onTrue := true
	carolClaimRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+saladID+"/claims", map[string]any{
		"member_id": carolID,
		"on":        onTrue,
	}, alice.headers(), alice.cookie)
	if carolClaimRec.Code != http.StatusOK {
		t.Fatalf("expected Carol claiming unclaimed item to succeed after Bob paid, got %d: %s", carolClaimRec.Code, carolClaimRec.Body.String())
	}
	if err := json.Unmarshal(carolClaimRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode after carol claim: %v", err)
	}
	if got := splitShareByMember(detail.Expense.Splits, bobID); got != 2200 {
		t.Fatalf("expected Bob share to stay 2200, got %d", got)
	}
	if got := splitShareByMember(detail.Expense.Splits, carolID); got != 2200 {
		t.Fatalf("expected Carol share to be 2200, got %d", got)
	}

	// A paid share does not lock the receipt: the payer can be corrected and Bob can be unclaimed.
	payerRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+expID+"/itemized", map[string]any{
		"paid_by_member_id": carolID,
	}, alice.headers(), alice.cookie)
	if payerRec.Code != http.StatusOK {
		t.Fatalf("payer change after a payment failed (%d): %s", payerRec.Code, payerRec.Body.String())
	}
	unclaimBobRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+expID+"/items/"+burgerID+"/claims", map[string]any{
		"member_id": bobID,
		"on":        false,
	}, alice.headers(), alice.cookie)
	if unclaimBobRec.Code != http.StatusOK {
		t.Fatalf("unclaim after a payment failed (%d): %s", unclaimBobRec.Code, unclaimBobRec.Body.String())
	}

	// Bob no longer has a share, so the group owes him back the $22 he paid Alice.
	balRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/balances", nil, alice.headers(), alice.cookie)
	var bal groupBalancesResponse
	if err := json.Unmarshal(balRec.Body.Bytes(), &bal); err != nil || len(bal.Currencies) != 1 {
		t.Fatalf("decode balances (%v): %s", err, balRec.Body.String())
	}
	for _, mb := range bal.Currencies[0].MemberBalances {
		if mb.MemberID == bobID && mb.NetMinor != 2200 {
			t.Fatalf("Bob net = %d, want 2200 owed back", mb.NetMinor)
		}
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

	// 3. Unauthenticated GET /api/v1/shared/{token} sanitizes payment handles!
	anonRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/shared/"+shareToken, nil, nil)
	if anonRec.Code != http.StatusOK {
		t.Fatalf("anon shared preview failed (%d): %s", anonRec.Code, anonRec.Body.String())
	}
	if strings.Contains(anonRec.Body.String(), "@alice-secret-handle") {
		t.Fatalf("SECURITY VIOLATION: payment_handle leaked in unauthenticated shared preview")
	}
	var anonResp sharedExpenseResponse
	if err := json.Unmarshal(anonRec.Body.Bytes(), &anonResp); err != nil {
		t.Fatalf("decode anon shared: %v", err)
	}
	if anonResp.Authenticated || anonResp.IsGroupMember || anonResp.ViewerMemberID != nil || anonResp.CanAssignOthers {
		t.Fatalf("unexpected anon flags: %+v", anonResp)
	}
	if anonResp.GroupName != "Bistro Night" || len(anonResp.Members) != 2 {
		t.Fatalf("unexpected anon group/members: %+v", anonResp)
	}
	for _, m := range anonResp.Members {
		if m.PaymentMethod != "" || m.PaymentHandle != "" {
			t.Fatalf("expected sanitized payment fields on anon preview, got %+v", m)
		}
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

	// 6. Dave joins via session claiming the unclaimed placeholder seat -> expense_only grant!
	daveJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareToken+"/join", map[string]any{
		"member_id": placeholderDaveID,
	}, dave.headers(), dave.cookie)
	if daveJoinRec.Code != http.StatusOK {
		t.Fatalf("dave join failed (%d): %s", daveJoinRec.Code, daveJoinRec.Body.String())
	}
	var daveJoined sharedExpenseResponse
	if err := json.Unmarshal(daveJoinRec.Body.Bytes(), &daveJoined); err != nil {
		t.Fatalf("decode dave join: %v", err)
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

	// Eve joins as a new expense_only member with display_name.
	eveJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareToken+"/join", map[string]any{
		"display_name": "Eve Guest",
	}, eve.headers(), eve.cookie)
	if eveJoinRec.Code != http.StatusOK {
		t.Fatalf("eve join as new member failed (%d): %s", eveJoinRec.Code, eveJoinRec.Body.String())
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

	// 9. Dave CANNOT edit Alice's claims or use batch member_ids mode!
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

	// Charlie joins via share link as an expense_only guest.
	charlieJoinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/shared/"+shareResp.ShareToken+"/join", map[string]any{
		"display_name": "Charlie",
	}, charlie.headers(), charlie.cookie)
	if charlieJoinRec.Code != http.StatusOK {
		t.Fatalf("charlie shared join failed (%d): %s", charlieJoinRec.Code, charlieJoinRec.Body.String())
	}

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
	var joined sharedExpenseResponse
	if err := json.Unmarshal(charlieJoinRec.Body.Bytes(), &joined); err != nil || joined.ViewerMemberID == nil {
		t.Fatalf("missing guest membership (%v): %s", err, charlieJoinRec.Body)
	}
	guestID := *joined.ViewerMemberID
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

func TestRedactLogPath_SharedAndShortLinks(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/api/v1/shared/secretTokenXYZ", "/api/v1/shared/[redacted]"},
		{"/api/v1/shared/secretTokenXYZ/join", "/api/v1/shared/[redacted]/join"},
		{"/e/secretTokenXYZ", "/e/[redacted]"},
		{"/e/secretTokenXYZ/extra", "/e/[redacted]/extra"},
		{"/api/v1/join/invSecret", "/api/v1/join/[redacted]"},
		{"/join/invSecret", "/join/[redacted]"},
		{"/api/v1/claim/oldSecret", "/api/v1/claim/[redacted]"},
		{"/claim/oldSecret", "/claim/[redacted]"},
		{"/api/v1/expenses/exp_123/itemized", "/api/v1/expenses/exp_123/itemized"},
	}
	for _, tc := range cases {
		if got := redactLogPath(tc.in); got != tc.want {
			t.Errorf("redactLogPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestOpenAPI_ItemizedV2Paths(t *testing.T) {
	env := newItemizedTestEnv(t, nil, 0)
	rec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/openapi.json", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET openapi.json failed (%d)", rec.Code)
	}
	var spec struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("decode openapi spec: %v", err)
	}

	requiredV2 := []string{
		"/api/v1/groups/{id}/expenses/itemized",
		"/api/v1/expenses/{id}/itemized",
		"/api/v1/expenses/{id}/items",
		"/api/v1/expenses/{id}/items/{itemId}",
		"/api/v1/expenses/{id}/items/{itemId}/claims",
		"/api/v1/expenses/{id}/share-link",
		"/api/v1/shared/{token}",
		"/api/v1/shared/{token}/join",
		"/api/v1/receipts/scan",
		"/api/v1/receipts/{receiptId}",
		"/api/v1/receipts/{receiptId}/image",
		"/api/v1/receipts/create-expense",
	}
	for _, p := range requiredV2 {
		if _, ok := spec.Paths[p]; !ok {
			t.Errorf("expected v2 path %q in OpenAPI spec", p)
		}
	}

	deletedV1 := []string{
		"/api/v1/expenses/{id}/itemization",
		"/api/v1/expenses/{id}/finalize",
		"/api/v1/expenses/{id}/unfinalize",
		"/api/v1/expenses/{id}/items/{itemId}/allocations",
		"/api/v1/expenses/{id}/allocations/{allocationId}",
		"/api/v1/expenses/{id}/share-links",
		"/api/v1/expenses/{id}/share-links/{linkId}",
		"/api/v1/claim/{token}",
		"/api/v1/claim/{token}/identify",
		"/api/v1/claim/{token}/allocations",
		"/api/v1/claim/{token}/finalize",
	}
	for _, p := range deletedV1 {
		if _, ok := spec.Paths[p]; ok {
			t.Errorf("deleted v1 path %q must NOT appear in OpenAPI spec", p)
		}
	}
}

// Keep context import used cleanly for future helpers if needed.
var _ = context.Background
