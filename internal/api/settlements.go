package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

// SettlementHandlers serves settlement listing, creation, and voiding routes.
type SettlementHandlers struct {
	store *store.Store
}

// NewSettlementHandlers constructs a SettlementHandlers instance.
func NewSettlementHandlers(st *store.Store) *SettlementHandlers {
	return &SettlementHandlers{store: st}
}

// RegisterRoutes registers all settlement endpoints on mux.
func (h *SettlementHandlers) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/groups/{id}/settlements", RequireAuth(auth.ScopeReadBalances, h.ListSettlements))
	mux.HandleFunc("POST /api/v1/groups/{id}/settlements", RequireAuth(auth.ScopeWriteSettlements, WithIdempotency(h.store, h.CreateSettlement)))
	mux.HandleFunc("POST /api/v1/settlements/{id}/void", RequireAuth(auth.ScopeWriteSettlements, h.VoidSettlement))
	mux.HandleFunc("DELETE /api/v1/settlements/{id}", RequireAuth(auth.ScopeWriteSettlements, h.VoidSettlement))
}

type createSettlementRequest struct {
	Mode          string  `json:"mode"`
	ExpenseID     string  `json:"expense_id"`
	FromMemberID  string  `json:"from_member_id"`
	ToMemberID    string  `json:"to_member_id"`
	Currency      string  `json:"currency"`
	AmountMinor   *int64  `json:"amount_minor"`
	PaymentMethod string  `json:"payment_method"`
	Note          *string `json:"note"`
}

type settlementResponse struct {
	ID            string                   `json:"id"`
	GroupID       string                   `json:"group_id"`
	FromMemberID  string                   `json:"from_member_id"`
	ToMemberID    string                   `json:"to_member_id"`
	Currency      string                   `json:"currency"`
	AmountMinor   int64                    `json:"amount_minor"`
	Mode          domain.SettlementMode    `json:"mode"`
	PaymentMethod string                   `json:"payment_method"`
	Note          *string                  `json:"note,omitempty"`
	CreatedBy     string                   `json:"created_by"`
	CreatedAt     time.Time                `json:"created_at"`
	VoidedAt      *time.Time               `json:"voided_at,omitempty"`
	Allocations   []domain.SettlementSplit `json:"allocations"`
	Splits        []domain.SettlementSplit `json:"splits"`
}

// ListSettlements handles GET /api/v1/groups/{id}/settlements.
func (h *SettlementHandlers) ListSettlements(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
		return
	}

	includeVoided := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_voided")), "true")
	settlements, err := h.store.ListSettlements(r.Context(), groupID, includeVoided)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list settlements", nil)
		return
	}

	resp := make([]settlementResponse, len(settlements))
	for i := range settlements {
		resp[i] = buildSettlementResponse(settlements[i])
	}
	WriteJSON(w, http.StatusOK, map[string]any{"settlements": resp})
}

