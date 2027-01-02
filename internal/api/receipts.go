package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const (
	multipartOverheadBytes      = 65536
	defaultUserDailyScanLimit   = 50
	defaultUserDailyUploadLimit = 200
	defaultUserDailyScanWindow  = 24 * time.Hour
	maxUserScanBuckets          = 10000
	orphanReceiptTTL            = 24 * time.Hour
	orphanReceiptPurgeInterval  = 15 * time.Minute
	maxSanitizedLogErrLen       = 240
)

type storedReceiptExtraction struct {
	receipt.ValidatedExtraction
	RawExtraction *receipt.RawExtraction `json:"raw_extraction,omitempty"`
}

func (h *ItemizedHandlers) lockReceiptExtraction(receiptID string) func() {
	h.extractMu.Lock()
	if h.extractLocks == nil {
		h.extractLocks = make(map[string]*receiptExtractLock)
	}
	entry := h.extractLocks[receiptID]
	if entry == nil {
		entry = &receiptExtractLock{}
		h.extractLocks[receiptID] = entry
	}
	entry.refs++
	h.extractMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		h.extractMu.Lock()
		entry.refs--
		if entry.refs == 0 && h.extractLocks[receiptID] == entry {
			delete(h.extractLocks, receiptID)
		}
		h.extractMu.Unlock()
	}
}

var (
	reProviderURL          = regexp.MustCompile(`https?://[^\s"'<>]+`)
	reProviderBearer       = regexp.MustCompile(`(?i)\bbearer\s+[^\s"',;]+`)
	reProviderSecretKey    = regexp.MustCompile(`\b(?:AIza[0-9A-Za-z_-]+|sk-[0-9A-Za-z_-]+)`)
	reProviderQuerySecret  = regexp.MustCompile(`(?i)\b(api[_-]?key|key|token)=[^\s&"']+`)
	reProviderUnavailCode  = regexp.MustCompile(`\bHTTP\s+(?:401|403|404|5[0-9]{2})\b`)
	reProviderRateLimitErr = regexp.MustCompile(`\b(?:HTTP\s+429|status\s+429)\b`)
)

type userScanBucket struct {
	windowStart time.Time
	count       int
}

type userDailyRateLimiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	maxBuckets int
	nowFunc    func() time.Time
	buckets    map[string]*userScanBucket
}

func newUserDailyRateLimiter(limit int, window time.Duration) *userDailyRateLimiter {
	if limit < 1 {
		limit = defaultUserDailyScanLimit
	}
	if window <= 0 {
		window = defaultUserDailyScanWindow
	}
	return &userDailyRateLimiter{
		limit:      limit,
		window:     window,
		maxBuckets: maxUserScanBuckets,
		nowFunc:    time.Now,
		buckets:    make(map[string]*userScanBucket),
	}
}

func (l *userDailyRateLimiter) allow(userID string) (bool, time.Duration) {
	now := l.nowFunc()

	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) >= l.maxBuckets {
		for uid, b := range l.buckets {
			if now.Sub(b.windowStart) >= l.window {
				delete(l.buckets, uid)
			}
		}
		if len(l.buckets) >= l.maxBuckets {
			var oldestUID string
			var oldestTime time.Time
			first := true
			for uid, b := range l.buckets {
				if first || b.windowStart.Before(oldestTime) {
					oldestUID = uid
					oldestTime = b.windowStart
					first = false
				}
			}
			if !first {
				delete(l.buckets, oldestUID)
			}
		}
	}

	b, ok := l.buckets[userID]
	if !ok || now.Sub(b.windowStart) >= l.window {
		l.buckets[userID] = &userScanBucket{
			windowStart: now,
			count:       1,
		}
		return true, 0
	}

	if b.count >= l.limit {
		retryAfter := l.window - now.Sub(b.windowStart)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, retryAfter
	}

	b.count++
	return true, 0
}

