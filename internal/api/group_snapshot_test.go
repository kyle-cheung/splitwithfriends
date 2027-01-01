package api

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/fx"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const snapshotExpenseDate = "2025-03-01"

type snapshotFXProvider func(context.Context, string, string) (*fx.ProviderFetchResult, error)

func (f snapshotFXProvider) FetchRates(ctx context.Context, date, base string) (*fx.ProviderFetchResult, error) {
	return f(ctx, date, base)
}

func snapshotFXRates(_ context.Context, date, base string) (*fx.ProviderFetchResult, error) {
	if base != "USD" {
		return nil, fmt.Errorf("unexpected FX base %q", base)
	}
	return &fx.ProviderFetchResult{
		BaseCurrency: base, EffectiveDate: date, Source: "test", Rates: map[string]string{"EUR": "0.8"},
	}, nil
}

type snapshotFixture struct {
	st      *store.Store
	router  http.Handler
	auth    *auth.Service
	group   *domain.Group
	owner   *domain.User
	ownerID string
	bobID   string
	token   string
	path    string
}

func newSnapshotFixture(t *testing.T, st *store.Store, provider fx.Provider) snapshotFixture {
	t.Helper()
	router, authSvc := setupFXTestRouter(t, st, fx.NewService(st, provider, fx.ServiceOptions{
		PerFetchTimeout: 20 * time.Second, OverallBudget: 25 * time.Second,
	}))
	owner, token := authTokenForTest(t, authSvc, "Alice", "alice-snapshot@example.com")
	group, members, err := st.CreateGroup(t.Context(), store.CreateGroupInput{
		UserID: owner.ID, UserName: owner.Name, Name: "Snapshot trip",
		DefaultCurrency: "USD", AvailableCurrencies: []string{"USD", "EUR", "CAD"},
		InitialMemberNames: []string{"Bob", "Casey"},
	})
	snapshotMust(t, err)
	return snapshotFixture{
		st: st, router: router, auth: authSvc, group: group, owner: owner, token: token,
		ownerID: members[0].ID, bobID: members[1].ID, path: "/api/v1/groups/" + group.ID,
	}
}

func openSnapshotStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "snapshot.db"))
	snapshotMust(t, err)
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func snapshotMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func snapshotDecode[T any](t *testing.T, rec *httptest.ResponseRecorder, wantStatus int) T {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d: %s", rec.Code, wantStatus, rec.Body.String())
	}
	var value T
	decoder := json.NewDecoder(rec.Body)
	decoder.UseNumber()
	snapshotMust(t, decoder.Decode(&value))
	return value
}

func (f snapshotFixture) get(t *testing.T, suffix, token string) *httptest.ResponseRecorder {
	t.Helper()
	return doBearerJSON(t, f.router, http.MethodGet, f.path+suffix, token, nil)
}

func legacyGroupSnapshot(t *testing.T, get func(string) *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	legacy := map[string]any{
		"group":    snapshotDecode[any](t, get(""), http.StatusOK),
		"balances": snapshotDecode[any](t, get("/balances"), http.StatusOK),
	}
	for _, field := range []string{"members", "expenses", "settlements"} {
		legacy[field] = snapshotDecode[map[string]any](t, get("/"+field), http.StatusOK)[field]
	}
	return legacy
}

func (f snapshotFixture) expense(t *testing.T, title, currency, kind string, extra map[string]any) expenseResponse {
	t.Helper()
	body := map[string]any{
		"title": title, "paid_currency": currency, "paid_amount_minor": 1200,
		"paid_by_member_id": f.ownerID, "split_type": kind, "expense_date": snapshotExpenseDate,
	}
	maps.Copy(body, extra)
	return snapshotDecode[expenseResponse](t, doBearerJSON(t, f.router, http.MethodPost, f.path+"/expenses", f.token, body), http.StatusCreated)
}

