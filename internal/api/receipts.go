package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

const (
	defaultShareLinkExpiresInHours = 336 // 14 days
	multipartOverheadBytes         = 65536
)

func (h *ItemizedHandlers) registerReceiptRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/receipts/scan", RequireAuth(auth.ScopeWriteExpenses, h.ScanReceipt))
	mux.HandleFunc("GET /api/v1/receipts/{receiptId}/image", RequireAuth(auth.ScopeReadGroups, h.GetReceiptImage))
	mux.HandleFunc("POST /api/v1/receipts/create-expense", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.CreateReceiptFirstExpense)))
}

type scanReceiptResponse struct {
	ReceiptID     string                       `json:"receipt_id"`
	ImageURL      string                       `json:"image_url"`
	Provider      string                       `json:"provider"`
	Extraction    *receipt.ValidatedExtraction `json:"extraction"`
	Discrepancies []receipt.Discrepancy        `json:"discrepancies"`
}

type createReceiptFirstExpenseRequest struct {
	GroupID                 string             `json:"group_id"`
	GroupName               string             `json:"group_name"`
	InitialMembers          []string           `json:"initial_members"`
	InitialMemberNames      []string           `json:"initial_member_names"`
	Title                   string             `json:"title"`
	ExpenseDate             string             `json:"expense_date"`
	Currency                string             `json:"currency"`
	PaidCurrency            string             `json:"paid_currency"`
	SettleCurrency          string             `json:"settle_currency"`
	PaidByMemberID          string             `json:"paid_by_member_id"`
	ReceiptID               *string            `json:"receipt_id"`
	ExtraChargeMode         string             `json:"extra_charge_mode"`
	TaxMinor                int64              `json:"tax_minor"`
	TipMinor                int64              `json:"tip_minor"`
	FeeMinor                int64              `json:"fee_minor"`
	DiscountMinor           int64              `json:"discount_minor"`
	Items                   []itemInputRequest `json:"items"`
	Finalize                bool               `json:"finalize"`
	CreateShareLink         bool               `json:"create_share_link"`
	ShareLinkExpiresInHours *int               `json:"share_link_expires_in_hours"`
}

type createReceiptFirstExpenseResponse struct {
	Group        groupDTO               `json:"group"`
	CreatedGroup bool                   `json:"created_group"`
	Expense      expenseResponse        `json:"expense"`
	Itemization  itemizedDetailResponse `json:"itemization"`
	ShareLink    *shareLinkDTO          `json:"share_link,omitempty"`
}

// ScanReceipt handles POST /api/v1/receipts/scan.
func (h *ItemizedHandlers) ScanReceipt(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	maxUploadBytes := h.receiptSvc.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+multipartOverheadBytes)

	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed upload size", map[string]any{
				"max_upload_bytes": maxUploadBytes,
			})
			return
		}
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Request must be multipart/form-data containing an image file", nil)
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}

	file, _, err := r.FormFile("image")
	if err != nil {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "image file field is required", map[string]any{"field": "image"})
		return
	}
	defer file.Close()

	imageBytes, err := io.ReadAll(io.LimitReader(file, maxUploadBytes+1))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed upload size", map[string]any{
				"max_upload_bytes": maxUploadBytes,
			})
			return
		}
		WriteError(w, http.StatusBadRequest, "INVALID_IMAGE", "Failed to read uploaded image", nil)
		return
	}
	if int64(len(imageBytes)) > maxUploadBytes {
		WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed upload size", map[string]any{
			"max_upload_bytes": maxUploadBytes,
		})
		return
	}

	groupID := strings.TrimSpace(r.FormValue("group_id"))
	fallbackCurrency := strings.ToUpper(strings.TrimSpace(r.FormValue("currency")))

	var groupIDPtr *string
	if groupID != "" {
		if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
			return
		}
		group, err := h.store.LoadGroupSummary(r.Context(), groupID)
		if err != nil {
			if errors.Is(err, store.ErrExpenseGroupNotFound) {
				WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group", nil)
			return
		}
		gid := group.ID
		groupIDPtr = &gid
		if fallbackCurrency == "" {
			fallbackCurrency = group.DefaultCurrency
		}
	}

	contentType, validated, err := h.receiptSvc.Scan(r.Context(), imageBytes, fallbackCurrency)
	if err != nil {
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
			WriteError(w, http.StatusBadGateway, "RECEIPT_SCAN_FAILED", "Receipt extraction provider failed to process image", nil)
		default:
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to scan receipt", nil)
		}
		return
	}

	extractionBytes, err := json.Marshal(validated)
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
		if errors.Is(err, store.ErrReceiptTooLarge) {
			WriteError(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Receipt image exceeds maximum allowed size", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to persist receipt", nil)
		return
	}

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

