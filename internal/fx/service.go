package fx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"sync"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const (
	defaultPerFetchTimeout    = 4000 * time.Millisecond
	defaultOverallBudget      = 4500 * time.Millisecond
	defaultFailureCooldown    = 30 * time.Second
	defaultTodayStaleTTL      = 15 * time.Minute
	maxMemCacheEntries        = 4096
	maxFailedFetchEntries     = 1024
	maxConcurrentFetches      = 4
	maxDistinctFetchesPerCall = 24
)

// RateCache abstracts SQLite FX rate persistence (satisfied by *store.Store).
type RateCache interface {
	GetFXRate(ctx context.Context, rateDate, baseCurrency, quoteCurrency string) (*store.FXRateRecord, error)
	GetFXRatesBatch(ctx context.Context, keys []store.FXRateKey) (map[store.FXRateKey]store.FXRateRecord, error)
	GetNearestFXRate(ctx context.Context, targetDate, baseCurrency, quoteCurrency string) (*store.FXRateRecord, error)
	UpsertFXRates(ctx context.Context, records []store.FXRateRecord) error
}

// RateRequest asks for the daily FX rate converting 1 unit of BaseCurrency into QuoteCurrency on RateDate.
type RateRequest struct {
	RateDate      string
	BaseCurrency  string
	QuoteCurrency string
}

// ResolvedRate contains an exact rational FX rate and provenance/staleness metadata.
type ResolvedRate struct {
	BaseCurrency  string
	QuoteCurrency string
	RequestedDate string
	EffectiveDate string
	Rate          *big.Rat
	RateDecimal   string
	Source        string
	IsStale       bool
}

// ServiceOptions configures optional Service behavior (primarily for testing and tuning).
type ServiceOptions struct {
	NowFunc                func() time.Time
	PerFetchTimeout        time.Duration
	OverallBudget          time.Duration
	FailureCooldown        time.Duration // <= 0 uses defaultFailureCooldown unless DisableFailureCooldown is true
	DisableFailureCooldown bool
}

type memCacheKey struct {
	date  string
	base  string
	quote string
}

type memCacheEntry struct {
	rate          *big.Rat
	rateDecimal   string
	effectiveDate string
	source        string
	isStale       bool
	expiresAt     time.Time // zero means immutable historical rate
}

type fetchKey struct {
	date string
	base string
}

type inFlightCall struct {
	done chan struct{}
	err  error
}

// Service resolves historical daily FX rates using an in-memory cache, persistent SQLite cache,
// singleflight-deduplicated external providers, and graceful nearest-cached-date offline fallback.
type Service struct {
	cache           RateCache
	provider        Provider
	nowFunc         func() time.Time
	perFetchTimeout time.Duration
	overallBudget   time.Duration
	failureCooldown time.Duration

	mu            sync.RWMutex
	memCache      map[memCacheKey]memCacheEntry
	failedFetches map[fetchKey]time.Time

	sfMu     sync.Mutex
	inFlight map[fetchKey]*inFlightCall
}

// NewService constructs an FX Service with the given cache and provider.
// Passing a nil provider creates an offline/cache-only Service that never makes outbound HTTP calls.
func NewService(cache RateCache, provider Provider, opts ...ServiceOptions) *Service {
	var opt ServiceOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	nowFn := opt.NowFunc
	if nowFn == nil {
		nowFn = time.Now
	}
	perFetch := opt.PerFetchTimeout
	if perFetch <= 0 {
		perFetch = defaultPerFetchTimeout
	}
	budget := opt.OverallBudget
	if budget <= 0 {
		budget = defaultOverallBudget
	}
	cooldown := defaultFailureCooldown
	if opt.DisableFailureCooldown {
		cooldown = 0
	} else if opt.FailureCooldown > 0 {
		cooldown = opt.FailureCooldown
	}

	return &Service{
		cache:           cache,
		provider:        provider,
		nowFunc:         nowFn,
		perFetchTimeout: perFetch,
		overallBudget:   budget,
		failureCooldown: cooldown,
		memCache:        make(map[memCacheKey]memCacheEntry),
		failedFetches:   make(map[fetchKey]time.Time),
		inFlight:        make(map[fetchKey]*inFlightCall),
	}
}

