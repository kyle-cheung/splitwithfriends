package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func (h *ItemizedHandlers) registerClaimLinkRoutes(mux *http.ServeMux) {
	// Owner / group member share-link management
	mux.HandleFunc("GET /api/v1/expenses/{id}/share-links", RequireAuth("", h.ListShareLinks))
	mux.HandleFunc("POST /api/v1/expenses/{id}/share-links", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.CreateShareLink)))
	mux.HandleFunc("DELETE /api/v1/expenses/{id}/share-links/{linkId}", RequireAuth(auth.ScopeWriteExpenses, h.RevokeShareLink))

	// Public / scoped collaborative claiming endpoints
	mux.HandleFunc("GET /api/v1/claim/{token}", h.GetClaimView)
	mux.HandleFunc("GET /api/v1/claim/{token}/receipt", h.GetClaimReceiptImage)
	mux.HandleFunc("POST /api/v1/claim/{token}/identify", RequireAuth("", RequireSession(h.IdentifyViaClaimLink)))
	mux.HandleFunc("POST /api/v1/claim/{token}/allocations", RequireAuth("", RequireSession(h.ClaimCreateAllocation)))
	mux.HandleFunc("PATCH /api/v1/claim/{token}/allocations/{allocationId}", RequireAuth("", RequireSession(h.ClaimUpdateAllocation)))
	mux.HandleFunc("DELETE /api/v1/claim/{token}/allocations/{allocationId}", RequireAuth("", RequireSession(h.ClaimDeleteAllocation)))
	mux.HandleFunc("POST /api/v1/claim/{token}/finalize", RequireAuth("", RequireSession(h.ClaimFinalize)))
}

type shareLinkDTO struct {
	ID        string     `json:"id"`
	Token     string     `json:"token"`
	ShareURL  string     `json:"share_url"`
	CreatedBy string     `json:"created_by"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	Active    bool       `json:"active"`
}

type createShareLinkRequest struct {
	ExpiresInHours *int `json:"expires_in_hours"`
}

type claimShareLinkInfo struct {
	ID        string     `json:"id"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type claimExpenseSummary struct {
	ID                string                  `json:"id"`
	Title             string                  `json:"title"`
	ExpenseDate       string                  `json:"expense_date"`
	PaidCurrency      string                  `json:"paid_currency"`
	SettleCurrency    string                  `json:"settle_currency"`
	SettleAmountMinor int64                   `json:"settle_amount_minor"`
	PaidByMemberID    string                  `json:"paid_by_member_id"`
	PaidByName        string                  `json:"paid_by_name"`
	AllocationStatus  domain.AllocationStatus `json:"allocation_status"`
	ExtraChargeMode   domain.ExtraChargeMode  `json:"extra_charge_mode"`
	SubtotalMinor     int64                   `json:"subtotal_minor"`
	TaxMinor          int64                   `json:"tax_minor"`
	TipMinor          int64                   `json:"tip_minor"`
	FeeMinor          int64                   `json:"fee_minor"`
	DiscountMinor     int64                   `json:"discount_minor"`
}

type claimPayerPayment struct {
	PaymentMethod string `json:"payment_method"`
	PaymentHandle string `json:"payment_handle"`
}

type claimParticipant struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	IsClaimed   bool   `json:"is_claimed"`
	IsPayer     bool   `json:"is_payer"`
}

type claimUnclaimedMember struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type claimViewResponse struct {
	ShareLink         claimShareLinkInfo            `json:"share_link"`
	GroupName         string                        `json:"group_name"`
	GroupID           string                        `json:"group_id,omitempty"`
	Expense           claimExpenseSummary           `json:"expense"`
	PayerPayment      *claimPayerPayment            `json:"payer_payment,omitempty"`
	ReceiptImageURL   string                        `json:"receipt_image_url,omitempty"`
	Items             []itemizedItemResponse        `json:"items"`
	MemberShares      []itemizedMemberShareResponse `json:"member_shares"`
	Progress          itemizedProgressResponse      `json:"progress"`
	Participants      []claimParticipant            `json:"participants"`
	UnclaimedMembers  []claimUnclaimedMember        `json:"unclaimed_members"`
	Authenticated     bool                          `json:"authenticated"`
	CurrentMemberID   string                        `json:"current_member_id,omitempty"`
	IsFullGroupMember bool                          `json:"is_full_group_member"`
	CanFinalize       bool                          `json:"can_finalize"`
}