func sanitizeProviderErrorForLog(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	s = reProviderURL.ReplaceAllString(s, "[redacted-url]")
	s = reProviderBearer.ReplaceAllString(s, "Bearer [redacted]")
	s = reProviderSecretKey.ReplaceAllString(s, "[redacted-key]")
	s = reProviderQuerySecret.ReplaceAllString(s, "$1=[redacted]")
	s = strings.TrimSpace(s)
	if len(s) > maxSanitizedLogErrLen {
		s = s[:maxSanitizedLogErrLen] + "..."
	}
	return s
}

func classifyReceiptScanClientMessage(err error) string {
	if err == nil {
		return "Receipt extraction provider failed to process image"
	}
	msg := err.Error()
	if reProviderRateLimitErr.MatchString(msg) {
		return "Receipt scanning rate limit reached — please try again shortly"
	}
	if errors.Is(err, context.DeadlineExceeded) || reProviderUnavailCode.MatchString(msg) {
		return "Receipt scanning is temporarily unavailable — enter items manually or try again"
	}
	return "Receipt extraction provider failed to process image"
}

func (h *ItemizedHandlers) maybePurgeOrphanedReceipts(ctx context.Context) {
	now := time.Now().Unix()
	last := h.lastOrphanPurgeUnix.Load()
	if last != 0 && now-last < int64(orphanReceiptPurgeInterval.Seconds()) {
		return
	}
	if !h.lastOrphanPurgeUnix.CompareAndSwap(last, now) {
		return
	}
	purgeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if purged, err := h.store.PurgeOrphanedReceipts(purgeCtx, orphanReceiptTTL); err != nil {
		slog.Default().Warn("failed to purge orphaned receipts", "error", err)
	} else if purged > 0 {
		slog.Default().Info("purged orphaned receipts", "count", purged)
	}
}

func (h *ItemizedHandlers) registerReceiptRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/receipts", RequireAuth(auth.ScopeWriteExpenses, h.UploadReceipt))
	mux.HandleFunc("POST /api/v1/receipts/scan", RequireAuth(auth.ScopeWriteExpenses, h.ScanReceipt))
	mux.HandleFunc("POST /api/v1/receipts/{receiptId}/extract", RequireAuth(auth.ScopeWriteExpenses, h.ExtractReceipt))
	mux.HandleFunc("GET /api/v1/receipts/{receiptId}", RequireAuth(auth.ScopeReadGroups, h.GetReceiptImage))
	mux.HandleFunc("GET /api/v1/receipts/{receiptId}/image", RequireAuth(auth.ScopeReadGroups, h.GetReceiptImage))
	mux.HandleFunc("POST /api/v1/receipts/create-expense", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.CreateReceiptFirstExpense)))
}

// readUploadedImage parses a multipart/form-data request containing an "image" file field
// and enforces maxUploadBytes before returning the raw bytes.
func readUploadedImage(w http.ResponseWriter, r *http.Request, maxUploadBytes int64) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+multipartOverheadBytes)

	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed upload size", map[string]any{
				"max_upload_bytes": maxUploadBytes,
			})
			return nil, false
		}
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Request must be multipart/form-data containing an image file", nil)
		return nil, false
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}

	file, _, err := r.FormFile("image")
	if err != nil {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "image file field is required", map[string]any{"field": "image"})
		return nil, false
	}
	defer file.Close()

	imageBytes, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed upload size", map[string]any{
				"max_upload_bytes": maxUploadBytes,
			})
			return nil, false
		}
		WriteError(w, http.StatusBadRequest, "INVALID_IMAGE", "Failed to read uploaded image", nil)
		return nil, false
	}
	if int64(len(imageBytes)) > maxUploadBytes {
		WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed upload size", map[string]any{
			"max_upload_bytes": maxUploadBytes,
		})
		return nil, false
	}
	return imageBytes, true
}

type rescanReceiptRequest struct {
	GroupID  string `json:"group_id"`
	Currency string `json:"currency"`
}

