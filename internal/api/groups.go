package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

// GroupHandlers serves group, member, and invite/join HTTP endpoints.
type GroupHandlers struct {
	store *store.Store
	cfg   config.Config
}

// NewGroupHandlers constructs a GroupHandlers instance.
func NewGroupHandlers(st *store.Store, cfg config.Config) *GroupHandlers {
	return &GroupHandlers{
		store: st,
		cfg:   cfg,
	}
}

// RegisterRoutes registers all group, member, invite, and join endpoints on mux.
func (h *GroupHandlers) RegisterRoutes(mux *http.ServeMux) {
	// Groups
	mux.HandleFunc("GET /api/v1/groups", RequireAuth(auth.ScopeReadGroups, h.ListGroups))
	mux.HandleFunc("POST /api/v1/groups", RequireAuth(auth.ScopeManageGroups, WithIdempotency(h.store, h.CreateGroup)))
	mux.HandleFunc("GET /api/v1/groups/{id}", RequireAuth(auth.ScopeReadGroups, h.GetGroup))
	mux.HandleFunc("PATCH /api/v1/groups/{id}", RequireAuth(auth.ScopeManageGroups, h.UpdateGroup))
	mux.HandleFunc("DELETE /api/v1/groups/{id}", RequireAuth(auth.ScopeManageGroups, h.DeleteGroup))
	mux.HandleFunc("PUT /api/v1/groups/{id}/archive", RequireAuth(auth.ScopeManageGroups, h.SetGroupArchive))

	// Members
	mux.HandleFunc("GET /api/v1/groups/{id}/members", RequireAuth(auth.ScopeReadGroups, h.ListMembers))
	mux.HandleFunc("POST /api/v1/groups/{id}/members", RequireAuth(auth.ScopeManageGroups, WithIdempotency(h.store, h.AddMember)))
	mux.HandleFunc("PATCH /api/v1/groups/{id}/members/{memberId}", RequireAuth(auth.ScopeManageGroups, h.UpdateMember))
	mux.HandleFunc("DELETE /api/v1/groups/{id}/members/{memberId}", RequireAuth(auth.ScopeManageGroups, h.RemoveMember))
	mux.HandleFunc("POST /api/v1/groups/{id}/members/{memberId}/release", RequireAuth(auth.ScopeManageGroups, WithIdempotency(h.store, h.ReleaseSeat)))

	// Invites & Join
	h.registerInviteRoutes(mux)
}

type groupMemberDTO struct {
	ID            string            `json:"id"`
	GroupID       string            `json:"group_id"`
	UserID        *string           `json:"user_id"`
	DisplayName   string            `json:"display_name"`
	Role          domain.MemberRole `json:"role"`
	AccessScope   string            `json:"access_scope"`
	PaymentMethod string            `json:"payment_method"`
	PaymentHandle string            `json:"payment_handle"`
	JoinedAt      time.Time         `json:"joined_at"`
	ClaimedAt     *time.Time        `json:"claimed_at"`
}

type groupDTO struct {
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	Emoji                string             `json:"emoji"`
	DefaultCurrency      string             `json:"default_currency"`
	AvailableCurrencies  []string           `json:"available_currencies"`
	DefaultSplitType     domain.SplitType   `json:"default_split_type"`
	CreatedBy            string             `json:"created_by"`
	CreatedAt            time.Time          `json:"created_at"`
	Status               domain.GroupStatus `json:"status"`
	LastActivityAt       time.Time          `json:"last_activity_at"`
	Members              []groupMemberDTO   `json:"members"`
	TotalSpendByCurrency map[string]int64   `json:"total_spend_by_currency"`
}

type createGroupRequest struct {
	Name                string           `json:"name"`
	Emoji               string           `json:"emoji"`
	DefaultCurrency     string           `json:"default_currency"`
	AvailableCurrencies []string         `json:"available_currencies"`
	DefaultSplitType    domain.SplitType `json:"default_split_type"`
	InitialMembers      []string         `json:"initial_members"`
	InitialMemberNames  []string         `json:"initial_member_names"`
}

type updateGroupRequest struct {
	Name                *string           `json:"name"`
	Emoji               *string           `json:"emoji"`
	DefaultCurrency     *string           `json:"default_currency"`
	AvailableCurrencies *[]string         `json:"available_currencies"`
	DefaultSplitType    *domain.SplitType `json:"default_split_type"`
}

type setGroupArchiveRequest struct {
	Archived *bool `json:"archived"`
}

type addMemberRequest struct {
	DisplayName                  string `json:"display_name"`
	BackfillHistorical           *bool  `json:"backfill_historical"`
	AddToHistoricalEqualExpenses *bool  `json:"add_to_historical_equal_expenses"`
}

