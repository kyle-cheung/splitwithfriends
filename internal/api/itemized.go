package api

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

// ItemizedHandlers serves v2 live itemized expense, receipt scanning, and shared expense endpoints.
type ItemizedHandlers struct {
	store               *store.Store
	cfg                 config.Config
	receiptSvc          *receipt.Service
	handoffs            *handoffStore
	scanUserLimiter     *userDailyRateLimiter
	scanGlobalLimiter   *userDailyRateLimiter
	uploadUserLimiter   *userDailyRateLimiter
	extractMu           sync.Mutex
	extractLocks        map[string]*receiptExtractLock
	lastOrphanPurgeUnix atomic.Int64
}

type receiptExtractLock struct {
	mu   sync.Mutex
	refs int
}

const expenseClaimsPattern = "PUT /api/v1/expenses/{id}/claims"

// NewItemizedHandlers constructs an ItemizedHandlers instance.
func NewItemizedHandlers(st *store.Store, cfg config.Config, receiptSvc *receipt.Service) *ItemizedHandlers {
	if receiptSvc == nil {
		receiptSvc = receipt.NewService(nil, cfg.ReceiptMaxUploadBytes)
	}
	userDailyLimit := cfg.ReceiptUserDailyLimit
	if userDailyLimit < 1 {
		userDailyLimit = defaultUserDailyScanLimit
	}
	uploadDailyLimit := defaultUserDailyUploadLimit
	if userDailyLimit > uploadDailyLimit {
		uploadDailyLimit = userDailyLimit
	}
	var globalLimiter *userDailyRateLimiter
	if cfg.ReceiptGlobalDailyLimit > 0 {
		globalLimiter = newUserDailyRateLimiter(cfg.ReceiptGlobalDailyLimit, defaultUserDailyScanWindow)
	}
	return &ItemizedHandlers{
		store:             st,
		cfg:               cfg,
		receiptSvc:        receiptSvc,
		handoffs:          newHandoffStore(),
		scanUserLimiter:   newUserDailyRateLimiter(userDailyLimit, defaultUserDailyScanWindow),
		scanGlobalLimiter: globalLimiter,
		uploadUserLimiter: newUserDailyRateLimiter(uploadDailyLimit, defaultUserDailyScanWindow),
		extractLocks:      make(map[string]*receiptExtractLock),
	}
}

// RegisterRoutes registers all v2 itemized, receipt scanning, and shared expense routes.
func (h *ItemizedHandlers) RegisterRoutes(mux *http.ServeMux) {
	// Live itemized expense management
	mux.HandleFunc("POST /api/v1/groups/{id}/expenses/itemized", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.CreateItemizedExpense)))
	mux.HandleFunc("GET /api/v1/expenses/{id}/itemized", RequireAuth(auth.ScopeReadGroups, h.GetItemizedExpense))
	mux.HandleFunc("PATCH /api/v1/expenses/{id}/itemized", RequireAuth(auth.ScopeWriteExpenses, h.UpdateItemizedExpense))
	mux.HandleFunc("POST /api/v1/expenses/{id}/items", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.AddItem)))
	mux.HandleFunc("PATCH /api/v1/expenses/{id}/items/{itemId}", RequireAuth(auth.ScopeWriteExpenses, h.UpdateItem))
	mux.HandleFunc("DELETE /api/v1/expenses/{id}/items/{itemId}", RequireAuth(auth.ScopeWriteExpenses, h.DeleteItem))
	mux.HandleFunc("PUT /api/v1/expenses/{id}/items/{itemId}/claims", RequireAuth(auth.ScopeWriteExpenses, h.SetItemClaims))
	mux.HandleFunc(expenseClaimsPattern, RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.SetExpenseClaims)))
	mux.HandleFunc("POST /api/v1/expenses/{id}/share-link", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.GetOrCreateShareLink)))

	// Receipt scanning, image download & receipt-first workflow
	h.registerReceiptRoutes(mux)

	// Desktop-to-phone camera handoff routes
	h.registerHandoffRoutes(mux)

	// Shared expense preview & session-only join
	h.registerSharedExpenseRoutes(mux)
}