type identifyClaimRequest struct {
	ClaimMemberID string `json:"claim_member_id"`
	DisplayName   string `json:"display_name"`
	PaymentMethod string `json:"payment_method"`
	PaymentHandle string `json:"payment_handle"`
}

type identifyClaimResponse struct {
	Member            groupMemberDTO `json:"member"`
	IsFullGroupMember bool           `json:"is_full_group_member"`
}

type claimCreateAllocationRequest struct {
	Action        string   `json:"action"`
	ItemID        string   `json:"item_id"`
	QuantityMilli int64    `json:"quantity_milli"`
	MemberIDs     []string `json:"member_ids"`
}

type claimUpdateAllocationRequest struct {
	Action        string   `json:"action"`
	QuantityMilli *int64   `json:"quantity_milli"`
	MemberIDs     []string `json:"member_ids"`
}

// ListShareLinks handles GET /api/v1/expenses/{id}/share-links.
func (h *ItemizedHandlers) ListShareLinks(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	if p.AuthMethod == AuthMethodBearer && !p.HasScope(auth.ScopeWriteExpenses) && !p.HasScope(auth.ScopeManageInvites) {
		WriteError(w, http.StatusForbidden, "INSUFFICIENT_SCOPE", "API token lacks write:expenses or manage:invites scope", map[string]any{
			"required_scopes": []string{auth.ScopeWriteExpenses, auth.ScopeManageInvites},
		})
		return
	}

	if _, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID); !ok {
		return
	}

	links, err := h.store.ListExpenseShareLinks(r.Context(), expenseID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	dtos := make([]shareLinkDTO, len(links))
	for i, l := range links {
		dtos[i] = h.buildShareLinkDTO(r, l)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"expense_id":  expenseID,
		"share_links": dtos,
	})
}

// CreateShareLink handles POST /api/v1/expenses/{id}/share-links.
func (h *ItemizedHandlers) CreateShareLink(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID)
	if !ok {
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Share links can only be created for itemized expenses", nil)
		return
	}

	var req createShareLinkRequest
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		writeDecodeError(w, err)
		return
	}

	hours := defaultShareLinkExpiresInHours
	if req.ExpiresInHours != nil {
		if *req.ExpiresInHours < 0 {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expires_in_hours must be >= 0", map[string]any{"field": "expires_in_hours"})
			return
		}
		hours = *req.ExpiresInHours
	}

	var expiresAt *time.Time
	if hours > 0 {
		expTime := time.Now().UTC().Truncate(time.Second).Add(time.Duration(hours) * time.Hour)
		expiresAt = &expTime
	}

	link, err := h.store.CreateExpenseShareLink(r.Context(), expenseID, p.User.ID, expiresAt)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	WriteJSON(w, http.StatusCreated, h.buildShareLinkDTO(r, *link))
}

