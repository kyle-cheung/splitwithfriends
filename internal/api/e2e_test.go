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
	"testing/fstest"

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

type e2eMember struct {
	ID            string  `json:"id"`
	UserID        *string `json:"user_id"`
	DisplayName   string  `json:"display_name"`
	Role          string  `json:"role"`
	PaymentMethod string  `json:"payment_method"`
	PaymentHandle string  `json:"payment_handle"`
	ClaimedAt     *string `json:"claimed_at"`
}

type e2eGroup struct {
	ID                  string      `json:"id"`
	Name                string      `json:"name"`
	DefaultCurrency     string      `json:"default_currency"`
	AvailableCurrencies []string    `json:"available_currencies"`
	SimplifyDebts       bool        `json:"simplify_debts"`
	InviteToken         string      `json:"invite_token"`
	Members             []e2eMember `json:"members"`
}

type e2eExpenseSplit struct {
	ExpenseID       string  `json:"expense_id"`
	MemberID        string  `json:"member_id"`
	MemberName      string  `json:"member_name"`
	ShareMinor      int64   `json:"share_minor"`
	InputValueMinor *int64  `json:"input_value_minor"`
	SettledMinor    int64   `json:"settled_minor"`
	SettledAt       *string `json:"settled_at"`
}

type e2eExpense struct {
	ID                string            `json:"id"`
	GroupID           string            `json:"group_id"`
	Title             string            `json:"title"`
	PaidCurrency      string            `json:"paid_currency"`
	PaidAmountMinor   int64             `json:"paid_amount_minor"`
	SettleCurrency    string            `json:"settle_currency"`
	SettleAmountMinor int64             `json:"settle_amount_minor"`
	FXSource          *string           `json:"fx_source"`
	PaidByMemberID    string            `json:"paid_by_member_id"`
	SplitType         string            `json:"split_type"`
	SplitScope        string            `json:"split_scope"`
	ExpenseDate       string            `json:"expense_date"`
	Splits            []e2eExpenseSplit `json:"splits"`
}

type e2eBalances struct {
	GroupID       string `json:"group_id"`
	SimplifyDebts bool   `json:"simplify_debts"`
	Currencies    []struct {
		Currency        string `json:"currency"`
		TotalSpendMinor int64  `json:"total_spend_minor"`
		MemberBalances  []struct {
			MemberID      string `json:"member_id"`
			DisplayName   string `json:"display_name"`
			NetMinor      int64  `json:"net_minor"`
			PaymentMethod string `json:"payment_method"`
			PaymentHandle string `json:"payment_handle"`
		} `json:"member_balances"`
		Transfers []struct {
			FromMemberID string `json:"from_member_id"`
			ToMemberID   string `json:"to_member_id"`
			AmountMinor  int64  `json:"amount_minor"`
		} `json:"transfers"`
		SimplifiedTransfers []struct {
			FromMemberID string `json:"from_member_id"`
			ToMemberID   string `json:"to_member_id"`
			AmountMinor  int64  `json:"amount_minor"`
		} `json:"simplified_transfers"`
		PairwiseTransfers []struct {
			FromMemberID string `json:"from_member_id"`
			ToMemberID   string `json:"to_member_id"`
			AmountMinor  int64  `json:"amount_minor"`
		} `json:"pairwise_transfers"`
	} `json:"currencies"`
}

