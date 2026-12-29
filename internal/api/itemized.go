package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/receipt"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

// ItemizedHandlers serves itemized expense, receipt scanning, and scoped claim-link endpoints.
type ItemizedHandlers struct {
	store      *store.Store
	cfg        config.Config
	receiptSvc *receipt.Service
}

// NewItemizedHandlers constructs an ItemizedHandlers instance.
func NewItemizedHandlers(st *store.Store, cfg config.Config, receiptSvc *receipt.Service) *ItemizedHandlers {
	if receiptSvc == nil {
		receiptSvc = receipt.NewService(nil, cfg.ReceiptMaxUploadBytes)
	}
	return &ItemizedHandlers{
		store:      st,
		cfg:        cfg,
		receiptSvc: receiptSvc,
	}
}

// RegisterRoutes registers all itemized, receipt scanning, share-link, and claim-view routes.
func (h *ItemizedHandlers) RegisterRoutes(mux *http.ServeMux) {
	// Itemized expense management
	mux.HandleFunc("GET /api/v1/expenses/{id}/itemization", RequireAuth(auth.ScopeReadGroups, h.GetItemization))
	mux.HandleFunc("PUT /api/v1/expenses/{id}/itemization", RequireAuth(auth.ScopeWriteExpenses, h.UpdateItemization))
	mux.HandleFunc("POST /api/v1/expenses/{id}/items", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.AddItem)))
	mux.HandleFunc("PATCH /api/v1/expenses/{id}/items/{itemId}", RequireAuth(auth.ScopeWriteExpenses, h.UpdateItem))
	mux.HandleFunc("DELETE /api/v1/expenses/{id}/items/{itemId}", RequireAuth(auth.ScopeWriteExpenses, h.DeleteItem))
	mux.HandleFunc("POST /api/v1/expenses/{id}/items/{itemId}/allocations", RequireAuth(auth.ScopeWriteExpenses, h.CreateAllocation))
	mux.HandleFunc("PATCH /api/v1/expenses/{id}/allocations/{allocationId}", RequireAuth(auth.ScopeWriteExpenses, h.UpdateAllocation))
	mux.HandleFunc("DELETE /api/v1/expenses/{id}/allocations/{allocationId}", RequireAuth(auth.ScopeWriteExpenses, h.DeleteAllocation))
	mux.HandleFunc("POST /api/v1/expenses/{id}/finalize", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.FinalizeExpense)))
	mux.HandleFunc("POST /api/v1/expenses/{id}/unfinalize", RequireAuth(auth.ScopeWriteExpenses, h.UnfinalizeExpense))

	// Receipt scanning, image download & receipt-first workflow
	h.registerReceiptRoutes(mux)

	// Scoped share links & collaborative claiming
	h.registerClaimLinkRoutes(mux)
}

type itemAllocationInputRequest struct {
	QuantityMilli int64    `json:"quantity_milli"`
	MemberIDs     []string `json:"member_ids"`
}

type itemInputRequest struct {
	Description    string                       `json:"description"`
	QuantityMilli  int64                        `json:"quantity_milli"`
	UnitPriceMinor *int64                       `json:"unit_price_minor"`
	AmountMinor    int64                        `json:"amount_minor"`
	Allocations    []itemAllocationInputRequest `json:"allocations"`
}

type updateItemizationRequest struct {
	TaxMinor        *int64              `json:"tax_minor"`
	TipMinor        *int64              `json:"tip_minor"`
	FeeMinor        *int64              `json:"fee_minor"`
	DiscountMinor   *int64              `json:"discount_minor"`
	ExtraChargeMode *string             `json:"extra_charge_mode"`
	Items           *[]itemInputRequest `json:"items"`
	ReceiptID       *string             `json:"receipt_id"`
}

type updateItemRequest struct {
	Description    *string `json:"description"`
	QuantityMilli  *int64  `json:"quantity_milli"`
	UnitPriceMinor *int64  `json:"unit_price_minor"`
	ClearUnitPrice bool    `json:"clear_unit_price"`
	AmountMinor    *int64  `json:"amount_minor"`
	Position       *int    `json:"position"`
}