// RevokeShareLink handles DELETE /api/v1/expenses/{id}/share-links/{linkId}.
func (h *ItemizedHandlers) RevokeShareLink(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	linkID := strings.TrimSpace(r.PathValue("linkId"))
	p := PrincipalFromContext(r.Context())

	if _, _, ok := h.requireExpenseGroupMember(w, r.Context(), expenseID, p.User.ID); !ok {
		return
	}

	if err := h.store.RevokeExpenseShareLink(r.Context(), expenseID, linkID); err != nil {
		if errors.Is(err, store.ErrShareLinkNotFound) {
			WriteError(w, http.StatusNotFound, "SHARE_LINK_NOT_FOUND", "Share link not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to revoke share link", nil)
		return
	}

	WriteJSON(w, http.StatusNoContent, nil)
}

// GetClaimView handles GET /api/v1/claim/{token} (public / optional auth).
func (h *ItemizedHandlers) GetClaimView(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	p := PrincipalFromContext(r.Context())

	link, exp, err := h.store.GetActiveShareLinkByToken(r.Context(), token)
	if err != nil {
		writeShareLinkError(w, err)
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	resp, err := h.buildClaimViewResponse(r.Context(), token, link, exp, p)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load claim view", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

// GetClaimReceiptImage handles GET /api/v1/claim/{token}/receipt.
func (h *ItemizedHandlers) GetClaimReceiptImage(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))

	_, exp, err := h.store.GetActiveShareLinkByToken(r.Context(), token)
	if err != nil {
		writeShareLinkError(w, err)
		return
	}

	rcp, err := h.store.GetReceiptByExpenseID(r.Context(), exp.ID)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "No receipt image is attached to this expense", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load receipt", nil)
		return
	}

	data, contentType, err := h.store.GetReceiptImage(r.Context(), rcp.ID)
	if err != nil {
		if errors.Is(err, store.ErrReceiptNotFound) {
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt image not found", nil)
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

// IdentifyViaClaimLink handles POST /api/v1/claim/{token}/identify (session-only).
func (h *ItemizedHandlers) IdentifyViaClaimLink(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	p := PrincipalFromContext(r.Context())

	var req identifyClaimRequest
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		writeDecodeError(w, err)
		return
	}

	pm := strings.ToLower(strings.TrimSpace(req.PaymentMethod))
	ph := strings.TrimSpace(req.PaymentHandle)
	if pm != "" && !domain.IsValidPaymentMethod(pm, true) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid payment_method", map[string]any{"field": "payment_method"})
		return
	}

	member, _, err := h.store.IdentifyViaShareLink(
		r.Context(),
		token,
		p.User.ID,
		strings.TrimSpace(req.ClaimMemberID),
		strings.TrimSpace(req.DisplayName),
		pm,
		ph,
	)
	if err != nil {
		if errors.Is(err, store.ErrShareLinkNotFound) || errors.Is(err, store.ErrShareLinkExpired) || errors.Is(err, store.ErrShareLinkRevoked) {
			writeShareLinkError(w, err)
			return
		}
		if errors.Is(err, store.ErrSeatAlreadyClaimed) {
			WriteError(w, http.StatusConflict, "SEAT_ALREADY_CLAIMED", "That member seat has already been claimed or does not exist", nil)
			return
		}
		if errors.Is(err, store.ErrInvalidName) {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "display_name"})
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to identify participant", nil)
		return
	}

	WriteJSON(w, http.StatusOK, identifyClaimResponse{
		Member:            toGroupMemberDTO(*member),
		IsFullGroupMember: member.AccessScope == domain.MemberAccessScopeGroup,
	})
}

// ClaimCreateAllocation handles POST /api/v1/claim/{token}/allocations (session-only).
func (h *ItemizedHandlers) ClaimCreateAllocation(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	p := PrincipalFromContext(r.Context())

	link, exp, err := h.store.GetActiveShareLinkByToken(r.Context(), token)
	if err != nil {
		writeShareLinkError(w, err)
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	callerMemberID, scope, granted, err := h.store.HasExpenseShareGrant(r.Context(), exp.ID, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify claim access", nil)
		return
	}
	if !granted {
		WriteError(w, http.StatusForbidden, "CLAIM_IDENTIFICATION_REQUIRED", "Identify yourself on this receipt link before claiming items", nil)
		return
	}

	if exp.AllocationStatus == domain.AllocationStatusFinalized {
		WriteError(w, http.StatusConflict, "EXPENSE_ALREADY_FINALIZED", "This itemized expense has already been finalized", nil)
		return
	}

	var req claimCreateAllocationRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	itemID := strings.TrimSpace(req.ItemID)
	if itemID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "item_id is required", map[string]any{"field": "item_id"})
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "toggle_self" {
		if _, err := h.store.ToggleSelfClaim(r.Context(), exp.ID, itemID, callerMemberID, p.User.ID); err != nil {
			writeItemizedStoreError(w, err)
			return
		}
		resp, err := h.buildClaimViewResponse(r.Context(), token, link, exp, p)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to reload claim view", nil)
			return
		}
		WriteJSON(w, http.StatusOK, resp)
		return
	}
	if action != "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Unsupported action; expected toggle_self or empty", map[string]any{"field": "action"})
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), exp.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}
	isManager := canUserManageClaimExpense(exp, p.User.ID, members, callerMemberID, scope)

	memberIDs := req.MemberIDs
	if len(memberIDs) == 0 {
		memberIDs = []string{callerMemberID}
	}
	if !isManager && !containsTrimmed(memberIDs, callerMemberID) {
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "Participants can only create allocations that include themselves", nil)
		return
	}

	if _, _, err := h.store.CreateItemAllocation(r.Context(), exp.ID, itemID, req.QuantityMilli, memberIDs, p.User.ID); err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	resp, err := h.buildClaimViewResponse(r.Context(), token, link, exp, p)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to reload claim view", nil)
		return
	}
	WriteJSON(w, http.StatusCreated, resp)
}

