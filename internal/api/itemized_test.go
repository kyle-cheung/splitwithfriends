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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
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
		AppEnv:                "development",
		BaseURL:               "https://split.example.com",
		ReceiptMaxUploadBytes: maxUploadBytes,
	}
	var svc *receipt.Service
	if extractor != nil {
		svc = receipt.NewService(extractor, maxUploadBytes)
	} else {
		svc = receipt.NewService(nil, maxUploadBytes)
	}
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

type discrepancyMockExtractor struct{}

func (discrepancyMockExtractor) ProviderName() string { return "mock-mismatch" }

func (discrepancyMockExtractor) Extract(_ context.Context, _ []byte, _ string) (*receipt.RawExtraction, error) {
	return &receipt.RawExtraction{
		Merchant:    "Corner Cafe",
		Description: "Lunch",
		ExpenseDate: "2026-03-15",
		Currency:    "USD",
		Items: []receipt.RawLineItem{
			{Description: "Sandwich", Quantity: "1", UnitPrice: "12.00", TotalPrice: "12.00"},
			{Description: "Coffee", Quantity: "1", UnitPrice: "4.00", TotalPrice: "4.00"},
		},
		Subtotal:   "16.00",
		Tax:        "1.60",
		Tip:        "0.00",
		Total:      "20.00", // intentional mismatch (16.00 + 1.60 = 17.60 != 20.00)
		Confidence: receipt.ConfidenceMedium,
	}, nil
}

func TestItemizedAPI_ReceiptScanAndImageAuth(t *testing.T) {
	pngBytes := makeTestPNGBytes(t)

	// 1. Unconfigured receipt service returns 503 RECEIPT_SCAN_UNAVAILABLE.
	unconfEnv := newItemizedTestEnv(t, nil, 0)
	unconfUser := unconfEnv.registerUser(t, "Alice", "alice@unconf.example", "venmo", "@alice")
	unconfRec := doMultipartUpload(t, unconfEnv.handler, "/api/v1/receipts/scan", "image", "receipt.png", pngBytes, nil, unconfUser.headers(), unconfUser.cookie)
	if unconfRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unconfigured, got %d: %s", unconfRec.Code, unconfRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, unconfRec); errEnv.Error.Code != "RECEIPT_SCAN_UNAVAILABLE" {
		t.Fatalf("expected RECEIPT_SCAN_UNAVAILABLE, got %+v", errEnv)
	}

	// 2. Configured MockExtractor tests.
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 512*1024)
	alice := env.registerUser(t, "Alice", "alice@scan.example", "venmo", "@alice")
	bob := env.registerUser(t, "Bob", "bob@scan.example", "zelle", "bob@scan.example")
	outsider := env.registerUser(t, "Eve", "eve@scan.example", "", "")

	group := env.createGroup(t, alice, "Dinner Group", "USD", []string{"Bob"})
	// Invite Bob into the group as full member.
	invRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/invites", nil, alice.headers(), alice.cookie)
	var inv inviteResponse
	if err := json.Unmarshal(invRec.Body.Bytes(), &inv); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	bobSeatID := group.Members[1].ID
	joinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{
		"claim_member_id": bobSeatID,
	}, bob.headers(), bob.cookie)
	if joinRec.Code != http.StatusOK {
		t.Fatalf("bob join failed (%d): %s", joinRec.Code, joinRec.Body.String())
	}

	// Invalid image -> 400 INVALID_IMAGE.
	badRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "bad.txt", []byte("not-an-image"), nil, alice.headers(), alice.cookie)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid image, got %d: %s", badRec.Code, badRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, badRec); errEnv.Error.Code != "INVALID_IMAGE" {
		t.Fatalf("expected INVALID_IMAGE, got %+v", errEnv)
	}

	// Oversized image -> 413 BODY_TOO_LARGE.
	bigBytes := bytes.Repeat([]byte("A"), 600*1024)
	bigRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "huge.png", bigBytes, nil, alice.headers(), alice.cookie)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized upload, got %d: %s", bigRec.Code, bigRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, bigRec); errEnv.Error.Code != "BODY_TOO_LARGE" {
		t.Fatalf("expected BODY_TOO_LARGE, got %+v", errEnv)
	}

	// Valid scan with group_id -> 200 OK.
	scanRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "bistro.png", pngBytes, map[string]string{
		"group_id": group.ID,
	}, alice.headers(), alice.cookie)
	if scanRec.Code != http.StatusOK {
		t.Fatalf("expected 200 scan, got %d: %s", scanRec.Code, scanRec.Body.String())
	}
	var scanResp scanReceiptResponse
	if err := json.Unmarshal(scanRec.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan response: %v", err)
	}
	if scanResp.ReceiptID == "" || scanResp.Provider != "mock" {
		t.Fatalf("unexpected scan response: %+v", scanResp)
	}
	if scanResp.ImageURL != "/api/v1/receipts/"+scanResp.ReceiptID+"/image" {
		t.Fatalf("unexpected image_url: %s", scanResp.ImageURL)
	}
	if scanResp.Extraction == nil || scanResp.Extraction.ComputedTotalMinor != 19685 || len(scanResp.Extraction.Items) != 4 {
		t.Fatalf("unexpected extraction: %+v", scanResp.Extraction)
	}
	if len(scanResp.Discrepancies) != 0 {
		t.Fatalf("expected 0 discrepancies, got %+v", scanResp.Discrepancies)
	}

	// Image download authorization: uploader (200), group member Bob (200), outsider Eve (403).
	for _, tc := range []struct {
		name   string
		user   testSessionUser
		status int
	}{
		{"uploader", alice, http.StatusOK},
		{"group_member", bob, http.StatusOK},
		{"outsider", outsider, http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, scanResp.ImageURL, nil)
		req.AddCookie(tc.user.cookie)
		rec := httptest.NewRecorder()
		env.handler.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s image fetch: want %d, got %d: %s", tc.name, tc.status, rec.Code, rec.Body.String())
		}
		if tc.status == http.StatusOK {
			if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
				t.Fatalf("%s content-type = %q, want image/png", tc.name, ct)
			}
			if nosniff := rec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
				t.Fatalf("%s X-Content-Type-Options = %q", tc.name, nosniff)
			}
			if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
				t.Fatalf("%s image bytes mismatch", tc.name)
			}
		}
	}

	// Discrepancy flagging test.
	mismatchEnv := newItemizedTestEnv(t, discrepancyMockExtractor{}, 0)
	mUser := mismatchEnv.registerUser(t, "Alice", "alice@mismatch.example", "", "")
	mRec := doMultipartUpload(t, mismatchEnv.handler, "/api/v1/receipts/scan", "image", "cafe.png", pngBytes, nil, mUser.headers(), mUser.cookie)
	if mRec.Code != http.StatusOK {
		t.Fatalf("mismatch scan failed (%d): %s", mRec.Code, mRec.Body.String())
	}
	var mResp scanReceiptResponse
	if err := json.Unmarshal(mRec.Body.Bytes(), &mResp); err != nil {
		t.Fatalf("decode mismatch scan: %v", err)
	}
	foundMismatch := false
	for _, d := range mResp.Discrepancies {
		if d.Code == receipt.DiscrepancyTotalMismatch {
			foundMismatch = true
			break
		}
	}
	if !foundMismatch {
		t.Fatalf("expected TOTAL_MISMATCH discrepancy, got %+v", mResp.Discrepancies)
	}
	if mResp.Extraction.ComputedTotalMinor != 1760 || mResp.Extraction.ExtractedTotalMinor == nil || *mResp.Extraction.ExtractedTotalMinor != 2000 {
		t.Fatalf("expected preserved extracted vs computed totals, got %+v", mResp.Extraction)
	}
}

