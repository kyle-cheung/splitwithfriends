package fx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

const (
	// maxResponseBodyBytes caps external FX API responses to 1 MiB to prevent memory exhaustion.
	maxResponseBodyBytes = 1 << 20
	// defaultHTTPTimeout bounds each individual outbound FX HTTP attempt so fallback
	// providers still have budget within defaultPerFetchTimeout if the primary hangs.
	defaultHTTPTimeout = 1500 * time.Millisecond
	// minSupportedDate is the earliest historical FX date accepted (ECB Euro launch).
	minSupportedDate = "1999-01-01"
)

var (
	// ErrInvalidDate is returned when an FX date fails strict YYYY-MM-DD validation.
	ErrInvalidDate = errors.New("invalid fx date")
	// ErrRateUnavailable is returned when neither live providers nor cache can supply a rate.
	ErrRateUnavailable = errors.New("fx rate unavailable")
	// ErrProviderUnsupportedCurrency is returned when a provider does not cover a currency.
	ErrProviderUnsupportedCurrency = errors.New("provider does not support currency")
)

// ProviderFetchResult carries validated exchange rates for 1 unit of BaseCurrency
// into supported quote currencies on EffectiveDate.
type ProviderFetchResult struct {
	BaseCurrency  string
	EffectiveDate string            // YYYY-MM-DD returned by the upstream provider
	Rates         map[string]string // uppercase quote currency -> exact decimal string
	Source        string            // provider identifier (e.g. "fawazahmed0", "frankfurter")
}

// Provider fetches historical daily FX rates for a base currency on a given date.
type Provider interface {
	FetchRates(ctx context.Context, rateDate, baseCurrency string) (*ProviderFetchResult, error)
}

// ValidateDateStrict enforces exact YYYY-MM-DD formatting and valid calendar date >= 1999-01-01.
func ValidateDateStrict(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return "", fmt.Errorf("%w: %q", ErrInvalidDate, raw)
	}
	for i := 0; i < 10; i++ {
		if i == 4 || i == 7 {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return "", fmt.Errorf("%w: %q", ErrInvalidDate, raw)
		}
	}
	parsed, err := time.Parse("2006-01-02", s)
	if err != nil || parsed.Format("2006-01-02") != s {
		return "", fmt.Errorf("%w: %q", ErrInvalidDate, raw)
	}
	if s < minSupportedDate {
		return "", fmt.Errorf("%w: %q precedes %s", ErrInvalidDate, raw, minSupportedDate)
	}
	return s, nil
}

// ValidateAndClampDate validates raw as YYYY-MM-DD and clamps future dates to today (UTC).
func ValidateAndClampDate(raw string, now time.Time) (date string, clamped bool, err error) {
	date, err = ValidateDateStrict(raw)
	if err != nil {
		return "", false, err
	}
	todayUTC := now.UTC().Format("2006-01-02")
	if date > todayUTC {
		return todayUTC, true, nil
	}
	return date, false, nil
}

// NewDefaultHTTPClient constructs a hardened HTTP client with strict timeout,
// same-host redirect enforcement, and HTTPS->HTTP downgrade protection.
func NewDefaultHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 2 {
				return errors.New("stopped after 2 redirects")
			}
			if len(via) == 0 {
				return errors.New("invalid redirect chain")
			}
			orig := via[0].URL
			origScheme := strings.ToLower(orig.Scheme)
			nextScheme := strings.ToLower(req.URL.Scheme)
			if origScheme == "https" && nextScheme != "https" {
				return fmt.Errorf("disallowed scheme downgrade from %q to %q", orig.Scheme, req.URL.Scheme)
			}
			if nextScheme != "https" && nextScheme != "http" {
				return fmt.Errorf("disallowed redirect scheme %q", req.URL.Scheme)
			}
			if !strings.EqualFold(req.URL.Hostname(), orig.Hostname()) || effectivePort(req.URL) != effectivePort(orig) {
				return fmt.Errorf("disallowed cross-host redirect from %q to %q", orig.Host, req.URL.Host)
			}
			return nil
		},
	}
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

// NewDefaultProvider returns the production fallback provider chain:
// 1. jsDelivr @fawazahmed0/currency-api (all 15 currencies including VND & TWD)
// 2. Cloudflare Pages @fawazahmed0 mirror (all 15 currencies)
// 3. Frankfurter / ECB API (historical archive back to 1999 for 13 ECB currencies)
func NewDefaultProvider() Provider {
	client := NewDefaultHTTPClient(defaultHTTPTimeout)
	return NewFallbackProviderWithTimeout(
		defaultHTTPTimeout,
		NewFawazProvider(client),
		NewFawazMirrorProvider(client),
		NewFrankfurterProvider(client),
	)
}

// FallbackProvider tries child providers in order until one returns valid rates,
// bounding each attempt with perAttemptTimeout so a hanging primary never starves mirrors.
type FallbackProvider struct {
	providers         []Provider
	perAttemptTimeout time.Duration
}

// NewFallbackProvider creates a provider that falls back sequentially across providers
// using defaultHTTPTimeout per attempt.
func NewFallbackProvider(providers ...Provider) *FallbackProvider {
	return NewFallbackProviderWithTimeout(defaultHTTPTimeout, providers...)
}

