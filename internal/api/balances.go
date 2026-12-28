package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

// BalanceHandlers serves group balances, cross-group balance search, and group digest routes.
type BalanceHandlers struct {
	store *store.Store
}

// NewBalanceHandlers constructs a BalanceHandlers instance.
func NewBalanceHandlers(st *store.Store) *BalanceHandlers {
	return &BalanceHandlers{store: st}
}

// RegisterRoutes registers all balance, search, and digest endpoints on mux.
func (h *BalanceHandlers) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/groups/{id}/balances", RequireAuth(auth.ScopeReadBalances, h.GetGroupBalances))
	mux.HandleFunc("GET /api/v1/balances/search", RequireAuth(auth.ScopeReadBalances, h.SearchBalances))
	mux.HandleFunc("GET /api/v1/groups/{id}/digest", RequireAuth(auth.ScopeReadBalances, h.GetGroupDigest))
}

type memberBalanceResponse struct {
	MemberID      string `json:"member_id"`
	DisplayName   string `json:"display_name"`
	Currency      string `json:"currency"`
	NetMinor      int64  `json:"net_minor"`
	Formatted     string `json:"formatted"`
	PaymentMethod string `json:"payment_method,omitempty"`
	PaymentHandle string `json:"payment_handle,omitempty"`
}

type suggestedTransferResponse struct {
	FromMemberID    string `json:"from_member_id"`
	FromName        string `json:"from_name"`
	ToMemberID      string `json:"to_member_id"`
	ToName          string `json:"to_name"`
	ToPaymentMethod string `json:"to_payment_method,omitempty"`
	ToPaymentHandle string `json:"to_payment_handle,omitempty"`
	Currency        string `json:"currency"`
	AmountMinor     int64  `json:"amount_minor"`
	Formatted       string `json:"formatted"`
}

type unsettledSplitItem struct {
	ExpenseID       string `json:"expense_id"`
	Title           string `json:"title"`
	ExpenseDate     string `json:"expense_date"`
	Currency        string `json:"currency"`
	FromMemberID    string `json:"from_member_id"`
	FromName        string `json:"from_name"`
	ToMemberID      string `json:"to_member_id"`
	ToName          string `json:"to_name"`
	ToPaymentMethod string `json:"to_payment_method,omitempty"`
	ToPaymentHandle string `json:"to_payment_handle,omitempty"`
	ShareMinor      int64  `json:"share_minor"`
	SettledMinor    int64  `json:"settled_minor"`
	RemainingMinor  int64  `json:"remaining_minor"`
	Formatted       string `json:"formatted"`
}

type currencyBalancesResponse struct {
	Currency            string                      `json:"currency"`
	TotalSpendMinor     int64                       `json:"total_spend_minor"`
	TotalSpendFormatted string                      `json:"total_spend_formatted"`
	MemberBalances      []memberBalanceResponse     `json:"member_balances"`
	Transfers           []suggestedTransferResponse `json:"transfers"`
	SimplifiedTransfers []suggestedTransferResponse `json:"simplified_transfers"`
	PairwiseTransfers   []suggestedTransferResponse `json:"pairwise_transfers"`
	DirectTransfers     []suggestedTransferResponse `json:"direct_transfers"`
	UnsettledSplits     []unsettledSplitItem        `json:"unsettled_splits"`
}

type groupBalancesResponse struct {
	GroupID       string                     `json:"group_id"`
	SimplifyDebts bool                       `json:"simplify_debts"`
	Currencies    []currencyBalancesResponse `json:"currencies"`
}

type balanceSearchExpenseRef struct {
	ExpenseID      string `json:"expense_id"`
	Title          string `json:"title"`
	ExpenseDate    string `json:"expense_date"`
	UnsettledMinor int64  `json:"unsettled_minor"`
	Formatted      string `json:"formatted"`
}

type balanceSearchItem struct {
	GroupID           string                    `json:"group_id"`
	GroupName         string                    `json:"group_name"`
	Currency          string                    `json:"currency"`
	FromMemberID      string                    `json:"from_member_id"`
	FromName          string                    `json:"from_name"`
	ToMemberID        string                    `json:"to_member_id"`
	ToName            string                    `json:"to_name"`
	ToPaymentMethod   string                    `json:"to_payment_method,omitempty"`
	ToPaymentHandle   string                    `json:"to_payment_handle,omitempty"`
	AmountMinor       int64                     `json:"amount_minor"`
	Formatted         string                    `json:"formatted"`
	UnsettledExpenses []balanceSearchExpenseRef `json:"unsettled_expenses"`
}

