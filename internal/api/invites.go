package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

func (h *GroupHandlers) registerInviteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/groups/{id}/invites", RequireAuth(auth.ScopeManageInvites, h.GetInvite))
	mux.HandleFunc("POST /api/v1/groups/{id}/invites/rotate", RequireAuth(auth.ScopeManageInvites, WithIdempotency(h.store, h.RotateInvite)))

	// Public invite preview (works both unauthenticated and authenticated).
	mux.HandleFunc("GET /api/v1/join/{token}", h.PreviewInvite)

	// Session-authenticated join via invite token (Bearer tokens are not permitted).
	mux.HandleFunc("POST /api/v1/join/{token}", RequireAuth("", RequireSession(h.JoinByToken)))
}

type inviteResponse struct {
	GroupID                      string `json:"group_id"`
	InviteToken                  string `json:"invite_token"`
	InviteURL                    string `json:"invite_url"`
	BackfillEligibleExpenseCount int    `json:"backfill_eligible_expense_count"`
}

type invitePreviewResponse struct {
	GroupID                      string           `json:"group_id"`
	GroupName                    string           `json:"group_name"`
	Emoji                        string           `json:"emoji"`
	DefaultCurrency              string           `json:"default_currency"`
	AvailableCurrencies          []string         `json:"available_currencies"`
	MemberCount                  int              `json:"member_count"`
	UnclaimedMembers             []groupMemberDTO `json:"unclaimed_members"`
	BackfillEligibleExpenseCount int              `json:"backfill_eligible_expense_count"`
	BackfillEligibleCount        int              `json:"backfill_eligible_count"`
	AlreadyMember                bool             `json:"already_member"`
	CurrentMemberID              string           `json:"current_member_id,omitempty"`
	ExistingGuestMemberID        *string          `json:"existing_guest_member_id,omitempty"`
}

type joinGroupRequest struct {
	ClaimMemberID                string  `json:"claim_member_id"`
	DisplayName                  string  `json:"display_name"`
	PaymentMethod                *string `json:"payment_method"`
	PaymentHandle                *string `json:"payment_handle"`
	AddToHistoricalEqualExpenses *bool   `json:"add_to_historical_equal_expenses"`
	BackfillHistorical           *bool   `json:"backfill_historical"`
}

type joinGroupResponse struct {
	Group                  groupDTO       `json:"group"`
	Member                 groupMemberDTO `json:"member"`
	BackfilledExpenseCount int            `json:"backfilled_expense_count"`
}

// GetInvite handles GET /api/v1/groups/{id}/invites.
// Requires session authentication or an API token with manage:invites scope.
func (h *GroupHandlers) GetInvite(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))
	group, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID)
	if !ok {
		return
	}

	backfillCount, err := h.store.CountBackfillEligibleExpenses(r.Context(), group.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to compute eligible historical expenses", nil)
		return
	}

	WriteJSON(w, http.StatusOK, inviteResponse{
		GroupID:                      group.ID,
		InviteToken:                  group.InviteToken,
		InviteURL:                    h.buildInviteURL(r, group.InviteToken),
		BackfillEligibleExpenseCount: backfillCount,
	})
}

// RotateInvite handles POST /api/v1/groups/{id}/invites/rotate.
func (h *GroupHandlers) RotateInvite(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))

	if _, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID); !ok {
		return
	}

	newToken, err := h.store.RotateInviteToken(r.Context(), groupID)
	if err != nil {
		writeGroupStoreError(w, err)
		return
	}

	backfillCount, err := h.store.CountBackfillEligibleExpenses(r.Context(), groupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to compute eligible historical expenses", nil)
		return
	}

	WriteJSON(w, http.StatusOK, inviteResponse{
		GroupID:                      groupID,
		InviteToken:                  newToken,
		InviteURL:                    h.buildInviteURL(r, newToken),
		BackfillEligibleExpenseCount: backfillCount,
	})
}

