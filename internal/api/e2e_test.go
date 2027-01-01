package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/api"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

type e2eClient struct {
	t           *testing.T
	baseURL     string
	httpClient  *http.Client
	csrfToken   string
	bearerToken string
}

func newE2EClient(t *testing.T, baseURL string) *e2eClient {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookiejar: %v", err)
	}
	return &e2eClient{
		t:       t,
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Jar: jar,
		},
	}
}

func newBearerClient(t *testing.T, baseURL, token string) *e2eClient {
	t.Helper()
	return &e2eClient{
		t:           t,
		baseURL:     strings.TrimRight(baseURL, "/"),
		httpClient:  &http.Client{},
		bearerToken: token,
	}
}

func (c *e2eClient) do(method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	c.t.Helper()

	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.t.Fatalf("marshal request body for %s %s: %v", method, path, err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequest(method, c.baseURL+path, bodyReader)
	if err != nil {
		c.t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
	} else if c.csrfToken != "" && (method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete) {
		req.Header.Set(api.CSRFHeaderName, c.csrfToken)
	}
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("read response body for %s %s: %v", method, path, err)
	}
	return resp, raw
}

func (c *e2eClient) signup(name, email, password, paymentMethod, paymentHandle string) string {
	c.t.Helper()

	resp, raw := c.do(http.MethodPost, "/api/v1/auth/signup", map[string]any{
		"name":           name,
		"email":          email,
		"password":       password,
		"payment_method": paymentMethod,
		"payment_handle": paymentHandle,
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		c.t.Fatalf("signup %s: want 201, got %d: %s", email, resp.StatusCode, string(raw))
	}

	var out struct {
		User struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Email         string `json:"email"`
			PaymentMethod string `json:"payment_method"`
			PaymentHandle string `json:"payment_handle"`
		} `json:"user"`
		CSRFToken string `json:"csrf_token"`
	}
	mustUnmarshal(c.t, raw, &out)
	if out.User.ID == "" {
		c.t.Fatalf("signup %s: empty user id", email)
	}
	if out.CSRFToken == "" {
		c.t.Fatalf("signup %s: empty csrf_token", email)
	}
	if resp.Header.Get(api.CSRFHeaderName) != out.CSRFToken {
		c.t.Fatalf("signup %s: header CSRF %q != body CSRF %q", email, resp.Header.Get(api.CSRFHeaderName), out.CSRFToken)
	}
	c.csrfToken = out.CSRFToken
	return out.User.ID
}

func mustUnmarshal(t *testing.T, data []byte, dst any) {
	t.Helper()
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("unmarshal JSON failed: %v\nbody: %s", err, string(data))
	}
}

func assertStatus(t *testing.T, step string, resp *http.Response, raw []byte, want int) {
	t.Helper()
	if resp.StatusCode != want {
		t.Fatalf("%s: want status %d, got %d: %s", step, want, resp.StatusCode, string(raw))
	}
}

func assertErrorCode(t *testing.T, step string, raw []byte, wantCode string) {
	t.Helper()
	var env api.ErrorEnvelope
	mustUnmarshal(t, raw, &env)
	if env.Error.Code != wantCode {
		t.Fatalf("%s: want error.code=%q, got %q (body: %s)", step, wantCode, env.Error.Code, string(raw))
	}
}