type addMemberResponse struct {
	groupMemberDTO
	BackfilledExpenseCount int `json:"backfilled_expense_count"`
}

type updateMemberRequest struct {
	DisplayName *string            `json:"display_name"`
	Role        *domain.MemberRole `json:"role"`
}

func toGroupMemberDTO(m domain.GroupMember) groupMemberDTO {
	scope := string(m.AccessScope)
	if scope == "" {
		scope = string(domain.MemberAccessScopeGroup)
	}
	return groupMemberDTO{
		ID:            m.ID,
		GroupID:       m.GroupID,
		UserID:        m.UserID,
		DisplayName:   m.DisplayName,
		Role:          m.Role,
		AccessScope:   scope,
		PaymentMethod: m.PaymentMethod,
		PaymentHandle: m.PaymentHandle,
		JoinedAt:      m.JoinedAt,
		ClaimedAt:     m.ClaimedAt,
	}
}

func toGroupMemberDTOs(members []domain.GroupMember) []groupMemberDTO {
	out := make([]groupMemberDTO, len(members))
	for i, m := range members {
		out[i] = toGroupMemberDTO(m)
	}
	return out
}

func toGroupDTO(g domain.Group, members []domain.GroupMember, totalSpend map[string]int64, status domain.GroupStatus, lastActivityAt time.Time) groupDTO {
	avail := g.AvailableCurrencies
	if avail == nil {
		avail = []string{g.DefaultCurrency}
	}
	if totalSpend == nil {
		totalSpend = make(map[string]int64)
	}
	return groupDTO{
		ID:                   g.ID,
		Name:                 g.Name,
		Emoji:                g.Emoji,
		DefaultCurrency:      g.DefaultCurrency,
		AvailableCurrencies:  avail,
		DefaultSplitType:     g.DefaultSplitType,
		CreatedBy:            g.CreatedBy,
		CreatedAt:            g.CreatedAt,
		Status:               status,
		LastActivityAt:       lastActivityAt,
		Members:              toGroupMemberDTOs(members),
		TotalSpendByCurrency: totalSpend,
	}
}

func buildGroupDTO(ctx context.Context, st *store.Store, g domain.Group, viewerUserID string) (groupDTO, error) {
	members, err := st.ListGroupMembers(ctx, g.ID)
	if err != nil {
		return groupDTO{}, err
	}
	spend, err := st.GetTotalSpendByCurrency(ctx, g.ID)
	if err != nil {
		return groupDTO{}, err
	}
	archiveState, err := st.GetGroupArchiveState(ctx, g.ID, viewerUserID)
	if err != nil {
		return groupDTO{}, err
	}
	return groupDTOWithArchiveState(g, members, spend, archiveState), nil
}

func groupDTOWithArchiveState(g domain.Group, members []domain.GroupMember, spend map[string]int64, archiveState *store.GroupArchiveState) groupDTO {
	lastActivityAt := g.CreatedAt
	if archiveState.LastExpenseAt != nil {
		lastActivityAt = *archiveState.LastExpenseAt
	}

	status := domain.GroupStatusActive
	if domain.GroupArchived(archiveState.Choice, archiveState.LastExpenseAt, archiveState.MemberSince, time.Now().UTC()) {
		status = domain.GroupStatusArchived
	}

	return toGroupDTO(g, members, spend, status, lastActivityAt)
}

func (h *GroupHandlers) buildGroupDTO(ctx context.Context, g domain.Group, viewerUserID string) (groupDTO, error) {
	return buildGroupDTO(ctx, h.store, g, viewerUserID)
}

// requireGroupMember verifies the group exists and the caller is a member of it.
// Returns (group, member, true) on success, or writes a 404/403/500 error and returns false.
func (h *GroupHandlers) requireGroupMember(w http.ResponseWriter, r *http.Request, groupID, userID string) (*domain.Group, *domain.GroupMember, bool) {
	group, err := h.store.GetGroup(r.Context(), groupID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
			return nil, nil, false
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group", nil)
		return nil, nil, false
	}

	member, err := h.store.GetMemberByUserID(r.Context(), groupID, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
			return nil, nil, false
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify group membership", nil)
		return nil, nil, false
	}

	return group, member, true
}

// ListGroups handles GET /api/v1/groups.
func (h *GroupHandlers) ListGroups(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groups, err := h.store.ListGroupsForUser(r.Context(), p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list groups", nil)
		return
	}

	dtos := make([]groupDTO, 0, len(groups))
	for _, g := range groups {
		dto, err := h.buildGroupDTO(r.Context(), g, p.User.ID)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group details", nil)
			return
		}
		dtos = append(dtos, dto)
	}

	WriteJSON(w, http.StatusOK, map[string]any{"groups": dtos})
}