// PreviewInvite handles GET /api/v1/join/{token} (public; works unauthenticated or authenticated).
func (h *GroupHandlers) PreviewInvite(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.PathValue("token"))
	group, err := h.store.GetGroupByInviteToken(r.Context(), token)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusNotFound, "INVITE_NOT_FOUND", "Invite link is invalid or has been rotated", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load invite preview", nil)
		return
	}

	members, err := h.store.ListGroupMembers(r.Context(), group.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}

	backfillCount, err := h.store.CountBackfillEligibleExpenses(r.Context(), group.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to compute eligible historical expenses", nil)
		return
	}

	p := PrincipalFromContext(r.Context())
	unclaimed := make([]groupMemberDTO, 0)
	alreadyMember := false
	currentMemberID := ""
	var existingGuestMemberID *string

	for _, m := range members {
		if m.UserID == nil {
			unclaimed = append(unclaimed, toGroupMemberDTO(m))
		} else if p != nil && p.User != nil && *m.UserID == p.User.ID {
			if m.AccessScope == "" || m.AccessScope == domain.MemberAccessScopeGroup {
				alreadyMember = true
				currentMemberID = m.ID
			} else {
				id := m.ID
				existingGuestMemberID = &id
			}
		}
	}

	avail := group.AvailableCurrencies
	if avail == nil {
		avail = []string{group.DefaultCurrency}
	}

	WriteJSON(w, http.StatusOK, invitePreviewResponse{
		GroupID:                      group.ID,
		GroupName:                    group.Name,
		Emoji:                        group.Emoji,
		DefaultCurrency:              group.DefaultCurrency,
		AvailableCurrencies:          avail,
		MemberCount:                  len(members),
		UnclaimedMembers:             unclaimed,
		BackfillEligibleExpenseCount: backfillCount,
		BackfillEligibleCount:        backfillCount,
		AlreadyMember:                alreadyMember,
		CurrentMemberID:              currentMemberID,
		ExistingGuestMemberID:        existingGuestMemberID,
	})
}

// JoinByToken handles POST /api/v1/join/{token}.
func (h *GroupHandlers) JoinByToken(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	token := strings.TrimSpace(r.PathValue("token"))

	var req joinGroupRequest
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, ErrEmptyBody) {
		writeDecodeError(w, err)
		return
	}

	// Validate optional payout preferences before mutating membership.
	updatePayment := false
	nextPaymentMethod := p.User.PaymentMethod
	nextPaymentHandle := p.User.PaymentHandle
	if req.PaymentMethod != nil {
		pm := strings.ToLower(strings.TrimSpace(*req.PaymentMethod))
		if !domain.IsValidPaymentMethod(pm, true) {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid payment method", map[string]any{"field": "payment_method"})
			return
		}
		if pm != "" || req.PaymentHandle != nil {
			nextPaymentMethod = pm
			updatePayment = true
		}
	}
	if req.PaymentHandle != nil {
		ph := strings.TrimSpace(*req.PaymentHandle)
		if ph != "" || req.PaymentMethod != nil {
			nextPaymentHandle = ph
			updatePayment = true
		}
	}

	claimMemberID := strings.TrimSpace(req.ClaimMemberID)
	var (
		group           *domain.Group
		member          *domain.GroupMember
		backfilledCount int
		err             error
	)

	if claimMemberID != "" {
		group, member, err = h.store.JoinGroupClaimSeat(r.Context(), token, p.User.ID, claimMemberID)
	} else {
		displayName := strings.TrimSpace(req.DisplayName)
		if displayName == "" {
			displayName = p.User.Name
		}
		backfill := false
		if req.AddToHistoricalEqualExpenses != nil {
			backfill = *req.AddToHistoricalEqualExpenses
		} else if req.BackfillHistorical != nil {
			backfill = *req.BackfillHistorical
		}
		auditCtx := withAuditActor(r.Context(), p, "", displayName)
		group, member, backfilledCount, err = h.store.JoinGroupAsNewMember(
			auditCtx,
			token,
			p.User.ID,
			displayName,
			backfill,
		)
	}
	if err != nil {
		writeGroupStoreError(w, err)
		return
	}

	if updatePayment {
		if err := h.store.UpdateUserPaymentInfo(r.Context(), p.User.ID, nextPaymentMethod, nextPaymentHandle); err == nil {
			if refreshed, reloadErr := h.store.GetMemberByID(r.Context(), group.ID, member.ID); reloadErr == nil {
				member = refreshed
			}
		}
	}

	groupResp, err := h.buildGroupDTO(r.Context(), *group, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load joined group details", nil)
		return
	}

	WriteJSON(w, http.StatusOK, joinGroupResponse{
		Group:                  groupResp,
		Member:                 toGroupMemberDTO(*member),
		BackfilledExpenseCount: backfilledCount,
	})
}

func (h *GroupHandlers) buildInviteURL(r *http.Request, token string) string {
	base := strings.TrimRight(strings.TrimSpace(h.cfg.BaseURL), "/")
	if base != "" {
		return base + "/join/" + token
	}
	if r != nil && strings.TrimSpace(r.Host) != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(firstForwardedProto(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
		return scheme + "://" + strings.TrimSpace(r.Host) + "/join/" + token
	}
	return "/join/" + token
}

func firstForwardedProto(v string) string {
	v = strings.TrimSpace(v)
	if idx := strings.IndexByte(v, ','); idx >= 0 {
		v = strings.TrimSpace(v[:idx])
	}
	return v
}
