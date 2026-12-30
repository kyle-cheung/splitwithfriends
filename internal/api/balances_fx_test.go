package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/fx"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func setupFXTestRouter(t *testing.T, st *store.Store, fxSvc *fx.Service) (http.Handler, *auth.Service) {
	t.Helper()
	cfg := config.Config{AppEnv: "test", BaseURL: "https://split.example.test"}
	router := NewRouterWithFX(st, cfg, nil, fxSvc)
	return router, auth.NewService(st)
}

func authTokenForTest(t *testing.T, authSvc *auth.Service, name, email string) (*domain.User, string) {
	t.Helper()
	ctx := context.Background()
	u, err := authSvc.CreateUser(ctx, name, email, "password123", "", "", "")
	if err != nil {
		t.Fatalf("CreateUser(%s): %v", email, err)
	}
	plaintext, _, err := authSvc.CreateAPIToken(ctx, u.ID, "test-tok", auth.AllScopes)
	if err != nil {
		t.Fatalf("CreateAPIToken(%s): %v", email, err)
	}
	return u, plaintext
}

func doBearerJSON(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestGroupBalancesUnifiedHistoricalFXAndZeroGhostBalances(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	var fxHits atomic.Int32
	mockFX := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fxHits.Add(1)
		switch r.URL.Path {
		case "/2026-03-01/v1/currencies/usd.json":
			// 1 USD = 0.8 EUR -> 1 EUR = 1.25 USD
			_, _ = w.Write([]byte(`{"date":"2026-03-01","usd":{"eur":0.8,"vnd":25000}}`))
		case "/2026-03-10/v1/currencies/usd.json":
			// 1 USD = 1.0 EUR -> 1 EUR = 1.00 USD; 1 USD = 25000 VND -> 1 VND = 0.00004 USD
			_, _ = w.Write([]byte(`{"date":"2026-03-10","usd":{"eur":1.0,"vnd":25000}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockFX.Close()

	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	provider := fx.NewFawazProviderWithBaseURL(mockFX.Client(), mockFX.URL, "fawazahmed0")
	fxSvc := fx.NewService(st, provider, fx.ServiceOptions{
		NowFunc:                func() time.Time { return now },
		PerFetchTimeout:        2 * time.Second,
		OverallBudget:          3 * time.Second,
		DisableFailureCooldown: true,
	})

	router, authSvc := setupFXTestRouter(t, st, fxSvc)
	aliceUser, aliceTok := authTokenForTest(t, authSvc, "Alice", "alice-fx@example.com")
	_, outsiderTok := authTokenForTest(t, authSvc, "Mallory", "mallory-fx@example.com")

	// Create group with default USD and available USD, EUR, VND; Alice (claimed) + Bob (placeholder).
	grp, members, err := st.CreateGroup(
		context.Background(),
		store.CreateGroupInput{
			UserID:              aliceUser.ID,
			UserName:            "Alice",
			Name:                "Euro-Vietnam Trip",
			DefaultCurrency:     "USD",
			AvailableCurrencies: []string{"USD", "EUR", "VND"},
			DefaultSplitType:    domain.SplitTypeEqual,
			SimplifyDebts:       true,
			InitialMemberNames:  []string{"Bob"},
		},
	)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	aliceMemID := members[0].ID
	bobMemID := members[1].ID

	// IDOR check: non-member gets 403 and triggers 0 FX lookups.
	recIDOR := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", outsiderTok, nil)
	if recIDOR.Code != http.StatusForbidden {
		t.Fatalf("expected 403 FORBIDDEN for non-member, got %d: %s", recIDOR.Code, recIDOR.Body.String())
	}
	if fxHits.Load() != 0 {
		t.Fatalf("expected 0 FX calls for rejected non-member, got %d", fxHits.Load())
	}

	// Expense 1 (2026-03-01, EUR): Alice pays €100.00 split equally -> Bob owes €50.00 (@ 1.25 = $62.50)
	exp1Res := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Paris Hotel",
		"paid_currency":     "EUR",
		"paid_amount_minor": 10000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"expense_date":      "2026-03-01",
	})
	if exp1Res.Code != http.StatusCreated {
		t.Fatalf("create exp1 failed: %d %s", exp1Res.Code, exp1Res.Body.String())
	}
	var exp1 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(exp1Res.Body.Bytes(), &exp1)

	// Expense 2 (2026-03-10, EUR): Alice pays €100.00 split equally -> Bob owes €50.00 (@ 1.00 = $50.00)
	exp2Res := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Rome Dinner",
		"paid_currency":     "EUR",
		"paid_amount_minor": 10000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"expense_date":      "2026-03-10",
	})
	if exp2Res.Code != http.StatusCreated {
		t.Fatalf("create exp2 failed: %d %s", exp2Res.Code, exp2Res.Body.String())
	}
	var exp2 struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(exp2Res.Body.Bytes(), &exp2)

	// Expense 3 (2026-03-10, VND): Bob pays ₫250,000 split equally -> Alice owes ₫125,000 (@ 0.00004 = $5.00)
	exp3Res := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Hanoi Pho",
		"paid_currency":     "VND",
		"paid_amount_minor": 250000,
		"paid_by_member_id": bobMemID,
		"split_type":        "equal",
		"expense_date":      "2026-03-10",
	})
	if exp3Res.Code != http.StatusCreated {
		t.Fatalf("create exp3 failed: %d %s", exp3Res.Code, exp3Res.Body.String())
	}

	// Expense 4 (2026-03-10, USD): Alice pays $20.00 split equally -> Bob owes $10.00 (1:1 exact)
	exp4Res := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Airport Uber",
		"paid_currency":     "USD",
		"paid_amount_minor": 2000,
		"paid_by_member_id": aliceMemID,
		"split_type":        "equal",
		"expense_date":      "2026-03-10",
	})
	if exp4Res.Code != http.StatusCreated {
		t.Fatalf("create exp4 failed: %d %s", exp4Res.Code, exp4Res.Body.String())
	}

	// Fetch balances -> expect historical weighted conversion:
	// EUR: +€100 @ weighted(1.25, 1.00) = 1.125 -> +$112.50 (+11250)
	// VND: -₫125,000 @ 0.00004 -> -$5.00 (-500)
	// USD: +$10.00 (+1000)
	// Total Alice = +11750 ($117.50), Bob = -11750 (-$117.50).
	balRec := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", aliceTok, nil)
	if balRec.Code != http.StatusOK {
		t.Fatalf("GET balances failed: %d %s", balRec.Code, balRec.Body.String())
	}
	var balResp groupBalancesResponse
	if err := json.Unmarshal(balRec.Body.Bytes(), &balResp); err != nil {
		t.Fatalf("unmarshal balances: %v", err)
	}

	// Canonical per-currency ledgers must remain untouched and exact.
	if len(balResp.Currencies) != 3 {
		t.Fatalf("expected 3 currencies (EUR, USD, VND), got %d", len(balResp.Currencies))
	}
	if balResp.UnifiedSummary == nil {
		t.Fatalf("expected unified_summary to be populated")
	}
	us := balResp.UnifiedSummary
	if us.DefaultCurrency != "USD" {
		t.Fatalf("expected default_currency USD, got %q", us.DefaultCurrency)
	}
	if !us.FXStatus.AllConverted || us.FXStatus.HasStaleRates || len(us.FXStatus.MissingCurrencies) != 0 {
		t.Fatalf("unexpected fx_status: %+v", us.FXStatus)
	}
	if len(us.FXStatus.RatesApplied) != 3 {
		t.Fatalf("expected 3 applied historical rates (EUR 03-01, EUR 03-10, VND 03-10), got %+v", us.FXStatus.RatesApplied)
	}

	var sumNet int64
	byMem := make(map[string]unifiedMemberSummaryResponse)
	for _, m := range us.Members {
		sumNet += m.NetMinor
		byMem[m.MemberID] = m
	}
	if sumNet != 0 {
		t.Fatalf("expected zero-sum unified net balances, got sum=%d", sumNet)
	}

	aliceSum := byMem[aliceMemID]
	bobSum := byMem[bobMemID]
	if !aliceSum.IsClaimed || aliceSum.UserID == nil || *aliceSum.UserID != aliceUser.ID {
		t.Fatalf("expected Alice claimed with user_id %s, got %+v", aliceUser.ID, aliceSum)
	}
	if bobSum.IsClaimed || bobSum.UserID != nil {
		t.Fatalf("expected Bob unclaimed placeholder, got %+v", bobSum)
	}
	if aliceSum.NetMinor != 11750 || bobSum.NetMinor != -11750 {
		t.Fatalf("expected Alice=+11750 Bob=-11750, got Alice=%d Bob=%d", aliceSum.NetMinor, bobSum.NetMinor)
	}
	if !aliceSum.HasNonZeroBalance || !bobSum.HasNonZeroBalance {
		t.Fatalf("expected both members has_nonzero_balance=true")
	}
	if len(aliceSum.Owes) != 1 || aliceSum.Owes[0].Currency != "VND" || aliceSum.Owes[0].AmountMinor != 125000 ||
		aliceSum.Owes[0].ConvertedMinor == nil || *aliceSum.Owes[0].ConvertedMinor != 500 || aliceSum.Owes[0].Mode != "simplified" {
		t.Fatalf("unexpected Alice owes: %+v", aliceSum.Owes)
	}
	if len(aliceSum.OwedBy) != 2 {
		t.Fatalf("expected Alice owed_by 2 transfers (EUR, USD), got %+v", aliceSum.OwedBy)
	}

	// Verify digest endpoint also carries unified_summary cleanly.
	digRec := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp.ID+"/digest", aliceTok, nil)
	if digRec.Code != http.StatusOK {
		t.Fatalf("GET digest failed: %d %s", digRec.Code, digRec.Body.String())
	}
	var digResp groupDigestResponse
	if err := json.Unmarshal(digRec.Body.Bytes(), &digResp); err != nil {
		t.Fatalf("unmarshal digest: %v", err)
	}
	if digResp.Balances.UnifiedSummary == nil || len(digResp.Balances.UnifiedSummary.Members) != 2 {
		t.Fatalf("expected digest balances to include unified_summary, got %+v", digResp.Balances.UnifiedSummary)
	}

	// Settle Expense 1 (2026-03-01 EUR €50.00): remaining EUR (€50 from 2026-03-10) must now use ONLY 2026-03-10 rate (1.00 = $50.00)!
	stl1Res := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/settlements", aliceTok, map[string]any{
		"mode":           "expense_split",
		"expense_id":     exp1.ID,
		"from_member_id": bobMemID,
		"payment_method": "cash",
	})
	if stl1Res.Code != http.StatusCreated {
		t.Fatalf("settle exp1 failed: %d %s", stl1Res.Code, stl1Res.Body.String())
	}

	balRec2 := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", aliceTok, nil)
	var balResp2 groupBalancesResponse
	_ = json.Unmarshal(balRec2.Body.Bytes(), &balResp2)
	for _, m := range balResp2.UnifiedSummary.Members {
		if m.MemberID == aliceMemID {
			// EUR +$50.00 (+5000) - VND $5.00 (-500) + USD $10.00 (+1000) = +5500
			if m.NetMinor != 5500 {
				t.Fatalf("after settling Mar 1 EUR expense, expected Alice net=+5500 (using Mar 10 rate 1.00), got %d (currency_nets=%+v)", m.NetMinor, m.CurrencyNets)
			}
		}
	}

	// Settle Expense 2 (2026-03-10 EUR €50.00): EUR is now 100% settled -> ZERO ghost FX balance from EUR!
	stl2Res := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/settlements", aliceTok, map[string]any{
		"mode":           "expense_split",
		"expense_id":     exp2.ID,
		"from_member_id": bobMemID,
		"payment_method": "cash",
	})
	if stl2Res.Code != http.StatusCreated {
		t.Fatalf("settle exp2 failed: %d %s", stl2Res.Code, stl2Res.Body.String())
	}

	balRec3 := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", aliceTok, nil)
	var balResp3 groupBalancesResponse
	_ = json.Unmarshal(balRec3.Body.Bytes(), &balResp3)
	for _, m := range balResp3.UnifiedSummary.Members {
		for _, cn := range m.CurrencyNets {
			if cn.Currency == "EUR" {
				t.Fatalf("expected fully settled EUR to produce ZERO ghost balance in currency_nets, got %+v", cn)
			}
		}
		if m.MemberID == aliceMemID {
			// USD +$10.00 - VND $5.00 = +$5.00 (+500)
			if m.NetMinor != 500 {
				t.Fatalf("after full EUR settlement, expected Alice=+500, got %d", m.NetMinor)
			}
		}
	}
	for _, ra := range balResp3.UnifiedSummary.FXStatus.RatesApplied {
		if ra.BaseCurrency == "EUR" {
			t.Fatalf("expected fully settled EUR to omit FX rate lookup/application, got %+v", ra)
		}
	}
}

func TestGroupBalancesTinyForeignDebtHasNonZeroAndThreeWayZeroSumAndDirectMode(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// Seed SQLite FX cache directly (offline mode -> still resolves exact cached dates!).
	ctx := context.Background()
	if err := st.UpsertFXRates(ctx, []store.FXRateRecord{
		{RateDate: "2026-03-10", BaseCurrency: "VND", QuoteCurrency: "USD", RateDecimal: "0.00004", Source: "fawazahmed0"},
		{RateDate: "2026-03-10", BaseCurrency: "EUR", QuoteCurrency: "USD", RateDecimal: "1.07", Source: "fawazahmed0"},
	}); err != nil {
		t.Fatalf("seed fx_rates: %v", err)
	}

	router, authSvc := setupFXTestRouter(t, st, fx.NewService(st, nil))
	aliceUser, aliceTok := authTokenForTest(t, authSvc, "Alice", "alice-tiny@example.com")

	// 1. Group with tiny VND debt (20 VND split 2 ways = 10 VND ~= $0.0004 -> rounds to 0 USD cents).
	grpTiny, memTiny, err := st.CreateGroup(
		ctx,
		store.CreateGroupInput{
			UserID:              aliceUser.ID,
			UserName:            "Alice",
			Name:                "Tiny VND",
			DefaultCurrency:     "USD",
			AvailableCurrencies: []string{"USD", "VND"},
			DefaultSplitType:    domain.SplitTypeEqual,
			SimplifyDebts:       true,
			InitialMemberNames:  []string{"Bob"},
		},
	)
	if err != nil {
		t.Fatalf("CreateGroup tiny: %v", err)
	}
	if r := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grpTiny.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Tiny candy",
		"paid_currency":     "VND",
		"paid_amount_minor": 20,
		"paid_by_member_id": memTiny[0].ID,
		"split_type":        "equal",
		"expense_date":      "2026-03-10",
	}); r.Code != http.StatusCreated {
		t.Fatalf("create tiny expense failed: %d %s", r.Code, r.Body.String())
	}

	recTiny := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grpTiny.ID+"/balances", aliceTok, nil)
	if recTiny.Code != http.StatusOK {
		t.Fatalf("GET tiny balances: %d %s", recTiny.Code, recTiny.Body.String())
	}
	var tinyResp groupBalancesResponse
	_ = json.Unmarshal(recTiny.Body.Bytes(), &tinyResp)
	for _, m := range tinyResp.UnifiedSummary.Members {
		if m.NetMinor != 0 {
			t.Fatalf("expected 10 VND to round to 0 USD cents, got %d for %s", m.NetMinor, m.DisplayName)
		}
		if !m.HasNonZeroBalance {
			t.Fatalf("expected has_nonzero_balance=true even when tiny VND rounds to 0 USD, got false for %s", m.DisplayName)
		}
		if len(m.CurrencyNets) != 1 || m.CurrencyNets[0].Currency != "VND" || m.CurrencyNets[0].ConvertedMinor == nil || *m.CurrencyNets[0].ConvertedMinor != 0 {
			t.Fatalf("expected VND currency_net with converted_minor=0, got %+v", m.CurrencyNets)
		}
	}

	// 2. 3-way group with simplify_debts=false (direct mode) and tricky EUR rounding -> strict zero-sum!
	grp3, mem3, err := st.CreateGroup(
		ctx,
		store.CreateGroupInput{
			UserID:              aliceUser.ID,
			UserName:            "Alice",
			Name:                "Direct 3-Way",
			DefaultCurrency:     "USD",
			AvailableCurrencies: []string{"USD", "EUR"},
			DefaultSplitType:    domain.SplitTypeEqual,
			SimplifyDebts:       false,
			InitialMemberNames:  []string{"Bob", "Carol"},
		},
	)
	if err != nil {
		t.Fatalf("CreateGroup 3-way: %v", err)
	}
	if r := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp3.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Tapas",
		"paid_currency":     "EUR",
		"paid_amount_minor": 10000,
		"paid_by_member_id": mem3[0].ID,
		"split_type":        "equal",
		"expense_date":      "2026-03-10",
	}); r.Code != http.StatusCreated {
		t.Fatalf("create tapas expense failed: %d %s", r.Code, r.Body.String())
	}

	rec3 := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp3.ID+"/balances", aliceTok, nil)
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET 3-way balances: %d %s", rec3.Code, rec3.Body.String())
	}
	var resp3 groupBalancesResponse
	_ = json.Unmarshal(rec3.Body.Bytes(), &resp3)
	var sum3 int64
	for _, m := range resp3.UnifiedSummary.Members {
		sum3 += m.NetMinor
		for _, o := range m.Owes {
			if o.Mode != "direct" {
				t.Fatalf("expected direct mode when simplify_debts=false, got %q", o.Mode)
			}
		}
		for _, ob := range m.OwedBy {
			if ob.Mode != "direct" {
				t.Fatalf("expected direct mode when simplify_debts=false, got %q", ob.Mode)
			}
		}
	}
	if sum3 != 0 {
		t.Fatalf("expected strict zero-sum across 3-way EUR->USD conversion, got sum=%d", sum3)
	}
}

func TestGroupBalancesOfflineFallbackAndConcurrentSafety(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	// Seed an older EUR rate, leave JPY completely uncached.
	if err := st.UpsertFXRates(ctx, []store.FXRateRecord{
		{RateDate: "2026-03-01", BaseCurrency: "EUR", QuoteCurrency: "USD", RateDecimal: "1.10", Source: "fawazahmed0"},
	}); err != nil {
		t.Fatalf("seed fx_rates: %v", err)
	}

	// Failing FX server (503) to test graceful offline fallback without ever failing the balances endpoint.
	var failHits atomic.Int32
	downSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failHits.Add(1)
		time.Sleep(15 * time.Millisecond)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer downSrv.Close()

	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	provider := fx.NewFawazProviderWithBaseURL(downSrv.Client(), downSrv.URL, "fawazahmed0")
	fxSvc := fx.NewService(st, provider, fx.ServiceOptions{
		NowFunc:         func() time.Time { return now },
		PerFetchTimeout: 500 * time.Millisecond,
		OverallBudget:   1 * time.Second,
		FailureCooldown: 10 * time.Second,
	})

	router, authSvc := setupFXTestRouter(t, st, fxSvc)
	aliceUser, aliceTok := authTokenForTest(t, authSvc, "Alice", "alice-off@example.com")

	grp, members, err := st.CreateGroup(
		ctx,
		store.CreateGroupInput{
			UserID:              aliceUser.ID,
			UserName:            "Alice",
			Name:                "Offline Trip",
			DefaultCurrency:     "USD",
			AvailableCurrencies: []string{"USD", "EUR", "JPY"},
			DefaultSplitType:    domain.SplitTypeEqual,
			SimplifyDebts:       true,
			InitialMemberNames:  []string{"Bob"},
		},
	)
	if err != nil {
		t.Fatalf("CreateGroup offline: %v", err)
	}

	// EUR expense on 2026-03-15 (will fall back to nearest cached 2026-03-01 -> stale).
	if r := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Berlin Train",
		"paid_currency":     "EUR",
		"paid_amount_minor": 10000,
		"paid_by_member_id": members[0].ID,
		"split_type":        "equal",
		"expense_date":      "2026-03-15",
	}); r.Code != http.StatusCreated {
		t.Fatalf("create EUR expense failed: %d %s", r.Code, r.Body.String())
	}
	// JPY expense on 2026-03-15 (completely uncached -> missing_currencies: ["JPY"]).
	if r := doBearerJSON(t, router, http.MethodPost, "/api/v1/groups/"+grp.ID+"/expenses", aliceTok, map[string]any{
		"title":             "Tokyo Ramen",
		"paid_currency":     "JPY",
		"paid_amount_minor": 2000,
		"paid_by_member_id": members[0].ID,
		"split_type":        "equal",
		"expense_date":      "2026-03-15",
	}); r.Code != http.StatusCreated {
		t.Fatalf("create JPY expense failed: %d %s", r.Code, r.Body.String())
	}

	// Fire 10 concurrent GET /balances requests to verify race safety & singleflight deduplication.
	const concurrent = 10
	var wg sync.WaitGroup
	errs := make(chan error, concurrent)
	for i := 0; i < concurrent; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", aliceTok, nil)
			if rec.Code != http.StatusOK {
				errs <- context.DeadlineExceeded
				return
			}
			var resp groupBalancesResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				errs <- err
				return
			}
			if resp.UnifiedSummary == nil {
				errs <- context.Canceled
				return
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent balances request failed: %v", err)
	}
	// Singleflight + failure cooldown means 10 concurrent requests hit the down upstream AT MOST once!
	if hits := failHits.Load(); hits != 1 {
		t.Fatalf("expected singleflight + cooldown to limit upstream hits to 1, got %d", hits)
	}

	// Verify exact response payload on offline fallback.
	rec := doBearerJSON(t, router, http.MethodGet, "/api/v1/groups/"+grp.ID+"/balances", aliceTok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK offline, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp groupBalancesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal offline response: %v", err)
	}

	fxStatus := resp.UnifiedSummary.FXStatus
	if fxStatus.AllConverted {
		t.Fatalf("expected all_converted=false when JPY is missing")
	}
	if !fxStatus.HasStaleRates {
		t.Fatalf("expected has_stale_rates=true when EUR fell back to nearest cached date")
	}
	if len(fxStatus.MissingCurrencies) != 1 || fxStatus.MissingCurrencies[0] != "JPY" {
		t.Fatalf("expected missing_currencies=[JPY], got %+v", fxStatus.MissingCurrencies)
	}
	if len(fxStatus.RatesApplied) != 1 || !fxStatus.RatesApplied[0].IsStale || fxStatus.RatesApplied[0].EffectiveDate != "2026-03-01" {
		t.Fatalf("expected stale EUR rate from 2026-03-01, got %+v", fxStatus.RatesApplied)
	}

	// Verify Alice's EUR converted to +$55.00 (+5500), while JPY has converted_minor=nil.
	for _, m := range resp.UnifiedSummary.Members {
		if m.MemberID == members[0].ID {
			if m.NetMinor != 5500 {
				t.Fatalf("expected Alice net_minor=5500 from stale EUR, got %d", m.NetMinor)
			}
			for _, cn := range m.CurrencyNets {
				if cn.Currency == "JPY" && cn.ConvertedMinor != nil {
					t.Fatalf("expected JPY converted_minor to be nil when uncached offline, got %d", *cn.ConvertedMinor)
				}
			}
		}
	}
}