func (h *ItemizedHandlers) resolveScanGroupContext(w http.ResponseWriter, r *http.Request, p *Principal, rawGroupID, rawCurrency string) (*string, string, bool) {
	groupID := strings.TrimSpace(rawGroupID)
	fallbackCurrency := strings.ToUpper(strings.TrimSpace(rawCurrency))

	if groupID == "" {
		return nil, fallbackCurrency, true
	}

	if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
		return nil, "", false
	}
	group, err := h.store.LoadGroupSummary(r.Context(), groupID)
	if err != nil {
		if errors.Is(err, store.ErrExpenseGroupNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
			return nil, "", false
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group", nil)
		return nil, "", false
	}
	gid := group.ID
	if fallbackCurrency == "" {
		fallbackCurrency = group.DefaultCurrency
	}
	return &gid, fallbackCurrency, true
}

func (h *ItemizedHandlers) chargeScanQuotas(w http.ResponseWriter, userID string) bool {
	if h.scanUserLimiter != nil {
		if allowed, retryAfter := h.scanUserLimiter.allow(userID); !allowed {
			writeRateLimited(w, retryAfter)
			return false
		}
	}
	if h.scanGlobalLimiter != nil {
		if allowed, retryAfter := h.scanGlobalLimiter.allow("global"); !allowed {
			writeRateLimited(w, retryAfter)
			return false
		}
	}
	return true
}

func (h *ItemizedHandlers) writeReceiptScanError(w http.ResponseWriter, err error, maxUploadBytes int64) {
	switch {
	case errors.Is(err, receipt.ErrUnavailable):
		WriteError(w, http.StatusServiceUnavailable, "RECEIPT_SCAN_UNAVAILABLE", "Receipt scanning is not configured on this server", nil)
	case errors.Is(err, receipt.ErrImageTooLarge):
		WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed upload size", map[string]any{
			"max_upload_bytes": maxUploadBytes,
		})
	case errors.Is(err, receipt.ErrInvalidImage):
		WriteError(w, http.StatusBadRequest, "INVALID_IMAGE", "Uploaded file must be a valid JPEG, PNG, or WebP image", nil)
	case errors.Is(err, receipt.ErrProviderFailed), errors.Is(err, receipt.ErrInvalidExtraction):
		slog.Default().Warn("receipt scan failed", "provider", h.receiptSvc.ProviderName(), "error", sanitizeProviderErrorForLog(err))
		WriteError(w, http.StatusBadGateway, "RECEIPT_SCAN_FAILED", classifyReceiptScanClientMessage(err), map[string]any{
			"provider": h.receiptSvc.ProviderName(),
		})
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to scan receipt", nil)
	}
}

type uploadReceiptResponse struct {
	ReceiptID string `json:"receipt_id"`
	ImageURL  string `json:"image_url"`
}

type scanReceiptResponse struct {
	ReceiptID     string                       `json:"receipt_id"`
	ImageURL      string                       `json:"image_url"`
	Provider      string                       `json:"provider"`
	Extraction    *receipt.ValidatedExtraction `json:"extraction"`
	Discrepancies []receipt.Discrepancy        `json:"discrepancies"`
}

type createReceiptFirstExpenseRequest struct {
	GroupID            string             `json:"group_id"`
	GroupName          string             `json:"group_name"`
	InitialMembers     []string           `json:"initial_members"`
	InitialMemberNames []string           `json:"initial_member_names"`
	Title              string             `json:"title"`
	ExpenseDate        string             `json:"expense_date"`
	Currency           string             `json:"currency"`
	PaidCurrency       string             `json:"paid_currency"`
	SettleCurrency     string             `json:"settle_currency"`
	PaidByMemberID     string             `json:"paid_by_member_id"`
	ReceiptID          *string            `json:"receipt_id"`
	TaxMinor           int64              `json:"tax_minor"`
	TipMinor           int64              `json:"tip_minor"`
	FeeMinor           int64              `json:"fee_minor"`
	DiscountMinor      int64              `json:"discount_minor"`
	Items              []itemInputRequest `json:"items"`
	CreateShareToken   bool               `json:"create_share_token"`
}