// CreateSettlement handles POST /api/v1/groups/{id}/settlements.
func (h *SettlementHandlers) CreateSettlement(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID)
	if !ok {
		return
	}

	var req createSettlementRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	paymentMethod := strings.ToLower(strings.TrimSpace(req.PaymentMethod))
	if paymentMethod == "" {
		paymentMethod = domain.PaymentMethodCash
	}
	if !domain.IsValidPaymentMethod(paymentMethod, false) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "payment_method must be one of etransfer, venmo, zelle, cashapp, cash", map[string]any{
			"field":          "payment_method",
			"payment_method": paymentMethod,
		})
		return
	}

	mode := domain.SettlementMode(strings.ToLower(strings.TrimSpace(req.Mode)))
	if mode == "" {
		if strings.TrimSpace(req.ExpenseID) != "" {
			mode = domain.SettlementModeExpenseSplit
		} else {
			mode = domain.SettlementModeBalanceTotal
		}
	}
	if !mode.IsValid() {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "mode must be one of expense_split, balance_total, partial", map[string]any{
			"field": "mode",
			"mode":  string(mode),
		})
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), groupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}
	memberSet := make(map[string]struct{}, len(members))
	callerMemberName := ""
	for _, m := range members {
		memberSet[m.ID] = struct{}{}
		if m.ID == callerMemberID {
			callerMemberName = m.DisplayName
		}
	}
	auditCtx := withAuditActor(r.Context(), p, callerMemberID, callerMemberName)

	fromMemberID := strings.TrimSpace(req.FromMemberID)
	if fromMemberID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "from_member_id is required", map[string]any{"field": "from_member_id"})
		return
	}
	if _, exists := memberSet[fromMemberID]; !exists {
		WriteError(w, http.StatusBadRequest, "INVALID_PARTICIPANT", "from_member_id is not a member of this group", map[string]any{"field": "from_member_id", "member_id": fromMemberID})
		return
	}

	var note *string
	if req.Note != nil {
		trimmed := strings.TrimSpace(*req.Note)
		if trimmed != "" {
			note = &trimmed
		}
	}

	switch mode {
	case domain.SettlementModeExpenseSplit:
		expenseID := strings.TrimSpace(req.ExpenseID)
		if expenseID == "" {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense_id is required for expense_split settlements", map[string]any{"field": "expense_id"})
			return
		}
		if req.AmountMinor != nil && (*req.AmountMinor <= 0 || *req.AmountMinor > domain.MaxAmountMinor) {
			WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "amount_minor must be greater than zero and within supported limits", map[string]any{"field": "amount_minor", "max_amount_minor": domain.MaxAmountMinor})
			return
		}

		st, remaining, err := h.store.CreateExpenseSplitSettlement(auditCtx, store.CreateExpenseSplitSettlementInput{
			GroupID:       groupID,
			ExpenseID:     expenseID,
			FromMemberID:  fromMemberID,
			ToMemberID:    strings.TrimSpace(req.ToMemberID),
			Currency:      strings.TrimSpace(req.Currency),
			AmountMinor:   req.AmountMinor,
			PaymentMethod: paymentMethod,
			Note:          note,
			CreatedBy:     p.User.ID,
		})
		if err != nil {
			writeSettlementStoreError(w, err, remaining, req.AmountMinor)
			return
		}
		WriteJSON(w, http.StatusCreated, buildSettlementResponse(*st))
		return

	case domain.SettlementModeBalanceTotal, domain.SettlementModePartial:
		toMemberID := strings.TrimSpace(req.ToMemberID)
		if toMemberID == "" {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "to_member_id is required", map[string]any{"field": "to_member_id"})
			return
		}
		if _, exists := memberSet[toMemberID]; !exists {
			WriteError(w, http.StatusBadRequest, "INVALID_PARTICIPANT", "to_member_id is not a member of this group", map[string]any{"field": "to_member_id", "member_id": toMemberID})
			return
		}
		if fromMemberID == toMemberID {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "from_member_id and to_member_id must be different", nil)
			return
		}

		currency := strings.ToUpper(strings.TrimSpace(req.Currency))
		if currency == "" {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "currency is required", map[string]any{"field": "currency"})
			return
		}
		if !domain.IsValidCurrency(currency) {
			WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", "Unsupported currency", map[string]any{"field": "currency", "currency": currency})
			return
		}

		if req.AmountMinor == nil || *req.AmountMinor <= 0 || *req.AmountMinor > domain.MaxAmountMinor {
			WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "amount_minor must be greater than zero and within supported limits", map[string]any{"field": "amount_minor", "max_amount_minor": domain.MaxAmountMinor})
			return
		}

		st, err := h.store.CreateBalanceSettlement(auditCtx, store.CreateBalanceSettlementInput{
			GroupID:       groupID,
			FromMemberID:  fromMemberID,
			ToMemberID:    toMemberID,
			Currency:      currency,
			AmountMinor:   *req.AmountMinor,
			Mode:          mode,
			PaymentMethod: paymentMethod,
			Note:          note,
			CreatedBy:     p.User.ID,
		})
		if err != nil {
			writeSettlementStoreError(w, err, 0, req.AmountMinor)
			return
		}
		WriteJSON(w, http.StatusCreated, buildSettlementResponse(*st))
		return
	}
}