// NewDefaultService constructs a production FX Service wired with SQLite cache and default HTTP providers.
func NewDefaultService(cache RateCache) *Service {
	return NewService(cache, NewDefaultProvider())
}

// GetRate resolves a single historical FX rate from fromCurrency into toCurrency on rateDate.
func (s *Service) GetRate(ctx context.Context, rateDate, fromCurrency, toCurrency string) (*ResolvedRate, error) {
	fromInfo, ok := domain.LookupCurrency(fromCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, fromCurrency)
	}
	toInfo, ok := domain.LookupCurrency(toCurrency)
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrUnsupportedCurrency, toCurrency)
	}
	if fromInfo.Code == toInfo.Code {
		date, clamped, err := ValidateAndClampDate(rateDate, s.nowFunc())
		if err != nil {
			date = s.nowFunc().UTC().Format("2006-01-02")
		}
		return &ResolvedRate{
			BaseCurrency:  fromInfo.Code,
			QuoteCurrency: toInfo.Code,
			RequestedDate: date,
			EffectiveDate: date,
			Rate:          new(big.Rat).SetInt64(1),
			RateDecimal:   "1",
			Source:        "identity",
			IsStale:       clamped,
		}, nil
	}

	clampedDate, clamped, err := ValidateAndClampDate(rateDate, s.nowFunc())
	if err != nil {
		return nil, err
	}

	// 1. Check in-memory cache.
	if entry, ok := s.getMemCache(clampedDate, fromInfo.Code, toInfo.Code); ok {
		return entryToResolved(fromInfo.Code, toInfo.Code, clampedDate, clamped, entry), nil
	}

	// 2. Check SQLite exact cache.
	if s.cache != nil {
		rec, err := s.cache.GetFXRate(ctx, clampedDate, fromInfo.Code, toInfo.Code)
		if err == nil && rec != nil {
			if resolved, pErr := s.cacheRecordToResolved(rec, clampedDate, clamped, false); pErr == nil {
				return resolved, nil
			}
		}
	}

	// 3. Attempt singleflight live fetch using toCurrency as base (batches all foreign currencies per date).
	if s.provider != nil {
		_ = s.fetchAndCache(ctx, clampedDate, toInfo.Code)
		if entry, ok := s.getMemCache(clampedDate, fromInfo.Code, toInfo.Code); ok {
			return entryToResolved(fromInfo.Code, toInfo.Code, clampedDate, clamped, entry), nil
		}
		if s.cache != nil {
			rec, err := s.cache.GetFXRate(ctx, clampedDate, fromInfo.Code, toInfo.Code)
			if err == nil && rec != nil {
				if resolved, pErr := s.cacheRecordToResolved(rec, clampedDate, clamped, false); pErr == nil {
					return resolved, nil
				}
			}
		}
	}

	// 4. Graceful offline fallback: nearest cached date in SQLite.
	if s.cache != nil {
		near, err := s.cache.GetNearestFXRate(ctx, clampedDate, fromInfo.Code, toInfo.Code)
		if err == nil && near != nil {
			rat, pErr := ParsePositiveRat(near.RateDecimal)
			if pErr == nil {
				return &ResolvedRate{
					BaseCurrency:  fromInfo.Code,
					QuoteCurrency: toInfo.Code,
					RequestedDate: clampedDate,
					EffectiveDate: near.RateDate,
					Rate:          rat,
					RateDecimal:   FormatRateDecimal(rat),
					Source:        near.Source,
					IsStale:       true,
				}, nil
			}
		}
	}

	return nil, ErrRateUnavailable
}