func TestFullProductE2E(t *testing.T) {
	// Boot real SQLite file in temp dir (real WAL mode) and real httptest.NewServer(api.NewRouter(...)).
	dbPath := filepath.Join(t.TempDir(), "splitwithfriends-e2e.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var journalMode string
	if err := st.DB().QueryRow("PRAGMA journal_mode;").Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("expected WAL journal_mode on file-backed SQLite, got %q", journalMode)
	}

	cfg := config.Config{
		Port:          "0",
		DBPath:        dbPath,
		AppEnv:        "test",
		BaseURL:       "https://split.example.test",
		SecureCookies: false,
	}

	srv := httptest.NewServer(api.NewRouter(st, cfg, nil))
	t.Cleanup(srv.Close)

	anon := newE2EClient(t, srv.URL)

	// 1. GET /healthz returns 200 ok.
	t.Run("01_healthz", func(t *testing.T) {
		resp, raw := anon.do(http.MethodGet, "/healthz", nil, nil)
		assertStatus(t, "GET /healthz", resp, raw, http.StatusOK)
		var out map[string]string
		mustUnmarshal(t, raw, &out)
		if out["status"] != "ok" {
			t.Fatalf("expected status=ok, got %v", out)
		}
	})

	// 2. Sign up Alice, verify session cookie + CSRF token + GET /api/v1/auth/me.
	alice := newE2EClient(t, srv.URL)
	aliceUserID := alice.signup("Alice", "alice@example.ca", "supersecret123", "etransfer", "alice@example.ca")

	{
		resp, raw := alice.do(http.MethodGet, "/api/v1/auth/me", nil, nil)
		assertStatus(t, "GET /api/v1/auth/me", resp, raw, http.StatusOK)
		var me struct {
			User struct {
				ID            string `json:"id"`
				Name          string `json:"name"`
				PaymentMethod string `json:"payment_method"`
				PaymentHandle string `json:"payment_handle"`
			} `json:"user"`
			CSRFToken string `json:"csrf_token"`
		}
		mustUnmarshal(t, raw, &me)
		if me.User.ID != aliceUserID || me.User.PaymentMethod != "etransfer" || me.User.PaymentHandle != "alice@example.ca" {
			t.Fatalf("unexpected /auth/me user: %+v", me.User)
		}
		if me.CSRFToken != alice.csrfToken {
			t.Fatalf("expected /auth/me csrf_token=%q, got %q", alice.csrfToken, me.CSRFToken)
		}

		// Verify CSRF protection blocks missing token on mutating session request.
		badResp, badRaw := alice.do(http.MethodPatch, "/api/v1/auth/me", map[string]any{"name": "Alice Blocked"}, map[string]string{
			api.CSRFHeaderName: "",
		})
		assertStatus(t, "PATCH /auth/me without CSRF", badResp, badRaw, http.StatusForbidden)
		assertErrorCode(t, "PATCH /auth/me without CSRF", badRaw, "CSRF_INVALID")
	}

	// 3. Create "Vietnam Trip" group with VND default, VND/CAD/USD available, simplify_debts=true, initial_members=["Rob","Pat"].
	var (
		group         e2eGroup
		aliceMemberID string
		robMemberID   string
		patMemberID   string
	)
	{
		resp, raw := alice.do(http.MethodPost, "/api/v1/groups", map[string]any{
			"name":                 "Vietnam Trip",
			"default_currency":     "VND",
			"available_currencies": []string{"VND", "CAD", "USD"},
			"simplify_debts":       true,
			"initial_members":      []string{"Rob", "Pat"},
		}, nil)
		assertStatus(t, "POST /api/v1/groups", resp, raw, http.StatusCreated)
		mustUnmarshal(t, raw, &group)

		if group.Name != "Vietnam Trip" || group.DefaultCurrency != "VND" || !group.SimplifyDebts {
			t.Fatalf("unexpected created group: %+v", group)
		}
		if len(group.Members) != 3 {
			t.Fatalf("expected 3 initial members (Alice, Rob, Pat), got %d", len(group.Members))
		}
		for _, m := range group.Members {
			switch m.DisplayName {
			case "Alice":
				aliceMemberID = m.ID
			case "Rob":
				robMemberID = m.ID
			case "Pat":
				patMemberID = m.ID
			}
		}
		if aliceMemberID == "" || robMemberID == "" || patMemberID == "" {
			t.Fatalf("missing expected members in group: %+v", group.Members)
		}
	}

	// 4. Add expenses: Pho 24 (Equal), Hotel Deposit (Exact), Street Food (Percentage 50/25/25), Airport Taxi (Manual FX VND->CAD).
	var (
		phoExp    e2eExpense
		hotelExp  e2eExpense
		streetExp e2eExpense
		taxiExp   e2eExpense
	)
	{
		// Pho 24: 400,000 VND, equal all_group, paid by Alice
		resp, raw := alice.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
			"title":             "Pho 24",
			"paid_currency":     "VND",
			"paid_amount_minor": 400000,
			"paid_by_member_id": aliceMemberID,
			"split_type":        "equal",
			"split_scope":       "all_group",
			"expense_date":      "2026-04-01",
		}, nil)
		assertStatus(t, "create Pho 24", resp, raw, http.StatusCreated)
		mustUnmarshal(t, raw, &phoExp)
		if len(phoExp.Splits) != 3 || sumSplits(phoExp.Splits) != 400000 || phoExp.SplitScope != "all_group" {
			t.Fatalf("unexpected Pho 24 splits: %+v", phoExp)
		}

		// Hotel Deposit: 300.00 CAD, exact split (120 / 100 / 80 CAD), paid by Alice
		resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
			"title":             "Hotel Deposit",
			"paid_currency":     "CAD",
			"paid_amount_minor": 30000,
			"paid_by_member_id": aliceMemberID,
			"split_type":        "exact",
			"expense_date":      "2026-04-02",
			"splits": []map[string]any{
				{"member_id": aliceMemberID, "share_minor": 12000},
				{"member_id": robMemberID, "share_minor": 10000},
				{"member_id": patMemberID, "share_minor": 8000},
			},
		}, nil)
		assertStatus(t, "create Hotel Deposit", resp, raw, http.StatusCreated)
		mustUnmarshal(t, raw, &hotelExp)
		if hotelExp.SettleCurrency != "CAD" || sumSplits(hotelExp.Splits) != 30000 {
			t.Fatalf("unexpected Hotel Deposit: %+v", hotelExp)
		}

		// Street Food: 200,000 VND, percentage 50/25/25 (5000/2500/2500 bps), paid by Rob
		resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
			"title":             "Street Food",
			"paid_currency":     "VND",
			"paid_amount_minor": 200000,
			"paid_by_member_id": robMemberID,
			"split_type":        "percentage",
			"expense_date":      "2026-04-03",
			"splits": []map[string]any{
				{"member_id": aliceMemberID, "input_value_minor": 5000},
				{"member_id": robMemberID, "input_value_minor": 2500},
				{"member_id": patMemberID, "input_value_minor": 2500},
			},
		}, nil)
		assertStatus(t, "create Street Food", resp, raw, http.StatusCreated)
		mustUnmarshal(t, raw, &streetExp)
		if splitByMember(streetExp.Splits, aliceMemberID).ShareMinor != 100000 ||
			splitByMember(streetExp.Splits, robMemberID).ShareMinor != 50000 ||
			splitByMember(streetExp.Splits, patMemberID).ShareMinor != 50000 {
			t.Fatalf("unexpected Street Food percentage splits: %+v", streetExp.Splits)
		}

		// Airport Taxi: 500,000 VND paid -> manual FX settle as 27.00 CAD, equal all_group, paid by Alice
		resp, raw = alice.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
			"title":               "Airport Taxi",
			"paid_currency":       "VND",
			"paid_amount_minor":   500000,
			"settle_currency":     "CAD",
			"settle_amount_minor": 2700,
			"fx_source":           "manual",
			"paid_by_member_id":   aliceMemberID,
			"split_type":          "equal",
			"split_scope":         "all_group",
			"expense_date":        "2026-04-04",
		}, nil)
		assertStatus(t, "create Airport Taxi", resp, raw, http.StatusCreated)
		mustUnmarshal(t, raw, &taxiExp)
		if taxiExp.PaidCurrency != "VND" || taxiExp.PaidAmountMinor != 500000 ||
			taxiExp.SettleCurrency != "CAD" || taxiExp.SettleAmountMinor != 2700 ||
			taxiExp.FXSource == nil || *taxiExp.FXSource != "manual" ||
			sumSplits(taxiExp.Splits) != 2700 {
			t.Fatalf("unexpected Airport Taxi FX expense: %+v", taxiExp)
		}
	}

	// 5. Bulk update (PATCH /api/v1/groups/{id}/expenses/bulk) and bulk delete + restore!
	{
		createTempExp := func(title string, amount int64) e2eExpense {
			resp, raw := alice.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", map[string]any{
				"title":             title,
				"paid_currency":     "VND",
				"paid_amount_minor": amount,
				"paid_by_member_id": aliceMemberID,
				"split_type":        "equal",
				"split_scope":       "selected_members",
				"participant_member_ids": []string{
					aliceMemberID,
					robMemberID,
				},
			}, nil)
			assertStatus(t, "create temp expense "+title, resp, raw, http.StatusCreated)
			var exp e2eExpense
			mustUnmarshal(t, raw, &exp)
			return exp
		}

		tmp1 := createTempExp("Temp Coffee", 60000)
		tmp2 := createTempExp("Temp Water", 30000)

		// Bulk update payer to Pat and reset split_scope to all_group.
		resp, raw := alice.do(http.MethodPatch, "/api/v1/groups/"+group.ID+"/expenses/bulk", map[string]any{
			"expense_ids":       []string{tmp1.ID, tmp2.ID},
			"paid_by_member_id": patMemberID,
			"split_type":        "equal",
			"split_scope":       "all_group",
		}, nil)
		assertStatus(t, "PATCH expenses/bulk", resp, raw, http.StatusOK)
		var bulkUpd struct {
			Expenses []e2eExpense `json:"expenses"`
		}
		mustUnmarshal(t, raw, &bulkUpd)
		if len(bulkUpd.Expenses) != 2 {
			t.Fatalf("expected 2 bulk-updated expenses, got %d", len(bulkUpd.Expenses))
		}
		for _, exp := range bulkUpd.Expenses {
			if exp.PaidByMemberID != patMemberID || exp.SplitScope != "all_group" || len(exp.Splits) != 3 {
				t.Fatalf("bulk update did not apply cleanly: %+v", exp)
			}
		}

		// Bulk delete both temp expenses.
		resp, raw = alice.do(http.MethodDelete, "/api/v1/groups/"+group.ID+"/expenses/bulk", map[string]any{
			"expense_ids": []string{tmp1.ID, tmp2.ID},
		}, nil)
		assertStatus(t, "DELETE expenses/bulk", resp, raw, http.StatusOK)
		var bulkDel struct {
			DeletedCount int `json:"deleted_count"`
		}
		mustUnmarshal(t, raw, &bulkDel)
		if bulkDel.DeletedCount != 2 {
			t.Fatalf("expected deleted_count=2, got %d", bulkDel.DeletedCount)
		}

		// Verify deleted expense returns 404 on GET.
		resp, raw = alice.do(http.MethodGet, "/api/v1/expenses/"+tmp1.ID, nil, nil)
		assertStatus(t, "GET deleted expense", resp, raw, http.StatusNotFound)

		// Restore tmp1 via POST /api/v1/expenses/{id}/restore and verify it returns.
		resp, raw = alice.do(http.MethodPost, "/api/v1/expenses/"+tmp1.ID+"/restore", nil, nil)
		assertStatus(t, "POST /expenses/{id}/restore", resp, raw, http.StatusOK)
		var restored e2eExpense
		mustUnmarshal(t, raw, &restored)
		if restored.ID != tmp1.ID || restored.Title != "Temp Coffee" {
			t.Fatalf("unexpected restored expense: %+v", restored)
		}

		// Cleanly soft-delete tmp1 so the 4 trip expenses remain exact for subsequent assertions.
		resp, raw = alice.do(http.MethodDelete, "/api/v1/expenses/"+tmp1.ID, nil, nil)
		assertStatus(t, "DELETE restored temp expense", resp, raw, http.StatusNoContent)
	}

	// 6. Fetch current invite link, rotate it, verify old token returns 404, new token returns preview with Rob, Pat, and backfill_eligible_expense_count.
	if group.InviteToken != "" {
		t.Fatalf("expected group DTO to omit invite_token, got %q", group.InviteToken)
	}
	var oldInviteToken string
	{
		resp, raw := alice.do(http.MethodGet, "/api/v1/groups/"+group.ID+"/invites", nil, nil)
		assertStatus(t, "GET /invites", resp, raw, http.StatusOK)
		var inv struct {
			InviteToken string `json:"invite_token"`
		}
		mustUnmarshal(t, raw, &inv)
		if inv.InviteToken == "" {
			t.Fatalf("expected non-empty invite_token from GET /invites")
		}
		oldInviteToken = inv.InviteToken
	}
	var newInviteToken string
	{
		resp, raw := alice.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/invites/rotate", nil, nil)
		assertStatus(t, "POST invites/rotate", resp, raw, http.StatusOK)
		var rot struct {
			GroupID     string `json:"group_id"`
			InviteToken string `json:"invite_token"`
			InviteURL   string `json:"invite_url"`
		}
		mustUnmarshal(t, raw, &rot)
		if rot.InviteToken == "" || rot.InviteToken == oldInviteToken {
			t.Fatalf("expected rotated invite token distinct from %q, got %q", oldInviteToken, rot.InviteToken)
		}
		if !strings.HasSuffix(rot.InviteURL, "/join/"+rot.InviteToken) {
			t.Fatalf("unexpected invite_url %q", rot.InviteURL)
		}
		newInviteToken = rot.InviteToken

		// Old token returns 404.
		resp, raw = anon.do(http.MethodGet, "/api/v1/join/"+oldInviteToken, nil, nil)
		assertStatus(t, "GET /join/{old}", resp, raw, http.StatusNotFound)
		assertErrorCode(t, "GET /join/{old}", raw, "INVITE_NOT_FOUND")

		// New token preview lists Rob and Pat as unclaimed and backfill_eligible_expense_count == 2 (Pho 24 + Airport Taxi).
		resp, raw = anon.do(http.MethodGet, "/api/v1/join/"+newInviteToken, nil, nil)
		assertStatus(t, "GET /join/{new}", resp, raw, http.StatusOK)
		var preview struct {
			GroupID                      string      `json:"group_id"`
			GroupName                    string      `json:"group_name"`
			MemberCount                  int         `json:"member_count"`
			UnclaimedMembers             []e2eMember `json:"unclaimed_members"`
			BackfillEligibleExpenseCount int         `json:"backfill_eligible_expense_count"`
		}
		mustUnmarshal(t, raw, &preview)
		if preview.GroupID != group.ID || preview.GroupName != "Vietnam Trip" || preview.MemberCount != 3 {
			t.Fatalf("unexpected invite preview: %+v", preview)
		}
		if len(preview.UnclaimedMembers) != 2 {
			t.Fatalf("expected 2 unclaimed members (Rob, Pat), got %+v", preview.UnclaimedMembers)
		}
		if preview.BackfillEligibleExpenseCount != 2 {
			t.Fatalf("expected backfill_eligible_expense_count=2 (Pho 24 & Airport Taxi), got %d", preview.BackfillEligibleExpenseCount)
		}
	}

	// 7. Sign up Rob (venmo / @rob), claim Rob's placeholder seat, verify historical inheritance + venmo handle + 409 on double-claim.
	rob := newE2EClient(t, srv.URL)
	robUserID := rob.signup("Rob", "rob@example.com", "robpassword123", "venmo", "@rob")

	eve := newE2EClient(t, srv.URL)
	_ = eve.signup("Eve", "eve@example.com", "evepassword123", "cash", "")

	{
		resp, raw := rob.do(http.MethodPost, "/api/v1/join/"+newInviteToken, map[string]any{
			"claim_member_id": robMemberID,
		}, nil)
		assertStatus(t, "Rob claim placeholder seat", resp, raw, http.StatusOK)
		var joinOut struct {
			Group  e2eGroup  `json:"group"`
			Member e2eMember `json:"member"`
		}
		mustUnmarshal(t, raw, &joinOut)
		if joinOut.Member.ID != robMemberID || joinOut.Member.UserID == nil || *joinOut.Member.UserID != robUserID {
			t.Fatalf("unexpected claimed member: %+v", joinOut.Member)
		}

		// Verify /members shows Rob's venmo handle & claimed_at.
		resp, raw = rob.do(http.MethodGet, "/api/v1/groups/"+group.ID+"/members", nil, nil)
		assertStatus(t, "GET /members as Rob", resp, raw, http.StatusOK)
		var membersOut struct {
			Members []e2eMember `json:"members"`
		}
		mustUnmarshal(t, raw, &membersOut)
		var foundRob *e2eMember
		for i := range membersOut.Members {
			if membersOut.Members[i].ID == robMemberID {
				foundRob = &membersOut.Members[i]
			}
		}
		if foundRob == nil || foundRob.PaymentMethod != "venmo" || foundRob.PaymentHandle != "@rob" || foundRob.ClaimedAt == nil {
			t.Fatalf("expected Rob member with venmo/@rob and claimed_at, got %+v", foundRob)
		}

		// Verify Rob sees his historical expenses and balances.
		resp, raw = rob.do(http.MethodGet, "/api/v1/groups/"+group.ID+"/expenses", nil, nil)
		assertStatus(t, "GET /expenses as Rob", resp, raw, http.StatusOK)
		var expList struct {
			Expenses []e2eExpense `json:"expenses"`
		}
		mustUnmarshal(t, raw, &expList)
		if len(expList.Expenses) != 4 {
			t.Fatalf("expected Rob to see 4 historical expenses, got %d", len(expList.Expenses))
		}

		// Verify double-claiming Rob's seat by Eve fails with 409 SEAT_ALREADY_CLAIMED.
		resp, raw = eve.do(http.MethodPost, "/api/v1/join/"+newInviteToken, map[string]any{
			"claim_member_id": robMemberID,
		}, nil)
		assertStatus(t, "double-claim Rob seat", resp, raw, http.StatusConflict)
		assertErrorCode(t, "double-claim Rob seat", raw, "SEAT_ALREADY_CLAIMED")
	}

	// 8. Sign up Maya, join as a new member with add_to_historical_equal_expenses=true -> eligible equal all_group expenses recalculated across 4 members.
	maya := newE2EClient(t, srv.URL)
	_ = maya.signup("Maya", "maya@example.com", "mayapassword123", "zelle", "maya@example.com")
	var mayaMemberID string
	{
		resp, raw := maya.do(http.MethodPost, "/api/v1/join/"+newInviteToken, map[string]any{
			"add_to_historical_equal_expenses": true,
		}, nil)
		assertStatus(t, "Maya join with backfill", resp, raw, http.StatusOK)
		var joinOut struct {
			Group                  e2eGroup  `json:"group"`
			Member                 e2eMember `json:"member"`
			BackfilledExpenseCount int       `json:"backfilled_expense_count"`
		}
		mustUnmarshal(t, raw, &joinOut)
		mayaMemberID = joinOut.Member.ID
		if joinOut.BackfilledExpenseCount != 2 {
			t.Fatalf("expected backfilled_expense_count=2, got %d", joinOut.BackfilledExpenseCount)
		}
		if len(joinOut.Group.Members) != 4 {
			t.Fatalf("expected 4 group members after Maya joins, got %d", len(joinOut.Group.Members))
		}

		// Pho 24 (400,000 VND) should now have 4 equal splits of 100,000 VND each.
		phoExp = fetchExpense(t, alice, phoExp.ID)
		if len(phoExp.Splits) != 4 || sumSplits(phoExp.Splits) != 400000 {
			t.Fatalf("expected Pho 24 to have 4 splits summing to 400000, got %+v", phoExp.Splits)
		}
		for _, sp := range phoExp.Splits {
			if sp.ShareMinor != 100000 {
				t.Fatalf("expected each Pho 24 split to be 100000, got %+v", sp)
			}
		}

		// Airport Taxi (2,700 CAD minor) should now have 4 equal splits of 675 each.
		taxiExp = fetchExpense(t, alice, taxiExp.ID)
		if len(taxiExp.Splits) != 4 || sumSplits(taxiExp.Splits) != 2700 {
			t.Fatalf("expected Airport Taxi to have 4 splits summing to 2700, got %+v", taxiExp.Splits)
		}
		for _, sp := range taxiExp.Splits {
			if sp.ShareMinor != 675 {
				t.Fatalf("expected each Airport Taxi split to be 675, got %+v", sp)
			}
		}

		// Hotel Deposit (exact) and Street Food (percentage) must remain at 3 splits.
		hotelExp = fetchExpense(t, alice, hotelExp.ID)
		if len(hotelExp.Splits) != 3 {
			t.Fatalf("Hotel Deposit (exact) should not have been backfilled, got %d splits", len(hotelExp.Splits))
		}

		streetExp = fetchExpense(t, alice, streetExp.ID)
		if len(streetExp.Splits) != 3 {
			t.Fatalf("Street Food (percentage) should not have been backfilled, got %d splits", len(streetExp.Splits))
		}
	}

	// 9. Single-transaction (expense_split) settle up: Rob settles his share of Pho 24 via etransfer.
	{
		resp, raw := rob.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/settlements", map[string]any{
			"mode":           "expense_split",
			"expense_id":     phoExp.ID,
			"from_member_id": robMemberID,
			"payment_method": "etransfer",
		}, nil)
		assertStatus(t, "Rob settle Pho 24 split", resp, raw, http.StatusCreated)
		var stl struct {
			ID            string `json:"id"`
			Mode          string `json:"mode"`
			Currency      string `json:"currency"`
			AmountMinor   int64  `json:"amount_minor"`
			FromMemberID  string `json:"from_member_id"`
			ToMemberID    string `json:"to_member_id"`
			PaymentMethod string `json:"payment_method"`
		}
		mustUnmarshal(t, raw, &stl)
		if stl.Mode != "expense_split" || stl.Currency != "VND" || stl.AmountMinor != 100000 ||
			stl.FromMemberID != robMemberID || stl.ToMemberID != aliceMemberID || stl.PaymentMethod != "etransfer" {
			t.Fatalf("unexpected Pho 24 settlement: %+v", stl)
		}

		// Verify Rob's share on Pho 24 is settled while Pat & Maya remain unsettled.
		phoExp = fetchExpense(t, alice, phoExp.ID)
		robSplit := splitByMember(phoExp.Splits, robMemberID)
		patSplit := splitByMember(phoExp.Splits, patMemberID)
		mayaSplit := splitByMember(phoExp.Splits, mayaMemberID)
		if robSplit.SettledMinor != 100000 || robSplit.SettledAt == nil {
			t.Fatalf("expected Rob's Pho 24 split to be settled, got %+v", robSplit)
		}
		if patSplit.SettledMinor != 0 || mayaSplit.SettledMinor != 0 {
			t.Fatalf("expected Pat and Maya splits on Pho 24 to remain unsettled: pat=%+v maya=%+v", patSplit, mayaSplit)
		}

		// Verify net balances sum to exact 0 in every currency.
		bal := fetchBalances(t, alice, group.ID)
		assertZeroSumBalances(t, bal)
		vndNets := netMapByCurrency(t, bal, "VND")
		if vndNets[aliceMemberID] != 100000 || vndNets[robMemberID] != 150000 ||
			vndNets[patMemberID] != -150000 || vndNets[mayaMemberID] != -100000 {
			t.Fatalf("unexpected VND net balances after Rob settles Pho 24: %+v", vndNets)
		}
	}

	// 10. Toggle simplify_debts ON vs OFF and verify balances switch between simplified and pairwise transfers while conserving zero-sum nets.
	{
		// Currently simplify_debts == true: VND has 2 simplified transfers vs 4 pairwise transfers.
		balSimplified := fetchBalances(t, alice, group.ID)
		assertZeroSumBalances(t, balSimplified)
		if !balSimplified.SimplifyDebts {
			t.Fatalf("expected simplify_debts=true initially")
		}
		vndOn := findCurrencyBalance(t, balSimplified, "VND")
		if len(vndOn.Transfers) != 2 || len(vndOn.SimplifiedTransfers) != 2 || len(vndOn.PairwiseTransfers) != 4 {
			t.Fatalf("expected simplify_debts=true VND transfers=2 (simplified=2, pairwise=4), got transfers=%d simplified=%d pairwise=%d",
				len(vndOn.Transfers), len(vndOn.SimplifiedTransfers), len(vndOn.PairwiseTransfers))
		}

		// Toggle simplify_debts OFF.
		resp, raw := alice.do(http.MethodPatch, "/api/v1/groups/"+group.ID, map[string]any{
			"simplify_debts": false,
		}, nil)
		assertStatus(t, "PATCH group simplify_debts=false", resp, raw, http.StatusOK)

		balPairwise := fetchBalances(t, alice, group.ID)
		assertZeroSumBalances(t, balPairwise)
		if balPairwise.SimplifyDebts {
			t.Fatalf("expected simplify_debts=false after toggle")
		}
		vndOff := findCurrencyBalance(t, balPairwise, "VND")
		if len(vndOff.Transfers) != 4 || len(vndOff.PairwiseTransfers) != 4 || len(vndOff.SimplifiedTransfers) != 2 {
			t.Fatalf("expected simplify_debts=false VND transfers=4 (pairwise=4, simplified=2), got transfers=%d pairwise=%d simplified=%d",
				len(vndOff.Transfers), len(vndOff.PairwiseTransfers), len(vndOff.SimplifiedTransfers))
		}

		// Confirm exact net balances are conserved across toggle.
		netsOn := netMapByCurrency(t, balSimplified, "VND")
		netsOff := netMapByCurrency(t, balPairwise, "VND")
		for mID, want := range netsOn {
			if netsOff[mID] != want {
				t.Fatalf("net balance changed across simplify_debts toggle for %s: on=%d off=%d", mID, want, netsOff[mID])
			}
		}

		// Toggle simplify_debts back ON.
		resp, raw = alice.do(http.MethodPatch, "/api/v1/groups/"+group.ID, map[string]any{
			"simplify_debts": true,
		}, nil)
		assertStatus(t, "PATCH group simplify_debts=true", resp, raw, http.StatusOK)
	}

	// 11. Total balance settle up (balance_total) + POST /api/v1/settlements/{id}/void verifying clean rollback of settled_minor and net balances.
	{
		balBefore := fetchBalances(t, alice, group.ID)
		cadBefore := netMapByCurrency(t, balBefore, "CAD")
		if cadBefore[robMemberID] != -10675 || cadBefore[aliceMemberID] != 20025 {
			t.Fatalf("unexpected CAD nets before balance_total settlement: %+v", cadBefore)
		}

		// Rob settles his full CAD balance (10000 Hotel Deposit + 675 Airport Taxi = 10675) to Alice.
		resp, raw := rob.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/settlements", map[string]any{
			"mode":           "balance_total",
			"from_member_id": robMemberID,
			"to_member_id":   aliceMemberID,
			"currency":       "CAD",
			"amount_minor":   10675,
			"payment_method": "etransfer",
		}, nil)
		assertStatus(t, "POST balance_total settlement", resp, raw, http.StatusCreated)
		var balStl struct {
			ID          string `json:"id"`
			Mode        string `json:"mode"`
			AmountMinor int64  `json:"amount_minor"`
			Allocations []struct {
				ExpenseID   string `json:"expense_id"`
				MemberID    string `json:"member_id"`
				AmountMinor int64  `json:"amount_minor"`
			} `json:"allocations"`
		}
		mustUnmarshal(t, raw, &balStl)
		if balStl.Mode != "balance_total" || balStl.AmountMinor != 10675 || len(balStl.Allocations) != 2 {
			t.Fatalf("expected 2 FIFO allocations for CAD balance_total, got %+v", balStl)
		}

		// Verify Rob's CAD net balance is 0 and both CAD expenses show Rob's split as settled.
		balAfter := fetchBalances(t, alice, group.ID)
		assertZeroSumBalances(t, balAfter)
		cadAfter := netMapByCurrency(t, balAfter, "CAD")
		if cadAfter[robMemberID] != 0 || cadAfter[aliceMemberID] != 9350 {
			t.Fatalf("unexpected CAD nets after balance_total settlement: %+v", cadAfter)
		}

		hotelExp = fetchExpense(t, alice, hotelExp.ID)
		if splitByMember(hotelExp.Splits, robMemberID).SettledMinor != 10000 {
			t.Fatalf("expected Rob's Hotel Deposit split settled_minor=10000, got %+v", splitByMember(hotelExp.Splits, robMemberID))
		}

		taxiExp = fetchExpense(t, alice, taxiExp.ID)
		if splitByMember(taxiExp.Splits, robMemberID).SettledMinor != 675 {
			t.Fatalf("expected Rob's Airport Taxi split settled_minor=675, got %+v", splitByMember(taxiExp.Splits, robMemberID))
		}

		// Void the settlement and verify clean rollback of settled_minor and net balances!
		resp, raw = alice.do(http.MethodPost, "/api/v1/settlements/"+balStl.ID+"/void", nil, nil)
		assertStatus(t, "POST /settlements/{id}/void", resp, raw, http.StatusOK)
		var voided struct {
			ID       string  `json:"id"`
			VoidedAt *string `json:"voided_at"`
		}
		mustUnmarshal(t, raw, &voided)
		if voided.VoidedAt == nil || *voided.VoidedAt == "" {
			t.Fatalf("expected voided_at to be set, got %+v", voided)
		}

		// Voiding again must fail with 409 ALREADY_VOIDED.
		resp, raw = alice.do(http.MethodPost, "/api/v1/settlements/"+balStl.ID+"/void", nil, nil)
		assertStatus(t, "double void settlement", resp, raw, http.StatusConflict)
		assertErrorCode(t, "double void settlement", raw, "ALREADY_VOIDED")

		// Verify settled_minor rolled back to 0 on both Hotel Deposit and Airport Taxi.
		hotelExp = fetchExpense(t, alice, hotelExp.ID)
		if sp := splitByMember(hotelExp.Splits, robMemberID); sp.SettledMinor != 0 || sp.SettledAt != nil {
			t.Fatalf("expected Hotel Deposit split rollback to 0, got %+v", sp)
		}

		taxiExp = fetchExpense(t, alice, taxiExp.ID)
		if sp := splitByMember(taxiExp.Splits, robMemberID); sp.SettledMinor != 0 || sp.SettledAt != nil {
			t.Fatalf("expected Airport Taxi split rollback to 0, got %+v", sp)
		}

		// Verify CAD net balances rolled back identically.
		balRolledBack := fetchBalances(t, alice, group.ID)
		assertZeroSumBalances(t, balRolledBack)
		cadRolledBack := netMapByCurrency(t, balRolledBack, "CAD")
		for mID, want := range cadBefore {
			if cadRolledBack[mID] != want {
				t.Fatalf("CAD net balance did not roll back for %s: want %d, got %d", mID, want, cadRolledBack[mID])
			}
		}
	}

	// 12. Agent API token flow: scoped Bearer token, /balances/search, /digest, 403 INSUFFICIENT_SCOPE, Idempotency-Key replay & 409 conflict, /openapi.json.
	{
		resp, raw := alice.do(http.MethodPost, "/api/v1/tokens", map[string]any{
			"name":   "E2E Agent Bot",
			"scopes": []string{"read:balances", "write:expenses"},
		}, nil)
		assertStatus(t, "POST /api/v1/tokens", resp, raw, http.StatusCreated)
		var tokResp struct {
			Plaintext string `json:"plaintext"`
		}
		mustUnmarshal(t, raw, &tokResp)
		if !strings.HasPrefix(tokResp.Plaintext, "swf_") {
			t.Fatalf("expected plaintext token with swf_ prefix, got %q", tokResp.Plaintext)
		}

		agent := newBearerClient(t, srv.URL, tokResp.Plaintext)

		// GET /api/v1/balances/search works with read:balances.
		resp, raw = agent.do(http.MethodGet, "/api/v1/balances/search?member=Pat", nil, nil)
		assertStatus(t, "agent GET /balances/search", resp, raw, http.StatusOK)
		var searchOut struct {
			Items           []map[string]any `json:"items"`
			UnsettledSplits []map[string]any `json:"unsettled_splits"`
		}
		mustUnmarshal(t, raw, &searchOut)
		if len(searchOut.Items) == 0 || len(searchOut.UnsettledSplits) == 0 {
			t.Fatalf("expected non-empty balance search results for Pat, got items=%d splits=%d", len(searchOut.Items), len(searchOut.UnsettledSplits))
		}

		// GET /api/v1/groups/{id}/digest works with read:balances.
		resp, raw = agent.do(http.MethodGet, "/api/v1/groups/"+group.ID+"/digest", nil, nil)
		assertStatus(t, "agent GET /digest", resp, raw, http.StatusOK)
		var digestOut struct {
			GroupID          string      `json:"group_id"`
			MemberCount      int         `json:"member_count"`
			UnclaimedMembers []e2eMember `json:"unclaimed_members"`
			Summary          struct {
				TotalExpenses        int `json:"total_expenses"`
				UnsettledExpenses    int `json:"unsettled_expense_count"`
				UnclaimedMemberCount int `json:"unclaimed_member_count"`
			} `json:"summary"`
		}
		mustUnmarshal(t, raw, &digestOut)
		if digestOut.GroupID != group.ID || digestOut.MemberCount != 4 || digestOut.Summary.UnclaimedMemberCount != 1 {
			t.Fatalf("unexpected group digest: %+v", digestOut)
		}

		// POST /api/v1/groups fails with 403 INSUFFICIENT_SCOPE (lacks manage:groups).
		resp, raw = agent.do(http.MethodPost, "/api/v1/groups", map[string]any{
			"name": "Unauthorized Bot Group",
		}, nil)
		assertStatus(t, "agent POST /groups insufficient scope", resp, raw, http.StatusForbidden)
		assertErrorCode(t, "agent POST /groups insufficient scope", raw, "INSUFFICIENT_SCOPE")

		// Idempotency-Key replays identical expense creation with X-Idempotent-Replay: true and no duplicate.
		idemKey := "e2e-agent-banh-mi-001"
		expensePayload := map[string]any{
			"title":             "Banh Mi",
			"paid_currency":     "VND",
			"paid_amount_minor": 80000,
			"paid_by_member_id": aliceMemberID,
			"split_type":        "equal",
			"expense_date":      "2026-04-05",
		}
		resp1, raw1 := agent.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", expensePayload, map[string]string{
			api.IdempotencyKeyHeader: idemKey,
		})
		assertStatus(t, "idempotent create expense #1", resp1, raw1, http.StatusCreated)
		if resp1.Header.Get(api.IdempotentReplayHeader) != "" {
			t.Fatalf("expected no replay header on first call, got %q", resp1.Header.Get(api.IdempotentReplayHeader))
		}
		var exp1 e2eExpense
		mustUnmarshal(t, raw1, &exp1)

		resp2, raw2 := agent.do(http.MethodPost, "/api/v1/groups/"+group.ID+"/expenses", expensePayload, map[string]string{
			api.IdempotencyKeyHeader: idemKey,
		})
		assertStatus(t, "idempotent create expense #2", resp2, raw2, http.StatusCreated)
		if resp2.Header.Get(api.IdempotentReplayHeader) != "true" {
			t.Fatalf("expected X-Idempotent-Replay=true on replay, got %q", resp2.Header.Get(api.IdempotentReplayHeader))
		}
		var exp2 e2eExpense
		mustUnmarshal(t, raw2, &exp2)
		if exp1.ID != exp2.ID {
			t.Fatalf("idempotent replay created duplicate expense: id1=%s id2=%s", exp1.ID, exp2.ID)
		}

		// Verify expense list count is 5 (4 trip expenses + 1 Banh Mi, not 6).
		resp, raw = alice.do(http.MethodGet, "/api/v1/groups/"+group.ID+"/expenses", nil, nil)
		assertStatus(t, "GET /expenses count after idempotency replay", resp, raw, http.StatusOK)
		var afterIdem struct {
			Expenses []e2eExpense `json:"expenses"`
		}
		mustUnmarshal(t, raw, &afterIdem)
		if len(afterIdem.Expenses) != 5 {
			t.Fatalf("expected 5 expenses after idempotent replay, got %d", len(afterIdem.Expenses))
		}

		// Reusing the same Idempotency-Key on a different path for the same user returns 409 IDEMPOTENCY_CONFLICT.
		respConflict, rawConflict := alice.do(http.MethodPost, "/api/v1/groups", map[string]any{
			"name": "Conflicting Idempotency Group",
		}, map[string]string{
			api.IdempotencyKeyHeader: idemKey,
		})
		assertStatus(t, "idempotency conflict on different path", respConflict, rawConflict, http.StatusConflict)
		assertErrorCode(t, "idempotency conflict on different path", rawConflict, "IDEMPOTENCY_CONFLICT")

		// GET /api/v1/openapi.json returns valid OpenAPI 3.1.0 JSON listing all key paths.
		resp, raw = anon.do(http.MethodGet, "/api/v1/openapi.json", nil, nil)
		assertStatus(t, "GET /api/v1/openapi.json", resp, raw, http.StatusOK)
		var spec struct {
			OpenAPI string         `json:"openapi"`
			Paths   map[string]any `json:"paths"`
		}
		mustUnmarshal(t, raw, &spec)
		if spec.OpenAPI != "3.1.0" {
			t.Fatalf("expected openapi 3.1.0, got %q", spec.OpenAPI)
		}
		requiredPaths := []string{
			"/api/v1/openapi.json",
			"/api/v1/auth/signup",
			"/api/v1/auth/login",
			"/api/v1/auth/me",
			"/api/v1/tokens",
			"/api/v1/groups",
			"/api/v1/groups/{id}",
			"/api/v1/groups/{id}/members",
			"/api/v1/groups/{id}/invites/rotate",
			"/api/v1/join/{token}",
			"/api/v1/groups/{id}/expenses",
			"/api/v1/groups/{id}/expenses/bulk",
			"/api/v1/expenses/{id}",
			"/api/v1/expenses/{id}/restore",
			"/api/v1/groups/{id}/settlements",
			"/api/v1/settlements/{id}/void",
			"/api/v1/groups/{id}/balances",
			"/api/v1/balances/search",
			"/api/v1/groups/{id}/digest",
		}
		for _, p := range requiredPaths {
			if _, ok := spec.Paths[p]; !ok {
				t.Fatalf("OpenAPI spec missing required path %q", p)
			}
		}
	}

	// 13. Verify unauthorized cross-user access to another user's group is rejected (403/404).
	{
		checks := []struct {
			method string
			path   string
			body   any
			want   int
		}{
			{http.MethodGet, "/api/v1/groups/" + group.ID, nil, http.StatusForbidden},
			{http.MethodGet, "/api/v1/groups/" + group.ID + "/expenses", nil, http.StatusForbidden},
			{http.MethodGet, "/api/v1/groups/" + group.ID + "/balances", nil, http.StatusForbidden},
			{http.MethodGet, "/api/v1/groups/" + group.ID + "/digest", nil, http.StatusForbidden},
			{http.MethodGet, "/api/v1/expenses/" + phoExp.ID, nil, http.StatusForbidden},
			{http.MethodPost, "/api/v1/groups/" + group.ID + "/expenses", map[string]any{
				"title":             "Sneaky Expense",
				"paid_currency":     "VND",
				"paid_amount_minor": 10000,
			}, http.StatusForbidden},
			{http.MethodGet, "/api/v1/groups/grp_does_not_exist", nil, http.StatusNotFound},
		}
		for _, tc := range checks {
			resp, raw := eve.do(tc.method, tc.path, tc.body, nil)
			assertStatus(t, "cross-user "+tc.method+" "+tc.path, resp, raw, tc.want)
		}

		// Eve's cross-group balance search must not leak any Vietnam Trip data.
		resp, raw := eve.do(http.MethodGet, "/api/v1/balances/search", nil, nil)
		assertStatus(t, "Eve GET /balances/search", resp, raw, http.StatusOK)
		var eveSearch struct {
			Items           []any `json:"items"`
			UnsettledSplits []any `json:"unsettled_splits"`
		}
		mustUnmarshal(t, raw, &eveSearch)
		if len(eveSearch.Items) != 0 || len(eveSearch.UnsettledSplits) != 0 {
			t.Fatalf("Eve balance search leaked data: %+v", eveSearch)
		}
	}
}