func TestItemizedAPI_ReceiptFirstWorkflow(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 0)
	alice := env.registerUser(t, "Alice", "alice@rf.example", "venmo", "@alice")

	// Scan receipt without group_id first.
	scanRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "receipt.png", makeTestPNGBytes(t), nil, alice.headers(), alice.cookie)
	if scanRec.Code != http.StatusOK {
		t.Fatalf("scan failed (%d): %s", scanRec.Code, scanRec.Body.String())
	}
	var scanResp scanReceiptResponse
	if err := json.Unmarshal(scanRec.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan: %v", err)
	}

	headers := alice.headers()
	headers[IdempotencyKeyHeader] = "rf-create-001"

	payload := map[string]any{
		"group_name":      "Friday Bistro",
		"initial_members": []string{"Bob", "Charlie"},
		"title":           "Bistro Lumiere",
		"expense_date":    "2026-03-14",
		"paid_currency":   "USD",
		"receipt_id":      scanResp.ReceiptID,
		"tax_minor":       1395,
		"tip_minor":       2790,
		"items": []map[string]any{
			{"description": "Pitchers of Beer", "quantity_milli": 4000, "unit_price_minor": 1800, "amount_minor": 7200},
			{"description": "Truffle Fries", "quantity_milli": 2000, "unit_price_minor": 1150, "amount_minor": 2300},
		},
		"finalize":          false,
		"create_share_link": true,
	}

	rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", payload, headers, alice.cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("receipt-first create failed (%d): %s", rec.Code, rec.Body.String())
	}

	var resp createReceiptFirstExpenseResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode receipt-first response: %v", err)
	}
	if !resp.CreatedGroup || resp.Group.Name != "Friday Bistro" || len(resp.Group.Members) != 3 {
		t.Fatalf("unexpected auto-created group: %+v", resp.Group)
	}
	if resp.Expense.SplitType != domain.SplitTypeItemized || resp.Expense.AllocationStatus != domain.AllocationStatusPending {
		t.Fatalf("unexpected expense: %+v", resp.Expense)
	}
	if resp.Expense.SettleAmountMinor != 7200+2300+1395+2790 {
		t.Fatalf("settle_amount_minor = %d, want %d", resp.Expense.SettleAmountMinor, 7200+2300+1395+2790)
	}
	if resp.Itemization.ReceiptID == nil || *resp.Itemization.ReceiptID != scanResp.ReceiptID {
		t.Fatalf("receipt_id not linked: %+v", resp.Itemization.ReceiptID)
	}
	if resp.ShareLink == nil || resp.ShareLink.Token == "" || !resp.ShareLink.Active || !strings.Contains(resp.ShareLink.ShareURL, "/claim/"+resp.ShareLink.Token) {
		t.Fatalf("unexpected share_link: %+v", resp.ShareLink)
	}

	// Idempotent replay should return identical payload with X-Idempotent-Replay: true.
	replayRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/receipts/create-expense", payload, headers, alice.cookie)
	if replayRec.Code != http.StatusCreated || replayRec.Header().Get(IdempotentReplayHeader) != "true" {
		t.Fatalf("expected idempotent replay 201, got %d (replay=%q): %s", replayRec.Code, replayRec.Header().Get(IdempotentReplayHeader), replayRec.Body.String())
	}
}