type createAllocationRequest struct {
	QuantityMilli int64    `json:"quantity_milli"`
	MemberIDs     []string `json:"member_ids"`
}

type updateAllocationRequest struct {
	QuantityMilli *int64   `json:"quantity_milli"`
	MemberIDs     []string `json:"member_ids"`
}

type finalizeExpenseRequest struct {
	ResolveUnallocated string   `json:"resolve_unallocated"`
	FallbackMemberID   string   `json:"fallback_member_id"`
	FallbackMemberIDs  []string `json:"fallback_member_ids"`
}

type itemizedAllocationResponse struct {
	ID            string   `json:"id"`
	ItemID        string   `json:"item_id"`
	QuantityMilli int64    `json:"quantity_milli"`
	AmountMinor   int64    `json:"amount_minor"`
	MemberIDs     []string `json:"member_ids"`
	MemberNames   []string `json:"member_names"`
}

type itemizedItemResponse struct {
	ID                     string                       `json:"id"`
	Position               int                          `json:"position"`
	Description            string                       `json:"description"`
	QuantityMilli          int64                        `json:"quantity_milli"`
	UnitPriceMinor         *int64                       `json:"unit_price_minor,omitempty"`
	AmountMinor            int64                        `json:"amount_minor"`
	AllocatedQuantityMilli int64                        `json:"allocated_quantity_milli"`
	RemainingQuantityMilli int64                        `json:"remaining_quantity_milli"`
	AllocatedAmountMinor   int64                        `json:"allocated_amount_minor"`
	UnallocatedAmountMinor int64                        `json:"unallocated_amount_minor"`
	Allocations            []itemizedAllocationResponse `json:"allocations"`
}

type itemizedMemberShareResponse struct {
	MemberID      string `json:"member_id"`
	MemberName    string `json:"member_name"`
	SubtotalMinor int64  `json:"subtotal_minor"`
	TaxMinor      int64  `json:"tax_minor"`
	TipMinor      int64  `json:"tip_minor"`
	FeeMinor      int64  `json:"fee_minor"`
	DiscountMinor int64  `json:"discount_minor"`
	TotalMinor    int64  `json:"total_minor"`
}

type itemizedProgressResponse struct {
	TotalItems               int   `json:"total_items"`
	UnallocatedItems         int   `json:"unallocated_items"`
	AllocatedSubtotalMinor   int64 `json:"allocated_subtotal_minor"`
	UnallocatedSubtotalMinor int64 `json:"unallocated_subtotal_minor"`
	UnallocatedTotalMinor    int64 `json:"unallocated_total_minor"`
	IsComplete               bool  `json:"is_complete"`
}

type itemizedDetailResponse struct {
	Expense              expenseResponse               `json:"expense"`
	AllocationStatus     domain.AllocationStatus       `json:"allocation_status"`
	ExtraChargeMode      domain.ExtraChargeMode        `json:"extra_charge_mode"`
	SubtotalMinor        int64                         `json:"subtotal_minor"`
	TaxMinor             int64                         `json:"tax_minor"`
	TipMinor             int64                         `json:"tip_minor"`
	FeeMinor             int64                         `json:"fee_minor"`
	DiscountMinor        int64                         `json:"discount_minor"`
	TotalMinor           int64                         `json:"total_minor"`
	Items                []itemizedItemResponse        `json:"items"`
	MemberShares         []itemizedMemberShareResponse `json:"member_shares"`
	Progress             itemizedProgressResponse      `json:"progress"`
	ReceiptID            *string                       `json:"receipt_id,omitempty"`
	ReceiptImageURL      string                        `json:"receipt_image_url,omitempty"`
	ActiveShareLinkCount int                           `json:"active_share_link_count"`
}

