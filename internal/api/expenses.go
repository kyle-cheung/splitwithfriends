package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
	"github.com/kyle-cheung/splitwithfriends/internal/store"
)

// ExpenseHandlers serves expense CRUD, restore, and bulk operation routes.
type ExpenseHandlers struct {
	store *store.Store
}

// NewExpenseHandlers constructs an ExpenseHandlers instance.
func NewExpenseHandlers(st *store.Store) *ExpenseHandlers {
	return &ExpenseHandlers{store: st}
}

// RegisterRoutes registers all expense endpoints on mux.
func (h *ExpenseHandlers) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/groups/{id}/expenses", RequireAuth(auth.ScopeReadGroups, h.ListExpenses))
	mux.HandleFunc("POST /api/v1/groups/{id}/expenses", RequireAuth(auth.ScopeWriteExpenses, WithIdempotency(h.store, h.CreateExpense)))
	mux.HandleFunc("PATCH /api/v1/groups/{id}/expenses/bulk", RequireAuth(auth.ScopeWriteExpenses, h.BulkUpdateExpenses))
	mux.HandleFunc("DELETE /api/v1/groups/{id}/expenses/bulk", RequireAuth(auth.ScopeWriteExpenses, h.BulkDeleteExpenses))
	mux.HandleFunc("GET /api/v1/groups/{id}/expenses/{expenseId}/history", RequireAuth(auth.ScopeReadGroups, h.GetExpenseHistory))

	mux.HandleFunc("GET /api/v1/expenses/{id}", RequireAuth(auth.ScopeReadGroups, h.GetExpense))
	mux.HandleFunc("PATCH /api/v1/expenses/{id}", RequireAuth(auth.ScopeWriteExpenses, h.UpdateExpense))
	mux.HandleFunc("DELETE /api/v1/expenses/{id}", RequireAuth(auth.ScopeWriteExpenses, h.DeleteExpense))
	mux.HandleFunc("POST /api/v1/expenses/{id}/restore", RequireAuth(auth.ScopeWriteExpenses, h.RestoreExpense))
	mux.HandleFunc("PUT /api/v1/expenses/{id}/receipt", RequireAuth(auth.ScopeWriteExpenses, h.SetExpenseReceipt))
	mux.HandleFunc("DELETE /api/v1/expenses/{id}/receipt", RequireAuth(auth.ScopeWriteExpenses, h.DeleteExpenseReceipt))
}

type expenseSplitInputRequest struct {
	MemberID        string `json:"member_id"`
	ShareMinor      *int64 `json:"share_minor"`
	InputValueMinor *int64 `json:"input_value_minor"`
}

type createExpenseRequest struct {
	Title             string                     `json:"title"`
	PaidCurrency      string                     `json:"paid_currency"`
	PaidAmountMinor   int64                      `json:"paid_amount_minor"`
	SettleCurrency    string                     `json:"settle_currency"`
	SettleAmountMinor *int64                     `json:"settle_amount_minor"`
	FXRateMicros      *int64                     `json:"fx_rate_micros"`
	FXSource          *string                    `json:"fx_source"`
	PaidByMemberID    string                     `json:"paid_by_member_id"`
	SplitType         string                     `json:"split_type"`
	SplitScope        string                     `json:"split_scope"`
	ExpenseDate       string                     `json:"expense_date"`
	Splits            []expenseSplitInputRequest `json:"splits"`
	ParticipantIDs    []string                   `json:"participant_member_ids"`
	Items             []itemInputRequest         `json:"items"`
	TaxMinor          int64                      `json:"tax_minor"`
	TipMinor          int64                      `json:"tip_minor"`
	FeeMinor          int64                      `json:"fee_minor"`
	DiscountMinor     int64                      `json:"discount_minor"`
	ReceiptID         *string                    `json:"receipt_id"`
}

type updateExpenseRequest struct {
	Title             *string                    `json:"title"`
	PaidCurrency      *string                    `json:"paid_currency"`
	PaidAmountMinor   *int64                     `json:"paid_amount_minor"`
	SettleCurrency    *string                    `json:"settle_currency"`
	SettleAmountMinor *int64                     `json:"settle_amount_minor"`
	FXRateMicros      *int64                     `json:"fx_rate_micros"`
	FXSource          *string                    `json:"fx_source"`
	PaidByMemberID    *string                    `json:"paid_by_member_id"`
	SplitType         *string                    `json:"split_type"`
	SplitScope        *string                    `json:"split_scope"`
	ExpenseDate       *string                    `json:"expense_date"`
	Splits            []expenseSplitInputRequest `json:"splits"`
}

type bulkUpdateExpensesRequest struct {
	ExpenseIDs     []string `json:"expense_ids"`
	PaidCurrency   *string  `json:"paid_currency"`
	SettleCurrency *string  `json:"settle_currency"`
	PaidByMemberID *string  `json:"paid_by_member_id"`
	SplitType      *string  `json:"split_type"`
	SplitScope     *string  `json:"split_scope"`
}

type bulkDeleteExpensesRequest struct {
	ExpenseIDs []string `json:"expense_ids"`
}

type setExpenseReceiptRequest struct {
	ReceiptID         string  `json:"receipt_id"`
	ExpectedReceiptID *string `json:"expected_receipt_id,omitempty"`
}

type expenseSplitResponse struct {
	ExpenseID       string `json:"expense_id"`
	MemberID        string `json:"member_id"`
	ShareMinor      int64  `json:"share_minor"`
	InputValueMinor *int64 `json:"input_value_minor,omitempty"`
	PaidMinor       int64  `json:"paid_minor"`
	MemberName      string `json:"member_name,omitempty"`
}

