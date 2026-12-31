package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func makeValidTestJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, color.RGBA{R: 230, G: 235, B: 245, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func makeImageMultipart(t *testing.T, fieldName, fileName string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile(fieldName, fileName)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return &body, mw.FormDataContentType()
}

func setupHandoffTestServer(t *testing.T, cfg config.Config, distFS fstest.MapFS) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if cfg.ReceiptMaxUploadBytes == 0 {
		cfg.ReceiptMaxUploadBytes = 5 * 1024 * 1024
	}
	receiptSvc := receipt.NewService(receipt.NewMockExtractor(), cfg.ReceiptMaxUploadBytes)
	handler := NewRouterWithReceiptService(st, cfg, distFS, receiptSvc)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, st
}

type sessionClient struct {
	client *http.Client
	csrf   string
	base   string
}

func registerUserWithSession(t *testing.T, baseURL, name, email string) *sessionClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar}

	payload := map[string]string{
		"name":     name,
		"email":    email,
		"password": "password123",
	}
	raw, _ := json.Marshal(payload)
	resp, err := client.Post(baseURL+"/api/v1/auth/register", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("register status %d: %s", resp.StatusCode, string(b))
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode register: %v", err)
	}
	return &sessionClient{client: client, csrf: out.CSRFToken, base: baseURL}
}

func (s *sessionClient) do(t *testing.T, method, path string, body io.Reader, contentType string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, s.base+path, body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if method != http.MethodGet && method != http.MethodHead && s.csrf != "" {
		req.Header.Set("X-CSRF-Token", s.csrf)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, path, err)
	}
	return resp
}