type createReceiptFirstExpenseResponse struct {
	Group        groupDTO               `json:"group"`
	CreatedGroup bool                   `json:"created_group"`
	Members      []groupMemberDTO       `json:"members"`
	Detail       itemizedDetailResponse `json:"detail"`
	ShareToken   string                 `json:"share_token,omitempty"`
	SharePath    string                 `json:"share_path,omitempty"`
	ShareURL     string                 `json:"share_url,omitempty"`
}

// UploadReceipt handles POST /api/v1/receipts.
// Validates and persists a receipt image blob without running AI extraction or charging AI scan quotas.
func (h *ItemizedHandlers) UploadReceipt(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	maxUploadBytes := h.receiptSvc.MaxUploadBytes()
	imageBytes, ok := readUploadedImage(w, r, maxUploadBytes)
	if !ok {
		return
	}

	contentType, err := h.receiptSvc.ValidateImage(imageBytes)
	if err != nil {
		h.writeReceiptScanError(w, err, maxUploadBytes)
		return
	}

	if h.uploadUserLimiter != nil {
		if allowed, retryAfter := h.uploadUserLimiter.allow(p.User.ID); !allowed {
			writeRateLimited(w, retryAfter)
			return
		}
	}

	imageBytes = receipt.StripImageMetadata(imageBytes, contentType)

	saved, err := h.store.SaveReceipt(r.Context(), &domain.ExpenseReceipt{
		ExpenseID:      nil,
		GroupID:        nil,
		UploadedBy:     p.User.ID,
		ContentType:    contentType,
		ImageData:      imageBytes,
		ExtractionJSON: nil,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrReceiptTooLarge):
			WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed size", nil)
		case errors.Is(err, store.ErrTooManyPendingReceipts):
			WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many unattached receipt uploads — attach or wait for older uploads to expire", nil)
		default:
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to persist receipt", nil)
		}
		return
	}

	h.maybePurgeOrphanedReceipts(r.Context())

	WriteJSON(w, http.StatusCreated, uploadReceiptResponse{
		ReceiptID: saved.ID,
		ImageURL:  "/api/v1/receipts/" + saved.ID + "/image",
	})
}