func TestItemizedAPI_GroupFirstFourPitchersAndItemCRUD(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 0)
	alice := env.registerUser(t, "Alice", "alice@pitchers.example", "venmo", "@alice")
	group := env.createGroup(t, alice, "Pub Night", "USD", []string{"Bob", "Charlie", "Dave"})

	aliceID := group.Members[0].ID
	bobID := group.Members[1].ID
	charlieID := group.Members[2].ID
	daveID := group.Members[3].ID

	// Create itemized expense via POST /api/v1/groups/{id}/expenses.
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
		"title":             "Pub Tab",
		"split_type":        "itemized",
		"paid_currency":     "USD",
		"paid_by_member_id": aliceID,
		"expense_date":      "2026-03-14",
		"tax_minor":         1000,
		"tip_minor":         2000,
		"extra_charge_mode": "proportional",
		"items": []map[string]any{
			{"description": "Pitchers of Beer", "quantity_milli": 4000, "unit_price_minor": 1800, "amount_minor": 7200},
			{"description": "Nachos", "quantity_milli": 1000, "amount_minor": 2800},
		},
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create itemized expense failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var createdExp expenseResponse
	if err := json.Unmarshal(createRec.Body.Bytes(), &createdExp); err != nil {
		t.Fatalf("decode created expense: %v", err)
	}
	if createdExp.SplitType != domain.SplitTypeItemized || createdExp.AllocationStatus != domain.AllocationStatusPending {
		t.Fatalf("unexpected created expense: %+v", createdExp)
	}
	if createdExp.SettleAmountMinor != 13000 || createdExp.ItemCount != 2 || createdExp.UnallocatedItemCount != 2 {
		t.Fatalf("unexpected itemized counts/total: %+v", createdExp)
	}

	// Filter by status=pending vs status=unsettled.
	pendingList := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/expenses?status=pending", nil, nil, alice.cookie)
	if pendingList.Code != http.StatusOK || !strings.Contains(pendingList.Body.String(), createdExp.ID) {
		t.Fatalf("expected pending list to include expense: %d %s", pendingList.Code, pendingList.Body.String())
	}
	unsettledList := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/expenses?status=unsettled", nil, nil, alice.cookie)
	if unsettledList.Code != http.StatusOK || strings.Contains(unsettledList.Body.String(), createdExp.ID) {
		t.Fatalf("expected unsettled list to exclude pending expense: %d %s", unsettledList.Code, unsettledList.Body.String())
	}

	// Load itemization.
	detRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+createdExp.ID+"/itemization", nil, nil, alice.cookie)
	if detRec.Code != http.StatusOK {
		t.Fatalf("get itemization failed (%d): %s", detRec.Code, detRec.Body.String())
	}
	var det itemizedDetailResponse
	if err := json.Unmarshal(detRec.Body.Bytes(), &det); err != nil {
		t.Fatalf("decode itemization: %v", err)
	}
	pitchersID := det.Items[0].ID
	nachosID := det.Items[1].ID

	// 4 Pitchers of Beer scenario:
	// 3 pitchers split among Alice, Bob, Charlie -> 5400 (1800 each).
	a1Rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+createdExp.ID+"/items/"+pitchersID+"/allocations", map[string]any{
		"quantity_milli": 3000,
		"member_ids":     []string{aliceID, bobID, charlieID},
	}, alice.headers(), alice.cookie)
	if a1Rec.Code != http.StatusCreated {
		t.Fatalf("3-pitcher allocation failed (%d): %s", a1Rec.Code, a1Rec.Body.String())
	}

	// 1 pitcher for Dave -> 1800.
	a2Rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+createdExp.ID+"/items/"+pitchersID+"/allocations", map[string]any{
		"quantity_milli": 1000,
		"member_ids":     []string{daveID},
	}, alice.headers(), alice.cookie)
	if a2Rec.Code != http.StatusCreated {
		t.Fatalf("1-pitcher allocation failed (%d): %s", a2Rec.Code, a2Rec.Body.String())
	}

	// Attempt over-allocation -> 409 OVER_ALLOCATED.
	overRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+createdExp.ID+"/items/"+pitchersID+"/allocations", map[string]any{
		"quantity_milli": 1000,
		"member_ids":     []string{aliceID},
	}, alice.headers(), alice.cookie)
	if overRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 OVER_ALLOCATED, got %d: %s", overRec.Code, overRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, overRec); errEnv.Error.Code != "OVER_ALLOCATED" {
		t.Fatalf("expected OVER_ALLOCATED, got %+v", errEnv)
	}

	// Add an item, edit it, and run concurrent over-allocation race on it.
	addItemRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+createdExp.ID+"/items", map[string]any{
		"description":    "Dessert Plate",
		"quantity_milli": 1000,
		"amount_minor":   1500,
	}, alice.headers(), alice.cookie)
	if addItemRec.Code != http.StatusCreated {
		t.Fatalf("add item failed (%d): %s", addItemRec.Code, addItemRec.Body.String())
	}
	var addItemResp struct {
		Item itemizedItemResponse `json:"item"`
	}
	if err := json.Unmarshal(addItemRec.Body.Bytes(), &addItemResp); err != nil {
		t.Fatalf("decode add item: %v", err)
	}
	dessertID := addItemResp.Item.ID

	patchItemRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+createdExp.ID+"/items/"+dessertID, map[string]any{
		"description":  "Chocolate Cake",
		"amount_minor": 1600,
	}, alice.headers(), alice.cookie)
	if patchItemRec.Code != http.StatusOK {
		t.Fatalf("patch item failed (%d): %s", patchItemRec.Code, patchItemRec.Body.String())
	}

	// Concurrent over-allocation check: 5 goroutines race to claim the single 1000 milli-unit cake.
	const workers = 5
	var wg sync.WaitGroup
	codes := make([]int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+createdExp.ID+"/items/"+dessertID+"/allocations", map[string]any{
				"quantity_milli": 1000,
				"member_ids":     []string{aliceID},
			}, alice.headers(), alice.cookie)
			codes[idx] = rec.Code
		}(i)
	}
	wg.Wait()
	createdCount := 0
	conflictCount := 0
	for _, c := range codes {
		switch c {
		case http.StatusCreated:
			createdCount++
		case http.StatusConflict:
			conflictCount++
		}
	}
	if createdCount != 1 || conflictCount != workers-1 {
		t.Fatalf("concurrent over-allocation race: want 1 created & %d conflicts, got codes=%v", workers-1, codes)
	}

	// Delete the cake item so we're back to Pitchers (7200) + Nachos (2800).
	delItemRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+createdExp.ID+"/items/"+dessertID, nil, alice.headers(), alice.cookie)
	if delItemRec.Code != http.StatusOK {
		t.Fatalf("delete item failed (%d): %s", delItemRec.Code, delItemRec.Body.String())
	}

	// Allocate Nachos solely to Dave (so Dave has 1800+2800=4600, Alice/Bob/Charlie have 1800 each).
	nachosAllocRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+createdExp.ID+"/items/"+nachosID+"/allocations", map[string]any{
		"quantity_milli": 1000,
		"member_ids":     []string{daveID},
	}, alice.headers(), alice.cookie)
	if nachosAllocRec.Code != http.StatusCreated {
		t.Fatalf("nachos allocation failed (%d): %s", nachosAllocRec.Code, nachosAllocRec.Body.String())
	}

	// Proportional tax(1000)+tip(2000)=3000:
	// Dave subtotal=4600 (46% of 10000) -> tax=460, tip=920, total=5980
	// Alice/Bob/Charlie subtotal=1800 (18% each) -> tax=180, tip=360, total=2340 each.
	propRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+createdExp.ID+"/itemization", nil, nil, alice.cookie)
	var propDet itemizedDetailResponse
	_ = json.Unmarshal(propRec.Body.Bytes(), &propDet)
	shareByMember := make(map[string]itemizedMemberShareResponse)
	for _, ms := range propDet.MemberShares {
		shareByMember[ms.MemberID] = ms
	}
	if shareByMember[daveID].TotalMinor != 5980 || shareByMember[aliceID].TotalMinor != 2340 {
		t.Fatalf("unexpected proportional shares: dave=%+v alice=%+v", shareByMember[daveID], shareByMember[aliceID])
	}

	// Switch to equal extra_charge_mode via PUT /itemization -> tax=250, tip=500 each (+750 each).
	eqRec := doJSONReq(t, env.handler, http.MethodPut, "/api/v1/expenses/"+createdExp.ID+"/itemization", map[string]any{
		"extra_charge_mode": "equal",
	}, alice.headers(), alice.cookie)
	if eqRec.Code != http.StatusOK {
		t.Fatalf("switch to equal mode failed (%d): %s", eqRec.Code, eqRec.Body.String())
	}
	var eqDet itemizedDetailResponse
	_ = json.Unmarshal(eqRec.Body.Bytes(), &eqDet)
	shareByMember = make(map[string]itemizedMemberShareResponse)
	for _, ms := range eqDet.MemberShares {
		shareByMember[ms.MemberID] = ms
	}
	if shareByMember[daveID].TotalMinor != 4600+750 || shareByMember[aliceID].TotalMinor != 1800+750 {
		t.Fatalf("unexpected equal extra-charge shares: dave=%+v alice=%+v", shareByMember[daveID], shareByMember[aliceID])
	}

	// PATCH /expenses/{id}: safe metadata edit succeeds, split_type conversion rejected.
	metaPatchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+createdExp.ID, map[string]any{
		"title":        "Pub Tab Updated",
		"expense_date": "2026-03-15",
	}, alice.headers(), alice.cookie)
	if metaPatchRec.Code != http.StatusOK {
		t.Fatalf("metadata PATCH on itemized expense failed (%d): %s", metaPatchRec.Code, metaPatchRec.Body.String())
	}
	badPatchRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/expenses/"+createdExp.ID, map[string]any{
		"split_type": "equal",
	}, alice.headers(), alice.cookie)
	if badPatchRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when switching itemized split_type, got %d: %s", badPatchRec.Code, badPatchRec.Body.String())
	}

	// Bulk update split_type on itemized expense -> 409 CANNOT_BULK_CONVERT_ITEMIZED.
	bulkRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/groups/"+group.ID+"/expenses/bulk", map[string]any{
		"expense_ids": []string{createdExp.ID},
		"split_type":  "equal",
	}, alice.headers(), alice.cookie)
	if bulkRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 CANNOT_BULK_CONVERT_ITEMIZED, got %d: %s", bulkRec.Code, bulkRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, bulkRec); errEnv.Error.Code != "CANNOT_BULK_CONVERT_ITEMIZED" {
		t.Fatalf("expected CANNOT_BULK_CONVERT_ITEMIZED, got %+v", errEnv)
	}
}