// ClaimUpdateAllocation handles PATCH /api/v1/claim/{token}/allocations/{allocationId} (session-only).
func (h *ItemizedHandlers) ClaimUpdateAllocation(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	allocationID := strings.TrimSpace(r.PathValue("allocationId"))
	p := PrincipalFromContext(r.Context())

	link, exp, err := h.store.GetActiveShareLinkByToken(r.Context(), token)
	if err != nil {
		writeShareLinkError(w, err)
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	callerMemberID, scope, granted, err := h.store.HasExpenseShareGrant(r.Context(), exp.ID, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify claim access", nil)
		return
	}
	if !granted {
		WriteError(w, http.StatusForbidden, "CLAIM_IDENTIFICATION_REQUIRED", "Identify yourself on this receipt link before editing allocations", nil)
		return
	}

	if exp.AllocationStatus == domain.AllocationStatusFinalized {
		WriteError(w, http.StatusConflict, "EXPENSE_ALREADY_FINALIZED", "This itemized expense has already been finalized", nil)
		return
	}

	var req claimUpdateAllocationRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	current, err := h.store.GetItemizedDetail(r.Context(), exp.ID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}
	alloc := findDomainAllocation(current.Items, allocationID)
	if alloc == nil {
		WriteError(w, http.StatusNotFound, "ALLOCATION_NOT_FOUND", "Allocation not found", nil)
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), exp.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}
	isManager := canUserManageClaimExpense(exp, p.User.ID, members, callerMemberID, scope)

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "join":
		if !containsTrimmed(alloc.MemberIDs, callerMemberID) {
			nextMembers := append(append([]string(nil), alloc.MemberIDs...), callerMemberID)
			if _, _, err := h.store.UpdateItemAllocation(r.Context(), exp.ID, alloc.ID, alloc.QuantityMilli, nextMembers); err != nil {
				writeItemizedStoreError(w, err)
				return
			}
		}

	case "leave":
		if containsTrimmed(alloc.MemberIDs, callerMemberID) {
			remaining := removeMemberID(alloc.MemberIDs, callerMemberID)
			if len(remaining) == 0 {
				if _, err := h.store.DeleteItemAllocation(r.Context(), exp.ID, alloc.ID); err != nil {
					writeItemizedStoreError(w, err)
					return
				}
			} else {
				if _, _, err := h.store.UpdateItemAllocation(r.Context(), exp.ID, alloc.ID, alloc.QuantityMilli, remaining); err != nil {
					writeItemizedStoreError(w, err)
					return
				}
			}
		}

	case "":
		inAlloc := containsTrimmed(alloc.MemberIDs, callerMemberID)
		if !isManager && !inAlloc {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You can only edit allocations that you participate in", nil)
			return
		}

		nextQty := alloc.QuantityMilli
		if req.QuantityMilli != nil {
			nextQty = *req.QuantityMilli
		}
		nextMembers := alloc.MemberIDs
		if req.MemberIDs != nil {
			if len(req.MemberIDs) == 0 {
				if _, err := h.store.DeleteItemAllocation(r.Context(), exp.ID, alloc.ID); err != nil {
					writeItemizedStoreError(w, err)
					return
				}
				resp, err := h.buildClaimViewResponse(r.Context(), token, link, exp, p)
				if err != nil {
					WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to reload claim view", nil)
					return
				}
				WriteJSON(w, http.StatusOK, resp)
				return
			}
			if !isManager && !containsTrimmed(req.MemberIDs, callerMemberID) {
				// Allow a participant to remove only themselves; forbid reassigning to others.
				expectedAfterLeave := removeMemberID(alloc.MemberIDs, callerMemberID)
				if !sameStringSet(req.MemberIDs, expectedAfterLeave) {
					WriteError(w, http.StatusForbidden, "FORBIDDEN", "Participants cannot reassign an allocation to exclude themselves", nil)
					return
				}
			}
			nextMembers = req.MemberIDs
		}

		if _, _, err := h.store.UpdateItemAllocation(r.Context(), exp.ID, alloc.ID, nextQty, nextMembers); err != nil {
			writeItemizedStoreError(w, err)
			return
		}

	default:
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Unsupported action; expected join, leave, or empty", map[string]any{"field": "action"})
		return
	}

	resp, err := h.buildClaimViewResponse(r.Context(), token, link, exp, p)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to reload claim view", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

