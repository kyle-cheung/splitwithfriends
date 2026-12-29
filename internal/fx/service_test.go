package fx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func TestValidateAndClampDate(t *testing.T) {
	now := time.Date(2026, 3, 20, 15, 0, 0, 0, time.UTC)

	// Valid historical date.
	d, clamped, err := ValidateAndClampDate("2026-03-10", now)
	if err != nil || clamped || d != "2026-03-10" {
		t.Fatalf("expected (2026-03-10, false, nil), got (%q, %v, %v)", d, clamped, err)
	}

	// Future date clamped to today UTC.
	d, clamped, err = ValidateAndClampDate("2026-12-31", now)
	if err != nil || !clamped || d != "2026-03-20" {
		t.Fatalf("expected (2026-03-20, true, nil), got (%q, %v, %v)", d, clamped, err)
	}

	// Malicious / SSRF / invalid dates rejected.
	badDates := []string{
		"",
		"latest",
		"2026-02-30",
		"2026-3-5",
		"../etc/passwd",
		"2026-03-10?evil=1",
		"2026-03-10#frag",
		"1998-12-31",
		"2026/03/10",
	}
	for _, bad := range badDates {
		if _, _, err := ValidateAndClampDate(bad, now); err == nil {
			t.Errorf("expected ValidateAndClampDate(%q) to fail", bad)
		}
	}
}

func TestFawazAndFrankfurterProvidersAndFallback(t *testing.T) {
	var fawazHits atomic.Int32
	var frankHits atomic.Int32

	fawazSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fawazHits.Add(1)
		switch r.URL.Path {
		case "/2026-03-15/v1/currencies/usd.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"date": "2026-03-15",
				"usd": {
					"cad": 1.365,
					"eur": 0.92,
					"gbp": 0.78,
					"aud": 1.52,
					"chf": 0.88,
					"sgd": 1.34,
					"nzd": 1.66,
					"mxn": 17.1,
					"thb": 35.5,
					"vnd": 25000,
					"jpy": 150,
					"krw": 1350,
					"idr": 15800,
					"twd": 32.0,
					"btc": 0.000015
				}
			}`))
		case "/2026-03-20/v1/currencies/usd.json":
			// Today's snapshot not published yet -> 404 triggers "latest".
			http.NotFound(w, r)
		case "/latest/v1/currencies/usd.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"date":"2026-03-19","usd":{"eur":0.91,"vnd":25100}}`))
		case "/2023-05-10/v1/currencies/usd.json":
			// Older than fawaz jsDelivr archive -> 404 triggers Frankfurter fallback.
			http.NotFound(w, r)
		case "/2026-03-16/v1/currencies/usd.json":
			// Oversized payload > 1 MiB must be rejected.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"date":"2026-03-16","usd":{"eur":0.92,"pad":"` + strings.Repeat("a", maxResponseBodyBytes+128) + `"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fawazSrv.Close()

	frankSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		frankHits.Add(1)
		if r.URL.Path == "/2023-05-10" && r.URL.Query().Get("from") == "USD" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"amount":1.0,"base":"USD","date":"2023-05-10","rates":{"EUR":0.9125,"JPY":135.2}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer frankSrv.Close()

	now := time.Date(2026, 3, 20, 10, 0, 0, 0, time.UTC)
	fawaz := NewFawazProviderWithBaseURL(fawazSrv.Client(), fawazSrv.URL, "fawazahmed0")
	fawaz.nowFunc = func() time.Time { return now }
	frank := NewFrankfurterProviderWithBaseURL(frankSrv.Client(), frankSrv.URL)
	chain := NewFallbackProvider(fawaz, frank)

	ctx := context.Background()

	// 1. Primary hit covers all 14 non-USD supported currencies (including VND and TWD) and filters unsupported BTC.
	res, err := chain.FetchRates(ctx, "2026-03-15", "USD")
	if err != nil {
		t.Fatalf("FetchRates(2026-03-15) failed: %v", err)
	}
	if res.Source != "fawazahmed0" || res.EffectiveDate != "2026-03-15" {
		t.Fatalf("unexpected result metadata: %+v", res)
	}
	if len(res.Rates) != len(domain.SupportedCurrencies())-1 {
		t.Fatalf("expected %d supported quote currencies, got %d: %+v", len(domain.SupportedCurrencies())-1, len(res.Rates), res.Rates)
	}
	if _, hasBTC := res.Rates["BTC"]; hasBTC {
		t.Fatalf("expected unsupported currency BTC to be filtered out")
	}
	if res.Rates["VND"] != "25000" || res.Rates["TWD"] != "32" {
		t.Fatalf("expected VND=25000 and TWD=32, got VND=%q TWD=%q", res.Rates["VND"], res.Rates["TWD"])
	}

	// 2. Today's 404 falls back to "latest" with EffectiveDate=2026-03-19.
	resToday, err := fawaz.FetchRates(ctx, "2026-03-20", "USD")
	if err != nil {
		t.Fatalf("FetchRates(today) failed: %v", err)
	}
	if resToday.EffectiveDate != "2026-03-19" || resToday.Rates["VND"] != "25100" {
		t.Fatalf("unexpected today->latest result: %+v", resToday)
	}

	// 3. Pre-archive 404 on fawaz falls back to Frankfurter.
	resOld, err := chain.FetchRates(ctx, "2023-05-10", "USD")
	if err != nil {
		t.Fatalf("FetchRates(2023-05-10) fallback failed: %v", err)
	}
	if resOld.Source != "frankfurter" || resOld.Rates["EUR"] != "0.9125" {
		t.Fatalf("unexpected frankfurter fallback result: %+v", resOld)
	}
	if frankHits.Load() != 1 {
		t.Fatalf("expected 1 frankfurter hit, got %d", frankHits.Load())
	}

	// 4. Oversized body (> 1 MiB) is rejected safely.
	if _, err := fawaz.FetchRates(ctx, "2026-03-16", "USD"); err == nil {
		t.Fatalf("expected oversized response body to be rejected")
	}

	// 5. Frankfurter rejects unsupported VND/TWD base without making HTTP calls.
	beforeFrank := frankHits.Load()
	if _, err := frank.FetchRates(ctx, "2026-03-15", "VND"); !errors.Is(err, ErrProviderUnsupportedCurrency) {
		t.Fatalf("expected ErrProviderUnsupportedCurrency for VND on frankfurter, got %v", err)
	}
	if frankHits.Load() != beforeFrank {
		t.Fatalf("expected zero HTTP calls when base is unsupported by frankfurter")
	}
}