func TestItemizedAPI_PendingExclusionFinalizeAndSettlementGuards(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 0)
	alice := env.registerUser(t, "Alice", "alice@guards.example", "venmo", "@alice")
	group := env.createGroup(t, alice, "Guards Group", "USD", []string{"Bob"})
	aliceID := group.Members[0].ID
	bobID := group.Members[1].ID

	// Create pending itemized expense (1 allocated item for Bob, 1 unallocated item).
	createRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
		"title":             "Sushi Dinner",
		"split_type":        "itemized",
		"paid_currency":     "USD",
		"paid_by_member_id": aliceID,
		"tax_minor":         1000,
		"items": []map[string]any{
			{
				"description":    "Ramen",
				"quantity_milli": 1000,
				"amount_minor":   2000,
				"allocations": []map[string]any{
					{"quantity_milli": 1000, "member_ids": []string{bobID}},
				},
			},
			{
				"description":    "Edamame",
				"quantity_milli": 1000,
				"amount_minor":   1000,
			},
		},
	}, alice.headers(), alice.cookie)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create itemized expense failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var exp expenseResponse
	_ = json.Unmarshal(createRec.Body.Bytes(), &exp)

	// 1. Pending exclusion checks: balances, search, digest, group total spend, settlement.
	balRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/balances", nil, nil, alice.cookie)
	var balResp groupBalancesResponse
	_ = json.Unmarshal(balRec.Body.Bytes(), &balResp)
	if len(balResp.Currencies) != 0 {
		t.Fatalf("expected pending expense excluded from balances, got %+v", balResp.Currencies)
	}

	searchRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/balances/search", nil, nil, alice.cookie)
	var searchResp balanceSearchResponse
	_ = json.Unmarshal(searchRec.Body.Bytes(), &searchResp)
	if len(searchResp.Items) != 0 || len(searchResp.UnsettledSplits) != 0 {
		t.Fatalf("expected pending expense excluded from balance search, got %+v", searchResp)
	}

	digestRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/digest", nil, nil, alice.cookie)
	var digestResp groupDigestResponse
	_ = json.Unmarshal(digestRec.Body.Bytes(), &digestResp)
	if len(digestResp.OldestUnsettledExpenses) != 0 || len(digestResp.Balances.Currencies) != 0 {
		t.Fatalf("expected pending expense excluded from digest, got %+v", digestResp)
	}

	grpRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID, nil, nil, alice.cookie)
	var grpResp groupDTO
	_ = json.Unmarshal(grpRec.Body.Bytes(), &grpResp)
	if grpResp.TotalSpendByCurrency["USD"] != 0 {
		t.Fatalf("expected pending expense excluded from group total spend, got %+v", grpResp.TotalSpendByCurrency)
	}

	settlePendingRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/settlements", map[string]any{
		"mode":           "expense_split",
		"expense_id":     exp.ID,
		"from_member_id": bobID,
		"payment_method": "venmo",
	}, alice.headers(), alice.cookie)
	if settlePendingRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 EXPENSE_PENDING_ALLOCATION, got %d: %s", settlePendingRec.Code, settlePendingRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, settlePendingRec); errEnv.Error.Code != "EXPENSE_PENDING_ALLOCATION" {
		t.Fatalf("expected EXPENSE_PENDING_ALLOCATION, got %+v", errEnv)
	}

	// 2. Finalize fails with 409 UNALLOCATED_ITEMS when resolve_unallocated is omitted.
	failFinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/finalize", map[string]any{}, alice.headers(), alice.cookie)
	if failFinRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 UNALLOCATED_ITEMS, got %d: %s", failFinRec.Code, failFinRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, failFinRec); errEnv.Error.Code != "UNALLOCATED_ITEMS" {
		t.Fatalf("expected UNALLOCATED_ITEMS, got %+v", errEnv)
	}

	// 3. Finalize with resolve_unallocated="split_equally" succeeds!
	finRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/finalize", map[string]any{
		"resolve_unallocated": "split_equally",
	}, alice.headers(), alice.cookie)
	if finRec.Code != http.StatusOK {
		t.Fatalf("finalize failed (%d): %s", finRec.Code, finRec.Body.String())
	}
	var finDet itemizedDetailResponse
	_ = json.Unmarshal(finRec.Body.Bytes(), &finDet)
	if finDet.AllocationStatus != domain.AllocationStatusFinalized || !finDet.Progress.IsComplete {
		t.Fatalf("expected finalized complete detail, got %+v", finDet)
	}
	var splitSum int64
	var bobShare int64
	for _, sp := range finDet.Expense.Splits {
		splitSum += sp.ShareMinor
		if sp.MemberID == bobID {
			bobShare = sp.ShareMinor
		}
	}
	if splitSum != 4000 || bobShare <= 0 {
		t.Fatalf("unexpected compiled splits: sum=%d bobShare=%d splits=%+v", splitSum, bobShare, finDet.Expense.Splits)
	}

	// Balances now reflect the finalized expense!
	balRec2 := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/balances", nil, nil, alice.cookie)
	var balResp2 groupBalancesResponse
	_ = json.Unmarshal(balRec2.Body.Bytes(), &balResp2)
	if len(balResp2.Currencies) != 1 || balResp2.Currencies[0].TotalSpendMinor != 4000 {
		t.Fatalf("expected finalized expense in balances, got %+v", balResp2.Currencies)
	}

	// 4. Record settlement for Bob.
	settleRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/settlements", map[string]any{
		"mode":           "expense_split",
		"expense_id":     exp.ID,
		"from_member_id": bobID,
		"payment_method": "venmo",
	}, alice.headers(), alice.cookie)
	if settleRec.Code != http.StatusCreated {
		t.Fatalf("settle finalized itemized expense failed (%d): %s", settleRec.Code, settleRec.Body.String())
	}
	var stl settlementResponse
	_ = json.Unmarshal(settleRec.Body.Bytes(), &stl)

	// 5. Active-settlement guards: unfinalize and destructive item/allocation edits fail with 409 EXPENSE_HAS_SETTLEMENTS.
	unfinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/unfinalize", nil, alice.headers(), alice.cookie)
	if unfinRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 EXPENSE_HAS_SETTLEMENTS on unfinalize, got %d: %s", unfinRec.Code, unfinRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, unfinRec); errEnv.Error.Code != "EXPENSE_HAS_SETTLEMENTS" {
		t.Fatalf("expected EXPENSE_HAS_SETTLEMENTS, got %+v", errEnv)
	}

	ramenID := finDet.Items[0].ID
	delItemRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+exp.ID+"/items/"+ramenID, nil, alice.headers(), alice.cookie)
	if delItemRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 EXPENSE_HAS_SETTLEMENTS deleting settled item, got %d: %s", delItemRec.Code, delItemRec.Body.String())
	}

	// Void settlement -> unfinalize now succeeds!
	voidRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/settlements/"+stl.ID+"/void", nil, alice.headers(), alice.cookie)
	if voidRec.Code != http.StatusOK {
		t.Fatalf("void settlement failed (%d): %s", voidRec.Code, voidRec.Body.String())
	}
	unfinOKRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/unfinalize", nil, alice.headers(), alice.cookie)
	if unfinOKRec.Code != http.StatusOK {
		t.Fatalf("unfinalize after void failed (%d): %s", unfinOKRec.Code, unfinOKRec.Body.String())
	}
}