// ClaimDeleteAllocation handles DELETE /api/v1/claim/{token}/allocations/{allocationId} (session-only).
func (h *ItemizedHandlers) ClaimDeleteAllocation(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	allocationID := strings.TrimSpace(r.PathValue("allocationId"))
	p := PrincipalFromContext(r.Context())

	link, exp, err := h.store.GetActiveShareLinkByToken(r.Context(), token)
	if err != nil {
		writeShareLinkError(w, err)
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	callerMemberID, scope, granted, err := h.store.HasExpenseShareGrant(r.Context(), exp.ID, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify claim access", nil)
		return
	}
	if !granted {
		WriteError(w, http.StatusForbidden, "CLAIM_IDENTIFICATION_REQUIRED", "Identify yourself on this receipt link before removing allocations", nil)
		return
	}

	if exp.AllocationStatus == domain.AllocationStatusFinalized {
		WriteError(w, http.StatusConflict, "EXPENSE_ALREADY_FINALIZED", "This itemized expense has already been finalized", nil)
		return
	}

	current, err := h.store.GetItemizedDetail(r.Context(), exp.ID)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}
	alloc := findDomainAllocation(current.Items, allocationID)
	if alloc == nil {
		WriteError(w, http.StatusNotFound, "ALLOCATION_NOT_FOUND", "Allocation not found", nil)
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), exp.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}
	isManager := canUserManageClaimExpense(exp, p.User.ID, members, callerMemberID, scope)

	if isManager {
		if _, err := h.store.DeleteItemAllocation(r.Context(), exp.ID, alloc.ID); err != nil {
			writeItemizedStoreError(w, err)
			return
		}
	} else {
		if !containsTrimmed(alloc.MemberIDs, callerMemberID) {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You can only remove allocations that you participate in", nil)
			return
		}
		remaining := removeMemberID(alloc.MemberIDs, callerMemberID)
		if len(remaining) == 0 {
			if _, err := h.store.DeleteItemAllocation(r.Context(), exp.ID, alloc.ID); err != nil {
				writeItemizedStoreError(w, err)
				return
			}
		} else {
			if _, _, err := h.store.UpdateItemAllocation(r.Context(), exp.ID, alloc.ID, alloc.QuantityMilli, remaining); err != nil {
				writeItemizedStoreError(w, err)
				return
			}
		}
	}

	resp, err := h.buildClaimViewResponse(r.Context(), token, link, exp, p)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to reload claim view", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