type itemInputRequest struct {
	Description    string           `json:"description"`
	Quantity       int              `json:"quantity"`
	QuantityMilli  *int64           `json:"quantity_milli,omitempty"`
	UnitPriceMinor *int64           `json:"unit_price_minor"`
	AmountMinor    int64            `json:"amount_minor"`
	MemberIDs      []string         `json:"member_ids"`
	UnitClaimants  map[int][]string `json:"unit_claimants"`
}

type createItemizedExpenseRequest struct {
	Title             string             `json:"title"`
	PaidCurrency      string             `json:"paid_currency"`
	SettleCurrency    string             `json:"settle_currency"`
	FXRateMicros      *int64             `json:"fx_rate_micros"`
	FXSource          *string            `json:"fx_source"`
	PaidAmountMinor   *int64             `json:"paid_amount_minor"`
	SettleAmountMinor *int64             `json:"settle_amount_minor"`
	PaidByMemberID    string             `json:"paid_by_member_id"`
	ExpenseDate       string             `json:"expense_date"`
	TaxMinor          int64              `json:"tax_minor"`
	TipMinor          int64              `json:"tip_minor"`
	FeeMinor          int64              `json:"fee_minor"`
	DiscountMinor     int64              `json:"discount_minor"`
	ReceiptID         *string            `json:"receipt_id"`
	Items             []itemInputRequest `json:"items"`
}

type updateItemizedExpenseRequest struct {
	Title          *string             `json:"title"`
	ExpenseDate    *string             `json:"expense_date"`
	PaidByMemberID *string             `json:"paid_by_member_id"`
	TaxMinor       *int64              `json:"tax_minor"`
	TipMinor       *int64              `json:"tip_minor"`
	FeeMinor       *int64              `json:"fee_minor"`
	DiscountMinor  *int64              `json:"discount_minor"`
	ReceiptID      *string             `json:"receipt_id"`
	Items          *[]itemInputRequest `json:"items"`
}

type updateItemRequest struct {
	Description    *string `json:"description"`
	Quantity       *int    `json:"quantity"`
	UnitPriceMinor *int64  `json:"unit_price_minor"`
	ClearUnitPrice bool    `json:"clear_unit_price"`
	AmountMinor    *int64  `json:"amount_minor"`
	Position       *int    `json:"position"`
}

type setItemClaimsRequest struct {
	UnitIndex *int      `json:"unit_index"`
	MemberID  string    `json:"member_id"`
	On        *bool     `json:"on"`
	MemberIDs *[]string `json:"member_ids"`
	All       bool      `json:"all"`
}

type setExpenseClaimsRequest struct {
	Items []struct {
		ItemID    string   `json:"item_id"`
		UnitIndex *int     `json:"unit_index"`
		MemberID  *string  `json:"member_id"`
		On        *bool    `json:"on"`
		MemberIDs []string `json:"member_ids"`
		All       bool     `json:"all"`
	} `json:"items"`
}

type itemizedDetailResponse struct {
	Expense         expenseResponse             `json:"expense"`
	Items           []domain.ExpenseItem        `json:"items"`
	Members         []domain.GroupMember        `json:"members"`
	Summary         split.ItemizedCompileResult `json:"summary"`
	HasReceipt      bool                        `json:"has_receipt"`
	ReceiptID       *string                     `json:"receipt_id,omitempty"`
	ViewerMemberID  *string                     `json:"viewer_member_id"`
	CanAssignOthers bool                        `json:"can_assign_others"`
}

type itemizedItemMutationResponse struct {
	Item *domain.ExpenseItem `json:"item"`
	itemizedDetailResponse
}