func TestServiceCacheHitMissPersistenceOfflineAndSingleflight(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	var httpCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpCalls.Add(1)
		// Slight delay so concurrent goroutines reliably overlap in singleflight.
		time.Sleep(25 * time.Millisecond)
		switch r.URL.Path {
		case "/2026-03-10/v1/currencies/usd.json":
			_, _ = w.Write([]byte(`{"date":"2026-03-10","usd":{"eur":0.8,"vnd":25000,"jpy":150}}`))
		case "/2026-03-12/v1/currencies/usd.json":
			_, _ = w.Write([]byte(`{"date":"2026-03-12","usd":{"eur":0.9,"vnd":25500,"jpy":155}}`))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	provider := NewFawazProviderWithBaseURL(srv.Client(), srv.URL, "fawazahmed0")
	provider.nowFunc = func() time.Time { return now }

	svc := NewService(st, provider, ServiceOptions{
		NowFunc:                func() time.Time { return now },
		PerFetchTimeout:        2 * time.Second,
		OverallBudget:          3 * time.Second,
		DisableFailureCooldown: true,
	})

	ctx := context.Background()

	// 1. Singleflight deduplication: 20 concurrent requests for the same cold date trigger ONLY 1 HTTP call!
	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			fromCur := "EUR"
			if idx%2 == 1 {
				fromCur = "VND"
			}
			got, err := svc.GetRate(ctx, "2026-03-10", fromCur, "USD")
			if err != nil {
				errs <- err
				return
			}
			if fromCur == "EUR" && got.RateDecimal != "1.25" {
				errs <- fmt.Errorf("expected EUR->USD 1.25, got %s", got.RateDecimal)
				return
			}
			if fromCur == "VND" && got.RateDecimal != "0.00004" {
				errs <- fmt.Errorf("expected VND->USD 0.00004, got %s", got.RateDecimal)
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent GetRate failed: %v", err)
	}
	if calls := httpCalls.Load(); calls != 1 {
		t.Fatalf("expected exactly 1 singleflight HTTP call for 20 concurrent requests, got %d", calls)
	}

	// 2. Second service instance with empty memory cache hits SQLite cache with ZERO HTTP calls.
	svcColdMem := NewService(st, provider, ServiceOptions{NowFunc: func() time.Time { return now }})
	gotDB, err := svcColdMem.GetRate(ctx, "2026-03-10", "JPY", "USD")
	if err != nil {
		t.Fatalf("SQLite cache hit GetRate failed: %v", err)
	}
	if gotDB.IsStale || gotDB.EffectiveDate != "2026-03-10" || gotDB.Source != "fawazahmed0" {
		t.Fatalf("unexpected SQLite hit metadata: %+v", gotDB)
	}
	if httpCalls.Load() != 1 {
		t.Fatalf("expected SQLite hit to make 0 extra HTTP calls, total=%d", httpCalls.Load())
	}

	// 3. Batch ResolveRates across multiple currencies on a new date triggers ONLY 1 HTTP call.
	resolved := svc.ResolveRates(ctx, []RateRequest{
		{RateDate: "2026-03-12", BaseCurrency: "EUR", QuoteCurrency: "USD"},
		{RateDate: "2026-03-12", BaseCurrency: "VND", QuoteCurrency: "USD"},
		{RateDate: "2026-03-12", BaseCurrency: "JPY", QuoteCurrency: "USD"},
	})
	if len(resolved) != 3 {
		t.Fatalf("expected 3 resolved rates, got %d", len(resolved))
	}
	if httpCalls.Load() != 2 {
		t.Fatalf("expected exactly 1 additional HTTP call for batch on 2026-03-12, got total=%d", httpCalls.Load())
	}

	// 4. Offline / 503 fallback uses nearest cached date in SQLite and marks IsStale=true.
	near, err := svc.GetRate(ctx, "2026-03-14", "VND", "USD")
	if err != nil {
		t.Fatalf("expected nearest-date fallback on 503, got error: %v", err)
	}
	if !near.IsStale || near.EffectiveDate != "2026-03-12" {
		t.Fatalf("expected stale fallback to 2026-03-12, got %+v", near)
	}

	// 5. Completely offline (nil provider) with uncached currency returns ErrRateUnavailable cleanly.
	offlineSvc := NewService(st, nil, ServiceOptions{NowFunc: func() time.Time { return now }})
	if _, err := offlineSvc.GetRate(ctx, "2026-03-10", "CAD", "USD"); !errors.Is(err, ErrRateUnavailable) {
		t.Fatalf("expected ErrRateUnavailable for uncached CAD offline, got %v", err)
	}
	// Cached currency still resolves offline!
	cachedOffline, err := offlineSvc.GetRate(ctx, "2026-03-11", "EUR", "USD")
	if err != nil {
		t.Fatalf("expected cached EUR nearest fallback offline, got %v", err)
	}
	if !cachedOffline.IsStale || cachedOffline.EffectiveDate != "2026-03-10" {
		t.Fatalf("expected nearest cached date 2026-03-10 (earlier tie-break), got %+v", cachedOffline)
	}
}

func TestServiceTimeoutFallbackDoesNotFail(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// Seed one older cached rate so timeout falls back to it.
	if err := st.UpsertFXRates(context.Background(), []store.FXRateRecord{
		{RateDate: "2026-03-01", BaseCurrency: "EUR", QuoteCurrency: "USD", RateDecimal: "1.10", Source: "fawazahmed0"},
	}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	// Hanging mock server that sleeps longer than PerFetchTimeout.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
			_, _ = w.Write([]byte(`{"date":"2026-03-15","usd":{"eur":0.9}}`))
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	client := NewDefaultHTTPClient(100 * time.Millisecond)
	provider := NewFawazProviderWithBaseURL(client, slowSrv.URL, "fawazahmed0")
	svc := NewService(st, provider, ServiceOptions{
		NowFunc:                func() time.Time { return time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC) },
		PerFetchTimeout:        100 * time.Millisecond,
		OverallBudget:          200 * time.Millisecond,
		DisableFailureCooldown: true,
	})

	start := time.Now()
	got, err := svc.GetRate(context.Background(), "2026-03-15", "EUR", "USD")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected timeout fallback to cached rate, got error: %v", err)
	}
	if !got.IsStale || got.EffectiveDate != "2026-03-01" || got.RateDecimal != "1.1" {
		t.Fatalf("unexpected fallback rate: %+v", got)
	}
	if elapsed > 1*time.Second {
		t.Fatalf("expected fast timeout fallback (<1s), took %v", elapsed)
	}
}