// ClaimFinalize handles POST /api/v1/claim/{token}/finalize (session-only, creator/owner).
func (h *ItemizedHandlers) ClaimFinalize(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	p := PrincipalFromContext(r.Context())

	link, exp, err := h.store.GetActiveShareLinkByToken(r.Context(), token)
	if err != nil {
		writeShareLinkError(w, err)
		return
	}
	if exp.SplitType != domain.SplitTypeItemized {
		WriteError(w, http.StatusBadRequest, "NOT_ITEMIZED_EXPENSE", "Expense is not itemized", nil)
		return
	}

	callerMemberID, scope, granted, err := h.store.HasExpenseShareGrant(r.Context(), exp.ID, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify claim access", nil)
		return
	}
	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), exp.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}

	if !granted || !canUserManageClaimExpense(exp, p.User.ID, members, callerMemberID, scope) {
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "Only the expense creator or a group owner can finalize this receipt", nil)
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
		exp.ID,
		strategy,
		strings.TrimSpace(req.FallbackMemberID),
		req.FallbackMemberIDs,
		p.User.ID,
	)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	resp, err := h.buildClaimViewResponse(r.Context(), token, link, detail.Expense, p)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to reload claim view", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (h *ItemizedHandlers) buildClaimViewResponse(
	ctx context.Context,
	token string,
	link *domain.ExpenseShareLink,
	exp *domain.Expense,
	p *Principal,
) (claimViewResponse, error) {
	detail, err := h.store.GetItemizedDetail(ctx, exp.ID)
	if err != nil {
		return claimViewResponse{}, err
	}
	group, err := h.store.LoadGroupSummary(ctx, detail.Expense.GroupID)
	if err != nil {
		return claimViewResponse{}, err
	}
	members, err := h.store.LoadGroupMembersWithPayout(ctx, detail.Expense.GroupID)
	if err != nil {
		return claimViewResponse{}, err
	}

	memberNames := indexMemberNames(members)
	itemsResp, memberSharesResp, progressResp := buildItemizedBreakdownResponses(detail, memberNames)

	var payer domain.GroupMember
	participants := make([]claimParticipant, 0, len(members))
	unclaimed := make([]claimUnclaimedMember, 0)
	for _, m := range members {
		isPayer := m.ID == detail.Expense.PaidByMemberID
		if isPayer {
			payer = m
		}
		participants = append(participants, claimParticipant{
			ID:          m.ID,
			DisplayName: m.DisplayName,
			IsClaimed:   m.UserID != nil,
			IsPayer:     isPayer,
		})
		if m.UserID == nil {
			unclaimed = append(unclaimed, claimUnclaimedMember{
				ID:          m.ID,
				DisplayName: m.DisplayName,
			})
		}
	}

	authenticated := p != nil && p.User != nil
	var (
		currentMemberID   string
		isFullGroupMember bool
		canFinalize       bool
		groupID           string
		payerPayment      *claimPayerPayment
	)

	if authenticated {
		memberID, scope, granted, grantErr := h.store.HasExpenseShareGrant(ctx, detail.Expense.ID, p.User.ID)
		if grantErr != nil {
			return claimViewResponse{}, grantErr
		}
		if granted {
			currentMemberID = memberID
			isFullGroupMember = scope == domain.MemberAccessScopeGroup
			if isFullGroupMember {
				groupID = group.ID
			}
			canFinalize = canUserManageClaimExpense(detail.Expense, p.User.ID, members, memberID, scope)
			if payer.PaymentMethod != "" || payer.PaymentHandle != "" {
				payerPayment = &claimPayerPayment{
					PaymentMethod: payer.PaymentMethod,
					PaymentHandle: payer.PaymentHandle,
				}
			}
		}
	}

	var receiptImageURL string
	if detail.ReceiptID != nil && strings.TrimSpace(*detail.ReceiptID) != "" {
		receiptImageURL = "/api/v1/claim/" + token + "/receipt"
	}

	return claimViewResponse{
		ShareLink: claimShareLinkInfo{
			ID:        link.ID,
			ExpiresAt: link.ExpiresAt,
		},
		GroupName: group.Name,
		GroupID:   groupID,
		Expense: claimExpenseSummary{
			ID:                detail.Expense.ID,
			Title:             detail.Expense.Title,
			ExpenseDate:       detail.Expense.ExpenseDate,
			PaidCurrency:      detail.Expense.PaidCurrency,
			SettleCurrency:    detail.Expense.SettleCurrency,
			SettleAmountMinor: detail.Expense.SettleAmountMinor,
			PaidByMemberID:    detail.Expense.PaidByMemberID,
			PaidByName:        payer.DisplayName,
			AllocationStatus:  detail.Expense.AllocationStatus,
			ExtraChargeMode:   detail.Expense.ExtraChargeMode,
			SubtotalMinor:     detail.Calculation.ItemsSubtotalMinor,
			TaxMinor:          detail.Calculation.TaxMinor,
			TipMinor:          detail.Calculation.TipMinor,
			FeeMinor:          detail.Calculation.FeeMinor,
			DiscountMinor:     detail.Calculation.DiscountMinor,
		},
		PayerPayment:      payerPayment,
		ReceiptImageURL:   receiptImageURL,
		Items:             itemsResp,
		MemberShares:      memberSharesResp,
		Progress:          progressResp,
		Participants:      participants,
		UnclaimedMembers:  unclaimed,
		Authenticated:     authenticated,
		CurrentMemberID:   currentMemberID,
		IsFullGroupMember: isFullGroupMember,
		CanFinalize:       canFinalize,
	}, nil
}