// CreateItemizedExpense handles POST /api/v1/groups/{id}/expenses/itemized.
func (h *ItemizedHandlers) CreateItemizedExpense(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID)
	if !ok {
		return
	}

	var req createItemizedExpenseRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "title is required", map[string]any{"field": "title"})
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

	paidCurrency := strings.ToUpper(strings.TrimSpace(req.PaidCurrency))
	if paidCurrency == "" {
		paidCurrency = group.DefaultCurrency
	}
	if !domain.IsValidCurrency(paidCurrency) {
		WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", "Unsupported paid_currency", map[string]any{"field": "paid_currency", "currency": paidCurrency})
		return
	}

	settleCurrency := strings.ToUpper(strings.TrimSpace(req.SettleCurrency))
	if settleCurrency == "" {
		settleCurrency = paidCurrency
	}
	if !domain.IsValidCurrency(settleCurrency) {
		WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", "Unsupported settle_currency", map[string]any{"field": "settle_currency", "currency": settleCurrency})
		return
	}

	if req.FXRateMicros != nil && *req.FXRateMicros <= 0 {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "fx_rate_micros must be greater than zero", map[string]any{"field": "fx_rate_micros"})
		return
	}

	var fxSource *domain.FXSource
	if req.FXSource != nil && strings.TrimSpace(*req.FXSource) != "" {
		src := domain.FXSource(strings.ToLower(strings.TrimSpace(*req.FXSource)))
		if src != domain.FXSourceManual && src != domain.FXSourceAuto {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "fx_source must be manual or auto", map[string]any{"field": "fx_source"})
			return
		}
		fxSource = &src
	} else if settleCurrency != paidCurrency {
		src := domain.FXSourceManual
		fxSource = &src
	}

	if req.PaidAmountMinor != nil && (*req.PaidAmountMinor <= 0 || *req.PaidAmountMinor > domain.MaxAmountMinor) {
		WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "paid_amount_minor must be greater than zero and within supported limits", map[string]any{"field": "paid_amount_minor", "max_amount_minor": domain.MaxAmountMinor})
		return
	}

	settleAmtPtr, ok := resolveItemizedSettleAmountMinor(
		w,
		req.SettleAmountMinor,
		paidCurrency,
		settleCurrency,
		req.FXRateMicros,
		req.Items,
		req.TaxMinor,
		req.TipMinor,
		req.FeeMinor,
		req.DiscountMinor,
	)
	if !ok {
		return
	}

	paidByMemberID := strings.TrimSpace(req.PaidByMemberID)
	if paidByMemberID == "" {
		paidByMemberID = callerMemberID
	}

	expenseDate := strings.TrimSpace(req.ExpenseDate)
	if expenseDate == "" {
		expenseDate = time.Now().UTC().Format("2006-01-02")
	} else if !isValidExpenseDate(expenseDate) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense_date must be formatted as YYYY-MM-DD", map[string]any{"field": "expense_date"})
		return
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	detail, err := h.store.CreateItemizedExpense(auditCtx, store.CreateItemizedExpenseInput{
		GroupID:           groupID,
		Title:             title,
		PaidCurrency:      paidCurrency,
		SettleCurrency:    settleCurrency,
		FXRateMicros:      req.FXRateMicros,
		FXSource:          fxSource,
		PaidAmountMinor:   req.PaidAmountMinor,
		SettleAmountMinor: settleAmtPtr,
		PaidByMemberID:    paidByMemberID,
		ExpenseDate:       expenseDate,
		CreatedBy:         p.User.ID,
		TaxMinor:          req.TaxMinor,
		TipMinor:          req.TipMinor,
		FeeMinor:          req.FeeMinor,
		DiscountMinor:     req.DiscountMinor,
		Items:             toStoreExpenseItemInputs(req.Items),
		ReceiptID:         req.ReceiptID,
	})
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	viewerID := callerMemberID
	WriteJSON(w, http.StatusCreated, buildItemizedDetailResponse(detail, &viewerID, true))
}