func TestItemizedAPI_ScopedShareLinksAndSecurity(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 0)
	alice := env.registerUser(t, "Alice", "alice@claim.example", "venmo", "@alice-venmo")
	guest := env.registerUser(t, "Guest", "guest@claim.example", "cashapp", "$guest")

	group := env.createGroup(t, alice, "Private Trip", "USD", []string{"Alex"})
	aliceID := group.Members[0].ID

	// Create an unrelated private expense in the same group (guest must NEVER see it).
	otherRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
		"title":             "Secret Hotel",
		"paid_currency":     "USD",
		"paid_amount_minor": 50000,
		"paid_by_member_id": aliceID,
		"split_type":        "equal",
	}, alice.headers(), alice.cookie)
	if otherRec.Code != http.StatusCreated {
		t.Fatalf("create unrelated expense failed (%d): %s", otherRec.Code, otherRec.Body.String())
	}
	var otherExp expenseResponse
	_ = json.Unmarshal(otherRec.Body.Bytes(), &otherExp)

	// Upload a receipt and create itemized expense with it.
	pngBytes := makeTestPNGBytes(t)
	scanRec := doMultipartUpload(t, env.handler, "/api/v1/receipts/scan", "image", "dinner.png", pngBytes, map[string]string{"group_id": group.ID}, alice.headers(), alice.cookie)
	var scanResp scanReceiptResponse
	_ = json.Unmarshal(scanRec.Body.Bytes(), &scanResp)

	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
		"title":             "Tapas Night",
		"split_type":        "itemized",
		"paid_currency":     "USD",
		"paid_by_member_id": aliceID,
		"receipt_id":        scanResp.ReceiptID,
		"tax_minor":         400,
		"items": []map[string]any{
			{"description": "Patatas Bravas", "quantity_milli": 1000, "amount_minor": 1200},
			{"description": "Sangria Pitchers", "quantity_milli": 2000, "amount_minor": 2800},
		},
	}, alice.headers(), alice.cookie)
	if expRec.Code != http.StatusCreated {
		t.Fatalf("create itemized expense failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	var exp expenseResponse
	_ = json.Unmarshal(expRec.Body.Bytes(), &exp)

	// Create share link.
	linkRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/share-links", map[string]any{
		"expires_in_hours": 48,
	}, alice.headers(), alice.cookie)
	if linkRec.Code != http.StatusCreated {
		t.Fatalf("create share link failed (%d): %s", linkRec.Code, linkRec.Body.String())
	}
	var link shareLinkDTO
	_ = json.Unmarshal(linkRec.Body.Bytes(), &link)
	if link.Token == "" || !link.Active {
		t.Fatalf("unexpected share link: %+v", link)
	}

	// Token MUST NEVER leak in GET /groups/{id}/expenses or GET /expenses/{id}.
	listExpRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/groups/"+group.ID+"/expenses", nil, nil, alice.cookie)
	if strings.Contains(listExpRec.Body.String(), link.Token) {
		t.Fatalf("share link token leaked in GET /groups/{id}/expenses!")
	}
	getExpRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/expenses/"+exp.ID, nil, nil, alice.cookie)
	if strings.Contains(getExpRec.Body.String(), link.Token) {
		t.Fatalf("share link token leaked in GET /expenses/{id}!")
	}

	// Verify redactLogPath redacts /claim/<tok> and /api/v1/claim/<tok>/*.
	for _, tc := range []struct {
		in, want string
	}{
		{"/claim/" + link.Token, "/claim/[redacted]"},
		{"/api/v1/claim/" + link.Token, "/api/v1/claim/[redacted]"},
		{"/api/v1/claim/" + link.Token + "/allocations", "/api/v1/claim/[redacted]/allocations"},
		{"/api/v1/claim/" + link.Token + "/receipt", "/api/v1/claim/[redacted]/receipt"},
	} {
		if got := redactLogPath(tc.in); got != tc.want {
			t.Fatalf("redactLogPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Public unauthenticated GET /api/v1/claim/{token} is strictly scoped.
	pubRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/claim/"+link.Token, nil, nil)
	if pubRec.Code != http.StatusOK {
		t.Fatalf("public claim GET failed (%d): %s", pubRec.Code, pubRec.Body.String())
	}
	var pubView claimViewResponse
	_ = json.Unmarshal(pubRec.Body.Bytes(), &pubView)
	if pubView.Authenticated || pubView.GroupID != "" || pubView.PayerPayment != nil || pubView.IsFullGroupMember {
		t.Fatalf("public claim view leaked private info: %+v", pubView)
	}
	if pubView.ReceiptImageURL != "/api/v1/claim/"+link.Token+"/receipt" {
		t.Fatalf("unexpected receipt_image_url: %q", pubView.ReceiptImageURL)
	}
	if strings.Contains(pubRec.Body.String(), "Secret Hotel") || strings.Contains(pubRec.Body.String(), "alice@claim.example") {
		t.Fatalf("public claim view leaked unrelated expenses or emails: %s", pubRec.Body.String())
	}

	// Public receipt download via /api/v1/claim/{token}/receipt works.
	claimImgRec := httptest.NewRecorder()
	env.handler.ServeHTTP(claimImgRec, httptest.NewRequest(http.MethodGet, pubView.ReceiptImageURL, nil))
	if claimImgRec.Code != http.StatusOK || !bytes.Equal(claimImgRec.Body.Bytes(), pngBytes) {
		t.Fatalf("claim receipt image failed: %d", claimImgRec.Code)
	}

	// Bearer token blocked on session-only /claim/{token}/identify -> 403 SESSION_REQUIRED.
	guestBearer, _, err := env.authSvc.CreateAPIToken(context.Background(), guest.user.ID, "guest-all", auth.AllScopes)
	if err != nil {
		t.Fatalf("create guest bearer: %v", err)
	}
	bearerIdRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/claim/"+link.Token+"/identify", map[string]any{
		"display_name": "Guest",
	}, map[string]string{"Authorization": "Bearer " + guestBearer})
	if bearerIdRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 SESSION_REQUIRED for Bearer identify, got %d: %s", bearerIdRec.Code, bearerIdRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, bearerIdRec); errEnv.Error.Code != "SESSION_REQUIRED" {
		t.Fatalf("expected SESSION_REQUIRED, got %+v", errEnv)
	}

	// Guest identifies via session (claiming placeholder "Alex" seat -> access_scope='expense_only').
	alexSeatID := group.Members[1].ID
	idRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/claim/"+link.Token+"/identify", map[string]any{
		"claim_member_id": alexSeatID,
	}, guest.headers(), guest.cookie)
	if idRec.Code != http.StatusOK {
		t.Fatalf("guest identify failed (%d): %s", idRec.Code, idRec.Body.String())
	}
	var idResp identifyClaimResponse
	_ = json.Unmarshal(idRec.Body.Bytes(), &idResp)
	if idResp.IsFullGroupMember || idResp.Member.ID != alexSeatID {
		t.Fatalf("unexpected identify response: %+v", idResp)
	}

	// Guest authenticated GET /claim/{token} sees payer payment info, still NO group_id, can_finalize=false.
	guestViewRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/claim/"+link.Token, nil, nil, guest.cookie)
	var guestView claimViewResponse
	_ = json.Unmarshal(guestViewRec.Body.Bytes(), &guestView)
	if !guestView.Authenticated || guestView.CurrentMemberID != alexSeatID || guestView.IsFullGroupMember || guestView.GroupID != "" || guestView.CanFinalize {
		t.Fatalf("unexpected guest claim view flags: %+v", guestView)
	}
	if guestView.PayerPayment == nil || guestView.PayerPayment.PaymentHandle != "@alice-venmo" {
		t.Fatalf("expected payer_payment for identified guest, got %+v", guestView.PayerPayment)
	}

	// Guest IS authorized to view this expense's receipt image via /api/v1/receipts/{id}/image.
	rcpImgReq := httptest.NewRequest(http.MethodGet, scanResp.ImageURL, nil)
	rcpImgReq.AddCookie(guest.cookie)
	rcpImgRec := httptest.NewRecorder()
	env.handler.ServeHTTP(rcpImgRec, rcpImgReq)
	if rcpImgRec.Code != http.StatusOK {
		t.Fatalf("expected expense_only grantee to view receipt image, got %d", rcpImgRec.Code)
	}

	// ISOLATION CHECK: expense_only guest CANNOT access full group or unrelated expense endpoints!
	forbiddenPaths := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/groups/" + group.ID, nil},
		{http.MethodGet, "/api/v1/groups/" + group.ID + "/expenses", nil},
		{http.MethodGet, "/api/v1/groups/" + group.ID + "/balances", nil},
		{http.MethodGet, "/api/v1/groups/" + group.ID + "/digest", nil},
		{http.MethodGet, "/api/v1/expenses/" + exp.ID, nil},
		{http.MethodPatch, "/api/v1/expenses/" + exp.ID, map[string]any{"title": "Hacked"}},
		{http.MethodGet, "/api/v1/expenses/" + otherExp.ID, nil},
		{http.MethodGet, "/api/v1/expenses/" + exp.ID + "/itemization", nil},
	}
	for _, tc := range forbiddenPaths {
		rec := doJSONReq(t, env.handler, tc.method, tc.path, tc.body, guest.headers(), guest.cookie)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expense_only guest %s %s: expected 403 FORBIDDEN, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Guest claims items via /claim/{token}/allocations:
	patatasID := guestView.Items[0].ID
	sangriaID := guestView.Items[1].ID

	// 1-tap toggle_self on Patatas Bravas.
	toggleRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/claim/"+link.Token+"/allocations", map[string]any{
		"action":  "toggle_self",
		"item_id": patatasID,
	}, guest.headers(), guest.cookie)
	if toggleRec.Code != http.StatusOK {
		t.Fatalf("toggle_self failed (%d): %s", toggleRec.Code, toggleRec.Body.String())
	}

	// Alice (full group member) creates a 2-pitcher sangria allocation, then Guest joins it!
	aliceSangriaRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/claim/"+link.Token+"/allocations", map[string]any{
		"item_id":        sangriaID,
		"quantity_milli": 2000,
		"member_ids":     []string{aliceID},
	}, alice.headers(), alice.cookie)
	if aliceSangriaRec.Code != http.StatusCreated {
		t.Fatalf("alice claim allocation failed (%d): %s", aliceSangriaRec.Code, aliceSangriaRec.Body.String())
	}
	var afterAlice claimViewResponse
	_ = json.Unmarshal(aliceSangriaRec.Body.Bytes(), &afterAlice)
	sangriaAllocID := afterAlice.Items[1].Allocations[0].ID

	joinAllocRec := doJSONReq(t, env.handler, http.MethodPatch, "/api/v1/claim/"+link.Token+"/allocations/"+sangriaAllocID, map[string]any{
		"action": "join",
	}, guest.headers(), guest.cookie)
	if joinAllocRec.Code != http.StatusOK {
		t.Fatalf("guest join allocation failed (%d): %s", joinAllocRec.Code, joinAllocRec.Body.String())
	}
	var afterJoin claimViewResponse
	_ = json.Unmarshal(joinAllocRec.Body.Bytes(), &afterJoin)
	if len(afterJoin.Items[1].Allocations[0].MemberIDs) != 2 {
		t.Fatalf("expected 2 members on shared sangria allocation, got %+v", afterJoin.Items[1].Allocations[0])
	}

	// Guest CANNOT finalize -> 403 FORBIDDEN.
	guestFinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/claim/"+link.Token+"/finalize", map[string]any{}, guest.headers(), guest.cookie)
	if guestFinRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when guest tries to finalize, got %d: %s", guestFinRec.Code, guestFinRec.Body.String())
	}

	// Alice (creator/owner) finalizes via /claim/{token}/finalize -> 200 OK.
	aliceFinRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/claim/"+link.Token+"/finalize", map[string]any{}, alice.headers(), alice.cookie)
	if aliceFinRec.Code != http.StatusOK {
		t.Fatalf("alice claim finalize failed (%d): %s", aliceFinRec.Code, aliceFinRec.Body.String())
	}
	var finView claimViewResponse
	_ = json.Unmarshal(aliceFinRec.Body.Bytes(), &finView)
	if finView.Expense.AllocationStatus != domain.AllocationStatusFinalized {
		t.Fatalf("expected finalized status, got %s", finView.Expense.AllocationStatus)
	}

	// Mutating allocation after finalization -> 409 EXPENSE_ALREADY_FINALIZED.
	afterFinMutRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/claim/"+link.Token+"/allocations", map[string]any{
		"action":  "toggle_self",
		"item_id": patatasID,
	}, guest.headers(), guest.cookie)
	if afterFinMutRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 EXPENSE_ALREADY_FINALIZED, got %d: %s", afterFinMutRec.Code, afterFinMutRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, afterFinMutRec); errEnv.Error.Code != "EXPENSE_ALREADY_FINALIZED" {
		t.Fatalf("expected EXPENSE_ALREADY_FINALIZED, got %+v", errEnv)
	}

	// Revoke link -> 204, subsequent GET /claim/{token} -> 410 SHARE_LINK_REVOKED.
	revRec := doJSONReq(t, env.handler, http.MethodDelete, "/api/v1/expenses/"+exp.ID+"/share-links/"+link.ID, nil, alice.headers(), alice.cookie)
	if revRec.Code != http.StatusNoContent {
		t.Fatalf("revoke share link failed (%d): %s", revRec.Code, revRec.Body.String())
	}
	revokedGetRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/claim/"+link.Token, nil, nil)
	if revokedGetRec.Code != http.StatusGone {
		t.Fatalf("expected 410 SHARE_LINK_REVOKED, got %d: %s", revokedGetRec.Code, revokedGetRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, revokedGetRec); errEnv.Error.Code != "SHARE_LINK_REVOKED" {
		t.Fatalf("expected SHARE_LINK_REVOKED, got %+v", errEnv)
	}

	// Expired link -> 410 SHARE_LINK_EXPIRED.
	past := time.Now().UTC().Add(-1 * time.Hour)
	expLink, err := env.st.CreateExpenseShareLink(context.Background(), exp.ID, alice.user.ID, &past)
	if err != nil {
		t.Fatalf("create expired share link: %v", err)
	}
	expiredGetRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/claim/"+expLink.Token, nil, nil)
	if expiredGetRec.Code != http.StatusGone {
		t.Fatalf("expected 410 SHARE_LINK_EXPIRED, got %d: %s", expiredGetRec.Code, expiredGetRec.Body.String())
	}
	if errEnv := decodeErrorEnvelope(t, expiredGetRec); errEnv.Error.Code != "SHARE_LINK_EXPIRED" {
		t.Fatalf("expected SHARE_LINK_EXPIRED, got %+v", errEnv)
	}
}