type expenseResponse struct {
	ID                 string                 `json:"id"`
	GroupID            string                 `json:"group_id"`
	Title              string                 `json:"title"`
	PaidCurrency       string                 `json:"paid_currency"`
	PaidAmountMinor    int64                  `json:"paid_amount_minor"`
	SettleCurrency     string                 `json:"settle_currency"`
	SettleAmountMinor  int64                  `json:"settle_amount_minor"`
	FXRateMicros       *int64                 `json:"fx_rate_micros,omitempty"`
	FXSource           *domain.FXSource       `json:"fx_source,omitempty"`
	PaidByMemberID     string                 `json:"paid_by_member_id"`
	SplitType          domain.SplitType       `json:"split_type"`
	SplitScope         domain.SplitScope      `json:"split_scope"`
	SubtotalMinor      int64                  `json:"subtotal_minor,omitempty"`
	TaxMinor           int64                  `json:"tax_minor,omitempty"`
	TipMinor           int64                  `json:"tip_minor,omitempty"`
	FeeMinor           int64                  `json:"fee_minor,omitempty"`
	DiscountMinor      int64                  `json:"discount_minor,omitempty"`
	ItemCount          int                    `json:"item_count,omitempty"`
	UnclaimedMinor     int64                  `json:"unclaimed_minor,omitempty"`
	UnclaimedItemCount int                    `json:"unclaimed_item_count,omitempty"`
	HasShareToken      bool                   `json:"has_share_token,omitempty"`
	ReceiptID          *string                `json:"receipt_id,omitempty"`
	ExpenseDate        string                 `json:"expense_date"`
	CreatedBy          string                 `json:"created_by"`
	CreatedAt          time.Time              `json:"created_at"`
	UpdatedAt          time.Time              `json:"updated_at"`
	Splits             []expenseSplitResponse `json:"splits"`
}

// ListExpenses handles GET /api/v1/groups/{id}/expenses.
func (h *ExpenseHandlers) ListExpenses(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID); !ok {
		return
	}

	q := r.URL.Query()
	paidBy := strings.TrimSpace(q.Get("paid_by_member_id"))
	if paidBy == "" {
		paidBy = strings.TrimSpace(q.Get("paid_by"))
	}
	fromDate := strings.TrimSpace(q.Get("from"))
	if fromDate == "" {
		fromDate = strings.TrimSpace(q.Get("from_date"))
	}
	if fromDate != "" && !isValidExpenseDate(fromDate) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "from date must be YYYY-MM-DD", map[string]any{"field": "from"})
		return
	}

	toDate := strings.TrimSpace(q.Get("to"))
	if toDate == "" {
		toDate = strings.TrimSpace(q.Get("to_date"))
	}
	if toDate != "" && !isValidExpenseDate(toDate) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "to date must be YYYY-MM-DD", map[string]any{"field": "to"})
		return
	}

	var limit, offset int
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v < 0 {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "limit must be a non-negative integer", map[string]any{"field": "limit"})
			return
		}
		limit = v
	}
	if rawOffset := strings.TrimSpace(q.Get("offset")); rawOffset != "" {
		v, err := strconv.Atoi(rawOffset)
		if err != nil || v < 0 {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "offset must be a non-negative integer", map[string]any{"field": "offset"})
			return
		}
		offset = v
	}

	filter := store.ExpenseFilter{
		MemberID:       strings.TrimSpace(q.Get("member_id")),
		PaidByMemberID: paidBy,
		Currency:       strings.TrimSpace(q.Get("currency")),
		FromDate:       fromDate,
		ToDate:         toDate,
		Query:          strings.TrimSpace(q.Get("q")),
		Limit:          limit,
		Offset:         offset,
	}

	expenses, err := h.store.ListExpenses(r.Context(), groupID, filter)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list expenses", nil)
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), groupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}
	memberNames := indexMemberNames(members)

	resp := make([]expenseResponse, len(expenses))
	for i := range expenses {
		resp[i] = buildExpenseResponse(expenses[i], memberNames)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"expenses": resp})
}