// VoidSettlement handles POST /api/v1/settlements/{id}/void and DELETE /api/v1/settlements/{id}.
func (h *SettlementHandlers) VoidSettlement(w http.ResponseWriter, r *http.Request) {
	settlementID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	existing, err := h.store.GetSettlement(r.Context(), settlementID)
	if err != nil {
		if errors.Is(err, store.ErrSettlementNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Settlement not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load settlement", nil)
		return
	}

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, existing.GroupID, p.User.ID)
	if !ok {
		return
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	voided, err := h.store.VoidSettlement(auditCtx, settlementID)
	if err != nil {
		if errors.Is(err, store.ErrSettlementNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Settlement not found", nil)
			return
		}
		if errors.Is(err, store.ErrSettlementAlreadyVoided) {
			WriteError(w, http.StatusConflict, "ALREADY_VOIDED", "Settlement has already been voided", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to void settlement", nil)
		return
	}

	WriteJSON(w, http.StatusOK, buildSettlementResponse(*voided))
}

func buildSettlementResponse(st domain.Settlement) settlementResponse {
	allocs := st.Splits
	if allocs == nil {
		allocs = []domain.SettlementSplit{}
	}
	return settlementResponse{
		ID:            st.ID,
		GroupID:       st.GroupID,
		FromMemberID:  st.FromMemberID,
		ToMemberID:    st.ToMemberID,
		Currency:      st.Currency,
		AmountMinor:   st.AmountMinor,
		Mode:          st.Mode,
		PaymentMethod: st.PaymentMethod,
		Note:          st.Note,
		CreatedBy:     st.CreatedBy,
		CreatedAt:     st.CreatedAt,
		VoidedAt:      st.VoidedAt,
		Allocations:   allocs,
		Splits:        allocs,
	}
}

func writeSettlementStoreError(w http.ResponseWriter, err error, remaining int64, amount *int64) {
	var overErr *store.OverpaymentError
	switch {
	case errors.As(err, &overErr):
		WriteError(w, http.StatusConflict, "OVERPAYMENT", "Settlement amount exceeds outstanding balance owed", map[string]any{
			"max_allowed_minor": overErr.MaxAllowedMinor,
			"requested_minor":   overErr.RequestedMinor,
		})
	case errors.Is(err, store.ErrExpenseNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found in group", nil)
	case errors.Is(err, store.ErrSettlementSplitNotFound):
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Member is not part of this expense", nil)
	case errors.Is(err, store.ErrMemberNetSettled):
		WriteError(w, http.StatusConflict, "ALREADY_SETTLED", "member has no remaining net balance owed in this currency", nil)
	case errors.Is(err, store.ErrAlreadySettled):
		WriteError(w, http.StatusConflict, "ALREADY_SETTLED", "Balance is already settled", nil)
	case errors.Is(err, store.ErrSettlementAlreadySettled):
		WriteError(w, http.StatusConflict, "ALREADY_SETTLED", "Expense split is already fully settled", nil)
	case errors.Is(err, store.ErrSettlementExceedsRemaining):
		details := map[string]any{"remaining_minor": remaining}
		if amount != nil {
			details["amount_minor"] = *amount
		}
		WriteError(w, http.StatusBadRequest, "AMOUNT_EXCEEDS_REMAINING", "Settlement amount exceeds remaining unsettled share", details)
	case errors.Is(err, store.ErrSettlementSelfPayment):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
	case errors.Is(err, store.ErrSettlementFieldMismatch):
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), nil)
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to record settlement", nil)
	}
}