func (f snapshotFixture) itemized(t *testing.T, receiptID *string) *domain.Expense {
	t.Helper()
	manual := domain.FXSourceManual
	rate, paid, settled := int64(800_000), int64(1000), int64(800)
	detail, err := f.st.CreateItemizedExpense(t.Context(), store.CreateItemizedExpenseInput{
		GroupID: f.group.ID, CreatedBy: f.owner.ID, PaidByMemberID: f.ownerID,
		Title: "Dinner receipt", ExpenseDate: snapshotExpenseDate,
		PaidCurrency: "USD", SettleCurrency: "EUR", FXSource: &manual, FXRateMicros: &rate,
		PaidAmountMinor: &paid, SettleAmountMinor: &settled, ReceiptID: receiptID,
		Items: []store.ExpenseItemInput{
			{Description: "Shared platter", AmountMinor: 600, MemberIDs: []string{f.bobID}},
			{Description: "Unclaimed side", AmountMinor: 400},
		},
	})
	snapshotMust(t, err)
	return detail.Expense
}

func (f snapshotFixture) payment(t *testing.T, expenseID string) *domain.Settlement {
	t.Helper()
	amount := int64(100)
	s, err := f.st.CreateSettlement(t.Context(), store.CreateSettlementInput{
		GroupID: f.group.ID, CreatedBy: f.owner.ID, FromMemberID: f.bobID,
		ToMemberID: f.ownerID, Currency: "EUR", AmountMinor: &amount,
		PaymentMethod: "cash", ExpenseID: expenseID,
	})
	snapshotMust(t, err)
	return s
}