// CreateExpense handles POST /api/v1/groups/{id}/expenses.
func (h *ExpenseHandlers) CreateExpense(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID)
	if !ok {
		return
	}

	var req createExpenseRequest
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

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), groupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}
	memberSet := make(map[string]domain.GroupMember, len(members))
	allMemberIDs := make([]string, 0, len(members))
	for _, m := range members {
		memberSet[m.ID] = m
		if m.AccessScope == "" || m.AccessScope == domain.MemberAccessScopeGroup {
			allMemberIDs = append(allMemberIDs, m.ID)
		}
	}

	splitType := domain.SplitType(strings.ToLower(strings.TrimSpace(req.SplitType)))
	if splitType == "" {
		splitType = group.DefaultSplitType
	}
	if !splitType.IsValid() {
		WriteError(w, http.StatusBadRequest, split.ErrCodeInvalidSplitType, "Unsupported split_type", map[string]any{"field": "split_type", "split_type": string(splitType)})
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

	paidByMemberID := strings.TrimSpace(req.PaidByMemberID)
	if paidByMemberID == "" {
		paidByMemberID = callerMemberID
	}
	if _, exists := memberSet[paidByMemberID]; !exists {
		WriteError(w, http.StatusBadRequest, "INVALID_PARTICIPANT", "paid_by_member_id is not a member of this group", map[string]any{"field": "paid_by_member_id", "member_id": paidByMemberID})
		return
	}

	expenseDate := strings.TrimSpace(req.ExpenseDate)
	if expenseDate == "" {
		expenseDate = time.Now().UTC().Format("2006-01-02")
	} else if !isValidExpenseDate(expenseDate) {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense_date must be formatted as YYYY-MM-DD", map[string]any{"field": "expense_date"})
		return
	}

	if splitType == domain.SplitTypeItemized {
		var paidAmtPtr *int64
		if req.PaidAmountMinor < 0 || req.PaidAmountMinor > domain.MaxAmountMinor {
			WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "paid_amount_minor must be within supported limits", map[string]any{"field": "paid_amount_minor", "max_amount_minor": domain.MaxAmountMinor})
			return
		}
		if req.PaidAmountMinor > 0 {
			v := req.PaidAmountMinor
			paidAmtPtr = &v
		}
		settleAmtPtr, ok := resolveItemizedSettleAmountMinor(w, req.SettleAmountMinor, paidCurrency, settleCurrency, req.FXRateMicros, req.Items, req.TaxMinor, req.TipMinor, req.FeeMinor, req.DiscountMinor)
		if !ok {
			return
		}

		auditCtx := withAuditActor(r.Context(), p, callerMemberID, memberSet[callerMemberID].DisplayName)
		detail, err := h.store.CreateItemizedExpense(auditCtx, store.CreateItemizedExpenseInput{
			GroupID:           groupID,
			Title:             title,
			PaidCurrency:      paidCurrency,
			SettleCurrency:    settleCurrency,
			FXRateMicros:      req.FXRateMicros,
			FXSource:          fxSource,
			PaidAmountMinor:   paidAmtPtr,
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
		WriteJSON(w, http.StatusCreated, buildExpenseResponse(*detail.Expense, indexMemberNames(members)))
		return
	}

	if req.PaidAmountMinor <= 0 || req.PaidAmountMinor > domain.MaxAmountMinor {
		WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "paid_amount_minor must be greater than zero and within supported limits", map[string]any{"field": "paid_amount_minor", "max_amount_minor": domain.MaxAmountMinor})
		return
	}

	var settleAmountMinor int64
	if req.SettleAmountMinor != nil {
		if *req.SettleAmountMinor <= 0 || *req.SettleAmountMinor > domain.MaxAmountMinor {
			WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "settle_amount_minor must be greater than zero and within supported limits", map[string]any{"field": "settle_amount_minor", "max_amount_minor": domain.MaxAmountMinor})
			return
		}
		settleAmountMinor = *req.SettleAmountMinor
	} else if settleCurrency == paidCurrency {
		settleAmountMinor = req.PaidAmountMinor
	} else if req.FXRateMicros != nil && *req.FXRateMicros > 0 {
		computed, ok := convertAmountByMicros(req.PaidAmountMinor, paidCurrency, settleCurrency, *req.FXRateMicros)
		if !ok || computed <= 0 || computed > domain.MaxAmountMinor {
			WriteError(w, http.StatusBadRequest, "INVALID_AMOUNT", "Computed settle_amount_minor must be greater than zero and within supported limits", map[string]any{"field": "fx_rate_micros", "max_amount_minor": domain.MaxAmountMinor})
			return
		}
		settleAmountMinor = computed
	} else {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "settle_amount_minor is required when settle_currency differs from paid_currency", map[string]any{"field": "settle_amount_minor"})
		return
	}

	participantIDs, inputs, splitScope, errCode, errMsg, errDetails := resolveCreateSplits(
		req.Splits,
		req.ParticipantIDs,
		req.SplitScope,
		splitType,
		allMemberIDs,
		memberSet,
	)
	if errCode != "" {
		WriteError(w, http.StatusBadRequest, errCode, errMsg, errDetails)
		return
	}

	computedSplits, err := split.ComputeSplits(settleAmountMinor, splitType, participantIDs, inputs)
	if err != nil {
		writeSplitEngineError(w, err)
		return
	}

	exp := &domain.Expense{
		GroupID:           groupID,
		Title:             title,
		PaidCurrency:      paidCurrency,
		PaidAmountMinor:   req.PaidAmountMinor,
		SettleCurrency:    settleCurrency,
		SettleAmountMinor: settleAmountMinor,
		FXRateMicros:      req.FXRateMicros,
		FXSource:          fxSource,
		PaidByMemberID:    paidByMemberID,
		SplitType:         splitType,
		SplitScope:        splitScope,
		ReceiptID:         req.ReceiptID,
		ExpenseDate:       expenseDate,
		CreatedBy:         p.User.ID,
		Splits:            computedSplits,
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, memberSet[callerMemberID].DisplayName)
	created, err := h.store.CreateExpense(auditCtx, exp)
	if err != nil {
		var curErr *store.CurrencyNotAllowedError
		if errors.As(err, &curErr) {
			WriteError(w, http.StatusBadRequest, "CURRENCY_NOT_ALLOWED", curErr.Error(), map[string]any{
				"currency":             curErr.Currency,
				"available_currencies": curErr.AvailableCurrencies,
			})
			return
		}
		switch {
		case errors.Is(err, store.ErrReceiptNotFound):
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
			return
		case errors.Is(err, store.ErrReceiptForbidden):
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have permission to attach this receipt", nil)
			return
		case errors.Is(err, store.ErrReceiptAlreadyAttached):
			WriteError(w, http.StatusConflict, "RECEIPT_ALREADY_ATTACHED", "Receipt is already attached to another expense", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to create expense", nil)
		return
	}

	WriteJSON(w, http.StatusCreated, buildExpenseResponse(*created, indexMemberNames(members)))
}

// GetExpense handles GET /api/v1/expenses/{id}.
func (h *ExpenseHandlers) GetExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, err := h.store.GetExpense(r.Context(), expenseID, false)
	if err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense", nil)
		return
	}

	if _, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, exp.GroupID, p.User.ID); !ok {
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), exp.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}

	WriteJSON(w, http.StatusOK, buildExpenseResponse(*exp, indexMemberNames(members)))
}

type apiPatchValidationError struct {
	status  int
	code    string
	message string
	details map[string]any
}

func (e *apiPatchValidationError) Error() string {
	return e.message
}