// NewFallbackProviderWithTimeout creates a FallbackProvider with an explicit per-attempt timeout.
func NewFallbackProviderWithTimeout(perAttemptTimeout time.Duration, providers ...Provider) *FallbackProvider {
	clean := make([]Provider, 0, len(providers))
	for _, p := range providers {
		if p != nil {
			clean = append(clean, p)
		}
	}
	return &FallbackProvider{
		providers:         clean,
		perAttemptTimeout: perAttemptTimeout,
	}
}

// FetchRates tries each configured provider in order until one succeeds.
func (f *FallbackProvider) FetchRates(ctx context.Context, rateDate, baseCurrency string) (*ProviderFetchResult, error) {
	if len(f.providers) == 0 {
		return nil, ErrRateUnavailable
	}
	var lastErr error
	for _, p := range f.providers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		attemptCtx := ctx
		var cancel context.CancelFunc
		if f.perAttemptTimeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, f.perAttemptTimeout)
		}
		res, err := p.FetchRates(attemptCtx, rateDate, baseCurrency)
		if cancel != nil {
			cancel()
		}
		if err == nil && res != nil && len(res.Rates) > 0 {
			return res, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, ErrRateUnavailable
}

// FawazProvider fetches historical rates from @fawazahmed0/currency-api endpoints.
type FawazProvider struct {
	client     *http.Client
	source     string
	urlBuilder func(dateTag, baseLower string) string
	nowFunc    func() time.Time
}

// NewFawazProvider creates a primary provider targeting jsDelivr CDN.
func NewFawazProvider(client *http.Client) *FawazProvider {
	if client == nil {
		client = NewDefaultHTTPClient(defaultHTTPTimeout)
	}
	return &FawazProvider{
		client: client,
		source: "fawazahmed0",
		urlBuilder: func(dateTag, baseLower string) string {
			return fmt.Sprintf("https://cdn.jsdelivr.net/npm/@fawazahmed0/currency-api@%s/v1/currencies/%s.json", dateTag, baseLower)
		},
		nowFunc: time.Now,
	}
}

// NewFawazMirrorProvider creates a secondary provider targeting the Cloudflare Pages mirror.
func NewFawazMirrorProvider(client *http.Client) *FawazProvider {
	if client == nil {
		client = NewDefaultHTTPClient(defaultHTTPTimeout)
	}
	return &FawazProvider{
		client: client,
		source: "fawazahmed0",
		urlBuilder: func(dateTag, baseLower string) string {
			return fmt.Sprintf("https://%s.currency-api.pages.dev/v1/currencies/%s.json", dateTag, baseLower)
		},
		nowFunc: time.Now,
	}
}

// NewFawazProviderWithBaseURL creates a FawazProvider against a custom base URL (for httptest servers).
func NewFawazProviderWithBaseURL(client *http.Client, baseURL, source string) *FawazProvider {
	if client == nil {
		client = NewDefaultHTTPClient(defaultHTTPTimeout)
	}
	if strings.TrimSpace(source) == "" {
		source = "fawazahmed0"
	}
	trimmed := strings.TrimRight(baseURL, "/")
	return &FawazProvider{
		client: client,
		source: source,
		urlBuilder: func(dateTag, baseLower string) string {
			return fmt.Sprintf("%s/%s/v1/currencies/%s.json", trimmed, dateTag, baseLower)
		},
		nowFunc: time.Now,
	}
}

// FetchRates downloads and validates supported currency rates for baseCurrency on rateDate.
func (p *FawazProvider) FetchRates(ctx context.Context, rateDate, baseCurrency string) (*ProviderFetchResult, error) {
	baseInfo, ok := domain.LookupCurrency(baseCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, baseCurrency)
	}
	validDate, err := ValidateDateStrict(rateDate)
	if err != nil {
		return nil, err
	}

	baseLower := strings.ToLower(baseInfo.Code)
	res, status, err := p.fetchTag(ctx, validDate, baseInfo.Code, baseLower)
	if err == nil {
		return res, nil
	}

	// If today's daily snapshot hasn't been published yet (404), fall back to "latest".
	now := time.Now
	if p.nowFunc != nil {
		now = p.nowFunc
	}
	todayUTC := now().UTC().Format("2006-01-02")
	if status == http.StatusNotFound && validDate == todayUTC {
		latestRes, _, latestErr := p.fetchTag(ctx, "latest", baseInfo.Code, baseLower)
		if latestErr == nil {
			return latestRes, nil
		}
	}
	return nil, err
}