func TestGroupSnapshotParityAndQueryReduction(t *testing.T) {
	st, counts := openCountingSnapshotStore(t)
	f := newSnapshotFixture(t, st, snapshotFXProvider(snapshotFXRates))
	ctx := t.Context()
	bobUser, bobToken := authTokenForTest(t, f.auth, "Bob", "bob-snapshot@example.com")
	_, bob, err := st.JoinGroupClaimSeat(ctx, f.group.InviteToken, bobUser.ID, f.bobID)
	snapshotMust(t, err)
	snapshotMust(t, st.UpdateUserPaymentInfo(ctx, bobUser.ID, "venmo", "bob-payout"))
	snapshotMust(t, st.UpdateUserPaymentInfo(ctx, f.owner.ID, "cashapp", "alice-payout"))
	_, err = st.UpdateMemberRole(ctx, f.group.ID, bob.ID, domain.MemberRoleOwner)
	snapshotMust(t, err)
	_, err = st.UpdateMemberRole(ctx, f.group.ID, f.ownerID, domain.MemberRoleMember)
	snapshotMust(t, err)
	_, err = st.DB().ExecContext(ctx, "UPDATE group_members SET joined_at = ? WHERE id = ?", "2026-03-01 12:00:00", f.ownerID)
	snapshotMust(t, err)
	_, err = st.DB().ExecContext(ctx, "UPDATE group_members SET joined_at = ? WHERE id = ?", "2026-03-02 12:00:00", bob.ID)
	snapshotMust(t, err)
	snapshotMust(t, st.SetMemberArchived(ctx, f.group.ID, f.owner.ID, true))
	snapshotMust(t, st.SetMemberArchived(ctx, f.group.ID, bobUser.ID, false))

	equal := f.expense(t, "EUR train", "EUR", "equal", nil)
	f.expense(t, "USD rideshare", "USD", "exact", map[string]any{"splits": []map[string]any{
		{"member_id": f.ownerID, "input_value_minor": 700}, {"member_id": bob.ID, "input_value_minor": 500},
	}})
	f.expense(t, "USD groceries", "USD", "percentage", map[string]any{"splits": []map[string]any{
		{"member_id": f.ownerID, "input_value_minor": 2500}, {"member_id": bob.ID, "input_value_minor": 7500},
	}})
	receipt, err := st.SaveReceipt(ctx, &domain.ExpenseReceipt{UploadedBy: f.owner.ID, ContentType: "image/png", ImageData: []byte("receipt fixture")})
	snapshotMust(t, err)
	itemized := f.itemized(t, &receipt.ID)
	shareToken, err := st.GetOrCreateExpenseShareToken(ctx, itemized.ID, false)
	snapshotMust(t, err)
	tagged := f.payment(t, equal.ID)
	general := f.payment(t, "")
	voided := f.payment(t, equal.ID)
	_, err = st.VoidSettlement(ctx, voided.ID)
	snapshotMust(t, err)
	deleted := f.expense(t, "Deleted CAD expense", "CAD", "equal", nil)
	snapshotMust(t, st.SoftDeleteExpense(ctx, deleted.ID))
	lastActivity := time.Date(2099, 1, 1, 12, 0, 0, 0, time.UTC)
	_, err = st.DB().ExecContext(ctx, "UPDATE expenses SET created_at = ? WHERE id = ?", lastActivity.Format(time.DateTime), deleted.ID)
	snapshotMust(t, err)

	// Warm historical FX so both measurements include the same cache behavior.
	snapshotDecode[groupBalancesResponse](t, f.get(t, "/balances", f.token), http.StatusOK)
	for _, viewer := range []struct {
		token  string
		status domain.GroupStatus
	}{{f.token, domain.GroupStatusArchived}, {bobToken, domain.GroupStatusActive}} {
		*counts = snapshotSQLCounts{}
		legacy := legacyGroupSnapshot(t, func(suffix string) *httptest.ResponseRecorder {
			return f.get(t, suffix, viewer.token)
		})
		before := *counts
		*counts = snapshotSQLCounts{}
		rec := f.get(t, "/snapshot", viewer.token)
		raw := bytes.Clone(rec.Body.Bytes())
		got := snapshotDecode[map[string]any](t, rec, http.StatusOK)
		after := *counts
		t.Logf("%s viewer: five GETs = %d queries + %d execs, snapshot = %d queries + %d execs", viewer.status, before.queries, before.execs, after.queries, after.execs)
		if after.queries*2 >= before.queries || after.readTx != 1 || after.otherTx != 0 {
			t.Fatalf("expected at least 50%% fewer queries and one read transaction: legacy %+v, snapshot %+v", before, after)
		}
		for _, token := range []struct{ name, value string }{
			{"invite_token", f.group.InviteToken},
			{"share_token", shareToken},
		} {
			if bytes.Contains(raw, []byte(`"`+token.name+`"`)) || bytes.Contains(raw, []byte(token.value)) {
				t.Fatalf("snapshot leaked %s", token.name)
			}
		}
		if bytes.Contains(raw, []byte(`"archived":`)) {
			t.Error("snapshot leaked the member archived field")
		}
		for field, want := range legacy {
			if !reflect.DeepEqual(got[field], want) {
				t.Errorf("%s differs from legacy\ngot:  %v\nwant: %v", field, got[field], want)
			}
		}
		var typed groupSnapshotResponse
		snapshotMust(t, json.Unmarshal(raw, &typed))
		if typed.Group.Status != viewer.status || !typed.Group.LastActivityAt.Equal(lastActivity) ||
			len(typed.Group.TotalSpendByCurrency) != 2 || typed.Group.TotalSpendByCurrency["EUR"] != 2000 {
			t.Fatalf("unexpected status, activity, or spend: %+v", typed.Group)
		}
		if len(typed.Members) != 3 || typed.Members[0].ID != bob.ID || typed.Members[0].PaymentHandle != "bob-payout" ||
			typed.Members[2].UserID != nil || typed.Balances.Currencies[0].MemberBalances[0].MemberID != f.ownerID {
			t.Fatalf("incorrect membership, payout, or ordering: %+v", typed.Members)
		}
		summary := typed.Balances.UnifiedSummary
		if summary == nil || !summary.FXStatus.AllConverted ||
			!slices.ContainsFunc(summary.FXStatus.RatesApplied, func(rate fxRateAppliedResponse) bool {
				return rate.BaseCurrency == "EUR" && rate.QuoteCurrency == "USD" &&
					rate.RateDate == snapshotExpenseDate && rate.Rate == "1.25" && rate.Source == "test"
			}) {
			t.Fatalf("missing historical FX: %+v", summary)
		}
		if len(typed.Settlements) != 2 ||
			!slices.ContainsFunc(typed.Settlements, func(s settlementResponse) bool {
				return s.ID == tagged.ID && s.ExpenseID != nil && *s.ExpenseID == equal.ID
			}) ||
			!slices.ContainsFunc(typed.Settlements, func(s settlementResponse) bool { return s.ID == general.ID && s.ExpenseID == nil }) {
			t.Fatalf("unexpected settlements: %+v", typed.Settlements)
		}
		expenses := make(map[string]expenseResponse, len(typed.Expenses))
		for _, expense := range typed.Expenses {
			expenses[expense.ID] = expense
		}
		dinner := expenses[itemized.ID]
		if len(expenses) != 4 || dinner.ItemCount != 2 || dinner.UnclaimedMinor != 400 ||
			dinner.UnclaimedItemCount != 1 || !dinner.HasShareToken || dinner.ReceiptID == nil ||
			*dinner.ReceiptID != receipt.ID || dinner.PaidCurrency != "USD" || dinner.SettleCurrency != "EUR" ||
			!slices.ContainsFunc(expenses[equal.ID].Splits, func(s expenseSplitResponse) bool { return s.MemberID == bob.ID && s.PaidMinor == 100 }) {
			t.Fatalf("missing expense details: %+v", expenses)
		}
	}
}