func TestFullProductE2E(t *testing.T) {
	// Boot real file-backed SQLite (WAL mode) and real TCP httptest.NewServer(api.NewRouter(...)).
	dbPath := filepath.Join(t.TempDir(), "splitwithfriends-e2e.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	router := api.NewRouter(st, config.Config{AppEnv: "test", FXDisabled: true}, nil)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	alice := newE2EClient(t, srv.URL)
	bob := newE2EClient(t, srv.URL)

	// 1. /healthz reports healthy DB.
	resp, raw := alice.do(http.MethodGet, "/healthz", nil, nil)
	assertStatus(t, "GET /healthz", resp, raw, http.StatusOK)

	// 2. Signup via real cookie jar + CSRF header.
	alice.signup("Alice", "alice@e2e.test", "password123", "venmo", "@alice")
	bob.signup("Bob", "bob@e2e.test", "password123", "etransfer", "bob@e2e.test")

	// Missing CSRF on mutation is rejected over the full router stack.
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups", map[string]any{"name": "No CSRF"}, map[string]string{api.CSRFHeaderName: ""})
	assertStatus(t, "POST /groups without CSRF", resp, raw, http.StatusForbidden)
	assertErrorCode(t, "missing CSRF", raw, "CSRF_INVALID")

	// 3. Alice creates group and invites Bob.
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups", map[string]any{
		"name":                 "Weekend Trip",
		"default_currency":     "USD",
		"available_currencies": []string{"USD"},
	}, nil)
	assertStatus(t, "create group", resp, raw, http.StatusCreated)
	var grp struct {
		ID      string `json:"id"`
		Members []struct {
			ID string `json:"id"`
		} `json:"members"`
	}
	mustUnmarshal(t, raw, &grp)
	aliceMem := grp.Members[0].ID

	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+grp.ID+"/invites", nil, nil)
	assertStatus(t, "get invite", resp, raw, http.StatusOK)
	var inv struct {
		InviteToken string `json:"invite_token"`
	}
	mustUnmarshal(t, raw, &inv)

	resp, raw = bob.do(http.MethodPost, "/api/v1/join/"+inv.InviteToken, map[string]any{}, nil)
	assertStatus(t, "bob join", resp, raw, http.StatusOK)
	var joined struct {
		Member struct {
			ID string `json:"id"`
		} `json:"member"`
	}
	mustUnmarshal(t, raw, &joined)
	bobMem := joined.Member.ID

	// 4. Alice logs an equal $60 expense -> Bob owes $30.
	resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", map[string]any{
		"title":             "Dinner",
		"paid_currency":     "USD",
		"paid_amount_minor": 6000,
		"paid_by_member_id": aliceMem,
		"split_type":        "equal",
	}, nil)
	assertStatus(t, "create expense", resp, raw, http.StatusCreated)

	// 5. Bob settles $30 and group balances square to zero transfers.
	resp, raw = bob.do(http.MethodPost, "/api/v1/groups/"+grp.ID+"/settlements", map[string]any{
		"from_member_id": bobMem,
		"to_member_id":   aliceMem,
		"currency":       "USD",
		"amount_minor":   3000,
		"payment_method": "venmo",
	}, nil)
	assertStatus(t, "create settlement", resp, raw, http.StatusCreated)

	resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", nil, nil)
	assertStatus(t, "GET /balances", resp, raw, http.StatusOK)
	var bal struct {
		Currencies []struct {
			Transfers []any `json:"transfers"`
		} `json:"currencies"`
	}
	mustUnmarshal(t, raw, &bal)
	if len(bal.Currencies) != 1 || len(bal.Currencies[0].Transfers) != 0 {
		t.Fatalf("expected settled group with 0 transfers, got %+v", bal)
	}
}

func TestOpenAPISpecValidJSON(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	router := api.NewRouter(st, config.Config{AppEnv: "test"}, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/openapi.json: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var doc struct {
		OpenAPI string         `json:"openapi"`
		Paths   map[string]any `json:"paths"`
	}
	mustUnmarshal(t, rec.Body.Bytes(), &doc)
	if doc.OpenAPI != "3.1.0" || len(doc.Paths) == 0 {
		t.Fatalf("unexpected OpenAPI spec: version=%q paths=%d", doc.OpenAPI, len(doc.Paths))
	}
}

func TestRouter_HealthzUnhealthyWhenDBClosed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "healthz.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}

	router := api.NewRouter(st, config.Config{AppEnv: "test"}, nil)
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when DB closed, got %d: %s", rec.Code, rec.Body.String())
	}
	var health map[string]string
	mustUnmarshal(t, rec.Body.Bytes(), &health)
	if health["status"] != "error" {
		t.Fatalf("expected status=error, got %+v", health)
	}
}