// UpdateExpense handles PATCH /api/v1/expenses/{id}.
func (h *ExpenseHandlers) UpdateExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	var req updateExpenseRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	checkCurrencies := req.PaidCurrency != nil || req.SettleCurrency != nil || req.FXSource != nil
	auditCtx := withAuditActor(r.Context(), p, "", "")

	saved, members, err := h.store.PatchExpense(
		auditCtx,
		expenseID,
		checkCurrencies,
		func(existing *domain.Expense, group *domain.Group, members []domain.GroupMember) (*domain.Expense, error) {
			isMember := false
			memberSet := make(map[string]domain.GroupMember, len(members))
			allMemberIDs := make([]string, 0, len(members))
			for _, m := range members {
				memberSet[m.ID] = m
				isFullGroup := m.AccessScope == "" || m.AccessScope == domain.MemberAccessScopeGroup
				if isFullGroup {
					allMemberIDs = append(allMemberIDs, m.ID)
				}
				if m.UserID != nil && *m.UserID == p.User.ID && isFullGroup {
					isMember = true
				}
			}
			if !isMember {
				return nil, store.ErrExpenseForbidden
			}

			if existing.SplitType == domain.SplitTypeItemized {
				if req.SplitType != nil {
					st := domain.SplitType(strings.ToLower(strings.TrimSpace(*req.SplitType)))
					if st != domain.SplitTypeItemized {
						return nil, &apiPatchValidationError{
							status:  http.StatusBadRequest,
							code:    "VALIDATION_ERROR",
							message: "Cannot change split_type on an itemized expense; use itemized endpoints",
							details: map[string]any{"field": "split_type"},
						}
					}
				}
				if req.Splits != nil {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "Cannot directly patch splits on an itemized expense; use /api/v1/expenses/{id}/itemized endpoints",
						details: map[string]any{"field": "splits"},
					}
				}
				if req.PaidAmountMinor != nil {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "paid_amount_minor on an itemized expense is derived from line items and extra charges",
						details: map[string]any{"field": "paid_amount_minor"},
					}
				}
				if req.SettleAmountMinor != nil {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "settle_amount_minor on an itemized expense is derived from line items and extra charges",
						details: map[string]any{"field": "settle_amount_minor"},
					}
				}
			} else if req.SplitType != nil {
				st := domain.SplitType(strings.ToLower(strings.TrimSpace(*req.SplitType)))
				if st == domain.SplitTypeItemized {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "Cannot convert an existing non-itemized expense to itemized via PATCH",
						details: map[string]any{"field": "split_type"},
					}
				}
			}

			updated := *existing
			updated.Splits = append([]domain.ExpenseSplit(nil), existing.Splits...)
			wasSameCurrency := existing.PaidCurrency == existing.SettleCurrency && existing.FXSource == nil

			if req.Title != nil {
				t := strings.TrimSpace(*req.Title)
				if t == "" {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "title must not be empty",
						details: map[string]any{"field": "title"},
					}
				}
				updated.Title = t
			}

			if req.PaidCurrency != nil {
				cur := strings.ToUpper(strings.TrimSpace(*req.PaidCurrency))
				if !domain.IsValidCurrency(cur) {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "UNSUPPORTED_CURRENCY",
						message: "Unsupported paid_currency",
						details: map[string]any{"field": "paid_currency", "currency": cur},
					}
				}
				updated.PaidCurrency = cur
				if req.SettleCurrency == nil && wasSameCurrency {
					updated.SettleCurrency = cur
				}
			}

			if req.PaidAmountMinor != nil {
				if *req.PaidAmountMinor <= 0 || *req.PaidAmountMinor > domain.MaxAmountMinor {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "INVALID_AMOUNT",
						message: "paid_amount_minor must be greater than zero and within supported limits",
						details: map[string]any{"field": "paid_amount_minor", "max_amount_minor": domain.MaxAmountMinor},
					}
				}
				updated.PaidAmountMinor = *req.PaidAmountMinor
				if existing.SplitType != domain.SplitTypeItemized && req.SettleAmountMinor == nil && updated.PaidCurrency == updated.SettleCurrency {
					updated.SettleAmountMinor = *req.PaidAmountMinor
				}
			}

			if req.SettleCurrency != nil {
				cur := strings.ToUpper(strings.TrimSpace(*req.SettleCurrency))
				if !domain.IsValidCurrency(cur) {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "UNSUPPORTED_CURRENCY",
						message: "Unsupported settle_currency",
						details: map[string]any{"field": "settle_currency", "currency": cur},
					}
				}
				updated.SettleCurrency = cur
			}

			if req.SettleAmountMinor != nil {
				if *req.SettleAmountMinor <= 0 || *req.SettleAmountMinor > domain.MaxAmountMinor {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "INVALID_AMOUNT",
						message: "settle_amount_minor must be greater than zero and within supported limits",
						details: map[string]any{"field": "settle_amount_minor", "max_amount_minor": domain.MaxAmountMinor},
					}
				}
				updated.SettleAmountMinor = *req.SettleAmountMinor
			}

			if req.FXRateMicros != nil {
				if *req.FXRateMicros <= 0 {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "fx_rate_micros must be greater than zero",
						details: map[string]any{"field": "fx_rate_micros"},
					}
				}
				v := *req.FXRateMicros
				updated.FXRateMicros = &v
			}

			if req.FXSource != nil {
				raw := strings.ToLower(strings.TrimSpace(*req.FXSource))
				if raw == "" {
					updated.FXSource = nil
				} else {
					src := domain.FXSource(raw)
					if src != domain.FXSourceManual && src != domain.FXSourceAuto {
						return nil, &apiPatchValidationError{
							status:  http.StatusBadRequest,
							code:    "VALIDATION_ERROR",
							message: "fx_source must be manual or auto",
							details: map[string]any{"field": "fx_source"},
						}
					}
					updated.FXSource = &src
				}
			} else if updated.PaidCurrency == updated.SettleCurrency {
				updated.FXSource = nil
				if req.FXRateMicros == nil {
					updated.FXRateMicros = nil
				}
			} else if updated.FXSource == nil {
				src := domain.FXSourceManual
				updated.FXSource = &src
			}

			pairChanged := updated.PaidCurrency != existing.PaidCurrency || updated.SettleCurrency != existing.SettleCurrency
			rateChanged := req.FXRateMicros != nil && (existing.FXRateMicros == nil || *existing.FXRateMicros != *req.FXRateMicros)
			paidChanged := updated.PaidAmountMinor != existing.PaidAmountMinor
			if pairChanged && req.FXRateMicros == nil {
				updated.FXRateMicros = nil // the stored rate belongs to the old pair
			}
			switch {
			case updated.PaidCurrency == updated.SettleCurrency:
				if pairChanged && existing.PaidCurrency != existing.SettleCurrency && req.SettleAmountMinor == nil {
					updated.SettleAmountMinor = updated.PaidAmountMinor
				}
			case req.SettleAmountMinor == nil && (pairChanged || rateChanged || paidChanged):
				// As on creation, a sent settle amount wins; otherwise the rate decides it.
				if updated.FXRateMicros == nil {
					message, field := "settle_amount_minor is required when settle_currency differs from paid_currency", "settle_amount_minor"
					if existing.SplitType == domain.SplitTypeItemized {
						message, field = "fx_rate_micros is required when changing the currencies of an itemized expense", "fx_rate_micros"
					}
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: message,
						details: map[string]any{"field": field},
					}
				}
				converted, ok := convertAmountByMicros(updated.PaidAmountMinor, updated.PaidCurrency, updated.SettleCurrency, *updated.FXRateMicros)
				if !ok {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "INVALID_AMOUNT",
						message: "Computed settle_amount_minor must be greater than zero and within supported limits",
						details: map[string]any{"field": "fx_rate_micros", "max_amount_minor": domain.MaxAmountMinor},
					}
				}
				updated.SettleAmountMinor = converted
			}

			if req.PaidByMemberID != nil {
				payer := strings.TrimSpace(*req.PaidByMemberID)
				if _, exists := memberSet[payer]; !exists {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "INVALID_PARTICIPANT",
						message: "paid_by_member_id is not a member of this group",
						details: map[string]any{"field": "paid_by_member_id", "member_id": payer},
					}
				}
				updated.PaidByMemberID = payer
			}

			if req.ExpenseDate != nil {
				d := strings.TrimSpace(*req.ExpenseDate)
				if !isValidExpenseDate(d) {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "expense_date must be formatted as YYYY-MM-DD",
						details: map[string]any{"field": "expense_date"},
					}
				}
				updated.ExpenseDate = d
			}

			if req.SplitType != nil {
				st := domain.SplitType(strings.ToLower(strings.TrimSpace(*req.SplitType)))
				if !st.IsValid() {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    split.ErrCodeInvalidSplitType,
						message: "Unsupported split_type",
						details: map[string]any{"field": "split_type"},
					}
				}
				updated.SplitType = st
			}

			if req.SplitScope != nil {
				sc := domain.SplitScope(strings.ToLower(strings.TrimSpace(*req.SplitScope)))
				if !sc.IsValid() {
					return nil, &apiPatchValidationError{
						status:  http.StatusBadRequest,
						code:    "VALIDATION_ERROR",
						message: "split_scope must be all_group or selected_members",
						details: map[string]any{"field": "split_scope"},
					}
				}
				updated.SplitScope = sc
			}

			needRecompute := existing.SplitType != domain.SplitTypeItemized &&
				(req.Splits != nil ||
					req.SplitType != nil ||
					req.SplitScope != nil ||
					updated.SettleAmountMinor != existing.SettleAmountMinor)

			if needRecompute {
				var participantIDs []string
				var inputs map[string]int64

				if req.Splits != nil {
					scopeRaw := ""
					if req.SplitScope != nil {
						scopeRaw = *req.SplitScope
					}
					var errCode, errMsg string
					var errDetails map[string]any
					participantIDs, inputs, updated.SplitScope, errCode, errMsg, errDetails = resolveCreateSplits(
						req.Splits,
						nil,
						scopeRaw,
						updated.SplitType,
						allMemberIDs,
						memberSet,
					)
					if errCode != "" {
						return nil, &apiPatchValidationError{
							status:  http.StatusBadRequest,
							code:    errCode,
							message: errMsg,
							details: errDetails,
						}
					}
				} else {
					if updated.SplitType == domain.SplitTypeEqual && updated.SplitScope == domain.SplitScopeAllGroup && req.SplitScope != nil {
						participantIDs = allMemberIDs
					} else {
						participantIDs = make([]string, 0, len(existing.Splits))
						inputs = make(map[string]int64, len(existing.Splits))
						for _, sp := range existing.Splits {
							participantIDs = append(participantIDs, sp.MemberID)
							if sp.InputValueMinor != nil {
								inputs[sp.MemberID] = *sp.InputValueMinor
							} else {
								inputs[sp.MemberID] = sp.ShareMinor
							}
						}
						if len(participantIDs) == 0 && updated.SplitType == domain.SplitTypeEqual {
							participantIDs = allMemberIDs
						}
					}
				}

				computedSplits, err := split.ComputeSplits(updated.SettleAmountMinor, updated.SplitType, participantIDs, inputs)
				if err != nil {
					return nil, err
				}
				updated.Splits = computedSplits
			}

			return &updated, nil
		},
	)
	if err != nil {
		var patchValErr *apiPatchValidationError
		if errors.As(err, &patchValErr) {
			WriteError(w, patchValErr.status, patchValErr.code, patchValErr.message, patchValErr.details)
			return
		}
		var curErr *store.CurrencyNotAllowedError
		if errors.As(err, &curErr) {
			WriteError(w, http.StatusBadRequest, "CURRENCY_NOT_ALLOWED", curErr.Error(), map[string]any{
				"currency":             curErr.Currency,
				"available_currencies": curErr.AvailableCurrencies,
			})
			return
		}
		var splitValErr *split.ValidationError
		if errors.As(err, &splitValErr) {
			WriteError(w, http.StatusBadRequest, splitValErr.Code, splitValErr.Message, splitValErr.Details)
			return
		}
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		if errors.Is(err, store.ErrExpenseForbidden) {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
			return
		}
		if errors.Is(err, store.ErrCannotBulkConvertItemized) {
			WriteError(w, http.StatusConflict, "CANNOT_BULK_CONVERT_ITEMIZED", "Cannot bulk change split_type on itemized expenses", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to update expense", nil)
		return
	}

	WriteJSON(w, http.StatusOK, buildExpenseResponse(*saved, indexMemberNames(members)))
}

// DeleteExpense handles DELETE /api/v1/expenses/{id}.
func (h *ExpenseHandlers) DeleteExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, err := h.store.GetExpense(r.Context(), expenseID, false)
	if err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense", nil)
		return
	}

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, exp.GroupID, p.User.ID)
	if !ok {
		return
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	if err := h.store.SoftDeleteExpense(auditCtx, expenseID); err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to delete expense", nil)
		return
	}

	WriteJSON(w, http.StatusNoContent, nil)
}