func TestRouter_HealthzUnhealthyAndSPAFallback(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "healthz-spa.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}

	distFS := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><html><body>SPA</body></html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('ok');")},
	}

	router := api.NewRouter(st, config.Config{AppEnv: "test"}, distFS)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	// SPA route fallback returns index.html.
	resp, err := http.Get(srv.URL + "/groups/grp_123")
	if err != nil {
		t.Fatalf("GET SPA route: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "SPA") {
		t.Fatalf("expected SPA index.html, got status=%d body=%q", resp.StatusCode, string(body))
	}

	// Immutable asset header on /assets/*.
	resp, err = http.Get(srv.URL + "/assets/app.js")
	if err != nil {
		t.Fatalf("GET asset: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("expected 200 + immutable Cache-Control, got status=%d cache=%q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}

	// Closing DB causes /healthz to return 503 {"status":"error"}.
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	resp, err = http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz after close: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when DB closed, got %d: %s", resp.StatusCode, string(body))
	}
	var health map[string]string
	mustUnmarshal(t, body, &health)
	if health["status"] != "error" {
		t.Fatalf("expected status=error, got %+v", health)
	}
}

func TestRouter_PanicRecoveryReturnsJSONForAPI(t *testing.T) {
	panicHandler := api.RecoverMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("simulated boom")
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/groups", nil)
	rec := httptest.NewRecorder()
	panicHandler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on API panic, got %d: %s", rec.Code, rec.Body.String())
	}
	assertErrorCode(t, "API panic recovery", rec.Body.Bytes(), "INTERNAL_ERROR")
}