// ResolveRates resolves a batch of historical FX requests efficiently:
//   - Checks memory cache and batches SQLite lookups in one short read transaction.
//   - Deduplicates and fetches missing (date, quoteCurrency) keys concurrently with bounded workers and overall timeout.
//   - Falls back gracefully to nearest cached SQLite date without ever failing the caller.
func (s *Service) ResolveRates(ctx context.Context, requests []RateRequest) map[RateRequest]*ResolvedRate {
	out := make(map[RateRequest]*ResolvedRate, len(requests))
	if len(requests) == 0 {
		return out
	}

	type normalizedReq struct {
		orig        RateRequest
		clampedDate string
		clamped     bool
		fromCode    string
		toCode      string
	}

	now := s.nowFunc()
	seenOrig := make(map[RateRequest]struct{}, len(requests))
	pending := make([]normalizedReq, 0, len(requests))

	for _, raw := range requests {
		if _, dup := seenOrig[raw]; dup {
			continue
		}
		seenOrig[raw] = struct{}{}

		fromInfo, ok1 := domain.LookupCurrency(raw.BaseCurrency)
		toInfo, ok2 := domain.LookupCurrency(raw.QuoteCurrency)
		if !ok1 || !ok2 {
			continue
		}
		if fromInfo.Code == toInfo.Code {
			date, clamped, err := ValidateAndClampDate(raw.RateDate, now)
			if err != nil {
				date = now.UTC().Format("2006-01-02")
			}
			out[raw] = &ResolvedRate{
				BaseCurrency:  fromInfo.Code,
				QuoteCurrency: toInfo.Code,
				RequestedDate: date,
				EffectiveDate: date,
				Rate:          new(big.Rat).SetInt64(1),
				RateDecimal:   "1",
				Source:        "identity",
				IsStale:       clamped,
			}
			continue
		}

		clampedDate, clamped, err := ValidateAndClampDate(raw.RateDate, now)
		if err != nil {
			continue
		}

		// Step 1: Memory cache hit.
		if entry, ok := s.getMemCache(clampedDate, fromInfo.Code, toInfo.Code); ok {
			out[raw] = entryToResolved(fromInfo.Code, toInfo.Code, clampedDate, clamped, entry)
			continue
		}

		pending = append(pending, normalizedReq{
			orig:        raw,
			clampedDate: clampedDate,
			clamped:     clamped,
			fromCode:    fromInfo.Code,
			toCode:      toInfo.Code,
		})
	}

	if len(pending) == 0 {
		return out
	}

	// Step 2: Single batched SQLite read for all memory-cache misses.
	stillMissing := make([]normalizedReq, 0, len(pending))
	if s.cache != nil {
		dbKeys := make([]store.FXRateKey, len(pending))
		for i, req := range pending {
			dbKeys[i] = store.FXRateKey{
				RateDate:      req.clampedDate,
				BaseCurrency:  req.fromCode,
				QuoteCurrency: req.toCode,
			}
		}
		cachedMap, err := s.cache.GetFXRatesBatch(ctx, dbKeys)
		if err != nil {
			slog.Default().Warn("fx batch cache read failed", "error", err)
			cachedMap = nil
		}
		for _, req := range pending {
			k := store.FXRateKey{
				RateDate:      req.clampedDate,
				BaseCurrency:  req.fromCode,
				QuoteCurrency: req.toCode,
			}
			if rec, ok := cachedMap[k]; ok {
				if resolved, pErr := s.cacheRecordToResolved(&rec, req.clampedDate, req.clamped, false); pErr == nil {
					out[req.orig] = resolved
					continue
				}
			}
			stillMissing = append(stillMissing, req)
		}
	} else {
		stillMissing = pending
	}

	if len(stillMissing) == 0 {
		return out
	}

	// Step 3: Deduplicated, bounded concurrent live fetches (never holding DB transactions).
	if s.provider != nil {
		fetchSet := make(map[fetchKey]struct{})
		fetchKeys := make([]fetchKey, 0)
		for _, req := range stillMissing {
			fk := fetchKey{date: req.clampedDate, base: req.toCode}
			if _, exists := fetchSet[fk]; !exists {
				fetchSet[fk] = struct{}{}
				fetchKeys = append(fetchKeys, fk)
			}
		}
		// Sort newest date first so if capped, recent expense dates are prioritized.
		sort.Slice(fetchKeys, func(i, j int) bool {
			if fetchKeys[i].date != fetchKeys[j].date {
				return fetchKeys[i].date > fetchKeys[j].date
			}
			return fetchKeys[i].base < fetchKeys[j].base
		})
		if len(fetchKeys) > maxDistinctFetchesPerCall {
			fetchKeys = fetchKeys[:maxDistinctFetchesPerCall]
		}

		budgetCtx, cancel := context.WithTimeout(ctx, s.overallBudget)
		sem := make(chan struct{}, maxConcurrentFetches)
		var wg sync.WaitGroup
		for _, fk := range fetchKeys {
			if budgetCtx.Err() != nil {
				break
			}
			fk := fk
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-budgetCtx.Done():
					return
				}
				_ = s.fetchAndCache(budgetCtx, fk.date, fk.base)
			}()
		}
		wg.Wait()
		cancel()
	}

	// Step 4: Resolve remaining items from refreshed cache or nearest-date SQLite fallback.
	type pairKey struct {
		from string
		to   string
	}
	nearestMiss := make(map[pairKey]bool)

	for _, req := range stillMissing {
		if s.provider != nil {
			if entry, ok := s.getMemCache(req.clampedDate, req.fromCode, req.toCode); ok {
				out[req.orig] = entryToResolved(req.fromCode, req.toCode, req.clampedDate, req.clamped, entry)
				continue
			}
		}
		if s.cache != nil {
			if s.provider != nil {
				if rec, err := s.cache.GetFXRate(ctx, req.clampedDate, req.fromCode, req.toCode); err == nil && rec != nil {
					if resolved, pErr := s.cacheRecordToResolved(rec, req.clampedDate, req.clamped, false); pErr == nil {
						out[req.orig] = resolved
						continue
					}
				}
			}
			pk := pairKey{from: req.fromCode, to: req.toCode}
			if nearestMiss[pk] {
				continue
			}
			near, err := s.cache.GetNearestFXRate(ctx, req.clampedDate, req.fromCode, req.toCode)
			if err != nil {
				if errors.Is(err, store.ErrFXRateNotFound) {
					nearestMiss[pk] = true
				}
				continue
			}
			if near != nil {
				if rat, pErr := ParsePositiveRat(near.RateDecimal); pErr == nil {
					out[req.orig] = &ResolvedRate{
						BaseCurrency:  req.fromCode,
						QuoteCurrency: req.toCode,
						RequestedDate: req.clampedDate,
						EffectiveDate: near.RateDate,
						Rate:          rat,
						RateDecimal:   FormatRateDecimal(rat),
						Source:        near.Source,
						IsStale:       true,
					}
				}
			}
		}
	}

	return out
}