func TestItemizedAPI_BearerAgentIdempotencyAndOpenAPI(t *testing.T) {
	env := newItemizedTestEnv(t, receipt.NewMockExtractor(), 0)
	alice := env.registerUser(t, "Alice", "alice@agent.example", "", "")
	outsider := env.registerUser(t, "Outsider", "outsider@agent.example", "", "")

	group := env.createGroup(t, alice, "Agent Group", "USD", []string{"Bob"})
	aliceID := group.Members[0].ID

	agentTok, _, err := env.authSvc.CreateAPIToken(context.Background(), alice.user.ID, "agent", []string{auth.ScopeReadGroups, auth.ScopeWriteExpenses})
	if err != nil {
		t.Fatalf("create agent token: %v", err)
	}
	outsiderTok, _, err := env.authSvc.CreateAPIToken(context.Background(), outsider.user.ID, "outsider", []string{auth.ScopeReadGroups, auth.ScopeWriteExpenses})
	if err != nil {
		t.Fatalf("create outsider token: %v", err)
	}

	// Agent creates itemized expense via Bearer token.
	expRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
		"title":             "Agent Receipt",
		"split_type":        "itemized",
		"paid_currency":     "USD",
		"paid_by_member_id": aliceID,
		"items": []map[string]any{
			{"description": "Burger", "quantity_milli": 1000, "amount_minor": 1500},
		},
	}, map[string]string{
		"Authorization":      "Bearer " + agentTok,
		IdempotencyKeyHeader: "agent-exp-1",
	})
	if expRec.Code != http.StatusCreated {
		t.Fatalf("agent create itemized failed (%d): %s", expRec.Code, expRec.Body.String())
	}
	var exp expenseResponse
	_ = json.Unmarshal(expRec.Body.Bytes(), &exp)

	// Agent adds item with Idempotency-Key -> 201, replay -> 201 + X-Idempotent-Replay: true.
	itemHeaders := map[string]string{
		"Authorization":      "Bearer " + agentTok,
		IdempotencyKeyHeader: "agent-item-1",
	}
	itemBody := map[string]any{"description": "Fries", "quantity_milli": 1000, "amount_minor": 600}
	r1 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/items", itemBody, itemHeaders)
	if r1.Code != http.StatusCreated {
		t.Fatalf("agent add item failed (%d): %s", r1.Code, r1.Body.String())
	}
	r2 := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/items", itemBody, itemHeaders)
	if r2.Code != http.StatusCreated || r2.Header().Get(IdempotentReplayHeader) != "true" {
		t.Fatalf("expected idempotent replay on /expenses/{id}/items, got %d (replay=%q)", r2.Code, r2.Header().Get(IdempotentReplayHeader))
	}

	// Outsider with Idempotency-Key on /api/v1/expenses/{id}/items is blocked with 403 FORBIDDEN BEFORE reading idempotency_keys.
	outRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/"+exp.ID+"/items", itemBody, map[string]string{
		"Authorization":      "Bearer " + outsiderTok,
		IdempotencyKeyHeader: "outsider-idem-1",
	})
	if outRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 FORBIDDEN for outsider on /expenses/{id}/items, got %d: %s", outRec.Code, outRec.Body.String())
	}

	// Nonexistent expense with Idempotency-Key returns 404 NOT_FOUND.
	nfRec := doJSONReq(t, env.handler, http.MethodPost, "/api/v1/expenses/exp_does_not_exist/items", itemBody, map[string]string{
		"Authorization":      "Bearer " + agentTok,
		IdempotencyKeyHeader: "nf-idem-1",
	})
	if nfRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 NOT_FOUND for nonexistent expense with idempotency key, got %d: %s", nfRec.Code, nfRec.Body.String())
	}

	// OpenAPI 3.1 spec exposes all new paths & itemized split_type.
	openAPIRec := doJSONReq(t, env.handler, http.MethodGet, "/api/v1/openapi.json", nil, nil)
	if openAPIRec.Code != http.StatusOK {
		t.Fatalf("openapi spec failed (%d)", openAPIRec.Code)
	}
	var spec map[string]any
	if err := json.Unmarshal(openAPIRec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("decode openapi json: %v", err)
	}
	paths, _ := spec["paths"].(map[string]any)
	requiredPaths := []string{
		"/api/v1/receipts/scan",
		"/api/v1/receipts/{receiptId}/image",
		"/api/v1/receipts/create-expense",
		"/api/v1/expenses/{id}/itemization",
		"/api/v1/expenses/{id}/items",
		"/api/v1/expenses/{id}/items/{itemId}",
		"/api/v1/expenses/{id}/items/{itemId}/allocations",
		"/api/v1/expenses/{id}/allocations/{allocationId}",
		"/api/v1/expenses/{id}/finalize",
		"/api/v1/expenses/{id}/unfinalize",
		"/api/v1/expenses/{id}/share-links",
		"/api/v1/expenses/{id}/share-links/{linkId}",
		"/api/v1/claim/{token}",
		"/api/v1/claim/{token}/receipt",
		"/api/v1/claim/{token}/identify",
		"/api/v1/claim/{token}/allocations",
		"/api/v1/claim/{token}/allocations/{allocationId}",
		"/api/v1/claim/{token}/finalize",
	}
	for _, p := range requiredPaths {
		if _, ok := paths[p]; !ok {
			t.Errorf("OpenAPI spec missing required path %q", p)
		}
	}
	if !strings.Contains(openAPIRec.Body.String(), `"itemized"`) {
		t.Errorf("OpenAPI spec missing itemized split_type")
	}
}