// GetItemization handles GET /api/v1/expenses/{id}/itemization.
func (h *ItemizedHandlers) GetItemization(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	detail, err := h.store.GetItemizedDetail(r.Context(), expenseID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	resp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

// UpdateItemization handles PUT /api/v1/expenses/{id}/itemization.
func (h *ItemizedHandlers) UpdateItemization(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req updateItemizationRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	patch := store.ItemizationPatch{
		TaxMinor:      req.TaxMinor,
		TipMinor:      req.TipMinor,
		FeeMinor:      req.FeeMinor,
		DiscountMinor: req.DiscountMinor,
		ReceiptID:     req.ReceiptID,
		ActorUserID:   p.User.ID,
	}
	if req.ExtraChargeMode != nil {
		mode, err := parseExtraChargeMode(*req.ExtraChargeMode)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "extra_charge_mode"})
			return
		}
		patch.ExtraChargeMode = &mode
	}
	if req.Items != nil {
		converted := toStoreExpenseItemInputs(*req.Items)
		patch.Items = &converted
	}

	detail, err := h.store.UpdateItemization(r.Context(), expenseID, patch)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	resp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

// AddItem handles POST /api/v1/expenses/{id}/items.
func (h *ItemizedHandlers) AddItem(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req itemInputRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	createdItem, detail, err := h.store.AddExpenseItem(r.Context(), expenseID, toStoreExpenseItemInput(req), p.User.ID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}

	var itemResp itemizedItemResponse
	if createdItem != nil {
		for _, it := range detailResp.Items {
			if it.ID == createdItem.ID {
				itemResp = it
				break
			}
		}
	}

	WriteJSON(w, http.StatusCreated, map[string]any{
		"item":        itemResp,
		"itemization": detailResp,
	})
}

// UpdateItem handles PATCH /api/v1/expenses/{id}/items/{itemId}.
func (h *ItemizedHandlers) UpdateItem(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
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

	updatedItem, detail, err := h.store.UpdateExpenseItem(r.Context(), expenseID, itemID, store.ExpenseItemPatch{
		Description:    req.Description,
		QuantityMilli:  req.QuantityMilli,
		UnitPriceMinor: req.UnitPriceMinor,
		ClearUnitPrice: req.ClearUnitPrice,
		AmountMinor:    req.AmountMinor,
		Position:       req.Position,
	})
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}

	var itemResp itemizedItemResponse
	if updatedItem != nil {
		for _, it := range detailResp.Items {
			if it.ID == updatedItem.ID {
				itemResp = it
				break
			}
		}
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"item":        itemResp,
		"itemization": detailResp,
	})
}

// DeleteItem handles DELETE /api/v1/expenses/{id}/items/{itemId}.
func (h *ItemizedHandlers) DeleteItem(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	detail, err := h.store.DeleteExpenseItem(r.Context(), expenseID, itemID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}
	WriteJSON(w, http.StatusOK, detailResp)
}