func (s *Service) fetchAndCache(ctx context.Context, date, baseCurrency string) error {
	fk := fetchKey{date: date, base: baseCurrency}

	// Short circuit during failure cooldown so offline/unhealthy endpoints don't stall repeated requests.
	if s.failureCooldown > 0 {
		s.mu.RLock()
		failedAt, failed := s.failedFetches[fk]
		s.mu.RUnlock()
		if failed && s.nowFunc().Sub(failedAt) < s.failureCooldown {
			return ErrRateUnavailable
		}
	}

	s.sfMu.Lock()
	if existing, ok := s.inFlight[fk]; ok {
		s.sfMu.Unlock()
		select {
		case <-existing.done:
			return existing.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	call := &inFlightCall{done: make(chan struct{})}
	s.inFlight[fk] = call
	s.sfMu.Unlock()

	// Run the detached upstream fetch + cache write in a background goroutine so BOTH the leader
	// and any duplicate waiters promptly honor ctx.Done() / overallBudget while still populating
	// the cache once the bounded upstream request completes.
	go func() {
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.perFetchTimeout)
		res, err := s.provider.FetchRates(fetchCtx, date, baseCurrency)
		cancel()

		if err == nil && res != nil && len(res.Rates) > 0 {
			s.storeFetchedRates(date, res)
			if s.failureCooldown > 0 {
				s.mu.Lock()
				delete(s.failedFetches, fk)
				s.mu.Unlock()
			}
		} else {
			if err == nil {
				err = ErrRateUnavailable
			}
			if !errors.Is(err, context.Canceled) {
				slog.Default().Warn("fx live fetch failed; falling back to cache",
					"rate_date", date,
					"base", baseCurrency,
					"error", err,
				)
			}
			if s.failureCooldown > 0 {
				s.recordFailedFetch(fk)
			}
		}

		s.sfMu.Lock()
		call.err = err
		delete(s.inFlight, fk)
		close(call.done)
		s.sfMu.Unlock()
	}()

	select {
	case <-call.done:
		return call.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) recordFailedFetch(fk fetchKey) {
	now := s.nowFunc()
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.failedFetches) >= maxFailedFetchEntries {
		for k, ts := range s.failedFetches {
			if now.Sub(ts) >= s.failureCooldown {
				delete(s.failedFetches, k)
			}
		}
		if len(s.failedFetches) >= maxFailedFetchEntries {
			var oldestKey fetchKey
			var oldestTime time.Time
			first := true
			for k, ts := range s.failedFetches {
				if first || ts.Before(oldestTime) {
					oldestKey = k
					oldestTime = ts
					first = false
				}
			}
			if !first {
				delete(s.failedFetches, oldestKey)
			}
		}
	}
	s.failedFetches[fk] = now
}

func (s *Service) storeFetchedRates(requestedDate string, res *ProviderFetchResult) {
	now := s.nowFunc().UTC()
	todayUTC := now.Format("2006-01-02")
	effectiveDate := res.EffectiveDate
	if effectiveDate == "" {
		effectiveDate = requestedDate
	}

	// If requesting today's date and upstream fell back to an earlier "latest" snapshot,
	// cache under requestedDate in memory with a short TTL (marked stale) rather than permanently
	// locking today's date in SQLite. For past dates (e.g. weekend fallback), persist under both
	// effectiveDate and requestedDate so historical weekends don't re-hit the network.
	todayFallback := requestedDate == todayUTC && effectiveDate != requestedDate
	persistRequestedDate := requestedDate != effectiveDate && !todayFallback

	dbRecords := make([]store.FXRateRecord, 0, len(res.Rates)*4)
	memEntries := make(map[memCacheKey]memCacheEntry, len(res.Rates)*4)

	addPair := func(dateKey, base, quote string, rat *big.Rat, dec string, stale bool, ttl time.Duration, persist bool) {
		var exp time.Time
		if ttl > 0 {
			exp = now.Add(ttl)
		}
		memEntries[memCacheKey{date: dateKey, base: base, quote: quote}] = memCacheEntry{
			rate:          new(big.Rat).Set(rat),
			rateDecimal:   dec,
			effectiveDate: effectiveDate,
			source:        res.Source,
			isStale:       stale,
			expiresAt:     exp,
		}
		if persist {
			dbRecords = append(dbRecords, store.FXRateRecord{
				RateDate:      dateKey,
				BaseCurrency:  base,
				QuoteCurrency: quote,
				RateDecimal:   dec,
				Source:        res.Source,
				FetchedAt:     now,
			})
		}
	}

	for quoteCode, decStr := range res.Rates {
		rat, err := ParsePositiveRat(decStr)
		if err != nil {
			continue
		}
		normDec := FormatRateDecimal(rat)
		invRat, err := InvertRat(rat)
		if err != nil {
			continue
		}
		invDec := FormatRateDecimal(invRat)

		// Store under effectiveDate (always persisted).
		addPair(effectiveDate, res.BaseCurrency, quoteCode, rat, normDec, false, 0, true)
		addPair(effectiveDate, quoteCode, res.BaseCurrency, invRat, invDec, false, 0, true)

		if persistRequestedDate {
			addPair(requestedDate, res.BaseCurrency, quoteCode, rat, normDec, false, 0, true)
			addPair(requestedDate, quoteCode, res.BaseCurrency, invRat, invDec, false, 0, true)
		} else if todayFallback {
			addPair(requestedDate, res.BaseCurrency, quoteCode, rat, normDec, true, defaultTodayStaleTTL, false)
			addPair(requestedDate, quoteCode, res.BaseCurrency, invRat, invDec, true, defaultTodayStaleTTL, false)
		}
	}

	// Update in-memory cache first.
	s.mu.Lock()
	if len(s.memCache)+len(memEntries) > maxMemCacheEntries {
		// Simple bounded reset to avoid unbounded memory growth.
		s.memCache = make(map[memCacheKey]memCacheEntry, len(memEntries))
	}
	for k, v := range memEntries {
		s.memCache[k] = v
	}
	s.mu.Unlock()

	// Persist to SQLite in a single short write transaction (strictly after HTTP completes).
	if s.cache != nil && len(dbRecords) > 0 {
		writeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.cache.UpsertFXRates(writeCtx, dbRecords); err != nil {
			slog.Default().Warn("failed to persist fx rates to sqlite cache", "count", len(dbRecords), "error", err)
		}
	}
}

func (s *Service) getMemCache(date, base, quote string) (memCacheEntry, bool) {
	key := memCacheKey{date: date, base: base, quote: quote}
	s.mu.RLock()
	entry, ok := s.memCache[key]
	s.mu.RUnlock()
	if !ok {
		return memCacheEntry{}, false
	}
	if !entry.expiresAt.IsZero() && s.nowFunc().UTC().After(entry.expiresAt) {
		s.mu.Lock()
		delete(s.memCache, key)
		s.mu.Unlock()
		return memCacheEntry{}, false
	}
	return entry, true
}

func (s *Service) cacheRecordToResolved(rec *store.FXRateRecord, requestedDate string, clamped, stale bool) (*ResolvedRate, error) {
	rat, err := ParsePositiveRat(rec.RateDecimal)
	if err != nil {
		return nil, err
	}
	normDec := FormatRateDecimal(rat)
	entry := memCacheEntry{
		rate:          new(big.Rat).Set(rat),
		rateDecimal:   normDec,
		effectiveDate: rec.RateDate,
		source:        rec.Source,
		isStale:       stale,
	}
	if !stale {
		s.mu.Lock()
		if len(s.memCache) >= maxMemCacheEntries {
			s.memCache = make(map[memCacheKey]memCacheEntry)
		}
		s.memCache[memCacheKey{date: rec.RateDate, base: rec.BaseCurrency, quote: rec.QuoteCurrency}] = entry
		s.mu.Unlock()
	}
	return entryToResolved(rec.BaseCurrency, rec.QuoteCurrency, requestedDate, clamped, entry), nil
}

func entryToResolved(base, quote, requestedDate string, clamped bool, entry memCacheEntry) *ResolvedRate {
	return &ResolvedRate{
		BaseCurrency:  base,
		QuoteCurrency: quote,
		RequestedDate: requestedDate,
		EffectiveDate: entry.effectiveDate,
		Rate:          new(big.Rat).Set(entry.rate),
		RateDecimal:   entry.rateDecimal,
		Source:        entry.source,
		IsStale:       entry.isStale || clamped,
	}
}