func TestDefaultHTTPClientRedirectHardening(t *testing.T) {
	client := NewDefaultHTTPClient(2 * time.Second)

	// 1. Direct CheckRedirect verification: HTTPS -> HTTP downgrade must be rejected.
	httpsOrigin, _ := http.NewRequest(http.MethodGet, "https://cdn.jsdelivr.net/a.json", nil)
	httpTarget, _ := http.NewRequest(http.MethodGet, "http://cdn.jsdelivr.net/b.json", nil)
	if err := client.CheckRedirect(httpTarget, []*http.Request{httpsOrigin}); err == nil {
		t.Fatalf("expected HTTPS->HTTP redirect downgrade to be rejected")
	}

	// 2. Direct CheckRedirect verification: cross-host HTTPS redirect must be rejected.
	evilTarget, _ := http.NewRequest(http.MethodGet, "https://evil.example.com/b.json", nil)
	if err := client.CheckRedirect(evilTarget, []*http.Request{httpsOrigin}); err == nil {
		t.Fatalf("expected cross-host redirect to be rejected")
	}

	// 3. Direct CheckRedirect verification: port change on same host must be rejected.
	portTarget, _ := http.NewRequest(http.MethodGet, "https://cdn.jsdelivr.net:8443/b.json", nil)
	if err := client.CheckRedirect(portTarget, []*http.Request{httpsOrigin}); err == nil {
		t.Fatalf("expected cross-port redirect to be rejected")
	}

	// 4. Direct CheckRedirect verification: same-host HTTPS redirect (including explicit :443) is allowed.
	sameHostTarget, _ := http.NewRequest(http.MethodGet, "https://cdn.jsdelivr.net:443/b.json", nil)
	if err := client.CheckRedirect(sameHostTarget, []*http.Request{httpsOrigin}); err != nil {
		t.Fatalf("expected same-host HTTPS redirect to be allowed, got: %v", err)
	}

	// 5. End-to-end httptest cross-host redirect must fail, while same-host redirect succeeds.
	var targetHits atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_, _ = w.Write([]byte(`{"date":"2026-03-15","usd":{"eur":0.9}}`))
	}))
	defer targetSrv.Close()

	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/2026-03-15/v1/currencies/usd.json":
			http.Redirect(w, r, targetSrv.URL+"/2026-03-15/v1/currencies/usd.json", http.StatusFound)
		case "/2026-03-16/v1/currencies/usd.json":
			http.Redirect(w, r, "/same-host-target", http.StatusFound)
		case "/same-host-target":
			_, _ = w.Write([]byte(`{"date":"2026-03-16","usd":{"eur":0.91}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer redirectSrv.Close()

	// Sanity check different host/port between redirectSrv and targetSrv.
	u1, _ := url.Parse(redirectSrv.URL)
	u2, _ := url.Parse(targetSrv.URL)
	if u1.Host == u2.Host {
		t.Fatalf("expected distinct httptest server ports")
	}

	p := NewFawazProviderWithBaseURL(client, redirectSrv.URL, "fawazahmed0")
	if _, err := p.FetchRates(context.Background(), "2026-03-15", "USD"); err == nil {
		t.Fatalf("expected cross-host redirect to fail FetchRates")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("expected cross-host redirect target never to be contacted, got %d hits", targetHits.Load())
	}

	res, err := p.FetchRates(context.Background(), "2026-03-16", "USD")
	if err != nil || res.Rates["EUR"] != "0.91" {
		t.Fatalf("expected same-host redirect to succeed with EUR=0.91, got res=%+v err=%v", res, err)
	}
}

func TestFallbackProviderDoesNotStarveOnPrimaryTimeout(t *testing.T) {
	// Primary provider hangs past perAttemptTimeout (100ms), while mirror responds immediately.
	hangingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
			_, _ = w.Write([]byte(`{"date":"2026-03-15","usd":{"eur":0.5}}`))
		case <-r.Context().Done():
		}
	}))
	defer hangingSrv.Close()

	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"date":"2026-03-15","usd":{"eur":0.92,"vnd":25000}}`))
	}))
	defer mirrorSrv.Close()

	client := NewDefaultHTTPClient(2 * time.Second)
	primary := NewFawazProviderWithBaseURL(client, hangingSrv.URL, "fawaz-primary")
	mirror := NewFawazProviderWithBaseURL(client, mirrorSrv.URL, "fawaz-mirror")
	chain := NewFallbackProviderWithTimeout(100*time.Millisecond, primary, mirror)

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()

	start := time.Now()
	res, err := chain.FetchRates(ctx, "2026-03-15", "USD")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected mirror fallback to succeed after primary timeout, got error: %v", err)
	}
	if res.Source != "fawaz-mirror" || res.Rates["VND"] != "25000" {
		t.Fatalf("unexpected mirror result: %+v", res)
	}
	if elapsed >= 500*time.Millisecond {
		t.Fatalf("expected mirror fallback well under 500ms, took %v", elapsed)
	}
}

