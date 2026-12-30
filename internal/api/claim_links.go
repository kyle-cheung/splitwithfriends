package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func (h *ItemizedHandlers) registerSharedExpenseRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/shared/{token}", h.GetSharedExpense)
	mux.HandleFunc("POST /api/v1/shared/{token}/join", RequireAuth("", RequireSession(h.JoinSharedExpense)))
}

type shareLinkRequest struct {
	Reset bool `json:"reset"`
}

type shareLinkResponse struct {
	ShareToken string `json:"share_token"`
	SharePath  string `json:"share_path"`
	ShareURL   string `json:"share_url"`
}

type joinSharedExpenseRequest struct {
	MemberID    string `json:"member_id"`
	DisplayName string `json:"display_name"`
}

type sharedMemberDTO struct {
	ID            string            `json:"id"`
	DisplayName   string            `json:"display_name"`
	IsClaimed     bool              `json:"is_claimed"`
	UserID        *string           `json:"user_id,omitempty"`
	Role          domain.MemberRole `json:"role,omitempty"`
	AccessScope   string            `json:"access_scope,omitempty"`
	PaymentMethod string            `json:"payment_method,omitempty"`
	PaymentHandle string            `json:"payment_handle,omitempty"`
	JoinedAt      time.Time         `json:"joined_at"`
	ClaimedAt     *time.Time        `json:"claimed_at,omitempty"`
}

type sharedExpenseResponse struct {
	GroupID            string                      `json:"group_id"`
	GroupName          string                      `json:"group_name"`
	Authenticated      bool                        `json:"authenticated"`
	IsGroupMember      bool                        `json:"is_group_member"`
	ViewerMemberID     *string                     `json:"viewer_member_id"`
	CanAssignOthers    bool                        `json:"can_assign_others"`
	CanAccessReceipt   bool                        `json:"can_access_receipt"`
	ClaimableMemberIDs []string                    `json:"claimable_member_ids"`
	ViewerPayableMinor *int64                      `json:"viewer_payable_minor,omitempty"`
	ViewerNetSettled   bool                        `json:"viewer_net_settled,omitempty"`
	Expense            expenseResponse             `json:"expense"`
	Items              []domain.ExpenseItem        `json:"items"`
	Members            []sharedMemberDTO           `json:"members"`
	Summary            split.ItemizedCompileResult `json:"summary"`
	HasReceipt         bool                        `json:"has_receipt"`
	ReceiptID          *string                     `json:"receipt_id,omitempty"`
}

// GetOrCreateShareLink handles POST /api/v1/expenses/{id}/share-link.
// Full group members only (write:expenses). Returns the durable share token (or rotates it when reset=true).
func (h *ItemizedHandlers) GetOrCreateShareLink(w http.ResponseWriter, r *http.Request) {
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

	var req shareLinkRequest
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		writeDecodeError(w, err)
		return
	}

	token, err := h.store.GetOrCreateExpenseShareToken(r.Context(), expenseID, req.Reset)
	if err != nil {
		writeItemizedStoreError(w, err)
		return
	}

	WriteJSON(w, http.StatusOK, shareLinkResponse{
		ShareToken: token,
		SharePath:  "/e/" + token,
		ShareURL:   h.buildSharedExpenseURL(r, token),
	})
}