type balanceSearchSplitItem struct {
	GroupID         string `json:"group_id"`
	GroupName       string `json:"group_name"`
	ExpenseID       string `json:"expense_id"`
	Title           string `json:"title"`
	ExpenseDate     string `json:"expense_date"`
	Currency        string `json:"currency"`
	FromMemberID    string `json:"from_member_id"`
	FromName        string `json:"from_name"`
	ToMemberID      string `json:"to_member_id"`
	ToName          string `json:"to_name"`
	ToPaymentMethod string `json:"to_payment_method,omitempty"`
	ToPaymentHandle string `json:"to_payment_handle,omitempty"`
	ShareMinor      int64  `json:"share_minor"`
	SettledMinor    int64  `json:"settled_minor"`
	RemainingMinor  int64  `json:"remaining_minor"`
	Settled         bool   `json:"settled"`
	Formatted       string `json:"formatted"`
}

type balanceSearchResponse struct {
	Items           []balanceSearchItem      `json:"items"`
	UnsettledSplits []balanceSearchSplitItem `json:"unsettled_splits"`
}

type digestExpenseResponse struct {
	expenseResponse
	AgeDays            int    `json:"age_days"`
	UnsettledMinor     int64  `json:"unsettled_minor"`
	UnsettledFormatted string `json:"unsettled_formatted"`
}

type digestSummaryResponse struct {
	TotalExpenses        int                         `json:"total_expenses"`
	UnsettledExpenses    int                         `json:"unsettled_expense_count"`
	UnclaimedMemberCount int                         `json:"unclaimed_member_count"`
	OutstandingTransfers []suggestedTransferResponse `json:"outstanding_transfers"`
}

type groupDigestResponse struct {
	GroupID                 string                  `json:"group_id"`
	GroupName               string                  `json:"group_name"`
	GeneratedAt             string                  `json:"generated_at"`
	MemberCount             int                     `json:"member_count"`
	Balances                groupBalancesResponse   `json:"balances"`
	OldestUnsettledExpenses []digestExpenseResponse `json:"oldest_unsettled_expenses"`
	RecentExpenses          []expenseResponse       `json:"recent_expenses"`
	RecentSettlements       []settlementResponse    `json:"recent_settlements"`
	UnclaimedMembers        []domain.GroupMember    `json:"unclaimed_members"`
	Summary                 digestSummaryResponse   `json:"summary"`
}

// GetGroupBalances handles GET /api/v1/groups/{id}/balances.
func (h *BalanceHandlers) GetGroupBalances(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
		return
	}

	group, members, expenses, settlements, err := h.loadGroupLedgerData(r.Context(), groupID)
	if err != nil {
		if errors.Is(err, store.ErrExpenseGroupNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to compute group balances", nil)
		return
	}

	resp := computeGroupBalancesResponse(group, members, expenses, settlements)
	WriteJSON(w, http.StatusOK, resp)
}