// ExtractReceipt handles POST /api/v1/receipts/{receiptId}/extract.
// Runs on-demand multimodal AI extraction against a stored receipt image, serving any cached
// extraction without calling the AI provider or charging AI scan quotas.
func (h *ItemizedHandlers) ExtractReceipt(w http.ResponseWriter, r *http.Request) {
	receiptID := strings.TrimSpace(r.PathValue("receiptId"))
	p := PrincipalFromContext(r.Context())

	var req rescanReceiptRequest
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		writeDecodeError(w, err)
		return
	}

	rcp, err := h.store.GetReceipt(r.Context(), receiptID)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load receipt", nil)
		return
	}

	var attachedGroupID string
	if rcp.ExpenseID == nil || strings.TrimSpace(*rcp.ExpenseID) == "" {
		if rcp.UploadedBy != p.User.ID {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have access to this receipt", nil)
			return
		}
	} else {
		exp, expErr := h.store.GetExpense(r.Context(), *rcp.ExpenseID, true)
		if expErr != nil {
			if errors.Is(expErr, store.ErrExpenseNotFound) {
				WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense", nil)
			return
		}
		if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, exp.GroupID, p.User.ID); !ok {
			return
		}
		if exp.DeletedAt != nil {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		attachedGroupID = exp.GroupID
	}

	rawGroupID := strings.TrimSpace(req.GroupID)
	if rawGroupID == "" && attachedGroupID != "" {
		rawGroupID = attachedGroupID
	}
	_, fallbackCurrency, ok := h.resolveScanGroupContext(w, r, p, rawGroupID, req.Currency)
	if !ok {
		return
	}

	// Serialize extraction per receipt so concurrent requests do not double-charge quota or call AI twice.
	unlock := h.lockReceiptExtraction(rcp.ID)
	defer unlock()

	// Re-read receipt metadata under the per-receipt lock in case a concurrent extract just finished.
	rcp, err = h.store.GetReceipt(r.Context(), rcp.ID)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load receipt", nil)
		return
	}

	if rcp.ExtractionJSON != nil && strings.TrimSpace(*rcp.ExtractionJSON) != "" {
		var cached storedReceiptExtraction
		if err := json.Unmarshal([]byte(*rcp.ExtractionJSON), &cached); err == nil {
			var result *receipt.ValidatedExtraction
			if cached.RawExtraction != nil {
				result = receipt.ValidateAndReconcile(cached.RawExtraction, cached.Provider, fallbackCurrency)
			} else {
				v := cached.ValidatedExtraction
				result = &v
			}
			discrepancies := result.Discrepancies
			if discrepancies == nil {
				discrepancies = []receipt.Discrepancy{}
			}
			WriteJSON(w, http.StatusOK, scanReceiptResponse{
				ReceiptID:     rcp.ID,
				ImageURL:      "/api/v1/receipts/" + rcp.ID + "/image",
				Provider:      result.Provider,
				Extraction:    result,
				Discrepancies: discrepancies,
			})
			return
		}
	}

	maxUploadBytes := h.receiptSvc.MaxUploadBytes()
	if !h.receiptSvc.IsConfigured() {
		h.writeReceiptScanError(w, receipt.ErrUnavailable, maxUploadBytes)
		return
	}

	if !h.chargeScanQuotas(w, p.User.ID) {
		return
	}

	imageBytes, _, err := h.store.GetReceiptImage(r.Context(), rcp.ID)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load receipt image", nil)
		return
	}

	_, rawExtraction, validated, err := h.receiptSvc.ScanWithRaw(r.Context(), imageBytes, fallbackCurrency)
	if err != nil {
		h.writeReceiptScanError(w, err, maxUploadBytes)
		return
	}

	extractionBytes, err := json.Marshal(storedReceiptExtraction{
		ValidatedExtraction: *validated,
		RawExtraction:       rawExtraction,
	})
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to serialize receipt extraction", nil)
		return
	}
	if err := h.store.UpdateReceiptExtraction(r.Context(), rcp.ID, string(extractionBytes)); err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to persist receipt extraction", nil)
		return
	}

	discrepancies := validated.Discrepancies
	if discrepancies == nil {
		discrepancies = []receipt.Discrepancy{}
	}

	WriteJSON(w, http.StatusOK, scanReceiptResponse{
		ReceiptID:     rcp.ID,
		ImageURL:      "/api/v1/receipts/" + rcp.ID + "/image",
		Provider:      validated.Provider,
		Extraction:    validated,
		Discrepancies: discrepancies,
	})
}