func TestReceiptHandoff_MailboxLifecycle(t *testing.T) {
	srv, _ := setupHandoffTestServer(t, config.Config{
		BaseURL: "https://receiptclub.example",
	}, nil)

	alice := registerUserWithSession(t, srv.URL, "Alice", "alice-mailbox@example.com")

	// 1. Desktop creates a handoff mailbox.
	createResp := alice.do(t, http.MethodPost, "/api/v1/receipt-handoffs", nil, "")
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(createResp.Body)
		t.Fatalf("create handoff status %d: %s", createResp.StatusCode, string(b))
	}
	if cc := createResp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	var created createHandoffResponse
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if !strings.HasPrefix(created.HandoffPath, "/scan/") {
		t.Fatalf("unexpected handoff_path %q", created.HandoffPath)
	}
	if created.HandoffURL != "https://receiptclub.example"+created.HandoffPath {
		t.Fatalf("unexpected handoff_url %q", created.HandoffURL)
	}
	if created.Status != handoffStatusWaiting || created.TTLSeconds <= 0 {
		t.Fatalf("unexpected initial handoff state: %+v", created)
	}
	token := strings.TrimPrefix(created.HandoffPath, "/scan/")

	// Before upload, image download returns 404 HANDOFF_NO_IMAGE.
	noImgResp := alice.do(t, http.MethodGet, "/api/v1/receipt-handoffs/"+created.ID+"/image", nil, "")
	noImgResp.Body.Close()
	if noImgResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 before upload, got %d", noImgResp.StatusCode)
	}

	// 2. Unauthenticated phone opens the link -> desktop poll sees "connected".
	phoneClient := &http.Client{}
	pubResp, err := phoneClient.Get(srv.URL + "/api/v1/scan-handoff/" + token)
	if err != nil {
		t.Fatalf("public status: %v", err)
	}
	var pubStatus struct {
		Status     string `json:"status"`
		TTLSeconds int    `json:"ttl_seconds"`
	}
	_ = json.NewDecoder(pubResp.Body).Decode(&pubStatus)
	pubResp.Body.Close()
	if pubResp.StatusCode != http.StatusOK || pubStatus.Status != handoffStatusConnected || pubStatus.TTLSeconds <= 0 {
		t.Fatalf("unexpected public status %d: %+v", pubResp.StatusCode, pubStatus)
	}

	poll1 := alice.do(t, http.MethodGet, "/api/v1/receipt-handoffs/"+created.ID, nil, "")
	var snap1 handoffSnapshot
	_ = json.NewDecoder(poll1.Body).Decode(&snap1)
	poll1.Body.Close()
	if poll1.StatusCode != http.StatusOK || snap1.Status != handoffStatusConnected {
		t.Fatalf("expected connected status, got %d %+v", poll1.StatusCode, snap1)
	}

	// 3. Phone uploads an invalid image -> 400 INVALID_IMAGE and does NOT burn the token.
	badBody, badCT := makeImageMultipart(t, "image", "bad.txt", []byte("not-a-real-image"))
	badResp, err := phoneClient.Post(srv.URL+"/api/v1/scan-handoff/"+token+"/upload", badCT, badBody)
	if err != nil {
		t.Fatalf("bad upload: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid image, got %d", badResp.StatusCode)
	}

	// 4. Phone uploads a valid JPEG -> 200 uploaded; second upload -> 409 HANDOFF_ALREADY_USED.
	validJPEG := makeValidTestJPEG(t)
	upBody, upCT := makeImageMultipart(t, "image", "receipt.jpg", validJPEG)
	upResp, err := phoneClient.Post(srv.URL+"/api/v1/scan-handoff/"+token+"/upload", upCT, upBody)
	if err != nil {
		t.Fatalf("valid upload: %v", err)
	}
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on valid upload, got %d", upResp.StatusCode)
	}

	dupBody, dupCT := makeImageMultipart(t, "image", "receipt2.jpg", validJPEG)
	dupResp, err := phoneClient.Post(srv.URL+"/api/v1/scan-handoff/"+token+"/upload", dupCT, dupBody)
	if err != nil {
		t.Fatalf("duplicate upload: %v", err)
	}
	dupResp.Body.Close()
	if dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on replay upload, got %d", dupResp.StatusCode)
	}

	// 5. Desktop polls "uploaded", downloads exact image bytes, and deletes the handoff.
	poll2 := alice.do(t, http.MethodGet, "/api/v1/receipt-handoffs/"+created.ID, nil, "")
	var snap2 handoffSnapshot
	_ = json.NewDecoder(poll2.Body).Decode(&snap2)
	poll2.Body.Close()
	if poll2.StatusCode != http.StatusOK || snap2.Status != handoffStatusUploaded || snap2.ByteSize != len(validJPEG) {
		t.Fatalf("expected uploaded snapshot, got %d %+v", poll2.StatusCode, snap2)
	}

	imgResp := alice.do(t, http.MethodGet, "/api/v1/receipt-handoffs/"+created.ID+"/image", nil, "")
	gotBytes, _ := io.ReadAll(imgResp.Body)
	imgResp.Body.Close()
	if imgResp.StatusCode != http.StatusOK || !bytes.Equal(gotBytes, validJPEG) {
		t.Fatalf("image download mismatch: status=%d len=%d want=%d", imgResp.StatusCode, len(gotBytes), len(validJPEG))
	}
	if ct := imgResp.Header.Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("expected image/jpeg, got %q", ct)
	}

	delResp := alice.do(t, http.MethodDelete, "/api/v1/receipt-handoffs/"+created.ID, nil, "")
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 on delete, got %d", delResp.StatusCode)
	}

	// After delete, both desktop image and public token are gone (404).
	afterDel := alice.do(t, http.MethodGet, "/api/v1/receipt-handoffs/"+created.ID, nil, "")
	afterDel.Body.Close()
	if afterDel.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", afterDel.StatusCode)
	}
	pubAfter, err := phoneClient.Get(srv.URL + "/api/v1/scan-handoff/" + token)
	if err != nil {
		t.Fatalf("public status after delete: %v", err)
	}
	pubAfter.Body.Close()
	if pubAfter.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on phone after delete, got %d", pubAfter.StatusCode)
	}

	// 6. Desktop submits the downloaded bytes to the existing /api/v1/receipts/scan endpoint.
	scanBody, scanCT := makeImageMultipart(t, "image", "receipt.jpg", gotBytes)
	scanResp := alice.do(t, http.MethodPost, "/api/v1/receipts/scan", scanBody, scanCT)
	defer scanResp.Body.Close()
	if scanResp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(scanResp.Body)
		t.Fatalf("scan status %d: %s", scanResp.StatusCode, string(b))
	}
}