// CreateAllocation handles POST /api/v1/expenses/{id}/items/{itemId}/allocations.
func (h *ItemizedHandlers) CreateAllocation(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	itemID := strings.TrimSpace(r.PathValue("itemId"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req createAllocationRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	createdAlloc, detail, err := h.store.CreateItemAllocation(r.Context(), expenseID, itemID, req.QuantityMilli, req.MemberIDs, p.User.ID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}

	allocResp := findAllocationInDetailResponse(detailResp, createdAlloc.ID)
	WriteJSON(w, http.StatusCreated, map[string]any{
		"allocation":  allocResp,
		"itemization": detailResp,
	})
}

// UpdateAllocation handles PATCH /api/v1/expenses/{id}/allocations/{allocationId}.
func (h *ItemizedHandlers) UpdateAllocation(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	allocationID := strings.TrimSpace(r.PathValue("allocationId"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req updateAllocationRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	// Support partial PATCH by loading current allocation values when omitted.
	var qtyMilli int64
	memberIDs := req.MemberIDs
	if req.QuantityMilli == nil || memberIDs == nil {
		current, err := h.store.GetItemizedDetail(r.Context(), expenseID)
		if err != nil {
			writeItemizedStoreError(w, err)
			return
		}
		existing := findDomainAllocation(current.Items, allocationID)
		if existing == nil {
			WriteError(w, http.StatusNotFound, "ALLOCATION_NOT_FOUND", "Allocation not found", nil)
			return
		}
		if req.QuantityMilli != nil {
			qtyMilli = *req.QuantityMilli
		} else {
			qtyMilli = existing.QuantityMilli
		}
		if memberIDs == nil {
			memberIDs = existing.MemberIDs
		}
	} else {
		qtyMilli = *req.QuantityMilli
	}

	updatedAlloc, detail, err := h.store.UpdateItemAllocation(r.Context(), expenseID, allocationID, qtyMilli, memberIDs)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}

	allocResp := findAllocationInDetailResponse(detailResp, updatedAlloc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{
		"allocation":  allocResp,
		"itemization": detailResp,
	})
}

// DeleteAllocation handles DELETE /api/v1/expenses/{id}/allocations/{allocationId}.
func (h *ItemizedHandlers) DeleteAllocation(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	allocationID := strings.TrimSpace(r.PathValue("allocationId"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	detail, err := h.store.DeleteItemAllocation(r.Context(), expenseID, allocationID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}
	WriteJSON(w, http.StatusOK, detailResp)
}

// FinalizeExpense handles POST /api/v1/expenses/{id}/finalize.
func (h *ItemizedHandlers) FinalizeExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	var req finalizeExpenseRequest
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		writeDecodeError(w, err)
		return
	}

	strategy := store.ResolveUnallocatedStrategy(strings.ToLower(strings.TrimSpace(req.ResolveUnallocated)))
	detail, err := h.store.FinalizeItemizedExpense(
		r.Context(),
		expenseID,
		strategy,
		strings.TrimSpace(req.FallbackMemberID),
		req.FallbackMemberIDs,
		p.User.ID,
	)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}
	WriteJSON(w, http.StatusOK, detailResp)
}

// UnfinalizeExpense handles POST /api/v1/expenses/{id}/unfinalize.
func (h *ItemizedHandlers) UnfinalizeExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	detail, err := h.store.UnfinalizeItemizedExpense(r.Context(), expenseID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	detailResp, err := h.loadAndBuildItemizedDetailResponse(r.Context(), detail)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build itemization response", nil)
		return
	}
	WriteJSON(w, http.StatusOK, detailResp)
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

func (h *ItemizedHandlers) loadAndBuildItemizedDetailResponse(ctx context.Context, detail *store.ItemizedExpenseDetail) (itemizedDetailResponse, error) {
	members, err := h.store.LoadGroupMembersWithPayout(ctx, detail.Expense.GroupID)
	if err != nil {
		return itemizedDetailResponse{}, err
	}
	return h.buildItemizedDetailResponse(ctx, detail, members)
}

func (h *ItemizedHandlers) buildItemizedDetailResponse(
	ctx context.Context,
	detail *store.ItemizedExpenseDetail,
	members []domain.GroupMember,
) (itemizedDetailResponse, error) {
	memberNames := indexMemberNames(members)
	itemsResp, memberSharesResp, progressResp := buildItemizedBreakdownResponses(detail, memberNames)

	activeLinks := 0
	if links, err := h.store.ListExpenseShareLinks(ctx, detail.Expense.ID); err == nil {
		now := time.Now().UTC()
		for _, l := range links {
			if isShareLinkActive(l, now) {
				activeLinks++
			}
		}
	}

	var receiptImageURL string
	if detail.ReceiptID != nil && strings.TrimSpace(*detail.ReceiptID) != "" {
		receiptImageURL = "/api/v1/receipts/" + strings.TrimSpace(*detail.ReceiptID) + "/image"
	}

	calc := detail.Calculation
	return itemizedDetailResponse{
		Expense:              buildExpenseResponse(*detail.Expense, memberNames),
		AllocationStatus:     detail.Expense.AllocationStatus,
		ExtraChargeMode:      detail.Expense.ExtraChargeMode,
		SubtotalMinor:        calc.ItemsSubtotalMinor,
		TaxMinor:             calc.TaxMinor,
		TipMinor:             calc.TipMinor,
		FeeMinor:             calc.FeeMinor,
		DiscountMinor:        calc.DiscountMinor,
		TotalMinor:           calc.TotalMinor,
		Items:                itemsResp,
		MemberShares:         memberSharesResp,
		Progress:             progressResp,
		ReceiptID:            detail.ReceiptID,
		ReceiptImageURL:      receiptImageURL,
		ActiveShareLinkCount: activeLinks,
	}, nil
}

func buildItemizedBreakdownResponses(
	detail *store.ItemizedExpenseDetail,
	memberNames map[string]string,
) ([]itemizedItemResponse, []itemizedMemberShareResponse, itemizedProgressResponse) {
	calc := detail.Calculation

	itemsResp := make([]itemizedItemResponse, len(detail.Items))
	for i, it := range detail.Items {
		summary := calc.ItemSummaries[it.ID]
		allocsResp := make([]itemizedAllocationResponse, len(it.Allocations))
		for j, a := range it.Allocations {
			names := make([]string, len(a.MemberIDs))
			for k, mid := range a.MemberIDs {
				names[k] = memberNames[mid]
			}
			mids := a.MemberIDs
			if mids == nil {
				mids = []string{}
			}
			allocsResp[j] = itemizedAllocationResponse{
				ID:            a.ID,
				ItemID:        a.ItemID,
				QuantityMilli: a.QuantityMilli,
				AmountMinor:   summary.AllocationAmounts[a.ID],
				MemberIDs:     mids,
				MemberNames:   names,
			}
		}
		itemsResp[i] = itemizedItemResponse{
			ID:                     it.ID,
			Position:               it.Position,
			Description:            it.Description,
			QuantityMilli:          it.QuantityMilli,
			UnitPriceMinor:         it.UnitPriceMinor,
			AmountMinor:            it.AmountMinor,
			AllocatedQuantityMilli: summary.AllocatedQuantityMilli,
			RemainingQuantityMilli: summary.RemainingQuantityMilli,
			AllocatedAmountMinor:   summary.AllocatedAmountMinor,
			UnallocatedAmountMinor: summary.UnallocatedAmountMinor,
			Allocations:            allocsResp,
		}
	}

	sharesResp := make([]itemizedMemberShareResponse, len(calc.MemberShares))
	for i, ms := range calc.MemberShares {
		sharesResp[i] = itemizedMemberShareResponse{
			MemberID:      ms.MemberID,
			MemberName:    memberNames[ms.MemberID],
			SubtotalMinor: ms.SubtotalMinor,
			TaxMinor:      ms.TaxMinor,
			TipMinor:      ms.TipMinor,
			FeeMinor:      ms.FeeMinor,
			DiscountMinor: ms.DiscountMinor,
			TotalMinor:    ms.TotalMinor,
		}
	}

	progressResp := itemizedProgressResponse{
		TotalItems:               calc.TotalItems,
		UnallocatedItems:         calc.UnallocatedItems,
		AllocatedSubtotalMinor:   calc.AllocatedSubtotalMinor,
		UnallocatedSubtotalMinor: calc.UnallocatedSubtotalMinor,
		UnallocatedTotalMinor:    calc.UnallocatedTotalMinor,
		IsComplete:               calc.IsComplete,
	}

	return itemsResp, sharesResp, progressResp
}

func findAllocationInDetailResponse(detail itemizedDetailResponse, allocationID string) *itemizedAllocationResponse {
	for _, it := range detail.Items {
		for _, a := range it.Allocations {
			if a.ID == allocationID {
				cp := a
				return &cp
			}
		}
	}
	return nil
}

func findDomainAllocation(items []domain.ExpenseItem, allocationID string) *domain.ExpenseItemAllocation {
	for i := range items {
		for j := range items[i].Allocations {
			if items[i].Allocations[j].ID == allocationID {
				cp := items[i].Allocations[j]
				return &cp
			}
		}
	}
	return nil
}

func parseExtraChargeMode(raw string) (domain.ExtraChargeMode, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return domain.ExtraChargeModeProportional, nil
	}
	mode := domain.ExtraChargeMode(trimmed)
	if !mode.IsValid() {
		return "", fmt.Errorf("extra_charge_mode must be proportional or equal")
	}
	return mode, nil
}

func toStoreExpenseItemInput(in itemInputRequest) store.ExpenseItemInput {
	allocs := make([]store.ItemAllocationInput, len(in.Allocations))
	for i, a := range in.Allocations {
		allocs[i] = store.ItemAllocationInput{
			QuantityMilli: a.QuantityMilli,
			MemberIDs:     a.MemberIDs,
		}
	}
	return store.ExpenseItemInput{
		Description:    in.Description,
		QuantityMilli:  in.QuantityMilli,
		UnitPriceMinor: in.UnitPriceMinor,
		AmountMinor:    in.AmountMinor,
		Allocations:    allocs,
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
	var overAllocErr *store.OverAllocatedError
	var curErr *store.CurrencyNotAllowedError
	var splitValErr *split.ValidationError

	switch {
	case errors.As(err, &overAllocErr):
		WriteError(w, http.StatusConflict, "OVER_ALLOCATED", overAllocErr.Error(), map[string]any{
			"item_id":                  overAllocErr.ItemID,
			"item_quantity_milli":      overAllocErr.ItemQuantityMilli,
			"allocated_quantity_milli": overAllocErr.AllocatedQuantityMilli,
			"requested_quantity_milli": overAllocErr.RequestedQuantityMilli,
			"remaining_quantity_milli": overAllocErr.RemainingQuantityMilli,
		})
	case errors.As(err, &curErr):
		WriteError(w, http.StatusBadRequest, "CURRENCY_NOT_ALLOWED", curErr.Error(), map[string]any{
			"currency":             curErr.Currency,
			"available_currencies": curErr.AvailableCurrencies,
		})
	case errors.As(err, &splitValErr):
		WriteError(w, http.StatusBadRequest, splitValErr.Code, splitValErr.Message, splitValErr.Details)
	case errors.Is(err, store.ErrUnallocatedItemsRemain):
		WriteError(w, http.StatusConflict, "UNALLOCATED_ITEMS", "All items must be fully allocated before finalizing, or specify resolve_unallocated", nil)
	case errors.Is(err, store.ErrExpenseHasSettlements), errors.Is(err, store.ErrExpenseSplitSettled):
		WriteError(w, http.StatusConflict, "EXPENSE_HAS_SETTLEMENTS", "Void settlements linked to this expense before modifying settled shares or unfinalizing", nil)
	case errors.Is(err, store.ErrExpenseNotFound), errors.Is(err, store.ErrExpenseGroupNotFound), errors.Is(err, store.ErrNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Resource not found", nil)
	case errors.Is(err, store.ErrExpenseItemNotFound):
		WriteError(w, http.StatusNotFound, "ITEM_NOT_FOUND", "Expense line item not found", nil)
	case errors.Is(err, store.ErrAllocationNotFound):
		WriteError(w, http.StatusNotFound, "ALLOCATION_NOT_FOUND", "Item allocation not found", nil)
	case errors.Is(err, store.ErrNotItemizedExpense):
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
	case errors.Is(err, store.ErrInvalidMember):
		WriteError(w, http.StatusBadRequest, "INVALID_PARTICIPANT", err.Error(), nil)
	case errors.Is(err, store.ErrInvalidResolveStrategy):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "resolve_unallocated"})
	case errors.Is(err, store.ErrInvalidItemDescription):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "description"})
	case errors.Is(err, store.ErrInvalidName):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "group_name"})
	case errors.Is(err, store.ErrInvalidCurrency):
		WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", err.Error(), map[string]any{"field": "currency"})
	case errors.Is(err, store.ErrReceiptNotFound):
		WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
	case errors.Is(err, store.ErrReceiptForbidden):
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have permission to attach this receipt", nil)
	case errors.Is(err, store.ErrReceiptAlreadyAttached):
		WriteError(w, http.StatusConflict, "RECEIPT_ALREADY_ATTACHED", "Receipt is already attached to another expense", nil)
	case errors.Is(err, domain.ErrAmountOverflow), errors.Is(err, domain.ErrAmountNotPositive):
		WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", err.Error(), nil)
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error", nil)
	}
}