// ScanReceipt handles POST /api/v1/receipts/scan.
func (h *ItemizedHandlers) ScanReceipt(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	maxUploadBytes := h.receiptSvc.MaxUploadBytes()
	imageBytes, ok := readUploadedImage(w, r, maxUploadBytes)
	if !ok {
		return
	}

	groupIDPtr, fallbackCurrency, ok := h.resolveScanGroupContext(w, r, p, r.FormValue("group_id"), r.FormValue("currency"))
	if !ok {
		return
	}

	// Validate image and strip EXIF/XMP/GPS metadata before checking quotas or calling the AI provider.
	contentType, err := receipt.ValidateImage(imageBytes, maxUploadBytes)
	if err != nil {
		h.writeReceiptScanError(w, err, maxUploadBytes)
		return
	}
	imageBytes = receipt.StripImageMetadata(imageBytes, contentType)

	// Check pending-receipt capacity before charging AI scan quotas.
	if err := h.store.CheckPendingReceiptCapacity(r.Context(), p.User.ID); err != nil {
		if errors.Is(err, store.ErrTooManyPendingReceipts) {
			WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many unattached receipt uploads — attach or wait for older uploads to expire", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify receipt upload capacity", nil)
		return
	}

	// Charge per-user and global scan quotas only after upload validation, group auth, and capacity checks succeed.
	if !h.chargeScanQuotas(w, p.User.ID) {
		return
	}

	contentType, rawExtraction, validated, err := h.receiptSvc.ScanWithRaw(r.Context(), imageBytes, fallbackCurrency)
	if err != nil {
		h.writeReceiptScanError(w, err, maxUploadBytes)
		return
	}

	extractionBytes, err := json.Marshal(storedReceiptExtraction{
		ValidatedExtraction: *validated,
		RawExtraction:       rawExtraction,
	})
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to serialize receipt extraction", nil)
		return
	}
	extractionJSON := string(extractionBytes)

	saved, err := h.store.SaveReceipt(r.Context(), &domain.ExpenseReceipt{
		GroupID:        groupIDPtr,
		UploadedBy:     p.User.ID,
		ContentType:    contentType,
		ImageData:      imageBytes,
		ExtractionJSON: &extractionJSON,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrReceiptTooLarge):
			WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed size", nil)
		case errors.Is(err, store.ErrTooManyPendingReceipts):
			WriteError(w, http.StatusTooManyRequests, "RATE_LIMITED", "Too many unattached receipt uploads — attach or wait for older uploads to expire", nil)
		default:
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to persist receipt", nil)
		}
		return
	}

	h.maybePurgeOrphanedReceipts(r.Context())

	discrepancies := validated.Discrepancies
	if discrepancies == nil {
		discrepancies = []receipt.Discrepancy{}
	}

	WriteJSON(w, http.StatusOK, scanReceiptResponse{
		ReceiptID:     saved.ID,
		ImageURL:      "/api/v1/receipts/" + saved.ID + "/image",
		Provider:      validated.Provider,
		Extraction:    validated,
		Discrepancies: discrepancies,
	})
}