// SearchBalances handles GET /api/v1/balances/search across all groups the caller belongs to.
func (h *BalanceHandlers) SearchBalances(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFromContext(r.Context())

	q := r.URL.Query()
	memberQuery := strings.TrimSpace(q.Get("member"))
	groupIDFilter := strings.TrimSpace(q.Get("group_id"))
	groupQuery := strings.TrimSpace(q.Get("group"))
	currencyFilter := strings.ToUpper(strings.TrimSpace(q.Get("currency")))
	status := strings.ToLower(strings.TrimSpace(q.Get("status")))
	if status == "" {
		status = "unsettled"
	}
	if status != "unsettled" && status != "settled" && status != "all" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "status must be one of unsettled, settled, all", map[string]any{"field": "status"})
		return
	}

	tx, err := h.store.DB().BeginTx(r.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to start balance search transaction", nil)
		return
	}
	defer func() { _ = tx.Rollback() }()

	groups, err := h.store.LoadUserGroupsTx(r.Context(), tx, p.User.ID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load user groups", nil)
		return
	}

	items := make([]balanceSearchItem, 0)
	splitsOut := make([]balanceSearchSplitItem, 0)

	for i := range groups {
		g := groups[i]
		if groupIDFilter != "" && g.ID != groupIDFilter {
			continue
		}
		if groupQuery != "" && g.ID != groupQuery && !strings.Contains(strings.ToLower(g.Name), strings.ToLower(groupQuery)) {
			continue
		}

		members, err := h.store.LoadGroupMembersWithPayoutTx(r.Context(), tx, g.ID)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
			return
		}
		expenses, err := h.store.ListExpensesTx(r.Context(), tx, g.ID, store.ExpenseFilter{})
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group expenses", nil)
			return
		}
		settlements, err := h.store.ListSettlementsTx(r.Context(), tx, g.ID, false)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group settlements", nil)
			return
		}

		memberByID := indexMembersByID(members)
		balancesByCur := split.ComputeGroupBalances(members, expenses, settlements, g.SimplifyDebts)
		unallocatedByCur := computeUnallocatedPaidByCurrency(settlements)

		// Collect itemized expense splits matching filters.
		type pairCurKey struct {
			fromID   string
			toID     string
			currency string
		}
		unsettledByPair := make(map[pairCurKey][]balanceSearchExpenseRef)

		for _, exp := range expenses {
			if exp.DeletedAt != nil {
				continue
			}
			cur := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
			if currencyFilter != "" && cur != currencyFilter {
				continue
			}
			summary := balancesByCur[cur]
			payer := memberByID[exp.PaidByMemberID]
			for _, sp := range exp.Splits {
				if sp.MemberID == exp.PaidByMemberID || sp.ShareMinor <= 0 {
					continue
				}
				debtor := memberByID[sp.MemberID]
				remaining := sp.ShareMinor - sp.SettledMinor
				if remaining < 0 {
					remaining = 0
				}
				netFrom := summary.NetByMember[sp.MemberID]
				clearedByLedger := isSplitClearedByLedger(cur, sp.MemberID, exp.PaidByMemberID, balancesByCur, unallocatedByCur)
				isSettled := remaining == 0 || clearedByLedger

				if remaining > 0 && netFrom < 0 && !clearedByLedger {
					pk := pairCurKey{fromID: sp.MemberID, toID: exp.PaidByMemberID, currency: cur}
					unsettledByPair[pk] = append(unsettledByPair[pk], balanceSearchExpenseRef{
						ExpenseID:      exp.ID,
						Title:          exp.Title,
						ExpenseDate:    exp.ExpenseDate,
						UnsettledMinor: remaining,
						Formatted:      domain.FormatMinor(remaining, cur),
					})
				}

				if status == "unsettled" && (isSettled || netFrom >= 0) {
					continue
				}
				if status == "settled" && !isSettled {
					continue
				}
				if memberQuery != "" && !memberMatchesQuery(debtor, memberQuery) && !memberMatchesQuery(payer, memberQuery) {
					continue
				}

				displayAmt := remaining
				if isSettled {
					displayAmt = sp.ShareMinor
				}
				splitsOut = append(splitsOut, balanceSearchSplitItem{
					GroupID:         g.ID,
					GroupName:       g.Name,
					ExpenseID:       exp.ID,
					Title:           exp.Title,
					ExpenseDate:     exp.ExpenseDate,
					Currency:        cur,
					FromMemberID:    debtor.ID,
					FromName:        debtor.DisplayName,
					ToMemberID:      payer.ID,
					ToName:          payer.DisplayName,
					ToPaymentMethod: payer.PaymentMethod,
					ToPaymentHandle: payer.PaymentHandle,
					ShareMinor:      sp.ShareMinor,
					SettledMinor:    sp.SettledMinor,
					RemainingMinor:  remaining,
					Settled:         isSettled,
					Formatted:       domain.FormatMinor(displayAmt, cur),
				})
			}
		}

		// Collect net transfers when status includes unsettled debts.
		if status != "settled" {
			curCodes := make([]string, 0, len(balancesByCur))
			for cur := range balancesByCur {
				curCodes = append(curCodes, cur)
			}
			sort.Strings(curCodes)

			for _, cur := range curCodes {
				if currencyFilter != "" && cur != currencyFilter {
					continue
				}
				summary := balancesByCur[cur]
				for _, tr := range summary.Transfers {
					fromM := memberByID[tr.FromMemberID]
					toM := memberByID[tr.ToMemberID]
					if memberQuery != "" && !memberMatchesQuery(fromM, memberQuery) && !memberMatchesQuery(toM, memberQuery) {
						continue
					}

					refs := unsettledByPair[pairCurKey{fromID: tr.FromMemberID, toID: tr.ToMemberID, currency: cur}]
					if refs == nil {
						refs = []balanceSearchExpenseRef{}
					}
					items = append(items, balanceSearchItem{
						GroupID:           g.ID,
						GroupName:         g.Name,
						Currency:          cur,
						FromMemberID:      tr.FromMemberID,
						FromName:          fromM.DisplayName,
						ToMemberID:        tr.ToMemberID,
						ToName:            toM.DisplayName,
						ToPaymentMethod:   toM.PaymentMethod,
						ToPaymentHandle:   toM.PaymentHandle,
						AmountMinor:       tr.AmountMinor,
						Formatted:         domain.FormatMinor(tr.AmountMinor, cur),
						UnsettledExpenses: refs,
					})
				}
			}
		}
	}

	WriteJSON(w, http.StatusOK, balanceSearchResponse{
		Items:           items,
		UnsettledSplits: splitsOut,
	})
}