// GetItemizedExpense handles GET /api/v1/expenses/{id}/itemized.
// Accessible to full group members and expense_only grant holders via CanUserAccessExpense.
func (h *ItemizedHandlers) GetItemizedExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	if expenseID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense id is required", nil)
		return
	}

	viewer, isFullGroupMember, err := h.store.CanUserAccessExpense(r.Context(), expenseID, p.User.ID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detail, err := h.store.GetItemizedExpenseDetail(r.Context(), expenseID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	viewerID := viewer.ID
	WriteJSON(w, http.StatusOK, buildItemizedDetailResponse(detail, &viewerID, isFullGroupMember))
}

// UpdateItemizedExpense handles PATCH /api/v1/expenses/{id}/itemized.
func (h *ItemizedHandlers) UpdateItemizedExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, callerMemberID, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req updateItemizedExpenseRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	if req.Title != nil && strings.TrimSpace(*req.Title) == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "title must not be empty", map[string]any{"field": "title"})
		return
	}
	if req.ExpenseDate != nil && !isValidExpenseDate(strings.TrimSpace(*req.ExpenseDate)) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense_date must be formatted as YYYY-MM-DD", map[string]any{"field": "expense_date"})
		return
	}

	in := store.UpdateItemizedExpenseInput{
		Title:          req.Title,
		ExpenseDate:    req.ExpenseDate,
		PaidByMemberID: req.PaidByMemberID,
		TaxMinor:       req.TaxMinor,
		TipMinor:       req.TipMinor,
		FeeMinor:       req.FeeMinor,
		DiscountMinor:  req.DiscountMinor,
		ReceiptID:      req.ReceiptID,
		ActorUserID:    p.User.ID,
	}
	if req.Items != nil {
		converted := toStoreExpenseItemInputs(*req.Items)
		in.Items = &converted
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	detail, err := h.store.UpdateItemizedExpense(auditCtx, expenseID, in)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	viewerID := callerMemberID
	WriteJSON(w, http.StatusOK, buildItemizedDetailResponse(detail, &viewerID, true))
}