func (p *FawazProvider) fetchTag(ctx context.Context, dateTag, baseCode, baseLower string) (*ProviderFetchResult, int, error) {
	reqURL := p.urlBuilder(dateTag, baseLower)
	body, status, err := doBoundedGet(ctx, p.client, reqURL)
	if err != nil {
		return nil, status, err
	}

	var raw map[string]json.RawMessage
	if err := decodeJSONWithNumbers(body, &raw); err != nil {
		return nil, status, fmt.Errorf("decode %s payload: %w", p.source, err)
	}

	effectiveDate := dateTag
	if dateRaw, ok := raw["date"]; ok {
		var parsedDate string
		if err := json.Unmarshal(dateRaw, &parsedDate); err == nil {
			if valid, vErr := ValidateDateStrict(parsedDate); vErr == nil {
				effectiveDate = valid
			}
		}
	}
	if _, err := ValidateDateStrict(effectiveDate); err != nil {
		return nil, status, fmt.Errorf("invalid effective date in %s response", p.source)
	}

	ratesRaw, ok := raw[baseLower]
	if !ok {
		return nil, status, fmt.Errorf("missing %q map in %s response", baseLower, p.source)
	}

	var quoteMap map[string]json.Number
	if err := decodeJSONWithNumbers(ratesRaw, &quoteMap); err != nil {
		return nil, status, fmt.Errorf("decode %s rates map: %w", p.source, err)
	}

	rates := extractSupportedRates(baseCode, quoteMap)
	if len(rates) == 0 {
		return nil, status, fmt.Errorf("no valid supported rates in %s response", p.source)
	}

	return &ProviderFetchResult{
		BaseCurrency:  baseCode,
		EffectiveDate: effectiveDate,
		Rates:         rates,
		Source:        p.source,
	}, status, nil
}

// FrankfurterProvider fetches historical rates from Frankfurter (ECB) API.
// Note: ECB does not carry VND or TWD, so this serves as a secondary historical fallback.
type FrankfurterProvider struct {
	client  *http.Client
	baseURL string
	source  string
}

// NewFrankfurterProvider creates a Frankfurter provider targeting api.frankfurter.app.
func NewFrankfurterProvider(client *http.Client) *FrankfurterProvider {
	return NewFrankfurterProviderWithBaseURL(client, "https://api.frankfurter.app")
}

// NewFrankfurterProviderWithBaseURL creates a Frankfurter provider against a custom base URL.
func NewFrankfurterProviderWithBaseURL(client *http.Client, baseURL string) *FrankfurterProvider {
	if client == nil {
		client = NewDefaultHTTPClient(defaultHTTPTimeout)
	}
	return &FrankfurterProvider{
		client:  client,
		baseURL: strings.TrimRight(baseURL, "/"),
		source:  "frankfurter",
	}
}

func isFrankfurterSupported(code string) bool {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "VND", "TWD":
		return false
	default:
		return domain.IsValidCurrency(code)
	}
}

// FetchRates downloads and validates supported ECB currency rates for baseCurrency on rateDate.
func (p *FrankfurterProvider) FetchRates(ctx context.Context, rateDate, baseCurrency string) (*ProviderFetchResult, error) {
	baseInfo, ok := domain.LookupCurrency(baseCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, baseCurrency)
	}
	if !isFrankfurterSupported(baseInfo.Code) {
		return nil, fmt.Errorf("%w: %s", ErrProviderUnsupportedCurrency, baseInfo.Code)
	}
	validDate, err := ValidateDateStrict(rateDate)
	if err != nil {
		return nil, err
	}

	reqURL := fmt.Sprintf("%s/%s?from=%s", p.baseURL, validDate, baseInfo.Code)
	body, _, err := doBoundedGet(ctx, p.client, reqURL)
	if err != nil {
		return nil, err
	}

	var payload struct {
		Date  string                 `json:"date"`
		Base  string                 `json:"base"`
		Rates map[string]json.Number `json:"rates"`
	}
	if err := decodeJSONWithNumbers(body, &payload); err != nil {
		return nil, fmt.Errorf("decode frankfurter payload: %w", err)
	}

	effectiveDate, err := ValidateDateStrict(payload.Date)
	if err != nil {
		effectiveDate = validDate
	}

	rates := extractSupportedRates(baseInfo.Code, payload.Rates)
	if len(rates) == 0 {
		return nil, fmt.Errorf("no valid supported rates in frankfurter response")
	}

	return &ProviderFetchResult{
		BaseCurrency:  baseInfo.Code,
		EffectiveDate: effectiveDate,
		Rates:         rates,
		Source:        p.source,
	}, nil
}

func doBoundedGet(ctx context.Context, client *http.Client, reqURL string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("build fx request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "SplitWithFriends/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("fx http request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, resp.StatusCode, fmt.Errorf("fx provider returned HTTP %d", resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, maxResponseBodyBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read fx response body: %w", err)
	}
	if len(data) > maxResponseBodyBytes {
		return nil, resp.StatusCode, fmt.Errorf("fx response body exceeded %d bytes", maxResponseBodyBytes)
	}
	return data, resp.StatusCode, nil
}

func decodeJSONWithNumbers(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(dst)
}

func extractSupportedRates(baseCode string, raw map[string]json.Number) map[string]string {
	out := make(map[string]string)
	for code, num := range raw {
		info, ok := domain.LookupCurrency(code)
		if !ok || info.Code == baseCode {
			continue
		}
		rat, err := ParsePositiveRat(num.String())
		if err != nil {
			continue
		}
		out[info.Code] = FormatRateDecimal(rat)
	}
	return out
}