// GetReceiptImage handles GET /api/v1/receipts/{receiptId}/image.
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

	allowed := rcp.UploadedBy == p.User.ID
	if !allowed && rcp.ExpenseID != nil && strings.TrimSpace(*rcp.ExpenseID) != "" {
		_, _, granted, grantErr := h.store.HasExpenseShareGrant(r.Context(), *rcp.ExpenseID, p.User.ID)
		if grantErr != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to authorize receipt access", nil)
			return
		}
		allowed = granted
	}
	if !allowed && rcp.GroupID != nil && strings.TrimSpace(*rcp.GroupID) != "" {
		if _, memErr := h.store.LookupMemberIDByUser(r.Context(), *rcp.GroupID, p.User.ID); memErr == nil {
			allowed = true
		} else if !errors.Is(memErr, sql.ErrNoRows) {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to authorize receipt access", nil)
			return
		}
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
	w.Header().Set("Cache-Control", "private, max-age=3600")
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

	title := strings.TrimSpace(req.Title)
	if title == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "title is required", map[string]any{"field": "title"})
		return
	}

	groupID := strings.TrimSpace(req.GroupID)
	createdGroup := groupID == ""
	if !createdGroup {
		if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
			return
		}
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

	extraMode, err := parseExtraChargeMode(req.ExtraChargeMode)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "extra_charge_mode"})
		return
	}

	var shareLinkExpiresAt *time.Time
	if req.CreateShareLink {
		hours := defaultShareLinkExpiresInHours
		if req.ShareLinkExpiresInHours != nil {
			if *req.ShareLinkExpiresInHours < 0 {
				WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "share_link_expires_in_hours must be >= 0", map[string]any{"field": "share_link_expires_in_hours"})
				return
			}
			hours = *req.ShareLinkExpiresInHours
		}
		if hours > 0 {
			exp := time.Now().UTC().Truncate(time.Second).Add(time.Duration(hours) * time.Hour)
			shareLinkExpiresAt = &exp
		}
	}

	initialMembers := req.InitialMembers
	if len(initialMembers) == 0 && len(req.InitialMemberNames) > 0 {
		initialMembers = req.InitialMemberNames
	}

	res, err := h.store.CreateReceiptFirstExpense(r.Context(), store.CreateReceiptFirstExpenseInput{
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
		ExtraChargeMode:    extraMode,
		Items:              toStoreExpenseItemInputs(req.Items),
		ReceiptID:          req.ReceiptID,
		Finalize:           req.Finalize,
		CreateShareLink:    req.CreateShareLink,
		ShareLinkExpiresAt: shareLinkExpiresAt,
	})
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	groupMembers, err := h.store.ListGroupMembers(r.Context(), res.Group.ID)
	if err != nil {
		groupMembers = res.Members
	}
	spend, err := h.store.GetTotalSpendByCurrency(r.Context(), res.Group.ID)
	if err != nil {
		spend = map[string]int64{}
	}

	detailResp, err := h.buildItemizedDetailResponse(r.Context(), res.Detail, res.Members)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}

	var shareLinkResp *shareLinkDTO
	if res.ShareLink != nil {
		dto := h.buildShareLinkDTO(r, *res.ShareLink)
		shareLinkResp = &dto
	}

	WriteJSON(w, http.StatusCreated, createReceiptFirstExpenseResponse{
		Group:        toGroupDTO(*res.Group, groupMembers, spend),
		CreatedGroup: createdGroup,
		Expense:      detailResp.Expense,
		Itemization:  detailResp,
		ShareLink:    shareLinkResp,
	})
}