// CreateGroup handles POST /api/v1/groups.
func (h *GroupHandlers) CreateGroup(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	var req createGroupRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	defaultCurrency := strings.TrimSpace(req.DefaultCurrency)
	if defaultCurrency == "" {
		defaultCurrency = "USD"
	}

	defaultSplit := req.DefaultSplitType
	if defaultSplit == "" {
		defaultSplit = domain.SplitTypeEqual
	}

	initialMembers := req.InitialMembers
	if len(initialMembers) == 0 && len(req.InitialMemberNames) > 0 {
		initialMembers = req.InitialMemberNames
	}

	group, members, err := h.store.CreateGroup(
		r.Context(),
		store.CreateGroupInput{
			UserID:              p.User.ID,
			UserName:            p.User.Name,
			Name:                req.Name,
			Emoji:               req.Emoji,
			DefaultCurrency:     defaultCurrency,
			AvailableCurrencies: req.AvailableCurrencies,
			DefaultSplitType:    defaultSplit,
			InitialMemberNames:  initialMembers,
		},
	)
	if err != nil {
		writeGroupStoreError(w, err)
		return
	}

	dto, err := h.buildGroupDTO(r.Context(), *group, p.User.ID)
	if err != nil {
		// Commit already succeeded; fall back so idempotent retries never duplicate the group.
		dto = toGroupDTO(*group, members, map[string]int64{}, domain.GroupStatusActive, group.CreatedAt)
	}

	WriteJSON(w, http.StatusCreated, dto)
}

// GetGroup handles GET /api/v1/groups/{id}.
func (h *GroupHandlers) GetGroup(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))

	group, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID)
	if !ok {
		return
	}

	dto, err := h.buildGroupDTO(r.Context(), *group, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group details", nil)
		return
	}

	WriteJSON(w, http.StatusOK, dto)
}

// UpdateGroup handles PATCH /api/v1/groups/{id}.
func (h *GroupHandlers) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))

	if _, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID); !ok {
		return
	}

	var req updateGroupRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	patch := store.GroupPatch{
		Name:                req.Name,
		Emoji:               req.Emoji,
		DefaultCurrency:     req.DefaultCurrency,
		AvailableCurrencies: req.AvailableCurrencies,
		DefaultSplitType:    req.DefaultSplitType,
	}

	updated, err := h.store.UpdateGroup(r.Context(), groupID, patch)
	if err != nil {
		writeGroupStoreError(w, err)
		return
	}

	dto, err := h.buildGroupDTO(r.Context(), *updated, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load updated group", nil)
		return
	}

	WriteJSON(w, http.StatusOK, dto)
}

// SetGroupArchive handles PUT /api/v1/groups/{id}/archive.
func (h *GroupHandlers) SetGroupArchive(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))

	group, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID)
	if !ok {
		return
	}

	var req setGroupArchiveRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Archived == nil {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "archived boolean is required", map[string]any{"field": "archived"})
		return
	}

	if err := h.store.SetMemberArchived(r.Context(), group.ID, p.User.ID, *req.Archived); err != nil {
		writeGroupStoreError(w, err)
		return
	}

	dto, err := h.buildGroupDTO(r.Context(), *group, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group details", nil)
		return
	}

	WriteJSON(w, http.StatusOK, dto)
}

// DeleteGroup handles DELETE /api/v1/groups/{id}.
func (h *GroupHandlers) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))

	_, member, ok := h.requireGroupMember(w, r, groupID, p.User.ID)
	if !ok {
		return
	}
	if member.Role != domain.MemberRoleOwner {
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "Only group owners can delete a group", nil)
		return
	}

	if err := h.store.DeleteGroup(r.Context(), groupID); err != nil {
		writeGroupStoreError(w, err)
		return
	}

	WriteJSON(w, http.StatusNoContent, nil)
}

// ListMembers handles GET /api/v1/groups/{id}/members.
func (h *GroupHandlers) ListMembers(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))

	if _, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID); !ok {
		return
	}

	members, err := h.store.ListGroupMembers(r.Context(), groupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list group members", nil)
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{"members": toGroupMemberDTOs(members)})
}

// AddMember handles POST /api/v1/groups/{id}/members.
func (h *GroupHandlers) AddMember(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))

	_, caller, ok := h.requireGroupMember(w, r, groupID, p.User.ID)
	if !ok {
		return
	}

	var req addMemberRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	backfill := (req.AddToHistoricalEqualExpenses != nil && *req.AddToHistoricalEqualExpenses) ||
		(req.BackfillHistorical != nil && *req.BackfillHistorical)

	auditCtx := withAuditActor(r.Context(), p, caller.ID, caller.DisplayName)
	member, backfilledCount, err := h.store.AddPlaceholderMemberWithBackfill(auditCtx, groupID, req.DisplayName, backfill)
	if err != nil {
		writeGroupStoreError(w, err)
		return
	}

	WriteJSON(w, http.StatusCreated, addMemberResponse{
		groupMemberDTO:         toGroupMemberDTO(*member),
		BackfilledExpenseCount: backfilledCount,
	})
}