func TestServiceResolveRatesRespectsOverallBudgetAndCallerCancel(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	// Seed a cached older rate so budget expiry falls back gracefully.
	if err := st.UpsertFXRates(context.Background(), []store.FXRateRecord{
		{RateDate: "2026-03-01", BaseCurrency: "EUR", QuoteCurrency: "USD", RateDecimal: "1.12", Source: "fawazahmed0"},
	}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	hangingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
			_, _ = w.Write([]byte(`{"date":"2026-03-15","usd":{"eur":0.9}}`))
		case <-r.Context().Done():
		}
	}))
	defer hangingSrv.Close()

	// PerFetchTimeout (500ms) is much longer than OverallBudget (80ms).
	// Leader goroutine MUST still return promptly when OverallBudget expires!
	client := NewDefaultHTTPClient(600 * time.Millisecond)
	provider := NewFawazProviderWithBaseURL(client, hangingSrv.URL, "fawazahmed0")
	now := time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC)
	svc := NewService(st, provider, ServiceOptions{
		NowFunc:                func() time.Time { return now },
		PerFetchTimeout:        500 * time.Millisecond,
		OverallBudget:          80 * time.Millisecond,
		DisableFailureCooldown: true,
	})

	// 1. OverallBudget expiry returns promptly (~80ms, well below PerFetchTimeout 500ms).
	req := RateRequest{RateDate: "2026-03-15", BaseCurrency: "EUR", QuoteCurrency: "USD"}
	start := time.Now()
	resolved := svc.ResolveRates(context.Background(), []RateRequest{req})
	elapsed := time.Since(start)
	if elapsed >= 300*time.Millisecond {
		t.Fatalf("expected ResolveRates to honor OverallBudget (80ms) instead of blocking for PerFetchTimeout (500ms); took %v", elapsed)
	}
	if resolved[req] == nil || !resolved[req].IsStale || resolved[req].EffectiveDate != "2026-03-01" {
		t.Fatalf("expected fallback to cached 2026-03-01 after budget expiry, got %+v", resolved[req])
	}

	// 2. Caller context cancellation returns promptly even for a fresh date.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req2 := RateRequest{RateDate: "2026-03-16", BaseCurrency: "EUR", QuoteCurrency: "USD"}
	start2 := time.Now()
	_ = svc.ResolveRates(cancelCtx, []RateRequest{req2})
	elapsed2 := time.Since(start2)
	if elapsed2 >= 300*time.Millisecond {
		t.Fatalf("expected ResolveRates to honor caller cancellation (~50ms); took %v", elapsed2)
	}

	// Wait briefly for detached background fetches to observe PerFetchTimeout before server closes.
	time.Sleep(550 * time.Millisecond)
}