// RestoreExpense handles POST /api/v1/expenses/{id}/restore.
func (h *ExpenseHandlers) RestoreExpense(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, err := h.store.GetExpense(r.Context(), expenseID, true)
	if err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense", nil)
		return
	}

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, exp.GroupID, p.User.ID)
	if !ok {
		return
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	restored, err := h.store.RestoreExpense(auditCtx, expenseID)
	if err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to restore expense", nil)
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), restored.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}

	WriteJSON(w, http.StatusOK, buildExpenseResponse(*restored, indexMemberNames(members)))
}

// SetExpenseReceipt handles PUT /api/v1/expenses/{id}/receipt.
func (h *ExpenseHandlers) SetExpenseReceipt(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, err := h.store.GetExpense(r.Context(), expenseID, false)
	if err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense", nil)
		return
	}

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, exp.GroupID, p.User.ID)
	if !ok {
		return
	}

	var req setExpenseReceiptRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	receiptID := strings.TrimSpace(req.ReceiptID)
	if receiptID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "receipt_id is required", map[string]any{"field": "receipt_id"})
		return
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	updated, err := h.store.SetExpenseReceipt(auditCtx, exp.ID, exp.GroupID, receiptID, p.User.ID, req.ExpectedReceiptID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrExpenseNotFound):
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
		case errors.Is(err, store.ErrReceiptNotFound):
			WriteError(w, http.StatusNotFound, "RECEIPT_NOT_FOUND", "Receipt not found", nil)
		case errors.Is(err, store.ErrReceiptForbidden), errors.Is(err, store.ErrForbidden):
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have permission to attach this receipt", nil)
		case errors.Is(err, store.ErrReceiptAlreadyAttached):
			WriteError(w, http.StatusConflict, "RECEIPT_ALREADY_ATTACHED", "Receipt is already attached to another expense", nil)
		case errors.Is(err, store.ErrReceiptConflict):
			WriteError(w, http.StatusConflict, "RECEIPT_CONFLICT", "Expense receipt changed since last read — refresh and try again", nil)
		default:
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to attach receipt", nil)
		}
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), updated.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}

	WriteJSON(w, http.StatusOK, buildExpenseResponse(*updated, indexMemberNames(members)))
}