func fetchExpense(t *testing.T, c *e2eClient, expenseID string) e2eExpense {
	t.Helper()
	resp, raw := c.do(http.MethodGet, "/api/v1/expenses/"+expenseID, nil, nil)
	assertStatus(t, "GET /api/v1/expenses/"+expenseID, resp, raw, http.StatusOK)
	var out e2eExpense
	mustUnmarshal(t, raw, &out)
	return out
}

func fetchBalances(t *testing.T, c *e2eClient, groupID string) e2eBalances {
	t.Helper()
	resp, raw := c.do(http.MethodGet, "/api/v1/groups/"+groupID+"/balances", nil, nil)
	assertStatus(t, "GET /balances", resp, raw, http.StatusOK)
	var out e2eBalances
	mustUnmarshal(t, raw, &out)
	return out
}

func assertZeroSumBalances(t *testing.T, bal e2eBalances) {
	t.Helper()
	for _, cur := range bal.Currencies {
		var sum int64
		for _, mb := range cur.MemberBalances {
			sum += mb.NetMinor
		}
		if sum != 0 {
			t.Fatalf("currency %s net balances do not sum to 0 (sum=%d): %+v", cur.Currency, sum, cur.MemberBalances)
		}
	}
}

func findCurrencyBalance(t *testing.T, bal e2eBalances, currency string) struct {
	Currency        string `json:"currency"`
	TotalSpendMinor int64  `json:"total_spend_minor"`
	MemberBalances  []struct {
		MemberID      string `json:"member_id"`
		DisplayName   string `json:"display_name"`
		NetMinor      int64  `json:"net_minor"`
		PaymentMethod string `json:"payment_method"`
		PaymentHandle string `json:"payment_handle"`
	} `json:"member_balances"`
	Transfers []struct {
		FromMemberID string `json:"from_member_id"`
		ToMemberID   string `json:"to_member_id"`
		AmountMinor  int64  `json:"amount_minor"`
	} `json:"transfers"`
	SimplifiedTransfers []struct {
		FromMemberID string `json:"from_member_id"`
		ToMemberID   string `json:"to_member_id"`
		AmountMinor  int64  `json:"amount_minor"`
	} `json:"simplified_transfers"`
	PairwiseTransfers []struct {
		FromMemberID string `json:"from_member_id"`
		ToMemberID   string `json:"to_member_id"`
		AmountMinor  int64  `json:"amount_minor"`
	} `json:"pairwise_transfers"`
} {
	t.Helper()
	for _, cur := range bal.Currencies {
		if cur.Currency == currency {
			return cur
		}
	}
	t.Fatalf("currency %s not found in balances response: %+v", currency, bal)
	return bal.Currencies[0]
}

func netMapByCurrency(t *testing.T, bal e2eBalances, currency string) map[string]int64 {
	t.Helper()
	cur := findCurrencyBalance(t, bal, currency)
	out := make(map[string]int64, len(cur.MemberBalances))
	for _, mb := range cur.MemberBalances {
		out[mb.MemberID] = mb.NetMinor
	}
	return out
}

func sumSplits(splits []e2eExpenseSplit) int64 {
	var total int64
	for _, sp := range splits {
		total += sp.ShareMinor
	}
	return total
}

func splitByMember(splits []e2eExpenseSplit, memberID string) e2eExpenseSplit {
	for _, sp := range splits {
		if sp.MemberID == memberID {
			return sp
		}
	}
	return e2eExpenseSplit{}
}