func TestGroupSnapshotEmptyGroupParity(t *testing.T) {
	st := openSnapshotStore(t)
	router, authSvc := setupFXTestRouter(t, st, nil)
	owner, token := authTokenForTest(t, authSvc, "Alice", "alice-empty-snapshot@example.com")
	group, _, err := st.CreateGroup(t.Context(), store.CreateGroupInput{
		UserID: owner.ID, UserName: owner.Name, Name: "Empty trip", DefaultCurrency: "USD",
	})
	snapshotMust(t, err)
	get := func(suffix string) *httptest.ResponseRecorder {
		return doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+group.ID+suffix, token, nil)
	}
	want := legacyGroupSnapshot(t, get)
	got := snapshotDecode[map[string]any](t, get("/snapshot"), http.StatusOK)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty group snapshot differs from legacy\ngot:  %v\nwant: %v", got, want)
	}

	checkEmptyArray := func(field string, value any) {
		t.Helper()
		if list, ok := value.([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %#v, want an empty JSON array", field, value)
		}
	}
	checkEmptyArray("expenses", got["expenses"])
	checkEmptyArray("settlements", got["settlements"])
	checkEmptyArray("balances.currencies", got["balances"].(map[string]any)["currencies"])
	groupJSON := got["group"].(map[string]any)
	if spend, ok := groupJSON["total_spend_by_currency"].(map[string]any); !ok || len(spend) != 0 {
		t.Errorf("group.total_spend_by_currency = %#v, want an empty JSON object", groupJSON["total_spend_by_currency"])
	}
	if members, ok := got["members"].([]any); !ok || len(members) != 1 ||
		members[0].(map[string]any)["user_id"] != owner.ID {
		t.Fatalf("members = %#v, want an array containing the group owner", got["members"])
	}

	// A successful request always has at least the requesting member. Exercise
	// empty member serialization through the same DTOs without an HTTP request.
	emptyGroup := toGroupDTO(*group, nil, nil, domain.GroupStatusActive, group.CreatedAt)
	raw, err := json.Marshal(groupSnapshotResponse{Group: emptyGroup, Members: emptyGroup.Members})
	snapshotMust(t, err)
	var empty map[string]any
	snapshotMust(t, json.Unmarshal(raw, &empty))
	checkEmptyArray("members", empty["members"])
	checkEmptyArray("group.members", empty["group"].(map[string]any)["members"])
}

type snapshotSQLCounts struct {
	queries int
	execs   int
	readTx  int
	otherTx int
}

type snapshotCountingConnector struct {
	driver.Connector
	counts *snapshotSQLCounts
}

func (c snapshotCountingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &snapshotCountingConn{Conn: conn, counts: c.counts}, nil
}

type snapshotCountingConn struct {
	driver.Conn
	counts *snapshotSQLCounts
}