// DeleteExpenseReceipt handles DELETE /api/v1/expenses/{id}/receipt.
func (h *ExpenseHandlers) DeleteExpenseReceipt(w http.ResponseWriter, r *http.Request) {
	expenseID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	exp, err := h.store.GetExpense(r.Context(), expenseID, false)
	if err != nil {
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense", nil)
		return
	}

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, exp.GroupID, p.User.ID)
	if !ok {
		return
	}

	var expectedReceiptID *string
	if r.URL.Query().Has("expected_receipt_id") {
		val := strings.TrimSpace(r.URL.Query().Get("expected_receipt_id"))
		expectedReceiptID = &val
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	updated, err := h.store.DeleteExpenseReceipt(auditCtx, exp.ID, exp.GroupID, p.User.ID, expectedReceiptID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrExpenseNotFound):
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
		case errors.Is(err, store.ErrForbidden):
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You do not have permission to modify this expense", nil)
		case errors.Is(err, store.ErrReceiptConflict):
			WriteError(w, http.StatusConflict, "RECEIPT_CONFLICT", "Expense receipt changed since last read — refresh and try again", nil)
		default:
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to remove receipt", nil)
		}
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), updated.GroupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}

	WriteJSON(w, http.StatusOK, buildExpenseResponse(*updated, indexMemberNames(members)))
}

// BulkUpdateExpenses handles PATCH /api/v1/groups/{id}/expenses/bulk.
func (h *ExpenseHandlers) BulkUpdateExpenses(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID)
	if !ok {
		return
	}

	var req bulkUpdateExpensesRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	expenseIDs := dedupeTrimmedIDs(req.ExpenseIDs)
	if len(expenseIDs) == 0 {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense_ids must contain at least one ID", map[string]any{"field": "expense_ids"})
		return
	}

	members, err := h.store.LoadGroupMembersWithPayout(r.Context(), groupID)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load group members", nil)
		return
	}
	memberSet := make(map[string]domain.GroupMember, len(members))
	allMemberIDs := make([]string, 0, len(members))
	for _, m := range members {
		memberSet[m.ID] = m
		allMemberIDs = append(allMemberIDs, m.ID)
	}

	patch := store.BulkUpdateExpensePatch{
		ExpenseIDs:     expenseIDs,
		GroupMemberIDs: allMemberIDs,
	}

	if req.PaidCurrency != nil {
		cur := strings.ToUpper(strings.TrimSpace(*req.PaidCurrency))
		if !domain.IsValidCurrency(cur) {
			WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", "Unsupported paid_currency", map[string]any{"field": "paid_currency", "currency": cur})
			return
		}
		patch.PaidCurrency = &cur
	}
	if req.SettleCurrency != nil {
		cur := strings.ToUpper(strings.TrimSpace(*req.SettleCurrency))
		if !domain.IsValidCurrency(cur) {
			WriteError(w, http.StatusBadRequest, "UNSUPPORTED_CURRENCY", "Unsupported settle_currency", map[string]any{"field": "settle_currency", "currency": cur})
			return
		}
		patch.SettleCurrency = &cur
	}
	if req.PaidByMemberID != nil {
		payer := strings.TrimSpace(*req.PaidByMemberID)
		if _, exists := memberSet[payer]; !exists {
			WriteError(w, http.StatusBadRequest, "INVALID_PARTICIPANT", "paid_by_member_id is not a member of this group", map[string]any{"field": "paid_by_member_id", "member_id": payer})
			return
		}
		patch.PaidByMemberID = &payer
	}
	if req.SplitType != nil {
		st := domain.SplitType(strings.ToLower(strings.TrimSpace(*req.SplitType)))
		if !st.IsValid() {
			WriteError(w, http.StatusBadRequest, split.ErrCodeInvalidSplitType, "Unsupported split_type", map[string]any{"field": "split_type"})
			return
		}
		if st != domain.SplitTypeEqual {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Bulk split_type reset only supports equal splits", map[string]any{"field": "split_type"})
			return
		}
		patch.SplitType = &st
	}
	if req.SplitScope != nil {
		sc := domain.SplitScope(strings.ToLower(strings.TrimSpace(*req.SplitScope)))
		if !sc.IsValid() {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "split_scope must be all_group or selected_members", map[string]any{"field": "split_scope"})
			return
		}
		patch.SplitScope = &sc
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, memberSet[callerMemberID].DisplayName)
	updated, err := h.store.BulkUpdateExpenses(auditCtx, groupID, patch)
	if err != nil {
		var missingErr *store.MissingExpensesError
		if errors.As(err, &missingErr) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", missingErr.Error(), map[string]any{"missing_expense_ids": missingErr.MissingIDs})
			return
		}
		var curErr *store.CurrencyNotAllowedError
		if errors.As(err, &curErr) {
			WriteError(w, http.StatusBadRequest, "CURRENCY_NOT_ALLOWED", curErr.Error(), map[string]any{
				"currency":             curErr.Currency,
				"available_currencies": curErr.AvailableCurrencies,
			})
			return
		}
		if errors.Is(err, store.ErrCannotBulkConvertItemized) {
			WriteError(w, http.StatusConflict, "CANNOT_BULK_CONVERT_ITEMIZED", "Cannot bulk change split_type on itemized expenses", nil)
			return
		}
		if errors.Is(err, store.ErrCurrencyPrecisionMismatch) {
			WriteError(w, http.StatusConflict, "CURRENCY_PRECISION_MISMATCH", "Bulk currency changes must keep the same number of decimal places (e.g. JPY to KRW, USD to EUR); edit amounts individually instead", nil)
			return
		}
		writeSplitEngineError(w, err)
		return
	}

	memberNames := indexMemberNames(members)
	resp := make([]expenseResponse, len(updated))
	for i := range updated {
		resp[i] = buildExpenseResponse(updated[i], memberNames)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"expenses": resp})
}