func TestServiceDefaultCooldownPreservedAndFailedFetchesBounded(t *testing.T) {
	now := time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC)
	svc := NewService(nil, nil, ServiceOptions{
		NowFunc: func() time.Time { return now },
	})
	if svc.failureCooldown != defaultFailureCooldown {
		t.Fatalf("expected defaultFailureCooldown (%v) when FailureCooldown omitted, got %v", defaultFailureCooldown, svc.failureCooldown)
	}

	// Fill beyond maxFailedFetchEntries and verify map size stays strictly bounded.
	for i := 0; i < maxFailedFetchEntries+200; i++ {
		svc.recordFailedFetch(fetchKey{date: fmt.Sprintf("2026-01-%04d", i), base: "USD"})
	}
	svc.mu.RLock()
	size := len(svc.failedFetches)
	svc.mu.RUnlock()
	if size > maxFailedFetchEntries {
		t.Fatalf("expected failedFetches size <= %d, got %d", maxFailedFetchEntries, size)
	}

	// Advance clock past failureCooldown; next record prunes all expired entries.
	now = now.Add(defaultFailureCooldown + time.Second)
	svc.recordFailedFetch(fetchKey{date: "2026-03-20", base: "USD"})
	svc.mu.RLock()
	sizeAfterPrune := len(svc.failedFetches)
	svc.mu.RUnlock()
	if sizeAfterPrune != 1 {
		t.Fatalf("expected expired failedFetches entries to be pruned to 1, got %d", sizeAfterPrune)
	}
}