func TestReceiptHandoff_SecurityAndAuthBoundaries(t *testing.T) {
	srv, _ := setupHandoffTestServer(t, config.Config{}, nil)

	alice := registerUserWithSession(t, srv.URL, "Alice", "alice-sec@example.com")
	bob := registerUserWithSession(t, srv.URL, "Bob", "bob-sec@example.com")

	// Create a Bearer API token for Alice and verify desktop handoff endpoints reject Bearer tokens (403 SESSION_REQUIRED).
	tokPayload, _ := json.Marshal(map[string]any{
		"name":   "cli",
		"scopes": []string{"read:groups", "write:expenses"},
	})
	tokResp := alice.do(t, http.MethodPost, "/api/v1/tokens", bytes.NewReader(tokPayload), "application/json")
	var tokOut struct {
		PlaintextToken string `json:"plaintext_token"`
	}
	_ = json.NewDecoder(tokResp.Body).Decode(&tokOut)
	tokResp.Body.Close()
	if tokResp.StatusCode != http.StatusCreated || tokOut.PlaintextToken == "" {
		t.Fatalf("failed to create API token: status=%d", tokResp.StatusCode)
	}

	bearerReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/receipt-handoffs", nil)
	bearerReq.Header.Set("Authorization", "Bearer "+tokOut.PlaintextToken)
	bearerResp, err := http.DefaultClient.Do(bearerReq)
	if err != nil {
		t.Fatalf("bearer create: %v", err)
	}
	bearerResp.Body.Close()
	if bearerResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 SESSION_REQUIRED for Bearer token, got %d", bearerResp.StatusCode)
	}

	// Missing CSRF token on session POST must return 403.
	noCSRFReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/receipt-handoffs", nil)
	noCSRFResp, err := alice.client.Do(noCSRFReq)
	if err != nil {
		t.Fatalf("no-csrf create: %v", err)
	}
	noCSRFResp.Body.Close()
	if noCSRFResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", noCSRFResp.StatusCode)
	}

	// Alice creates a valid handoff; Bob cannot poll, download image, or cancel it (IDOR -> 403).
	createResp := alice.do(t, http.MethodPost, "/api/v1/receipt-handoffs", nil, "")
	var created createHandoffResponse
	_ = json.NewDecoder(createResp.Body).Decode(&created)
	createResp.Body.Close()

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/receipt-handoffs/" + created.ID},
		{http.MethodGet, "/api/v1/receipt-handoffs/" + created.ID + "/image"},
		{http.MethodDelete, "/api/v1/receipt-handoffs/" + created.ID},
	} {
		resp := bob.do(t, tc.method, tc.path, nil, "")
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for Bob on %s %s, got %d", tc.method, tc.path, resp.StatusCode)
		}
	}
}

func TestHandoffStore_ActiveTimerWipesIdleUploadedPhoto(t *testing.T) {
	hs := newHandoffStore()
	hs.ttl = 40 * time.Millisecond

	id, token, _, err := hs.Create("user-1")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := hs.StorePublicUpload(token, []byte("fake-jpeg-bytes"), "image/jpeg"); err != nil {
		t.Fatalf("store upload: %v", err)
	}

	// Wait for the per-session expiry timer to fire with ZERO subsequent traffic.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		hs.mu.Lock()
		n := len(hs.byID)
		bytesLeft := hs.bufferedBytesLocked()
		hs.mu.Unlock()
		if n == 0 && bytesLeft == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	hs.mu.Lock()
	defer hs.mu.Unlock()
	if len(hs.byID) != 0 || len(hs.byTokenHash) != 0 || hs.bufferedBytesLocked() != 0 {
		t.Fatalf("expected idle expired session %s to be wiped from memory automatically, got byID=%d byToken=%d bytes=%d",
			id, len(hs.byID), len(hs.byTokenHash), hs.bufferedBytesLocked())
	}
}

func TestRedactLogPath_And_SPASecretScanRoute(t *testing.T) {
	cases := map[string]string{
		"/scan/secret-token-123":                       "/scan/[redacted]",
		"/api/v1/scan-handoff/secret-token-123":        "/api/v1/scan-handoff/[redacted]",
		"/api/v1/scan-handoff/secret-token-123/upload": "/api/v1/scan-handoff/[redacted]/upload",
		"/api/v1/receipt-handoffs/hnd_abc123":          "/api/v1/receipt-handoffs/hnd_abc123",
	}
	for in, want := range cases {
		if got := redactLogPath(in); got != want {
			t.Fatalf("redactLogPath(%q) = %q, want %q", in, got, want)
		}
	}

	distFS := fstest.MapFS{
		"index.html": {Data: []byte("<html><head><title>Receipt Club</title></head><body><div id=\"app\"></div></body></html>")},
	}
	srv, _ := setupHandoffTestServer(t, config.Config{
		BaseURL:                     "https://receiptclub.example",
		CloudflareWebAnalyticsToken: "cf-test-token",
	}, distFS)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/scan/super-secret-token", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /scan/secret: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for SPA /scan route, got %d", resp.StatusCode)
	}
	if robots := resp.Header.Get("X-Robots-Tag"); !strings.Contains(robots, "noindex") {
		t.Fatalf("expected X-Robots-Tag noindex, got %q", robots)
	}
	if strings.Contains(string(bodyBytes), "cf-test-token") {
		t.Fatalf("expected Cloudflare analytics beacon to be omitted on /scan/* secret route")
	}
}