// BulkDeleteExpenses handles DELETE /api/v1/groups/{id}/expenses/bulk.
func (h *ExpenseHandlers) BulkDeleteExpenses(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	p := PrincipalFromContext(r.Context())

	callerMemberID, ok := requireGroupMemberOrWriteError(w, r.Context(), h.store, groupID, p.User.ID)
	if !ok {
		return
	}

	var req bulkDeleteExpensesRequest
	if err := DecodeJSON(r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	expenseIDs := dedupeTrimmedIDs(req.ExpenseIDs)
	if len(expenseIDs) == 0 {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "expense_ids must contain at least one ID", map[string]any{"field": "expense_ids"})
		return
	}

	auditCtx := withAuditActor(r.Context(), p, callerMemberID, "")
	deletedCount, err := h.store.BulkSoftDeleteExpenses(auditCtx, groupID, expenseIDs)
	if err != nil {
		var missingErr *store.MissingExpensesError
		if errors.As(err, &missingErr) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", missingErr.Error(), map[string]any{"missing_expense_ids": missingErr.MissingIDs})
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to delete expenses", nil)
		return
	}

	WriteJSON(w, http.StatusOK, map[string]any{"deleted_count": deletedCount})
}

// GetExpenseHistory handles GET /api/v1/groups/{id}/expenses/{expenseId}/history.
func (h *ExpenseHandlers) GetExpenseHistory(w http.ResponseWriter, r *http.Request) {
	groupID := strings.TrimSpace(r.PathValue("id"))
	expenseID := strings.TrimSpace(r.PathValue("expenseId"))
	p := PrincipalFromContext(r.Context())

	if groupID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "group id is required", nil)
		return
	}

	limit := 50
	offset := 0
	var beforeSeq *int64
	q := r.URL.Query()
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		v, err := strconv.Atoi(rawLimit)
		if err != nil || v < 1 || v > 200 {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "limit must be an integer between 1 and 200", map[string]any{"field": "limit"})
			return
		}
		limit = v
	}
	if rawOffset := strings.TrimSpace(q.Get("offset")); rawOffset != "" {
		v, err := strconv.Atoi(rawOffset)
		if err != nil || v < 0 {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "offset must be a non-negative integer", map[string]any{"field": "offset"})
			return
		}
		offset = v
	}
	if rawBeforeSeq := strings.TrimSpace(q.Get("before_seq")); rawBeforeSeq != "" {
		v, err := strconv.ParseInt(rawBeforeSeq, 10, 64)
		if err != nil || v <= 0 {
			WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "before_seq must be a positive integer", map[string]any{"field": "before_seq"})
			return
		}
		beforeSeq = &v
	}

	page, err := h.store.GetExpenseHistoryPage(r.Context(), groupID, expenseID, p.User.ID, limit, offset, beforeSeq)
	if err != nil {
		if errors.Is(err, store.ErrExpenseGroupNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
			return
		}
		if errors.Is(err, store.ErrExpenseForbidden) {
			WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
			return
		}
		if errors.Is(err, store.ErrExpenseNotFound) {
			WriteError(w, http.StatusNotFound, "NOT_FOUND", "Expense not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to load expense history", nil)
		return
	}

	events := page.Events
	if p.AuthMethod == AuthMethodBearer && !p.HasScope(auth.ScopeReadBalances) {
		events = redactSettlementAuditEvents(events)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"expense_id":      expenseID,
		"group_id":        groupID,
		"events":          events,
		"total":           page.Total,
		"limit":           limit,
		"offset":          offset,
		"has_more":        page.HasMore,
		"next_before_seq": page.NextBeforeSeq,
	})
}

func redactSettlementAuditEvents(events []domain.ExpenseAuditEvent) []domain.ExpenseAuditEvent {
	out := make([]domain.ExpenseAuditEvent, len(events))
	for i, ev := range events {
		out[i] = ev
		if ev.Action != domain.AuditActionSplitSettled && ev.Action != domain.AuditActionSettlementVoided {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(ev.Changes, &payload); err != nil || payload == nil {
			continue
		}
		delete(payload, "note")
		delete(payload, "payment_method")
		delete(payload, "settlement_total_minor")
		if redacted, err := json.Marshal(payload); err == nil {
			out[i].Changes = json.RawMessage(redacted)
		}
	}
	return out
}

func withAuditActor(ctx context.Context, p *Principal, memberID, memberName string) context.Context {
	if p == nil || p.User == nil {
		return ctx
	}
	authMethod := strings.TrimSpace(p.AuthMethod)
	if authMethod == "" {
		authMethod = AuthMethodSession
	}
	return store.WithAuditActor(ctx, domain.AuditActor{
		UserID:     p.User.ID,
		MemberID:   strings.TrimSpace(memberID),
		Name:       strings.TrimSpace(memberName),
		AuthMethod: authMethod,
	})
}

func requireGroupMemberOrWriteError(w http.ResponseWriter, ctx context.Context, st *store.Store, groupID, userID string) (string, bool) {
	if groupID == "" {
		WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", "group id is required", nil)
		return "", false
	}
	memberID, err := st.LookupMemberIDByUser(ctx, groupID, userID)
	if err == nil {
		return memberID, true
	}
	if !errors.Is(err, sql.ErrNoRows) {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify group membership", nil)
		return "", false
	}
	exists, existsErr := st.GroupExistsByID(ctx, groupID)
	if existsErr != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to verify group", nil)
		return "", false
	}
	if !exists {
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", nil)
		return "", false
	}
	WriteError(w, http.StatusForbidden, "FORBIDDEN", "You are not a member of this group", nil)
	return "", false
}