func (c *snapshotCountingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.counts.queries++
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}

func (c *snapshotCountingConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.counts.execs++
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func (c *snapshotCountingConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if opts.ReadOnly {
		c.counts.readTx++
	} else {
		c.counts.otherTx++
	}
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

// Use the production SQLite setup. The counter records
// database/sql statements and transaction opens separately.
func openCountingSnapshotStore(t *testing.T) (*store.Store, *snapshotSQLCounts) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "counting.db")
	counts := new(snapshotSQLCounts)
	st, err := store.OpenWithConnector(path, func(connector driver.Connector) driver.Connector {
		return snapshotCountingConnector{Connector: connector, counts: counts}
	})
	snapshotMust(t, err)
	t.Cleanup(func() { _ = st.Close() })
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000", "synchronous": "1"} {
		var got string
		snapshotMust(t, st.DB().QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got))
		if got != want {
			t.Fatalf("PRAGMA %s = %q, want %q", pragma, got, want)
		}
	}
	return st, counts
}

func TestGroupSnapshotQueryCountIsConstant(t *testing.T) {
	st, counts := openCountingSnapshotStore(t)
	f := newSnapshotFixture(t, st, snapshotFXProvider(snapshotFXRates))
	f.itemized(t, nil)
	// Warm the same historical FX cache for both measurements.
	snapshotDecode[groupSnapshotResponse](t, f.get(t, "/snapshot", f.token), http.StatusOK)
	*counts = snapshotSQLCounts{}
	one := snapshotDecode[groupSnapshotResponse](t, f.get(t, "/snapshot", f.token), http.StatusOK)
	baseline := *counts
	for i := 1; i < 100; i++ {
		f.itemized(t, nil)
	}
	*counts = snapshotSQLCounts{}
	hundred := snapshotDecode[groupSnapshotResponse](t, f.get(t, "/snapshot", f.token), http.StatusOK)
	t.Logf("1 itemized expense: %+v; 100 itemized expenses: %+v", baseline, *counts)
	if len(one.Expenses) != 1 || len(hundred.Expenses) != 100 || baseline != *counts {
		t.Fatalf("query count changed with expense count: one %+v, hundred %+v", baseline, *counts)
	}
}