func (h *ItemizedHandlers) buildShareLinkDTO(r *http.Request, link domain.ExpenseShareLink) shareLinkDTO {
	return shareLinkDTO{
		ID:        link.ID,
		Token:     link.Token,
		ShareURL:  h.buildClaimURL(r, link.Token),
		CreatedBy: link.CreatedBy,
		ExpiresAt: link.ExpiresAt,
		RevokedAt: link.RevokedAt,
		CreatedAt: link.CreatedAt,
		Active:    isShareLinkActive(link, time.Now().UTC()),
	}
}

func (h *ItemizedHandlers) buildClaimURL(r *http.Request, token string) string {
	base := strings.TrimRight(strings.TrimSpace(h.cfg.BaseURL), "/")
	if base != "" {
		return base + "/claim/" + token
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(firstForwardedProto(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimSpace(r.Host) + "/claim/" + token
	}
	return "/claim/" + token
}

func isShareLinkActive(link domain.ExpenseShareLink, now time.Time) bool {
	if link.RevokedAt != nil {
		return false
	}
	if link.ExpiresAt != nil && !link.ExpiresAt.After(now) {
		return false
	}
	return true
}

func canUserManageClaimExpense(
	exp *domain.Expense,
	userID string,
	members []domain.GroupMember,
	callerMemberID string,
	scope domain.MemberAccessScope,
) bool {
	if exp != nil && exp.CreatedBy == userID {
		return true
	}
	if scope != domain.MemberAccessScopeGroup {
		return false
	}
	for _, m := range members {
		if m.ID == callerMemberID && m.Role == domain.MemberRoleOwner {
			return true
		}
	}
	return false
}

func writeShareLinkError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrShareLinkNotFound):
		WriteError(w, http.StatusNotFound, "SHARE_LINK_NOT_FOUND", "Share link not found", nil)
	case errors.Is(err, store.ErrShareLinkExpired):
		WriteError(w, http.StatusGone, "SHARE_LINK_EXPIRED", "This share link has expired", nil)
	case errors.Is(err, store.ErrShareLinkRevoked):
		WriteError(w, http.StatusGone, "SHARE_LINK_REVOKED", "This share link has been revoked", nil)
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load share link", nil)
	}
}

func containsTrimmed(list []string, target string) bool {
	target = strings.TrimSpace(target)
	for _, v := range list {
		if strings.TrimSpace(v) == target {
			return true
		}
	}
	return false
}

func removeMemberID(list []string, target string) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		if strings.TrimSpace(v) != target {
			out = append(out, v)
		}
	}
	return out
}

func sameStringSet(a, b []string) bool {
	setA := make(map[string]struct{}, len(a))
	for _, v := range a {
		v = strings.TrimSpace(v)
		if v != "" {
			setA[v] = struct{}{}
		}
	}
	setB := make(map[string]struct{}, len(b))
	for _, v := range b {
		v = strings.TrimSpace(v)
		if v != "" {
			setB[v] = struct{}{}
		}
	}
	if len(setA) != len(setB) {
		return false
	}
	for k := range setA {
		if _, ok := setB[k]; !ok {
			return false
		}
	}
	return true
}