// GetSharedExpense handles GET /api/v1/shared/{token} (optional auth public preview).
func (h *ItemizedHandlers) GetSharedExpense(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	p := PrincipalFromContext(r.Context())

	// Only personalize responses for browser sessions or Bearer tokens with read:groups.
	effectivePrincipal := p
	if p != nil && p.AuthMethod == AuthMethodBearer && !p.HasScope(auth.ScopeReadGroups) {
		effectivePrincipal = nil
	}

	viewerUserID := ""
	if effectivePrincipal != nil && effectivePrincipal.User != nil {
		viewerUserID = effectivePrincipal.User.ID
	}

	preview, err := h.store.GetSharedExpensePreviewForUser(r.Context(), token, viewerUserID)
	if err != nil {
		if errors.Is(err, store.ErrShareLinkNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Shared expense not found", nil)
			return
		}
		writeItemizedStoreError(w, err)
		return
	}

	resp, err := h.buildSharedExpenseResponse(r.Context(), preview, effectivePrincipal)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load shared expense", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

// JoinSharedExpense handles POST /api/v1/shared/{token}/join (strictly session-only).
func (h *ItemizedHandlers) JoinSharedExpense(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	p := PrincipalFromContext(r.Context())

	var req joinSharedExpenseRequest
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		writeDecodeError(w, err)
		return
	}

	if _, _, _, err := h.store.GrantExpenseShareAccess(
		r.Context(),
		token,
		p.User.ID,
		strings.TrimSpace(req.MemberID),
		strings.TrimSpace(req.DisplayName),
	); err != nil {
		switch {
		case errors.Is(err, store.ErrShareLinkNotFound):
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Shared expense not found", nil)
		case errors.Is(err, store.ErrSeatRequiresGroupInvite):
			WriteError(w, http.StatusConflict, "SEAT_REQUIRES_GROUP_INVITE", "That member seat has activity on other group expenses and requires a group invite link to claim", nil)
		case errors.Is(err, store.ErrSeatMergeConflict):
			WriteError(w, http.StatusConflict, "SEAT_MERGE_CONFLICT", "Cannot merge your guest seat into this member because both have activity on the same expense or settlement", nil)
		case errors.Is(err, store.ErrSeatAlreadyClaimed):
			WriteError(w, http.StatusConflict, "SEAT_ALREADY_CLAIMED", "That member seat has already been claimed or does not exist", nil)
		case errors.Is(err, store.ErrInvalidName):
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "display_name"})
		case errors.Is(err, store.ErrNotFound):
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Resource not found", nil)
		default:
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to join shared expense", nil)
		}
		return
	}

	preview, err := h.store.GetSharedExpensePreviewForUser(r.Context(), token, p.User.ID)
	if err != nil {
		if errors.Is(err, store.ErrShareLinkNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Shared expense not found", nil)
			return
		}
		writeItemizedStoreError(w, err)
		return
	}

	resp, err := h.buildSharedExpenseResponse(r.Context(), preview, p)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load shared expense", nil)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (h *ItemizedHandlers) buildSharedExpenseResponse(
	ctx context.Context,
	preview *store.SharedExpensePreview,
	p *Principal,
) (sharedExpenseResponse, error) {
	detail := preview.Detail
	authenticated := p != nil && p.User != nil

	var (
		viewerMemberID   *string
		isGroupMember    bool
		canAssignOthers  bool
		hasExpenseAccess bool
	)

	if authenticated {
		member, isFullGroup, err := h.store.CanUserAccessExpense(ctx, detail.Expense.ID, p.User.ID)
		if err == nil {
			id := member.ID
			viewerMemberID = &id
			isGroupMember = isFullGroup
			canAssignOthers = isFullGroup
			hasExpenseAccess = true
		} else if !errors.Is(err, store.ErrForbidden) {
			return sharedExpenseResponse{}, err
		}
	}

	payerID := ""
	if detail.Expense != nil {
		payerID = detail.Expense.PaidByMemberID
	}

	rawMembers := detail.Members
	if rawMembers == nil {
		rawMembers = []domain.GroupMember{}
	}
	memberDTOs := make([]sharedMemberDTO, 0, len(rawMembers))
	for _, m := range rawMembers {
		dto := sharedMemberDTO{
			ID:          m.ID,
			DisplayName: m.DisplayName,
			IsClaimed:   m.UserID != nil,
			JoinedAt:    m.JoinedAt,
		}
		if hasExpenseAccess {
			dto.UserID = m.UserID
			dto.Role = m.Role
			scope := string(m.AccessScope)
			if scope == "" {
				scope = string(domain.MemberAccessScopeGroup)
			}
			dto.AccessScope = scope
			dto.ClaimedAt = m.ClaimedAt
			if m.ID == payerID {
				dto.PaymentMethod = m.PaymentMethod
				dto.PaymentHandle = m.PaymentHandle
			}
		}
		memberDTOs = append(memberDTOs, dto)
	}

	items := detail.Items
	if items == nil {
		items = []domain.ExpenseItem{}
	}
	summary := detail.Summary
	if summary.Members == nil {
		summary.Members = []split.ItemizedMemberBreakdown{}
	}
	if summary.Splits == nil {
		summary.Splits = []domain.ExpenseSplit{}
	}
	claimable := preview.ClaimableMemberIDs
	if claimable == nil {
		claimable = []string{}
	}

	canAccessReceipt := authenticated && hasExpenseAccess
	var receiptID *string
	if canAccessReceipt {
		receiptID = detail.ReceiptID
	}

	expResp := buildExpenseResponse(*detail.Expense, indexMemberNames(rawMembers))
	if !hasExpenseAccess {
		expResp.CreatedBy = ""
	}
	if !canAccessReceipt {
		expResp.ReceiptID = nil
	}

	return sharedExpenseResponse{
		GroupID:            preview.GroupID,
		GroupName:          preview.GroupName,
		Authenticated:      authenticated,
		IsGroupMember:      isGroupMember,
		ViewerMemberID:     viewerMemberID,
		CanAssignOthers:    canAssignOthers,
		CanAccessReceipt:   canAccessReceipt,
		ClaimableMemberIDs: claimable,
		ViewerPayableMinor: preview.ViewerPayableMinor,
		ViewerNetSettled:   preview.ViewerNetSettled,
		Expense:            expResp,
		Items:              items,
		Members:            memberDTOs,
		Summary:            summary,
		HasReceipt:         detail.HasReceipt,
		ReceiptID:          receiptID,
	}, nil
}

func (h *ItemizedHandlers) buildSharedExpenseURL(r *http.Request, token string) string {
	base := strings.TrimRight(strings.TrimSpace(h.cfg.BaseURL), "/")
	if base != "" {
		return base + "/e/" + token
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(firstForwardedProto(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimSpace(r.Host) + "/e/" + token
	}
	return "/e/" + token
}