func TestGroupSnapshotPermissions(t *testing.T) {
	f := newSnapshotFixture(t, openSnapshotStore(t), nil)
	ctx := t.Context()
	itemized := f.itemized(t, nil)
	shareToken, err := f.st.GetOrCreateExpenseShareToken(ctx, itemized.ID, false)
	snapshotMust(t, err)
	guest, guestToken := authTokenForTest(t, f.auth, "Guest", "guest-snapshot@example.com")
	seat, _, _, err := f.st.GrantExpenseShareAccess(ctx, shareToken, guest.ID, "", guest.Name)
	snapshotMust(t, err)
	if seat.AccessScope != domain.MemberAccessScopeExpenseOnly {
		t.Fatalf("expected an expense-only guest, got %q", seat.AccessScope)
	}
	_, outsiderToken := authTokenForTest(t, f.auth, "Outsider", "outsider-snapshot@example.com")
	groupsOnly, _, err := f.auth.CreateAPIToken(ctx, f.owner.ID, "groups", []string{auth.ScopeReadGroups})
	snapshotMust(t, err)
	balancesOnly, _, err := f.auth.CreateAPIToken(ctx, f.owner.ID, "balances", []string{auth.ScopeReadBalances})
	snapshotMust(t, err)
	bothScopes := []string{auth.ScopeReadGroups, auth.ScopeReadBalances}
	both, _, err := f.auth.CreateAPIToken(ctx, f.owner.ID, "both", bothScopes)
	snapshotMust(t, err)
	revoked, token, err := f.auth.CreateAPIToken(ctx, f.owner.ID, "revoked", bothScopes)
	snapshotMust(t, err)
	snapshotMust(t, f.auth.RevokeAPIToken(ctx, f.owner.ID, token.ID))
	session, _, _, err := f.auth.CreateSession(ctx, f.owner.ID, time.Hour)
	snapshotMust(t, err)

	for _, tt := range []struct {
		name, token, code, requiredScope string
		status                           int
		missingGroup                     bool
	}{
		{name: "unauthenticated", status: 401, code: "UNAUTHORIZED"},
		{name: "invalid token", token: "swf_invalid", status: 401, code: "UNAUTHORIZED"},
		{name: "revoked token", token: revoked, status: 401, code: "UNAUTHORIZED"},
		{name: "groups only", token: groupsOnly, status: 403, code: "INSUFFICIENT_SCOPE", requiredScope: auth.ScopeReadBalances},
		{name: "balances only", token: balancesOnly, status: 403, code: "INSUFFICIENT_SCOPE", requiredScope: auth.ScopeReadGroups},
		{name: "both scopes", token: both, status: 200},
		{name: "session", status: 200},
		{name: "non-member", token: outsiderToken, status: 403, code: "FORBIDDEN"},
		{name: "shared-expense guest", token: guestToken, status: 403, code: "FORBIDDEN"},
		{name: "missing group", token: both, status: 404, code: "NOT_FOUND", missingGroup: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := f.path
			if tt.missingGroup {
				path = "/api/v1/groups/nonexistent"
			}
			req := httptest.NewRequest(http.MethodGet, path+"/snapshot", nil)
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			if tt.name == "session" {
				req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: session})
			}
			rec := httptest.NewRecorder()
			f.router.ServeHTTP(rec, req)
			if tt.status == http.StatusOK {
				got := snapshotDecode[groupSnapshotResponse](t, rec, tt.status)
				if got.Group.ID != f.group.ID {
					t.Fatalf("unexpected group: %s", got.Group.ID)
				}
				return
			}
			got := snapshotDecode[ErrorEnvelope](t, rec, tt.status).Error
			if got.Code != tt.code || (tt.requiredScope != "" && got.Details["required_scope"] != tt.requiredScope) {
				t.Fatalf("error = %+v, want code %s and required scope %q", got, tt.code, tt.requiredScope)
			}
		})
	}
}