// AddItem handles POST /api/v1/expenses/{id}/items.
func (h *ItemizedHandlers) AddItem(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, callerMemberID, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req struct {
		itemInputRequest
		Position *int `json:"position"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	in := toStoreExpenseItemInput(req.itemInputRequest)
	in.Position = req.Position
	createdItem, detail, err := h.store.AddExpenseItem(withAuditActor(r.Context(), p, callerMemberID, ""), expenseID, in)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	viewerID := callerMemberID
	WriteJSON(w, http.StatusCreated, itemizedItemMutationResponse{
		Item:                   createdItem,
		itemizedDetailResponse: buildItemizedDetailResponse(detail, &viewerID, true),
	})
}

// UpdateItem handles PATCH /api/v1/expenses/{id}/items/{itemId}.
func (h *ItemizedHandlers) UpdateItem(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	p := PrincipalFromContext(r.Context())

	exp, callerMemberID, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req updateItemRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	updatedItem, detail, err := h.store.UpdateExpenseItem(withAuditActor(r.Context(), p, callerMemberID, ""), expenseID, itemID, store.UpdateExpenseItemInput{
		Description:    req.Description,
		Quantity:       req.Quantity,
		UnitPriceMinor: req.UnitPriceMinor,
		ClearUnitPrice: req.ClearUnitPrice,
		AmountMinor:    req.AmountMinor,
		Position:       req.Position,
	})
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	viewerID := callerMemberID
	WriteJSON(w, http.StatusOK, itemizedItemMutationResponse{
		Item:                   updatedItem,
		itemizedDetailResponse: buildItemizedDetailResponse(detail, &viewerID, true),
	})
}

// DeleteItem handles DELETE /api/v1/expenses/{id}/items/{itemId}.
func (h *ItemizedHandlers) DeleteItem(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	p := PrincipalFromContext(r.Context())

	exp, callerMemberID, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	detail, err := h.store.DeleteExpenseItem(withAuditActor(r.Context(), p, callerMemberID, ""), expenseID, itemID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	viewerID := callerMemberID
	WriteJSON(w, http.StatusOK, buildItemizedDetailResponse(detail, &viewerID, true))
}

// SetItemClaims handles PUT /api/v1/expenses/{id}/items/{itemId}/claims.
// Accessible to full group members (single-member or batch mode) and expense_only
// grant holders (strictly single-member toggle on their own member_id).
func (h *ItemizedHandlers) SetItemClaims(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	p := PrincipalFromContext(r.Context())

	if expenseID == "" || itemID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense id and item id are required", nil)
		return
	}

	viewer, isFullGroupMember, err := h.store.CanUserAccessExpense(r.Context(), expenseID, p.User.ID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	var req setItemClaimsRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	targetMemberID := strings.TrimSpace(req.MemberID)
	var claimsInput store.SetItemClaimsInput

	if !isFullGroupMember {
		if req.All || req.MemberIDs != nil {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "Guests cannot batch-assign claims for other members", nil)
			return
		}
		if targetMemberID == "" {
			targetMemberID = viewer.ID
		} else if targetMemberID != viewer.ID {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "Guests can only edit their own claims", nil)
			return
		}
		if req.On == nil {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "on is required when updating your claim", map[string]any{"field": "on"})
			return
		}
		claimsInput = store.SetItemClaimsInput{
			UnitIndex: req.UnitIndex,
			MemberID:  targetMemberID,
			On:        req.On,
		}
	} else {
		modeCount := 0
		if req.All {
			modeCount++
		}
		if req.MemberIDs != nil {
			modeCount++
		}
		if targetMemberID != "" {
			modeCount++
		}
		if modeCount > 1 {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Specify only one of all, member_id, or member_ids", nil)
			return
		}
		switch {
		case req.All:
			claimsInput = store.SetItemClaimsInput{
				UnitIndex: req.UnitIndex,
				All:       true,
			}
		case req.MemberIDs != nil:
			claimsInput = store.SetItemClaimsInput{
				UnitIndex: req.UnitIndex,
				MemberIDs: *req.MemberIDs,
			}
		default:
			if targetMemberID == "" {
				if req.On == nil {
					WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "all, member_id, or member_ids is required", nil)
					return
				}
				targetMemberID = viewer.ID
			}
			claimsInput = store.SetItemClaimsInput{
				UnitIndex: req.UnitIndex,
				MemberID:  targetMemberID,
				On:        req.On,
			}
		}
	}

	detail, err := h.store.SetItemClaims(withAuditActor(r.Context(), p, viewer.ID, ""), expenseID, itemID, viewer, claimsInput)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	viewerID := viewer.ID
	WriteJSON(w, http.StatusOK, buildItemizedDetailResponse(detail, &viewerID, isFullGroupMember))
}

// SetExpenseClaims handles PUT /api/v1/expenses/{id}/claims.
func (h *ItemizedHandlers) SetExpenseClaims(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())
	viewer, canAssignOthers, err := h.store.CanUserAccessExpense(r.Context(), expenseID, p.User.ID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	var req setExpenseClaimsRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	updates := make([]store.ItemClaimUpdate, len(req.Items))
	for i, item := range req.Items {
		updates[i] = store.ItemClaimUpdate{
			ItemID: item.ItemID, UnitIndex: item.UnitIndex,
			MemberID: item.MemberID, On: item.On, MemberIDs: item.MemberIDs, All: item.All,
		}
	}
	ctx := withAuditActor(r.Context(), p, viewer.ID, viewer.DisplayName)
	detail, err := h.store.SetExpenseClaims(ctx, expenseID, viewer, updates)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, buildItemizedDetailResponse(detail, &viewer.ID, canAssignOthers))
}

// requireExpenseGroupMember loads the active expense and verifies the caller is a full
// group member (access_scope = 'group') of the expense's group.
func (h *ItemizedHandlers) requireExpenseGroupMember(
	w http.ResponseWriter,
	ctx context.Context,
	expenseID, userID string,
) (*domain.Expense, string, bool) {
	if expenseID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense id is required", nil)
		return nil, "", false
	}
	exp, err := h.store.GetExpense(ctx, expenseID, false)
	if err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return nil, "", false
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense", nil)
		return nil, "", false
	}
	memberID, err := h.store.LookupMemberIDByUser(ctx, exp.GroupID, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
			return nil, "", false
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify group membership", nil)
		return nil, "", false
	}
	return exp, memberID, true
}

func buildItemizedDetailResponse(
	detail *store.ItemizedExpenseDetail,
	viewerMemberID *string,
	canAssignOthers bool,
) itemizedDetailResponse {
	items := detail.Items
	if items == nil {
		items = []domain.ExpenseItem{}
	}
	members := detail.Members
	if members == nil {
		members = []domain.GroupMember{}
	} else if !canAssignOthers {
		// Expense-only share-link guests may only view the expense payer's payout details.
		payerID := detail.Expense.PaidByMemberID
		sanitized := make([]domain.GroupMember, len(members))
		for i, m := range members {
			if m.ID != payerID {
				m.PaymentMethod = ""
				m.PaymentHandle = ""
			}
			sanitized[i] = m
		}
		members = sanitized
	}
	summary := detail.Summary
	if summary.Members == nil {
		summary.Members = []split.ItemizedMemberBreakdown{}
	}
	if summary.Splits == nil {
		summary.Splits = []domain.ExpenseSplit{}
	}
	return itemizedDetailResponse{
		Expense:         buildExpenseResponse(*detail.Expense, indexMemberNames(members)),
		Items:           items,
		Members:         members,
		Summary:         summary,
		HasReceipt:      detail.HasReceipt,
		ReceiptID:       detail.ReceiptID,
		ViewerMemberID:  viewerMemberID,
		CanAssignOthers: canAssignOthers,
	}
}

func resolveItemizedSettleAmountMinor(
	w http.ResponseWriter,
	reqSettle *int64,
	paidCurrency, settleCurrency string,
	fxRateMicros *int64,
	items []itemInputRequest,
	taxMinor, tipMinor, feeMinor, discountMinor int64,
) (*int64, bool) {
	if reqSettle != nil {
		if *reqSettle <= 0 || *reqSettle > domain.MaxAmountMinor {
			WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "settle_amount_minor must be greater than zero and within supported limits", map[string]any{"field": "settle_amount_minor", "max_amount_minor": domain.MaxAmountMinor})
			return nil, false
		}
		v := *reqSettle
		return &v, true
	}
	if settleCurrency == paidCurrency {
		return nil, true
	}
	if fxRateMicros == nil || *fxRateMicros <= 0 {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "settle_amount_minor or fx_rate_micros is required when settle_currency differs from paid_currency", map[string]any{"field": "settle_amount_minor"})
		return nil, false
	}

	var subtotal int64
	for _, it := range items {
		if it.AmountMinor < 0 || it.AmountMinor > math.MaxInt64-subtotal {
			// Let the store/split engine emit the canonical validation error.
			return nil, true
		}
		subtotal += it.AmountMinor
	}
	gross := subtotal
	for _, add := range []int64{taxMinor, tipMinor, feeMinor} {
		if add < 0 || add > math.MaxInt64-gross {
			return nil, true
		}
		gross += add
	}
	if discountMinor < 0 || discountMinor >= gross {
		return nil, true
	}
	paidTotal := gross - discountMinor
	computed, ok := convertAmountByMicros(paidTotal, paidCurrency, settleCurrency, *fxRateMicros)
	if !ok || computed <= 0 || computed > domain.MaxAmountMinor {
		WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "Computed settle_amount_minor must be greater than zero and within supported limits", map[string]any{"field": "fx_rate_micros", "max_amount_minor": domain.MaxAmountMinor})
		return nil, false
	}
	return &computed, true
}

func toStoreExpenseItemInput(in itemInputRequest) store.ExpenseItemInput {
	qty := in.Quantity
	if qty == 0 {
		if in.QuantityMilli != nil {
			if *in.QuantityMilli < 0 {
				qty = -1
			} else if *in.QuantityMilli > 0 {
				var rounded64 int64
				if *in.QuantityMilli > math.MaxInt64-500 {
					rounded64 = math.MaxInt64 / 1000
				} else {
					rounded64 = (*in.QuantityMilli + 500) / 1000
				}
				if rounded64 < 1 {
					rounded64 = 1
				}
				if rounded64 > split.MaxItemQuantity+1 {
					rounded64 = split.MaxItemQuantity + 1
				}
				qty = int(rounded64)
			} else {
				qty = 1
			}
		} else {
			qty = 1
		}
	}
	return store.ExpenseItemInput{
		Description:    in.Description,
		Quantity:       qty,
		UnitPriceMinor: in.UnitPriceMinor,
		AmountMinor:    in.AmountMinor,
		UnitClaimants:  in.UnitClaimants,
		MemberIDs:      in.MemberIDs,
	}
}

func toStoreExpenseItemInputs(items []itemInputRequest) []store.ExpenseItemInput {
	out := make([]store.ExpenseItemInput, len(items))
	for i, it := range items {
		out[i] = toStoreExpenseItemInput(it)
	}
	return out
}

func writeItemizedStoreError(w http.ResponseWriter, err error) {
	var curErr *store.CurrencyNotAllowedError
	var splitValErr *split.ValidationError

	switch {
	case errors.As(err, &curErr):
		WriteError(w, http.StatusBadRequest, "CURRENCY_NOT_ALLOWED", curErr.Error(), map[string]any{
			"currency":             curErr.Currency,
			"available_currencies": curErr.AvailableCurrencies,
		})
	case errors.As(err, &splitValErr):
		WriteError(w, http.StatusBadRequest, splitValErr.Code, splitValErr.Message, splitValErr.Details)
	case errors.Is(err, store.ErrExpenseNotFound), errors.Is(err, store.ErrExpenseGroupNotFound), errors.Is(err, store.ErrNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Resource not found", nil)
	case errors.Is(err, store.ErrExpenseItemNotFound):
		WriteError(w, http.StatusNotFound, "ITEM_NOT_FOUND", "Expense line item not found", nil)
	case errors.Is(err, store.ErrNotItemizedExpense):
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
	case errors.Is(err, store.ErrInvalidMember):
		WriteError(w, http.StatusBadRequest, "INVALID_PARTICIPANT", err.Error(), nil)
	case errors.Is(err, store.ErrInvalidItemDescription):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "description"})
	case errors.Is(err, store.ErrInvalidInput):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
	case errors.Is(err, store.ErrInvalidName):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "group_name"})
	case errors.Is(err, store.ErrInvalidEmoji):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "emoji"})
	case errors.Is(err, store.ErrInvalidCurrency):
		WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", err.Error(), map[string]any{"field": "currency"})
	case errors.Is(err, store.ErrForbidden):
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have access to this expense", nil)
	case errors.Is(err, store.ErrReceiptNotFound):
		WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
	case errors.Is(err, store.ErrReceiptForbidden):
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have permission to attach this receipt", nil)
	case errors.Is(err, store.ErrReceiptAlreadyAttached):
		WriteError(w, http.StatusConflict, "RECEIPT_ALREADY_ATTACHED", "Receipt is already attached to another expense", nil)
	case errors.Is(err, store.ErrSeatRequiresGroupInvite):
		WriteError(w, http.StatusConflict, "SEAT_REQUIRES_GROUP_INVITE", "That member seat has activity on other group expenses and requires a group invite link to claim", nil)
	case errors.Is(err, store.ErrSeatMergeConflict):
		WriteError(w, http.StatusConflict, "SEAT_MERGE_CONFLICT", "Cannot merge your guest seat into this member because both have activity on the same expense or settlement", nil)
	case errors.Is(err, store.ErrCannotPromoteExpenseOnly):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "role"})
	case errors.Is(err, domain.ErrAmountOverflow), errors.Is(err, domain.ErrAmountNotPositive):
		WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", err.Error(), nil)
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error", nil)
	}
}