// UpdateMember handles PATCH /api/v1/groups/{id}/members/{memberId}.
func (h *GroupHandlers) UpdateMember(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))
	memberID := strings.TrimSpace(r.PathValue("memberId"))

	_, caller, ok := h.requireGroupMember(w, r, groupID, p.User.ID)
	if !ok {
		return
	}

	var req updateMemberRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	if req.DisplayName == nil && req.Role == nil {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "At least one field to update is required", nil)
		return
	}

	if req.Role != nil && caller.Role != domain.MemberRoleOwner {
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "Only group owners can change member roles", nil)
		return
	}

	var updated *domain.GroupMember
	var err error

	if req.DisplayName != nil {
		updated, err = h.store.UpdateMember(r.Context(), groupID, memberID, *req.DisplayName)
		if err != nil {
			writeGroupStoreError(w, err)
			return
		}
	}

	if req.Role != nil {
		updated, err = h.store.UpdateMemberRole(r.Context(), groupID, memberID, *req.Role)
		if err != nil {
			writeGroupStoreError(w, err)
			return
		}
	}

	WriteJSON(w, http.StatusOK, toGroupMemberDTO(*updated))
}

// RemoveMember handles DELETE /api/v1/groups/{id}/members/{memberId}.
func (h *GroupHandlers) RemoveMember(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))
	memberID := strings.TrimSpace(r.PathValue("memberId"))

	if _, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID); !ok {
		return
	}

	if err := h.store.RemoveMember(r.Context(), groupID, memberID); err != nil {
		writeGroupStoreError(w, err)
		return
	}

	WriteJSON(w, http.StatusNoContent, nil)
}

// ReleaseSeat handles POST /api/v1/groups/{id}/members/{memberId}/release.
func (h *GroupHandlers) ReleaseSeat(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())
	groupID := strings.TrimSpace(r.PathValue("id"))
	memberID := strings.TrimSpace(r.PathValue("memberId"))

	if _, _, ok := h.requireGroupMember(w, r, groupID, p.User.ID); !ok {
		return
	}

	if err := h.store.ReleaseSeat(r.Context(), groupID, memberID); err != nil {
		writeGroupStoreError(w, err)
		return
	}

	members, err := h.store.ListGroupMembers(r.Context(), groupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list group members", nil)
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"released": true,
		"members":  toGroupMemberDTOs(members),
	})
}

func writeGroupStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Resource not found", nil)
	case errors.Is(err, store.ErrInvalidInviteToken):
		WriteError(w, http.StatusNotFound, "INVITE_NOT_FOUND", "Invite link is invalid or has been rotated", nil)
	case errors.Is(err, store.ErrInvalidName):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "name"})
	case errors.Is(err, store.ErrInvalidEmoji):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "emoji"})
	case errors.Is(err, store.ErrInvalidCurrency):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "currency"})
	case errors.Is(err, store.ErrInvalidSplitType):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "default_split_type"})
	case errors.Is(err, store.ErrCannotPromoteExpenseOnly):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "role"})
	case errors.Is(err, store.ErrInvalidRole):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), map[string]any{"field": "role"})
	case errors.Is(err, store.ErrMemberHasActivity):
		WriteError(w, http.StatusConflict, "MEMBER_HAS_ACTIVITY", "Cannot remove a member who participates in existing expenses or settlements", nil)
	case errors.Is(err, store.ErrCannotRemoveLastOwner):
		WriteError(w, http.StatusConflict, "CANNOT_REMOVE_LAST_OWNER", "Cannot remove or demote the last owner of a group", nil)
	case errors.Is(err, store.ErrAlreadyMember):
		WriteError(w, http.StatusConflict, "ALREADY_MEMBER", "You are already a member of this group", nil)
	case errors.Is(err, store.ErrSeatAlreadyClaimed):
		WriteError(w, http.StatusConflict, "SEAT_ALREADY_CLAIMED", "That member seat has already been claimed or does not exist", nil)
	case errors.Is(err, store.ErrSeatRequiresGroupInvite):
		WriteError(w, http.StatusConflict, "SEAT_REQUIRES_GROUP_INVITE", "That member seat has activity on other group expenses and requires a group invite link to claim", nil)
	case errors.Is(err, store.ErrSeatMergeConflict):
		WriteError(w, http.StatusConflict, "SEAT_MERGE_CONFLICT", "Cannot merge your guest seat into this member because both have activity on the same expense or settlement", nil)
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error", nil)
	}
}