func TestGroupSnapshotReleasesTransactionBeforeFX(t *testing.T) {
	st := openSnapshotStore(t)
	if st.DB().Stats().MaxOpenConnections != 1 {
		t.Fatal("test requires a single connection so a held read transaction would block the write")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	f := newSnapshotFixture(t, st, snapshotFXProvider(func(ctx context.Context, date, base string) (*fx.ProviderFetchResult, error) {
		enterOnce.Do(func() { close(entered) })
		select {
		case <-release:
			return snapshotFXRates(ctx, date, base)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	f.expense(t, "EUR train", "EUR", "equal", nil)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.get(t, "/snapshot", f.token) }()
	select {
	case <-entered:
	case rec := <-done:
		t.Fatalf("snapshot returned before entering FX: %d %s", rec.Code, rec.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot did not enter FX")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	newName := "Renamed during the FX fetch"
	updated, err := st.UpdateGroup(ctx, f.group.ID, store.GroupPatch{Name: &newName})
	if err != nil || updated.Name != newName {
		t.Fatalf("group write must commit while FX is blocked: group=%+v err=%v", updated, err)
	}
	unblock()
	select {
	case rec := <-done:
		got := snapshotDecode[groupSnapshotResponse](t, rec, http.StatusOK)
		if got.Group.Name != f.group.Name || got.Balances.UnifiedSummary == nil || !got.Balances.UnifiedSummary.FXStatus.AllConverted {
			t.Fatalf("snapshot lost the pre-write group or the historical FX result: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot did not finish after FX was released")
	}
}

func TestGroupSnapshotConcurrentEdits(t *testing.T) {
	f := newSnapshotFixture(t, openSnapshotStore(t), nil)
	participants := []string{f.ownerID, f.bobID}
	f.expense(t, "Base balance", "USD", "equal", map[string]any{
		"paid_amount_minor": 100000, "participant_member_ids": participants,
	})
	const iterations = 20
	start := make(chan struct{})
	var workers sync.WaitGroup
	run := func(work func()) {
		workers.Go(func() {
			<-start
			work()
		})
	}
	request := func(method, path string, body any, want int) *httptest.ResponseRecorder {
		rec := doBearerJSON(t, f.router, method, path, f.token, body)
		if rec.Code != want || strings.Contains(strings.ToLower(rec.Body.String()), "database is locked") ||
			strings.Contains(rec.Body.String(), "SQLITE_BUSY") || strings.Contains(rec.Body.String(), "SQLITE_LOCKED") {
			t.Errorf("%s %s: got %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
			return nil
		}
		return rec
	}

	run(func() {
		for i := 0; i < iterations; i++ {
			rec := request(http.MethodPost, f.path+"/expenses", map[string]any{
				"title": fmt.Sprintf("New expense %d", i), "paid_currency": "USD", "paid_amount_minor": 1200,
				"paid_by_member_id": f.ownerID, "split_type": "equal", "expense_date": snapshotExpenseDate,
				"participant_member_ids": participants,
			}, http.StatusCreated)
			if rec == nil {
				return
			}
			var expense expenseResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &expense); err != nil {
				t.Errorf("decode created expense: %v", err)
				return
			}
			expensePath := "/api/v1/expenses/" + expense.ID
			if request(http.MethodPatch, expensePath, map[string]any{"paid_amount_minor": 1600}, http.StatusOK) == nil ||
				request(http.MethodPost, f.path+"/settlements", map[string]any{
					"expense_id": expense.ID, "from_member_id": f.bobID, "amount_minor": 50, "payment_method": "cash",
				}, http.StatusCreated) == nil ||
				request(http.MethodDelete, expensePath, nil, http.StatusNoContent) == nil {
				return
			}
		}
	})
	run(func() {
		for i := 0; i < iterations; i++ {
			if request(http.MethodPost, f.path+"/members", map[string]any{"display_name": fmt.Sprintf("Seat %d", i)}, http.StatusCreated) == nil ||
				request(http.MethodPut, f.path+"/archive", map[string]any{"archived": i%2 == 0}, http.StatusOK) == nil {
				return
			}
		}
	})
	for range 3 {
		run(func() {
			for i := 0; i < iterations; i++ {
				rec := request(http.MethodGet, f.path+"/snapshot", nil, http.StatusOK)
				if rec == nil {
					return
				}
				var snapshot groupSnapshotResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &snapshot); err != nil {
					t.Errorf("decode snapshot: %v", err)
					return
				}
				if err := checkSnapshotLedger(snapshot); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	close(start)
	workers.Wait()
}

func checkSnapshotLedger(s groupSnapshotResponse) error {
	if !reflect.DeepEqual(s.Group.Members, s.Members) {
		return fmt.Errorf("group.members differs from members")
	}
	members := make([]domain.GroupMember, len(s.Members))
	present := make(map[string]bool, len(s.Members))
	for i, member := range s.Members {
		present[member.ID] = true
		members[i] = domain.GroupMember{
			ID: member.ID, DisplayName: member.DisplayName, JoinedAt: member.JoinedAt,
			PaymentMethod: member.PaymentMethod, PaymentHandle: member.PaymentHandle,
		}
	}
	slices.SortFunc(members, func(a, b domain.GroupMember) int {
		if n := a.JoinedAt.Compare(b.JoinedAt); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	settlements := make([]domain.Settlement, len(s.Settlements))
	type expenseMember struct{ expenseID, memberID string }
	paid := make(map[expenseMember]int64)
	for i, settlement := range s.Settlements {
		if !present[settlement.FromMemberID] || !present[settlement.ToMemberID] || settlement.VoidedAt != nil {
			return fmt.Errorf("settlement %s has unknown members or is voided", settlement.ID)
		}
		settlements[i] = domain.Settlement{
			FromMemberID: settlement.FromMemberID, ToMemberID: settlement.ToMemberID,
			Currency: settlement.Currency, AmountMinor: settlement.AmountMinor,
		}
		if settlement.ExpenseID != nil {
			paid[expenseMember{*settlement.ExpenseID, settlement.FromMemberID}] += settlement.AmountMinor
		}
	}
	expenses := make([]domain.Expense, len(s.Expenses))
	spend := make(map[string]int64)
	for i, expense := range s.Expenses {
		if !present[expense.PaidByMemberID] {
			return fmt.Errorf("expense %s has an unknown payer", expense.ID)
		}
		splits := make([]domain.ExpenseSplit, len(expense.Splits))
		for j, sp := range expense.Splits {
			if !present[sp.MemberID] {
				return fmt.Errorf("expense %s has an unknown split member", expense.ID)
			}
			if want := paid[expenseMember{expense.ID, sp.MemberID}]; want != sp.PaidMinor {
				return fmt.Errorf("expense %s paid_minor = %d, want %d", expense.ID, sp.PaidMinor, want)
			}
			splits[j] = domain.ExpenseSplit{MemberID: sp.MemberID, ShareMinor: sp.ShareMinor}
		}
		spend[expense.SettleCurrency] += expense.SettleAmountMinor
		expenses[i] = domain.Expense{
			PaidByMemberID: expense.PaidByMemberID, SettleCurrency: expense.SettleCurrency,
			SettleAmountMinor: expense.SettleAmountMinor, Splits: splits,
		}
	}
	if !maps.Equal(spend, s.Group.TotalSpendByCurrency) {
		return fmt.Errorf("group spend = %v, computed from expenses = %v", s.Group.TotalSpendByCurrency, spend)
	}
	ledger := split.ComputeGroupBalances(members, expenses, settlements)
	group := &domain.Group{ID: s.Group.ID, DefaultCurrency: s.Group.DefaultCurrency}
	want := computeGroupBalancesResponseFromLedger(group, members, ledger)
	if s.Balances.GroupID != want.GroupID || !reflect.DeepEqual(s.Balances.Currencies, want.Currencies) {
		return fmt.Errorf("snapshot balances differ from its ledger: got %+v, want %+v", s.Balances.Currencies, want.Currencies)
	}
	return nil
}

func TestGroupSnapshotOpenAPI(t *testing.T) {
	router, _ := setupFXTestRouter(t, openSnapshotStore(t), nil)
	rec := doJSONReq(t, router, http.MethodGet, "/api/v1/openapi.json", nil, nil)
	type schema struct {
		Ref   string  `json:"$ref"`
		Items *schema `json:"items"`
	}
	type content struct {
		Schema schema `json:"schema"`
	}
	spec := snapshotDecode[struct {
		Paths map[string]map[string]struct {
			Security  []map[string][]string
			Responses map[string]struct{ Content map[string]content }
		}
		Components struct {
			Schemas map[string]struct {
				Required   []string
				Properties map[string]schema
			}
		}
	}](t, rec, http.StatusOK)
	op := spec.Paths["/api/v1/groups/{id}/snapshot"]["get"]
	wantSecurity := []map[string][]string{
		{"bearerAuth": {auth.ScopeReadGroups, auth.ScopeReadBalances}},
		{"sessionCookie": {}},
	}
	if !reflect.DeepEqual(op.Security, wantSecurity) || op.Responses["200"].Content["application/json"].Schema.Ref != "#/components/schemas/GroupSnapshotResponse" {
		t.Fatalf("unexpected snapshot operation: %+v", op)
	}
	response := spec.Components.Schemas["GroupSnapshotResponse"]
	for field, want := range map[string]schema{
		"group":       {Ref: "#/components/schemas/Group"},
		"members":     {Items: &schema{Ref: "#/components/schemas/GroupMember"}},
		"expenses":    {Items: &schema{Ref: "#/components/schemas/Expense"}},
		"balances":    {Ref: "#/components/schemas/GroupBalancesResponse"},
		"settlements": {Items: &schema{Ref: "#/components/schemas/Settlement"}},
	} {
		if !slices.Contains(response.Required, field) || !reflect.DeepEqual(response.Properties[field], want) {
			t.Errorf("schema is missing required field %s with schema %+v", field, want)
		}
	}
}