// GetGroupDigest handles GET /api/v1/groups/{id}/digest.
func (h *BalanceHandlers) GetGroupDigest(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
		return
	}

	group, members, expenses, settlements, err := h.loadGroupLedgerData(r.Context(), groupID)
	if err != nil {
		if errors.Is(err, store.ErrExpenseGroupNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to build group digest", nil)
		return
	}

	now := time.Now().UTC()
	today := now.Truncate(24 * time.Hour)
	memberNames := indexMemberNames(members)
	balancesResp := computeGroupBalancesResponse(group, members, expenses, settlements)

	// Unclaimed placeholder seats.
	unclaimed := make([]domain.GroupMember, 0)
	for _, m := range members {
		if m.UserID == nil {
			unclaimed = append(unclaimed, m)
		}
	}

	// Unsettled expenses sorted oldest-first (expense_date ASC, created_at ASC),
	// excluding splits already cleared by simplified settlements.
	balancesByCur := split.ComputeGroupBalances(members, expenses, settlements, group.SimplifyDebts)
	unallocatedByCur := computeUnallocatedPaidByCurrency(settlements)
	unsettledList := make([]digestExpenseResponse, 0)
	for _, exp := range expenses {
		cur := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
		var unsettledMinor int64
		for _, sp := range exp.Splits {
			if sp.MemberID == exp.PaidByMemberID || sp.SettledMinor >= sp.ShareMinor {
				continue
			}
			if isSplitClearedByLedger(cur, sp.MemberID, exp.PaidByMemberID, balancesByCur, unallocatedByCur) {
				continue
			}
			unsettledMinor += sp.ShareMinor - sp.SettledMinor
		}
		if unsettledMinor <= 0 {
			continue
		}
		ageDays := 0
		if parsedDate, parseErr := time.Parse("2006-01-02", exp.ExpenseDate); parseErr == nil {
			d := int(today.Sub(parsedDate.UTC()).Hours() / 24)
			if d > 0 {
				ageDays = d
			}
		}
		unsettledList = append(unsettledList, digestExpenseResponse{
			expenseResponse:    buildExpenseResponse(exp, memberNames),
			AgeDays:            ageDays,
			UnsettledMinor:     unsettledMinor,
			UnsettledFormatted: domain.FormatMinor(unsettledMinor, exp.SettleCurrency),
		})
	}
	sort.Slice(unsettledList, func(i, j int) bool {
		if unsettledList[i].ExpenseDate != unsettledList[j].ExpenseDate {
			return unsettledList[i].ExpenseDate < unsettledList[j].ExpenseDate
		}
		if !unsettledList[i].CreatedAt.Equal(unsettledList[j].CreatedAt) {
			return unsettledList[i].CreatedAt.Before(unsettledList[j].CreatedAt)
		}
		return unsettledList[i].ID < unsettledList[j].ID
	})
	totalUnsettledCount := len(unsettledList)
	if len(unsettledList) > 10 {
		unsettledList = unsettledList[:10]
	}

	// Recent expenses (already sorted newest-first).
	recentExpLimit := len(expenses)
	if recentExpLimit > 10 {
		recentExpLimit = 10
	}
	recentExpenses := make([]expenseResponse, recentExpLimit)
	for i := 0; i < recentExpLimit; i++ {
		recentExpenses[i] = buildExpenseResponse(expenses[i], memberNames)
	}

	// Recent settlements (already sorted newest-first).
	recentStlLimit := len(settlements)
	if recentStlLimit > 10 {
		recentStlLimit = 10
	}
	recentSettlements := make([]settlementResponse, recentStlLimit)
	for i := 0; i < recentStlLimit; i++ {
		recentSettlements[i] = buildSettlementResponse(settlements[i])
	}

	outstandingTransfers := make([]suggestedTransferResponse, 0)
	for _, cur := range balancesResp.Currencies {
		outstandingTransfers = append(outstandingTransfers, cur.Transfers...)
	}

	resp := groupDigestResponse{
		GroupID:                 group.ID,
		GroupName:               group.Name,
		GeneratedAt:             now.Format(time.RFC3339),
		MemberCount:             len(members),
		Balances:                balancesResp,
		OldestUnsettledExpenses: unsettledList,
		RecentExpenses:          recentExpenses,
		RecentSettlements:       recentSettlements,
		UnclaimedMembers:        unclaimed,
		Summary: digestSummaryResponse{
			TotalExpenses:        len(expenses),
			UnsettledExpenses:    totalUnsettledCount,
			UnclaimedMemberCount: len(unclaimed),
			OutstandingTransfers: outstandingTransfers,
		},
	}

	WriteJSON(w, http.StatusOK, resp)
}