func resolveCreateSplits(
	rawSplits []expenseSplitInputRequest,
	rawParticipantIDs []string,
	rawScope string,
	splitType domain.SplitType,
	allMemberIDs []string,
	memberSet map[string]domain.GroupMember,
) (participantIDs []string, inputs map[string]int64, scope domain.SplitScope, errCode, errMsg string, errDetails map[string]any) {
	if strings.TrimSpace(rawScope) != "" {
		sc := domain.SplitScope(strings.ToLower(strings.TrimSpace(rawScope)))
		if !sc.IsValid() {
			return nil, nil, "", "VALIDATION_ERROR", "split_scope must be all_group or selected_members", map[string]any{"field": "split_scope"}
		}
		scope = sc
	}

	if len(rawSplits) > 0 {
		participantIDs = make([]string, 0, len(rawSplits))
		inputs = make(map[string]int64, len(rawSplits))
		for _, sp := range rawSplits {
			mid := strings.TrimSpace(sp.MemberID)
			if mid == "" {
				return nil, nil, "", split.ErrCodeInvalidParticipant, "split member_id must not be empty", nil
			}
			if _, ok := memberSet[mid]; !ok {
				return nil, nil, "", split.ErrCodeInvalidParticipant, "split participant is not a member of this group", map[string]any{"member_id": mid}
			}
			participantIDs = append(participantIDs, mid)
			if sp.InputValueMinor != nil {
				inputs[mid] = *sp.InputValueMinor
			} else if sp.ShareMinor != nil {
				inputs[mid] = *sp.ShareMinor
			}
		}
	} else if len(rawParticipantIDs) > 0 {
		participantIDs = make([]string, 0, len(rawParticipantIDs))
		for _, rawID := range rawParticipantIDs {
			mid := strings.TrimSpace(rawID)
			if mid == "" {
				return nil, nil, "", split.ErrCodeInvalidParticipant, "participant member_id must not be empty", nil
			}
			if _, ok := memberSet[mid]; !ok {
				return nil, nil, "", split.ErrCodeInvalidParticipant, "participant is not a member of this group", map[string]any{"member_id": mid}
			}
			participantIDs = append(participantIDs, mid)
		}
	} else if splitType == domain.SplitTypeEqual {
		participantIDs = append([]string(nil), allMemberIDs...)
		if scope == "" {
			scope = domain.SplitScopeAllGroup
		}
	}

	if scope == "" {
		if coversAllMembers(participantIDs, allMemberIDs) {
			scope = domain.SplitScopeAllGroup
		} else {
			scope = domain.SplitScopeSelectedMembers
		}
	}

	return participantIDs, inputs, scope, "", "", nil
}

func coversAllMembers(participantIDs, allMemberIDs []string) bool {
	if len(allMemberIDs) == 0 || len(participantIDs) < len(allMemberIDs) {
		return false
	}
	seen := make(map[string]struct{}, len(participantIDs))
	for _, id := range participantIDs {
		seen[id] = struct{}{}
	}
	for _, id := range allMemberIDs {
		if _, ok := seen[id]; !ok {
			return false
		}
	}
	return true
}

func writeSplitEngineError(w http.ResponseWriter, err error) {
	var valErr *split.ValidationError
	if errors.As(err, &valErr) {
		WriteError(w, http.StatusBadRequest, valErr.Code, valErr.Message, valErr.Details)
		return
	}
	WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to compute splits", nil)
}

func buildExpenseResponse(exp domain.Expense, memberNames map[string]string) expenseResponse {
	splits := make([]expenseSplitResponse, len(exp.Splits))
	for i, sp := range exp.Splits {
		splits[i] = expenseSplitResponse{
			ExpenseID:       sp.ExpenseID,
			MemberID:        sp.MemberID,
			ShareMinor:      sp.ShareMinor,
			InputValueMinor: sp.InputValueMinor,
			PaidMinor:       sp.PaidMinor,
			MemberName:      memberNames[sp.MemberID],
		}
	}
	resp := expenseResponse{
		ID:                exp.ID,
		GroupID:           exp.GroupID,
		Title:             exp.Title,
		PaidCurrency:      exp.PaidCurrency,
		PaidAmountMinor:   exp.PaidAmountMinor,
		SettleCurrency:    exp.SettleCurrency,
		SettleAmountMinor: exp.SettleAmountMinor,
		FXRateMicros:      exp.FXRateMicros,
		FXSource:          exp.FXSource,
		PaidByMemberID:    exp.PaidByMemberID,
		SplitType:         exp.SplitType,
		SplitScope:        exp.SplitScope,
		ReceiptID:         exp.ReceiptID,
		ExpenseDate:       exp.ExpenseDate,
		CreatedBy:         exp.CreatedBy,
		CreatedAt:         exp.CreatedAt,
		UpdatedAt:         exp.UpdatedAt,
		Splits:            splits,
	}
	if exp.SplitType == domain.SplitTypeItemized {
		resp.SubtotalMinor = exp.SubtotalMinor
		resp.TaxMinor = exp.TaxMinor
		resp.TipMinor = exp.TipMinor
		resp.FeeMinor = exp.FeeMinor
		resp.DiscountMinor = exp.DiscountMinor
		resp.ItemCount = exp.ItemCount
		resp.UnclaimedMinor = exp.UnclaimedMinor
		resp.UnclaimedItemCount = exp.UnclaimedItemCount
		resp.HasShareToken = exp.HasShareToken
	}
	return resp
}

func indexMemberNames(members []domain.GroupMember) map[string]string {
	names := make(map[string]string, len(members))
	for _, m := range members {
		names[m.ID] = m.DisplayName
	}
	return names
}

func isValidExpenseDate(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func dedupeTrimmedIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func convertAmountByMicros(paidMinor int64, paidCurrency, settleCurrency string, fxRateMicros int64) (int64, bool) {
	paidInfo, ok1 := domain.LookupCurrency(paidCurrency)
	settleInfo, ok2 := domain.LookupCurrency(settleCurrency)
	if !ok1 || !ok2 || paidMinor <= 0 || fxRateMicros <= 0 {
		return 0, false
	}
	converted, err := split.ConvertMinorWithRateMicros(paidMinor, fxRateMicros, paidInfo.Decimals, settleInfo.Decimals)
	if err != nil || converted <= 0 || converted > domain.MaxAmountMinor {
		return 0, false
	}
	return converted, true
}
