package api

import (
	"errors"
	"math"
	"net/http"
	"slices"
	"sort"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

type groupSnapshotResponse struct {
	Group       groupDTO              `json:"group"`
	Members     []groupMemberDTO      `json:"members"`
	Expenses    []expenseResponse     `json:"expenses"`
	Balances    groupBalancesResponse `json:"balances"`
	Settlements []settlementResponse  `json:"settlements"`
}

// GetGroupSnapshot handles GET /api/v1/groups/{id}/snapshot.
func (h *BalanceHandlers) GetGroupSnapshot(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	snapshot, err := h.store.LoadGroupSnapshot(ctx, r.PathValue("id"), PrincipalFromContext(ctx).User.ID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
		return
	case errors.Is(err, store.ErrForbidden):
		WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
		return
	case err != nil:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group snapshot", nil)
		return
	}

	// The ledger uses join order. Group details put owners first, keeping join order within each role.
	members := slices.Clone(snapshot.Members)
	sort.SliceStable(members, func(i, j int) bool {
		return members[i].Role == domain.MemberRoleOwner && members[j].Role != domain.MemberRoleOwner
	})

	spend := make(map[string]int64)
	memberNames := indexMemberNames(members)
	expenses := make([]expenseResponse, len(snapshot.Expenses))
	for i, expense := range snapshot.Expenses {
		currency := expense.SettleCurrency
		if spend[currency] > math.MaxInt64-expense.SettleAmountMinor {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Group spend exceeds the supported total", nil)
			return
		}
		spend[currency] += expense.SettleAmountMinor
		expenses[i] = buildExpenseResponse(expense, memberNames)
	}
	settlements := make([]settlementResponse, len(snapshot.Settlements))
	for i, settlement := range snapshot.Settlements {
		settlements[i] = buildSettlementResponse(settlement)
	}
	group := groupDTOWithArchiveState(*snapshot.Group, members, spend, snapshot.ArchiveState)
	WriteJSON(w, http.StatusOK, groupSnapshotResponse{
		Group:       group,
		Members:     group.Members,
		Expenses:    expenses,
		Balances:    h.buildGroupBalancesResponse(ctx, snapshot.Group, snapshot.Members, snapshot.Expenses, snapshot.Settlements),
		Settlements: settlements,
	})
}