// GetReceiptImage handles GET /api/v1/receipts/{receiptId} and GET /api/v1/receipts/{receiptId}/image.
// Authorizes strictly via CanUserAccessExpense when attached to an expense (blocking removed members
// and soft-deleted expenses even for the original uploader), and strictly via uploader ownership when unattached.
func (h *ItemizedHandlers) GetReceiptImage(w http.ResponseWriter, r *http.Request) {
	receiptID := strings.TrimSpace(r.PathValue("receiptId"))
	p := PrincipalFromContext(r.Context())

	rcp, err := h.store.GetReceipt(r.Context(), receiptID)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load receipt", nil)
		return
	}

	var allowed bool
	if rcp.ExpenseID != nil && strings.TrimSpace(*rcp.ExpenseID) != "" {
		_, _, accessErr := h.store.CanUserAccessExpense(r.Context(), *rcp.ExpenseID, p.User.ID)
		if accessErr == nil {
			allowed = true
		} else if !errors.Is(accessErr, store.ErrForbidden) && !errors.Is(accessErr, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to authorize receipt access", nil)
			return
		}
	} else {
		allowed = rcp.UploadedBy == p.User.ID
	}
	if !allowed {
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have access to this receipt", nil)
		return
	}

	data, contentType, err := h.store.GetReceiptImage(r.Context(), receiptID)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load receipt image", nil)
		return
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// CreateReceiptFirstExpense handles POST /api/v1/receipts/create-expense.
func (h *ItemizedHandlers) CreateReceiptFirstExpense(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	var req createReceiptFirstExpenseRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	groupID := strings.TrimSpace(req.GroupID)
	createdGroup := groupID == ""
	if createdGroup {
		if !p.HasScope(auth.ScopeManageGroups) {
			WriteError(
				w,
				http.StatusForbidden,
				"INSUFFICIENT_SCOPE",
				"API token lacks required scope",
				map[string]any{"required_scope": auth.ScopeManageGroups},
			)
			return
		}
	}
	// A share link lets people join the group, so minting one needs manage:invites too.
	if req.CreateShareToken && !p.HasScope(auth.ScopeManageInvites) {
		WriteError(
			w,
			http.StatusForbidden,
			"INSUFFICIENT_SCOPE",
			"API token lacks required scope",
			map[string]any{"required_scope": auth.ScopeManageInvites},
		)
		return
	}
	if !createdGroup {
		if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
			return
		}
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "title is required", map[string]any{"field": "title"})
		return
	}

	groupName := strings.TrimSpace(req.GroupName)
	if createdGroup && groupName == "" {
		groupName = title
		if groupName == "" {
			groupName = "Receipt Split"
		}
	}

	currency := strings.ToUpper(strings.TrimSpace(req.SettleCurrency))
	if currency == "" {
		currency = strings.ToUpper(strings.TrimSpace(req.PaidCurrency))
	}
	if currency == "" {
		currency = strings.ToUpper(strings.TrimSpace(req.Currency))
	}
	if currency != "" && !domain.IsValidCurrency(currency) {
		WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", "Unsupported currency", map[string]any{"field": "currency", "currency": currency})
		return
	}

	expenseDate := strings.TrimSpace(req.ExpenseDate)
	if expenseDate != "" && !isValidExpenseDate(expenseDate) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense_date must be formatted as YYYY-MM-DD", map[string]any{"field": "expense_date"})
		return
	}

	initialMembers := req.InitialMembers
	if len(initialMembers) == 0 && len(req.InitialMemberNames) > 0 {
		initialMembers = req.InitialMemberNames
	}

	auditCtx := withAuditActor(r.Context(), p, "", p.User.Name)
	res, err := h.store.CreateReceiptFirstExpense(auditCtx, store.CreateReceiptFirstExpenseInput{
		GroupID:            groupID,
		GroupName:          groupName,
		UserID:             p.User.ID,
		UserName:           p.User.Name,
		InitialMemberNames: initialMembers,
		Title:              title,
		Currency:           currency,
		PaidByMemberID:     strings.TrimSpace(req.PaidByMemberID),
		ExpenseDate:        expenseDate,
		TaxMinor:           req.TaxMinor,
		TipMinor:           req.TipMinor,
		FeeMinor:           req.FeeMinor,
		DiscountMinor:      req.DiscountMinor,
		Items:              toStoreExpenseItemInputs(req.Items),
		ReceiptID:          req.ReceiptID,
		CreateShareToken:   req.CreateShareToken,
	})
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	groupResp, err := buildGroupDTO(r.Context(), h.store, *res.Group, p.User.ID)
	if err != nil {
		// Commit already succeeded; fall back so idempotent retries never duplicate the expense or group.
		lastActivityAt := res.Group.CreatedAt
		if res.Detail != nil && res.Detail.Expense != nil && !res.Detail.Expense.CreatedAt.IsZero() {
			lastActivityAt = res.Detail.Expense.CreatedAt
		}
		groupResp = toGroupDTO(*res.Group, res.Members, map[string]int64{}, domain.GroupStatusActive, lastActivityAt)
	}

	var viewerMemberID *string
	for _, m := range groupResp.Members {
		if m.UserID != nil && *m.UserID == p.User.ID {
			id := m.ID
			viewerMemberID = &id
			break
		}
	}

	detailResp := buildItemizedDetailResponse(res.Detail, viewerMemberID, true)

	var sharePath, shareURL string
	if res.ShareToken != "" {
		sharePath = "/e/" + res.ShareToken
		shareURL = h.buildSharedExpenseURL(r, res.ShareToken)
	}

	WriteJSON(w, http.StatusCreated, createReceiptFirstExpenseResponse{
		Group:        groupResp,
		CreatedGroup: createdGroup,
		Members:      groupResp.Members,
		Detail:       detailResp,
		ShareToken:   res.ShareToken,
		SharePath:    sharePath,
		ShareURL:     shareURL,
	})
}