func (h *BalanceHandlers) loadGroupLedgerData(ctx context.Context, groupID string) (*domain.Group, []domain.GroupMember, []domain.Expense, []domain.Settlement, error) {
	tx, err := h.store.DB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	group, err := h.store.LoadGroupSummaryTx(ctx, tx, groupID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	members, err := h.store.LoadGroupMembersWithPayoutTx(ctx, tx, groupID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	expenses, err := h.store.ListExpensesTx(ctx, tx, groupID, store.ExpenseFilter{})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	settlements, err := h.store.ListSettlementsTx(ctx, tx, groupID, false)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return group, members, expenses, settlements, nil
}

func computeUnallocatedPaidByCurrency(settlements []domain.Settlement) map[string]map[string]int64 {
	out := make(map[string]map[string]int64)
	for _, st := range settlements {
		if st.VoidedAt != nil {
			continue
		}
		var allocated int64
		for _, alloc := range st.Splits {
			allocated += alloc.AmountMinor
		}
		if st.AmountMinor <= allocated {
			continue
		}
		cur := strings.ToUpper(strings.TrimSpace(st.Currency))
		if out[cur] == nil {
			out[cur] = make(map[string]int64)
		}
		out[cur][st.FromMemberID] += st.AmountMinor - allocated
	}
	return out
}

func isSplitClearedByLedger(
	currency, fromMemberID, toMemberID string,
	balancesByCur map[string]split.CurrencyBalanceSummary,
	unallocatedByCur map[string]map[string]int64,
) bool {
	summary, ok := balancesByCur[currency]
	if !ok {
		return false
	}
	netFrom := summary.NetByMember[fromMemberID]
	netTo := summary.NetByMember[toMemberID]
	if netFrom >= 0 && (netTo <= 0 || unallocatedByCur[currency][fromMemberID] > 0) {
		return true
	}
	return false
}

func computeGroupBalancesResponse(
	group *domain.Group,
	members []domain.GroupMember,
	expenses []domain.Expense,
	settlements []domain.Settlement,
) groupBalancesResponse {
	memberByID := indexMembersByID(members)
	byCurrency := split.ComputeGroupBalances(members, expenses, settlements, group.SimplifyDebts)
	unallocatedByCur := computeUnallocatedPaidByCurrency(settlements)

	// Index unsettled splits per currency, excluding splits cleared by simplified settlements.
	unsettledByCur := make(map[string][]unsettledSplitItem)
	for _, exp := range expenses {
		if exp.DeletedAt != nil {
			continue
		}
		cur := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
		payer := memberByID[exp.PaidByMemberID]
		for _, sp := range exp.Splits {
			if sp.MemberID == exp.PaidByMemberID {
				continue
			}
			remaining := sp.ShareMinor - sp.SettledMinor
			if remaining <= 0 {
				continue
			}
			if isSplitClearedByLedger(cur, sp.MemberID, exp.PaidByMemberID, byCurrency, unallocatedByCur) {
				continue
			}
			debtor := memberByID[sp.MemberID]
			unsettledByCur[cur] = append(unsettledByCur[cur], unsettledSplitItem{
				ExpenseID:       exp.ID,
				Title:           exp.Title,
				ExpenseDate:     exp.ExpenseDate,
				Currency:        cur,
				FromMemberID:    debtor.ID,
				FromName:        debtor.DisplayName,
				ToMemberID:      payer.ID,
				ToName:          payer.DisplayName,
				ToPaymentMethod: payer.PaymentMethod,
				ToPaymentHandle: payer.PaymentHandle,
				ShareMinor:      sp.ShareMinor,
				SettledMinor:    sp.SettledMinor,
				RemainingMinor:  remaining,
				Formatted:       domain.FormatMinor(remaining, cur),
			})
		}
	}

	curCodes := make([]string, 0, len(byCurrency))
	for cur := range byCurrency {
		curCodes = append(curCodes, cur)
	}
	sort.Strings(curCodes)

	currencies := make([]currencyBalancesResponse, 0, len(curCodes))
	for _, cur := range curCodes {
		summary := byCurrency[cur]

		memberBalances := make([]memberBalanceResponse, 0, len(members))
		seenMembers := make(map[string]struct{}, len(members))
		for _, m := range members {
			seenMembers[m.ID] = struct{}{}
			net := summary.NetByMember[m.ID]
			memberBalances = append(memberBalances, memberBalanceResponse{
				MemberID:      m.ID,
				DisplayName:   m.DisplayName,
				Currency:      cur,
				NetMinor:      net,
				Formatted:     domain.FormatMinor(net, cur),
				PaymentMethod: m.PaymentMethod,
				PaymentHandle: m.PaymentHandle,
			})
		}
		// Include any member present in NetByMember not in members slice (defensive).
		for id, net := range summary.NetByMember {
			if _, ok := seenMembers[id]; ok {
				continue
			}
			memberBalances = append(memberBalances, memberBalanceResponse{
				MemberID:  id,
				Currency:  cur,
				NetMinor:  net,
				Formatted: domain.FormatMinor(net, cur),
			})
		}

		simplified := mapSuggestedTransfers(summary.SimplifiedTransfers, memberByID)
		direct := mapSuggestedTransfers(summary.DirectTransfers, memberByID)
		active := mapSuggestedTransfers(summary.Transfers, memberByID)

		unsettled := unsettledByCur[cur]
		if unsettled == nil {
			unsettled = []unsettledSplitItem{}
		}

		currencies = append(currencies, currencyBalancesResponse{
			Currency:            cur,
			TotalSpendMinor:     summary.TotalSpendMinor,
			TotalSpendFormatted: domain.FormatMinor(summary.TotalSpendMinor, cur),
			MemberBalances:      memberBalances,
			Transfers:           active,
			SimplifiedTransfers: simplified,
			PairwiseTransfers:   direct,
			DirectTransfers:     direct,
			UnsettledSplits:     unsettled,
		})
	}

	return groupBalancesResponse{
		GroupID:       group.ID,
		SimplifyDebts: group.SimplifyDebts,
		Currencies:    currencies,
	}
}

func mapSuggestedTransfers(transfers []split.Transfer, memberByID map[string]domain.GroupMember) []suggestedTransferResponse {
	out := make([]suggestedTransferResponse, len(transfers))
	for i, tr := range transfers {
		fromM := memberByID[tr.FromMemberID]
		toM := memberByID[tr.ToMemberID]
		out[i] = suggestedTransferResponse{
			FromMemberID:    tr.FromMemberID,
			FromName:        fromM.DisplayName,
			ToMemberID:      tr.ToMemberID,
			ToName:          toM.DisplayName,
			ToPaymentMethod: toM.PaymentMethod,
			ToPaymentHandle: toM.PaymentHandle,
			Currency:        tr.Currency,
			AmountMinor:     tr.AmountMinor,
			Formatted:       domain.FormatMinor(tr.AmountMinor, tr.Currency),
		}
	}
	return out
}

func indexMembersByID(members []domain.GroupMember) map[string]domain.GroupMember {
	m := make(map[string]domain.GroupMember, len(members))
	for _, mem := range members {
		m[mem.ID] = mem
	}
	return m
}

func memberMatchesQuery(m domain.GroupMember, query string) bool {
	if query == "" {
		return true
	}
	if m.ID == query {
		return true
	}
	return strings.Contains(strings.ToLower(m.DisplayName), strings.ToLower(query))
}
