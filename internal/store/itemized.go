package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

// Sentinel errors returned by itemized expense store operations.
var (
	ErrNotItemizedExpense      = errors.New("expense is not itemized")
	ErrExpenseItemNotFound     = errors.New("expense item not found")
	ErrAllocationNotFound      = errors.New("expense item allocation not found")
	ErrOverAllocated           = errors.New("item allocation exceeds item quantity")
	ErrUnallocatedItemsRemain  = errors.New("unallocated items remain")
	ErrInvalidMember           = errors.New("member does not belong to this group")
	ErrInvalidResolveStrategy  = errors.New("invalid unallocated resolution strategy")
	ErrInvalidItemDescription  = errors.New("item description must not be empty")
)

// OverAllocatedError reports an allocation request exceeding an item's remaining quantity.
type OverAllocatedError struct {
	ItemID                 string
	ItemQuantityMilli      int64
	AllocatedQuantityMilli int64
	RequestedQuantityMilli int64
	RemainingQuantityMilli int64
}

func (e *OverAllocatedError) Error() string {
	return fmt.Sprintf(
		"allocation on item %s requests %d milli-units, but only %d of %d remain",
		e.ItemID, e.RequestedQuantityMilli, e.RemainingQuantityMilli, e.ItemQuantityMilli,
	)
}

func (e *OverAllocatedError) Unwrap() error {
	return ErrOverAllocated
}

// ResolveUnallocatedStrategy controls how FinalizeItemizedExpense handles remaining
// unallocated item quantities.
type ResolveUnallocatedStrategy string

const (
	ResolveStrategyNone           ResolveUnallocatedStrategy = "none"
	ResolveStrategyAssignToMember ResolveUnallocatedStrategy = "assign_to_member"
	ResolveStrategySplitEqually   ResolveUnallocatedStrategy = "split_equally"
)

// ItemAllocationInput specifies a quantity slice and participating members for an item.
type ItemAllocationInput struct {
	QuantityMilli int64
	MemberIDs     []string
}

// ExpenseItemInput describes a line item to create on an itemized expense.
type ExpenseItemInput struct {
	Description    string
	QuantityMilli  int64 // defaults to domain.QuantityScale (1000) when 0
	UnitPriceMinor *int64
	AmountMinor    int64
	Allocations    []ItemAllocationInput
}

// CreateItemizedExpenseInput carries validated parameters to create a new itemized expense.
type CreateItemizedExpenseInput struct {
	GroupID         string
	Title           string
	PaidCurrency    string
	SettleCurrency  string
	FXRateMicros    *int64
	FXSource        *domain.FXSource
	PaidAmountMinor *int64
	PaidByMemberID  string
	ExpenseDate     string
	CreatedBy       string
	TaxMinor        int64
	TipMinor        int64
	FeeMinor        int64
	DiscountMinor   int64
	ExtraChargeMode domain.ExtraChargeMode
	Items           []ExpenseItemInput
	ReceiptID       *string
	Finalize        bool
}

// CreateReceiptFirstExpenseInput supports creating an itemized expense (and optionally
// auto-creating a new group and scoped share link) atomically in a single transaction.
type CreateReceiptFirstExpenseInput struct {
	GroupID            string
	GroupName          string
	UserID             string
	UserName           string
	InitialMemberNames []string
	Title              string
	Currency           string
	PaidByMemberID     string
	ExpenseDate        string
	TaxMinor           int64
	TipMinor           int64
	FeeMinor           int64
	DiscountMinor      int64
	ExtraChargeMode    domain.ExtraChargeMode
	Items              []ExpenseItemInput
	ReceiptID          *string
	Finalize           bool
	CreateShareLink    bool
	ShareLinkExpiresAt *time.Time
}

// ReceiptFirstExpenseResult returns the created/target group, members, itemized detail,
// and optional share link produced by CreateReceiptFirstExpense.
type ReceiptFirstExpenseResult struct {
	Group     *domain.Group            `json:"group"`
	Members   []domain.GroupMember     `json:"members"`
	Detail    *ItemizedExpenseDetail   `json:"detail"`
	ShareLink *domain.ExpenseShareLink `json:"share_link,omitempty"`
}

// ItemizedExpenseDetail bundles an itemized expense with its line items, allocations,
// attached receipt ID, and deterministic integer calculation breakdown.
type ItemizedExpenseDetail struct {
	Expense     *domain.Expense             `json:"expense"`
	Items       []domain.ExpenseItem        `json:"items"`
	ReceiptID   *string                     `json:"receipt_id,omitempty"`
	Calculation *domain.ItemizedCalculation `json:"calculation"`
}

// ItemizationPatch updates extra charges, extra charge mode, items, and/or receipt link.
type ItemizationPatch struct {
	TaxMinor        *int64
	TipMinor        *int64
	FeeMinor        *int64
	DiscountMinor   *int64
	ExtraChargeMode *domain.ExtraChargeMode
	Items           *[]ExpenseItemInput
	ReceiptID       *string
	ActorUserID     string
}

// ExpenseItemPatch updates mutable fields on a single line item.
type ExpenseItemPatch struct {
	Description    *string
	QuantityMilli  *int64
	UnitPriceMinor *int64
	ClearUnitPrice bool
	AmountMinor    *int64
	Position       *int
}

// CreateItemizedExpense atomically creates an itemized expense, its items, optional
// initial allocations, optional receipt link, and (when Finalize is true) compiled splits.
func (s *Store) CreateItemizedExpense(ctx context.Context, in CreateItemizedExpenseInput) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create itemized expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	detail, err := createItemizedExpenseTx(ctx, tx, in)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create itemized expense tx: %w", err)
	}
	return detail, nil
}

// CreateReceiptFirstExpense atomically creates an itemized expense, optionally auto-creating
// a new group (with owner + placeholder members) when GroupID is empty, linking an optional
// receipt, and optionally creating a scoped claim share link.
func (s *Store) CreateReceiptFirstExpense(ctx context.Context, in CreateReceiptFirstExpenseInput) (*ReceiptFirstExpenseResult, error) {
	userID := strings.TrimSpace(in.UserID)
	if userID == "" {
		return nil, ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create receipt-first expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		group          *domain.Group
		members        []domain.GroupMember
		paidByMemberID = strings.TrimSpace(in.PaidByMemberID)
		currency       = strings.ToUpper(strings.TrimSpace(in.Currency))
	)

	if strings.TrimSpace(in.GroupID) == "" {
		groupName := strings.TrimSpace(in.GroupName)
		if groupName == "" {
			groupName = strings.TrimSpace(in.Title)
		}
		if groupName == "" {
			return nil, ErrInvalidName
		}
		userName := strings.TrimSpace(in.UserName)
		if userName == "" {
			if err := tx.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, userID).Scan(&userName); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, ErrNotFound
				}
				return nil, fmt.Errorf("lookup user for receipt-first group: %w", err)
			}
		}
		if currency == "" {
			currency = "USD"
		}
		defCur, availCurs, err := normalizeCurrencies(currency, []string{currency})
		if err != nil {
			return nil, err
		}
		currency = defCur
		availJSON, err := json.Marshal(availCurs)
		if err != nil {
			return nil, fmt.Errorf("marshal available_currencies: %w", err)
		}
		inviteToken, err := generateInviteToken()
		if err != nil {
			return nil, err
		}

		now := time.Now().UTC().Truncate(time.Second)
		nowStr := formatStoreTime(now)
		group = &domain.Group{
			ID:                  NewID("grp"),
			Name:                groupName,
			DefaultCurrency:     defCur,
			AvailableCurrencies: availCurs,
			DefaultSplitType:    domain.SplitTypeEqual,
			SimplifyDebts:       true,
			InviteToken:         inviteToken,
			CreatedBy:           userID,
			CreatedAt:           now,
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO groups (
				id, name, default_currency, available_currencies,
				default_split_type, simplify_debts, invite_token, created_by, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			group.ID,
			group.Name,
			group.DefaultCurrency,
			string(availJSON),
			string(group.DefaultSplitType),
			1,
			group.InviteToken,
			group.CreatedBy,
			nowStr,
		); err != nil {
			return nil, fmt.Errorf("insert auto-created group: %w", err)
		}

		var ownerPM, ownerPH string
		if err := tx.QueryRowContext(
			ctx,
			`SELECT payment_method, payment_handle FROM users WHERE id = ?`,
			userID,
		).Scan(&ownerPM, &ownerPH); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrNotFound
			}
			return nil, fmt.Errorf("lookup creator user: %w", err)
		}

		ownerUID := userID
		claimedAt := now
		ownerMember := domain.GroupMember{
			ID:            NewID("mem"),
			GroupID:       group.ID,
			UserID:        &ownerUID,
			DisplayName:   userName,
			Role:          domain.MemberRoleOwner,
			AccessScope:   domain.MemberAccessScopeGroup,
			PaymentMethod: ownerPM,
			PaymentHandle: ownerPH,
			JoinedAt:      now,
			ClaimedAt:     &claimedAt,
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at)
			 VALUES (?, ?, ?, ?, ?, 'group', ?, ?)`,
			ownerMember.ID,
			ownerMember.GroupID,
			ownerUID,
			ownerMember.DisplayName,
			string(ownerMember.Role),
			nowStr,
			nowStr,
		); err != nil {
			return nil, fmt.Errorf("insert auto-created group owner: %w", err)
		}

		members = make([]domain.GroupMember, 0, 1+len(in.InitialMemberNames))
		members = append(members, ownerMember)
		for _, rawName := range in.InitialMemberNames {
			displayName := strings.TrimSpace(rawName)
			if displayName == "" {
				continue
			}
			ph := domain.GroupMember{
				ID:          NewID("mem"),
				GroupID:     group.ID,
				DisplayName: displayName,
				Role:        domain.MemberRoleMember,
				AccessScope: domain.MemberAccessScopeGroup,
				JoinedAt:    now,
			}
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at)
				 VALUES (?, ?, NULL, ?, ?, 'group', ?, NULL)`,
				ph.ID,
				ph.GroupID,
				ph.DisplayName,
				string(ph.Role),
				nowStr,
			); err != nil {
				return nil, fmt.Errorf("insert auto-created placeholder member: %w", err)
			}
			members = append(members, ph)
		}

		if paidByMemberID == "" {
			paidByMemberID = ownerMember.ID
		}
	} else {
		group, err = loadGroupSummaryWithExec(ctx, tx, strings.TrimSpace(in.GroupID))
		if err != nil {
			return nil, err
		}
		members, err = loadGroupMembersWithPayoutWithExec(ctx, tx, group.ID)
		if err != nil {
			return nil, err
		}
		if currency == "" {
			currency = group.DefaultCurrency
		}
		if paidByMemberID == "" {
			for _, m := range members {
				if m.UserID != nil && *m.UserID == userID {
					paidByMemberID = m.ID
					break
				}
			}
		}
	}

	expDate := strings.TrimSpace(in.ExpenseDate)
	if expDate == "" {
		expDate = time.Now().UTC().Format("2006-01-02")
	}

	detail, err := createItemizedExpenseTx(ctx, tx, CreateItemizedExpenseInput{
		GroupID:         group.ID,
		Title:           in.Title,
		PaidCurrency:    currency,
		SettleCurrency:  currency,
		PaidByMemberID:  paidByMemberID,
		ExpenseDate:     expDate,
		CreatedBy:       userID,
		TaxMinor:        in.TaxMinor,
		TipMinor:        in.TipMinor,
		FeeMinor:        in.FeeMinor,
		DiscountMinor:   in.DiscountMinor,
		ExtraChargeMode: in.ExtraChargeMode,
		Items:           in.Items,
		ReceiptID:       in.ReceiptID,
		Finalize:        in.Finalize,
	})
	if err != nil {
		return nil, err
	}

	var shareLink *domain.ExpenseShareLink
	if in.CreateShareLink {
		shareLink, err = createExpenseShareLinkTx(ctx, tx, detail.Expense.ID, userID, in.ShareLinkExpiresAt)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create receipt-first expense tx: %w", err)
	}

	return &ReceiptFirstExpenseResult{
		Group:     group,
		Members:   members,
		Detail:    detail,
		ShareLink: shareLink,
	}, nil
}

func createItemizedExpenseTx(ctx context.Context, tx *sql.Tx, in CreateItemizedExpenseInput) (*ItemizedExpenseDetail, error) {
	group, err := loadGroupSummaryWithExec(ctx, tx, in.GroupID)
	if err != nil {
		return nil, err
	}

	paidCur := strings.ToUpper(strings.TrimSpace(in.PaidCurrency))
	settleCur := strings.ToUpper(strings.TrimSpace(in.SettleCurrency))
	if settleCur == "" {
		settleCur = group.DefaultCurrency
	}
	if paidCur == "" {
		paidCur = settleCur
	}
	if err := validateExpenseCurrencies(group, paidCur, settleCur, in.FXSource); err != nil {
		return nil, err
	}

	memberSet, err := loadGroupMemberIDSetTx(ctx, tx, group.ID)
	if err != nil {
		return nil, err
	}
	if _, ok := memberSet[in.PaidByMemberID]; !ok {
		return nil, ErrInvalidMember
	}

	mode := in.ExtraChargeMode
	if mode == "" {
		mode = domain.ExtraChargeModeProportional
	}

	now := time.Now().UTC().Truncate(time.Second)
	expID := NewID("exp")
	builtItems, err := buildExpenseItemsFromInputs(expID, in.Items, memberSet, in.CreatedBy, now)
	if err != nil {
		return nil, err
	}

	calc, err := split.ComputeItemized(split.ItemizedInput{
		Items:           builtItems,
		TaxMinor:        in.TaxMinor,
		TipMinor:        in.TipMinor,
		FeeMinor:        in.FeeMinor,
		DiscountMinor:   in.DiscountMinor,
		ExtraChargeMode: mode,
	})
	if err != nil {
		return nil, err
	}
	if calc.TotalMinor > domain.MaxAmountMinor {
		return nil, domain.ErrAmountOverflow
	}
	if in.Finalize && !calc.IsComplete {
		return nil, ErrUnallocatedItemsRemain
	}

	allocStatus := domain.AllocationStatusPending
	if in.Finalize {
		allocStatus = domain.AllocationStatusFinalized
	}

	settleAmount := calc.TotalMinor
	paidAmount := settleAmount
	if in.PaidAmountMinor != nil {
		if *in.PaidAmountMinor <= 0 {
			return nil, domain.ErrAmountNotPositive
		}
		if *in.PaidAmountMinor > domain.MaxAmountMinor {
			return nil, domain.ErrAmountOverflow
		}
		paidAmount = *in.PaidAmountMinor
	}

	var fxRateVal, fxSourceVal any
	if in.FXRateMicros != nil {
		fxRateVal = *in.FXRateMicros
	}
	if in.FXSource != nil {
		fxSourceVal = string(*in.FXSource)
	}

	nowStr := formatStoreTime(now)
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO expenses (
			id, group_id, title, paid_currency, paid_amount_minor,
			settle_currency, settle_amount_minor, fx_rate_micros, fx_source,
			paid_by_member_id, split_type, split_scope,
			allocation_status, subtotal_minor, tax_minor, tip_minor,
			fee_minor, discount_minor, extra_charge_mode,
			expense_date, created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'itemized', 'selected_members', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		expID,
		group.ID,
		strings.TrimSpace(in.Title),
		paidCur,
		paidAmount,
		settleCur,
		settleAmount,
		fxRateVal,
		fxSourceVal,
		in.PaidByMemberID,
		string(allocStatus),
		calc.ItemsSubtotalMinor,
		in.TaxMinor,
		in.TipMinor,
		in.FeeMinor,
		in.DiscountMinor,
		string(mode),
		in.ExpenseDate,
		in.CreatedBy,
		nowStr,
		nowStr,
	); err != nil {
		return nil, fmt.Errorf("insert itemized expense: %w", err)
	}

	if err := insertExpenseItemsTx(ctx, tx, builtItems); err != nil {
		return nil, err
	}

	if in.ReceiptID != nil && strings.TrimSpace(*in.ReceiptID) != "" {
		if err := attachReceiptToExpenseTx(ctx, tx, *in.ReceiptID, expID, group.ID, in.CreatedBy); err != nil {
			return nil, err
		}
	}

	if in.Finalize {
		for _, sp := range calc.Splits {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO expense_splits (expense_id, member_id, share_minor, input_value_minor, settled_minor, settled_at)
				 VALUES (?, ?, ?, NULL, 0, NULL)`,
				expID,
				sp.MemberID,
				sp.ShareMinor,
			); err != nil {
				return nil, fmt.Errorf("insert finalized itemized split: %w", err)
			}
		}
	}

	return getItemizedDetailWithExec(ctx, tx, expID)
}

// GetItemizedDetail loads an itemized expense, all of its items and allocations,
// attached receipt ID, and computes the full deterministic split.ComputeItemized breakdown.
func (s *Store) GetItemizedDetail(ctx context.Context, expenseID string) (*ItemizedExpenseDetail, error) {
	return getItemizedDetailWithExec(ctx, s.db, expenseID)
}

func getItemizedDetailWithExec(ctx context.Context, exec queryExecutor, expenseID string) (*ItemizedExpenseDetail, error) {
	exp, err := getExpenseWithExec(ctx, exec, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	items, err := loadExpenseItemsWithAllocations(ctx, exec, expenseID)
	if err != nil {
		return nil, err
	}

	calc, err := split.ComputeItemized(split.ItemizedInput{
		Items:           items,
		TaxMinor:        exp.TaxMinor,
		TipMinor:        exp.TipMinor,
		FeeMinor:        exp.FeeMinor,
		DiscountMinor:   exp.DiscountMinor,
		ExtraChargeMode: exp.ExtraChargeMode,
	})
	if err != nil {
		return nil, err
	}

	return &ItemizedExpenseDetail{
		Expense:     exp,
		Items:       items,
		ReceiptID:   exp.ReceiptID,
		Calculation: calc,
	}, nil
}

// UpdateItemization updates tax/tip/fee/discount, extra_charge_mode, optional full items
// replacement, and optional receipt attachment on an itemized expense.
// Enforces active-settlement guards whenever the expense is finalized.
func (s *Store) UpdateItemization(ctx context.Context, expenseID string, patch ItemizationPatch) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin update itemization tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	if patch.TaxMinor != nil {
		exp.TaxMinor = *patch.TaxMinor
	}
	if patch.TipMinor != nil {
		exp.TipMinor = *patch.TipMinor
	}
	if patch.FeeMinor != nil {
		exp.FeeMinor = *patch.FeeMinor
	}
	if patch.DiscountMinor != nil {
		exp.DiscountMinor = *patch.DiscountMinor
	}
	if patch.ExtraChargeMode != nil {
		exp.ExtraChargeMode = *patch.ExtraChargeMode
	}

	now := time.Now().UTC().Truncate(time.Second)

	if patch.Items != nil {
		memberSet, err := loadGroupMemberIDSetTx(ctx, tx, exp.GroupID)
		if err != nil {
			return nil, err
		}
		builtItems, err := buildExpenseItemsFromInputs(exp.ID, *patch.Items, memberSet, patch.ActorUserID, now)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM expense_items WHERE expense_id = ?`, exp.ID); err != nil {
			return nil, fmt.Errorf("clear existing expense items: %w", err)
		}
		if err := insertExpenseItemsTx(ctx, tx, builtItems); err != nil {
			return nil, err
		}
	}

	if patch.ReceiptID != nil && strings.TrimSpace(*patch.ReceiptID) != "" {
		if err := attachReceiptToExpenseTx(ctx, tx, *patch.ReceiptID, exp.ID, exp.GroupID, patch.ActorUserID); err != nil {
			return nil, err
		}
	}

	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit update itemization tx: %w", err)
	}
	return detail, nil
}

// AddExpenseItem appends a new line item (with optional initial allocations) to an itemized expense.
func (s *Store) AddExpenseItem(ctx context.Context, expenseID string, in ExpenseItemInput, actorUserID string) (*domain.ExpenseItem, *ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin add expense item tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, nil, ErrNotItemizedExpense
	}

	memberSet, err := loadGroupMemberIDSetTx(ctx, tx, exp.GroupID)
	if err != nil {
		return nil, nil, err
	}

	var maxPos sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(position) FROM expense_items WHERE expense_id = ?`, exp.ID).Scan(&maxPos); err != nil {
		return nil, nil, fmt.Errorf("query max item position: %w", err)
	}
	nextPos := 0
	if maxPos.Valid {
		nextPos = int(maxPos.Int64) + 1
	}

	now := time.Now().UTC().Truncate(time.Second)
	built, err := buildExpenseItemsFromInputs(exp.ID, []ExpenseItemInput{in}, memberSet, actorUserID, now)
	if err != nil {
		return nil, nil, err
	}
	built[0].Position = nextPos

	if err := insertExpenseItemsTx(ctx, tx, built); err != nil {
		return nil, nil, err
	}

	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit add expense item tx: %w", err)
	}

	var createdItem *domain.ExpenseItem
	for i := range detail.Items {
		if detail.Items[i].ID == built[0].ID {
			cp := detail.Items[i]
			createdItem = &cp
			break
		}
	}
	return createdItem, detail, nil
}

// UpdateExpenseItem updates a line item's description, quantity, unit price, amount, or position.
func (s *Store) UpdateExpenseItem(ctx context.Context, expenseID, itemID string, patch ExpenseItemPatch) (*domain.ExpenseItem, *ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin update expense item tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, nil, ErrNotItemizedExpense
	}

	var (
		desc           string
		qtyMilli       int64
		unitPriceNull  sql.NullInt64
		amountMinor    int64
		position       int
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT description, quantity_milli, unit_price_minor, amount_minor, position
		 FROM expense_items
		 WHERE id = ? AND expense_id = ?`,
		itemID,
		exp.ID,
	).Scan(&desc, &qtyMilli, &unitPriceNull, &amountMinor, &position)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrExpenseItemNotFound
		}
		return nil, nil, fmt.Errorf("load expense item: %w", err)
	}

	if patch.Description != nil {
		trimmed := strings.TrimSpace(*patch.Description)
		if trimmed == "" {
			return nil, nil, ErrInvalidItemDescription
		}
		desc = trimmed
	}
	if patch.QuantityMilli != nil {
		if *patch.QuantityMilli <= 0 {
			return nil, nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidQuantity,
				Message: "quantity_milli must be greater than zero",
				Details: map[string]any{"quantity_milli": *patch.QuantityMilli},
			}
		}
		var allocatedQty int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COALESCE(SUM(quantity_milli), 0) FROM expense_item_allocations WHERE item_id = ?`,
			itemID,
		).Scan(&allocatedQty); err != nil {
			return nil, nil, fmt.Errorf("sum allocated qty for item: %w", err)
		}
		if *patch.QuantityMilli < allocatedQty {
			return nil, nil, &OverAllocatedError{
				ItemID:                 itemID,
				ItemQuantityMilli:      *patch.QuantityMilli,
				AllocatedQuantityMilli: allocatedQty,
				RequestedQuantityMilli: allocatedQty,
				RemainingQuantityMilli: 0,
			}
		}
		qtyMilli = *patch.QuantityMilli
	}
	if patch.ClearUnitPrice {
		unitPriceNull = sql.NullInt64{}
	} else if patch.UnitPriceMinor != nil {
		if *patch.UnitPriceMinor < 0 {
			return nil, nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidAmount,
				Message: "unit_price_minor must not be negative",
			}
		}
		unitPriceNull = sql.NullInt64{Int64: *patch.UnitPriceMinor, Valid: true}
	}
	if patch.AmountMinor != nil {
		if *patch.AmountMinor < 0 {
			return nil, nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidAmount,
				Message: "amount_minor must not be negative",
			}
		}
		amountMinor = *patch.AmountMinor
	}
	if patch.Position != nil {
		position = *patch.Position
	}

	now := time.Now().UTC().Truncate(time.Second)
	var unitPriceVal any
	if unitPriceNull.Valid {
		unitPriceVal = unitPriceNull.Int64
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expense_items
		 SET description = ?, quantity_milli = ?, unit_price_minor = ?, amount_minor = ?, position = ?, updated_at = ?
		 WHERE id = ? AND expense_id = ?`,
		desc,
		qtyMilli,
		unitPriceVal,
		amountMinor,
		position,
		formatStoreTime(now),
		itemID,
		exp.ID,
	); err != nil {
		return nil, nil, fmt.Errorf("update expense item: %w", err)
	}

	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit update expense item tx: %w", err)
	}

	var updatedItem *domain.ExpenseItem
	for i := range detail.Items {
		if detail.Items[i].ID == itemID {
			cp := detail.Items[i]
			updatedItem = &cp
			break
		}
	}
	return updatedItem, detail, nil
}

// DeleteExpenseItem removes a line item and its allocations from an itemized expense,
// enforcing non-empty items and active-settlement guards.
func (s *Store) DeleteExpenseItem(ctx context.Context, expenseID, itemID string) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete expense item tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM expense_items WHERE id = ? AND expense_id = ?`, itemID, exp.ID)
	if err != nil {
		return nil, fmt.Errorf("delete expense item: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("check deleted expense item rows: %w", err)
	}
	if affected == 0 {
		return nil, ErrExpenseItemNotFound
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit delete expense item tx: %w", err)
	}
	return detail, nil
}

// CreateItemAllocation atomically creates a quantity allocation on itemID inside a write
// transaction, enforcing SUM(quantity_milli) <= item.QuantityMilli (ErrOverAllocated)
// and group membership validation, and recompiling splits if finalized.
func (s *Store) CreateItemAllocation(
	ctx context.Context,
	expenseID, itemID string,
	quantityMilli int64,
	memberIDs []string,
	actorUserID string,
) (*domain.ExpenseItemAllocation, *ItemizedExpenseDetail, error) {
	if quantityMilli <= 0 {
		return nil, nil, &split.ValidationError{
			Code:    split.ErrCodeInvalidQuantity,
			Message: "quantity_milli must be greater than zero",
			Details: map[string]any{"quantity_milli": quantityMilli},
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin create item allocation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, nil, ErrNotItemizedExpense
	}

	var itemQtyMilli int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT quantity_milli FROM expense_items WHERE id = ? AND expense_id = ?`,
		itemID,
		exp.ID,
	).Scan(&itemQtyMilli); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrExpenseItemNotFound
		}
		return nil, nil, fmt.Errorf("load item for allocation: %w", err)
	}

	memberSet, err := loadGroupMemberIDSetTx(ctx, tx, exp.GroupID)
	if err != nil {
		return nil, nil, err
	}
	sortedMembers, err := validateAllocationMembers(memberIDs, memberSet)
	if err != nil {
		return nil, nil, err
	}

	var allocatedQty int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(quantity_milli), 0) FROM expense_item_allocations WHERE item_id = ?`,
		itemID,
	).Scan(&allocatedQty); err != nil {
		return nil, nil, fmt.Errorf("sum allocated qty: %w", err)
	}

	if allocatedQty+quantityMilli > itemQtyMilli {
		return nil, nil, &OverAllocatedError{
			ItemID:                 itemID,
			ItemQuantityMilli:      itemQtyMilli,
			AllocatedQuantityMilli: allocatedQty,
			RequestedQuantityMilli: quantityMilli,
			RemainingQuantityMilli: itemQtyMilli - allocatedQty,
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatStoreTime(now)
	allocID := NewID("alc")

	var createdByVal any
	var createdByPtr *string
	if trimmed := strings.TrimSpace(actorUserID); trimmed != "" {
		createdByVal = trimmed
		createdByPtr = &trimmed
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO expense_item_allocations (id, expense_id, item_id, quantity_milli, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		allocID,
		exp.ID,
		itemID,
		quantityMilli,
		createdByVal,
		nowStr,
		nowStr,
	); err != nil {
		return nil, nil, fmt.Errorf("insert expense item allocation: %w", err)
	}

	for _, memberID := range sortedMembers {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO expense_item_allocation_members (allocation_id, member_id) VALUES (?, ?)`,
			allocID,
			memberID,
		); err != nil {
			return nil, nil, fmt.Errorf("insert allocation member: %w", err)
		}
	}

	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit create item allocation tx: %w", err)
	}

	createdAlloc := &domain.ExpenseItemAllocation{
		ID:            allocID,
		ExpenseID:     exp.ID,
		ItemID:        itemID,
		QuantityMilli: quantityMilli,
		MemberIDs:     sortedMembers,
		CreatedBy:     createdByPtr,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	return createdAlloc, detail, nil
}

// UpdateItemAllocation atomically updates an existing allocation's quantity and/or member list,
// checking SUM(other_allocs) + quantityMilli <= item.QuantityMilli and active-settlement guards.
func (s *Store) UpdateItemAllocation(
	ctx context.Context,
	expenseID, allocationID string,
	quantityMilli int64,
	memberIDs []string,
) (*domain.ExpenseItemAllocation, *ItemizedExpenseDetail, error) {
	if quantityMilli <= 0 {
		return nil, nil, &split.ValidationError{
			Code:    split.ErrCodeInvalidQuantity,
			Message: "quantity_milli must be greater than zero",
			Details: map[string]any{"quantity_milli": quantityMilli},
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin update item allocation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, nil, ErrNotItemizedExpense
	}

	var (
		itemID       string
		itemQtyMilli int64
		createdBy    sql.NullString
		createdAtRaw any
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT a.item_id, i.quantity_milli, a.created_by, a.created_at
		 FROM expense_item_allocations a
		 JOIN expense_items i ON i.id = a.item_id
		 WHERE a.id = ? AND a.expense_id = ?`,
		allocationID,
		exp.ID,
	).Scan(&itemID, &itemQtyMilli, &createdBy, &createdAtRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrAllocationNotFound
		}
		return nil, nil, fmt.Errorf("load item allocation: %w", err)
	}

	memberSet, err := loadGroupMemberIDSetTx(ctx, tx, exp.GroupID)
	if err != nil {
		return nil, nil, err
	}
	sortedMembers, err := validateAllocationMembers(memberIDs, memberSet)
	if err != nil {
		return nil, nil, err
	}

	var otherAllocatedQty int64
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(quantity_milli), 0)
		 FROM expense_item_allocations
		 WHERE item_id = ? AND id != ?`,
		itemID,
		allocationID,
	).Scan(&otherAllocatedQty); err != nil {
		return nil, nil, fmt.Errorf("sum other allocations: %w", err)
	}

	if otherAllocatedQty+quantityMilli > itemQtyMilli {
		return nil, nil, &OverAllocatedError{
			ItemID:                 itemID,
			ItemQuantityMilli:      itemQtyMilli,
			AllocatedQuantityMilli: otherAllocatedQty,
			RequestedQuantityMilli: quantityMilli,
			RemainingQuantityMilli: itemQtyMilli - otherAllocatedQty,
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expense_item_allocations SET quantity_milli = ?, updated_at = ? WHERE id = ? AND expense_id = ?`,
		quantityMilli,
		formatStoreTime(now),
		allocationID,
		exp.ID,
	); err != nil {
		return nil, nil, fmt.Errorf("update item allocation: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM expense_item_allocation_members WHERE allocation_id = ?`, allocationID); err != nil {
		return nil, nil, fmt.Errorf("clear allocation members: %w", err)
	}
	for _, memberID := range sortedMembers {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO expense_item_allocation_members (allocation_id, member_id) VALUES (?, ?)`,
			allocationID,
			memberID,
		); err != nil {
			return nil, nil, fmt.Errorf("insert updated allocation member: %w", err)
		}
	}

	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit update item allocation tx: %w", err)
	}

	createdAt, _ := parseStoreTime(createdAtRaw)
	var createdByPtr *string
	if createdBy.Valid {
		v := createdBy.String
		createdByPtr = &v
	}

	updatedAlloc := &domain.ExpenseItemAllocation{
		ID:            allocationID,
		ExpenseID:     exp.ID,
		ItemID:        itemID,
		QuantityMilli: quantityMilli,
		MemberIDs:     sortedMembers,
		CreatedBy:     createdByPtr,
		CreatedAt:     createdAt,
		UpdatedAt:     now,
	}
	return updatedAlloc, detail, nil
}

// DeleteItemAllocation removes an allocation from an itemized expense and recomputes totals/splits.
func (s *Store) DeleteItemAllocation(ctx context.Context, expenseID, allocationID string) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin delete item allocation tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	res, err := tx.ExecContext(
		ctx,
		`DELETE FROM expense_item_allocations WHERE id = ? AND expense_id = ?`,
		allocationID,
		exp.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("delete item allocation: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("check deleted allocation rows: %w", err)
	}
	if affected == 0 {
		return nil, ErrAllocationNotFound
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit delete item allocation tx: %w", err)
	}
	return detail, nil
}

// ToggleSelfClaim is a transactional 1-tap convenience helper for collaborative claiming:
//   - If memberID is already on an allocation for itemID, removes them (deleting the allocation if sole member).
//   - Else if remaining unallocated quantity > 0, claims min(QuantityScale, remainingQty) for memberID.
//   - Else (item is already fully claimed by others), adds memberID to the first allocation to share it.
func (s *Store) ToggleSelfClaim(ctx context.Context, expenseID, itemID, memberID, actorUserID string) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin toggle self claim tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	memberSet, err := loadGroupMemberIDSetTx(ctx, tx, exp.GroupID)
	if err != nil {
		return nil, err
	}
	if _, ok := memberSet[memberID]; !ok {
		return nil, ErrInvalidMember
	}

	items, err := loadExpenseItemsWithAllocations(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	var targetItem *domain.ExpenseItem
	for i := range items {
		if items[i].ID == itemID {
			targetItem = &items[i]
			break
		}
	}
	if targetItem == nil {
		return nil, ErrExpenseItemNotFound
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatStoreTime(now)

	// Check if memberID already participates in an allocation on this item (prefer sole-member allocation first).
	var existingAlloc *domain.ExpenseItemAllocation
	for i := range targetItem.Allocations {
		a := &targetItem.Allocations[i]
		if containsString(a.MemberIDs, memberID) {
			if len(a.MemberIDs) == 1 {
				existingAlloc = a
				break
			}
			if existingAlloc == nil {
				existingAlloc = a
			}
		}
	}

	if existingAlloc != nil {
		if len(existingAlloc.MemberIDs) <= 1 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM expense_item_allocations WHERE id = ?`, existingAlloc.ID); err != nil {
				return nil, fmt.Errorf("delete self-claimed allocation: %w", err)
			}
		} else {
			if _, err := tx.ExecContext(
				ctx,
				`DELETE FROM expense_item_allocation_members WHERE allocation_id = ? AND member_id = ?`,
				existingAlloc.ID,
				memberID,
			); err != nil {
				return nil, fmt.Errorf("leave shared allocation: %w", err)
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE expense_item_allocations SET updated_at = ? WHERE id = ?`,
				nowStr,
				existingAlloc.ID,
			); err != nil {
				return nil, fmt.Errorf("touch shared allocation updated_at: %w", err)
			}
		}
	} else {
		var allocatedQty int64
		for _, a := range targetItem.Allocations {
			allocatedQty += a.QuantityMilli
		}
		remainingQty := targetItem.QuantityMilli - allocatedQty

		if remainingQty > 0 {
			claimQty := remainingQty
			if claimQty > domain.QuantityScale {
				claimQty = domain.QuantityScale
			}
			allocID := NewID("alc")
			var createdByVal any
			if trimmed := strings.TrimSpace(actorUserID); trimmed != "" {
				createdByVal = trimmed
			}
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO expense_item_allocations (id, expense_id, item_id, quantity_milli, created_by, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				allocID,
				exp.ID,
				targetItem.ID,
				claimQty,
				createdByVal,
				nowStr,
				nowStr,
			); err != nil {
				return nil, fmt.Errorf("insert self-claim allocation: %w", err)
			}
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO expense_item_allocation_members (allocation_id, member_id) VALUES (?, ?)`,
				allocID,
				memberID,
			); err != nil {
				return nil, fmt.Errorf("insert self-claim member: %w", err)
			}
		} else if len(targetItem.Allocations) > 0 {
			// Item is fully claimed by others: join the first allocation to share it.
			targetAllocID := targetItem.Allocations[0].ID
			if _, err := tx.ExecContext(
				ctx,
				`INSERT OR IGNORE INTO expense_item_allocation_members (allocation_id, member_id) VALUES (?, ?)`,
				targetAllocID,
				memberID,
			); err != nil {
				return nil, fmt.Errorf("join shared allocation: %w", err)
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE expense_item_allocations SET updated_at = ? WHERE id = ?`,
				nowStr,
				targetAllocID,
			); err != nil {
				return nil, fmt.Errorf("touch joined allocation updated_at: %w", err)
			}
		}
	}

	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit toggle self claim tx: %w", err)
	}
	return detail, nil
}

// FinalizeItemizedExpense resolves any remaining unallocated item quantities according to
// resolveStrategy ("none", "assign_to_member", "split_equally"), compiles canonical
// expense_splits summing strictly to settle_amount_minor, and sets allocation_status='finalized'.
func (s *Store) FinalizeItemizedExpense(
	ctx context.Context,
	expenseID string,
	resolveStrategy ResolveUnallocatedStrategy,
	fallbackMemberID string,
	fallbackMemberIDs []string,
	actorUserID string,
) (*ItemizedExpenseDetail, error) {
	if resolveStrategy == "" {
		resolveStrategy = ResolveStrategyNone
	}
	switch resolveStrategy {
	case ResolveStrategyNone, ResolveStrategyAssignToMember, ResolveStrategySplitEqually:
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidResolveStrategy, resolveStrategy)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin finalize itemized expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	items, err := loadExpenseItemsWithAllocations(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	memberSet, err := loadGroupMemberIDSetTx(ctx, tx, exp.GroupID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatStoreTime(now)
	var createdByVal any
	if trimmed := strings.TrimSpace(actorUserID); trimmed != "" {
		createdByVal = trimmed
	}

	// Find any items with remaining unallocated quantity.
	type unallocItem struct {
		itemID       string
		remainingQty int64
	}
	var unallocated []unallocItem
	for _, it := range items {
		var allocated int64
		for _, a := range it.Allocations {
			allocated += a.QuantityMilli
		}
		if allocated < it.QuantityMilli {
			unallocated = append(unallocated, unallocItem{
				itemID:       it.ID,
				remainingQty: it.QuantityMilli - allocated,
			})
		}
	}

	if len(unallocated) > 0 {
		switch resolveStrategy {
		case ResolveStrategyNone:
			return nil, ErrUnallocatedItemsRemain

		case ResolveStrategyAssignToMember:
			targetID := strings.TrimSpace(fallbackMemberID)
			if targetID == "" {
				return nil, ErrInvalidMember
			}
			if _, ok := memberSet[targetID]; !ok {
				return nil, ErrInvalidMember
			}
			for _, u := range unallocated {
				allocID := NewID("alc")
				if _, err := tx.ExecContext(
					ctx,
					`INSERT INTO expense_item_allocations (id, expense_id, item_id, quantity_milli, created_by, created_at, updated_at)
					 VALUES (?, ?, ?, ?, ?, ?, ?)`,
					allocID,
					exp.ID,
					u.itemID,
					u.remainingQty,
					createdByVal,
					nowStr,
					nowStr,
				); err != nil {
					return nil, fmt.Errorf("insert assign_to_member fallback allocation: %w", err)
				}
				if _, err := tx.ExecContext(
					ctx,
					`INSERT INTO expense_item_allocation_members (allocation_id, member_id) VALUES (?, ?)`,
					allocID,
					targetID,
				); err != nil {
					return nil, fmt.Errorf("insert assign_to_member fallback member: %w", err)
				}
			}

		case ResolveStrategySplitEqually:
			var targetMembers []string
			if len(fallbackMemberIDs) > 0 {
				targetMembers, err = validateAllocationMembers(fallbackMemberIDs, memberSet)
				if err != nil {
					return nil, err
				}
			} else {
				targetMembers, err = loadEligibleSplitMembersForExpenseTx(ctx, tx, exp.GroupID, exp.ID)
				if err != nil {
					return nil, err
				}
			}
			if len(targetMembers) == 0 {
				return nil, &split.ValidationError{
					Code:    split.ErrCodeNoParticipants,
					Message: "at least one member is required to split unallocated items",
				}
			}
			for _, u := range unallocated {
				allocID := NewID("alc")
				if _, err := tx.ExecContext(
					ctx,
					`INSERT INTO expense_item_allocations (id, expense_id, item_id, quantity_milli, created_by, created_at, updated_at)
					 VALUES (?, ?, ?, ?, ?, ?, ?)`,
					allocID,
					exp.ID,
					u.itemID,
					u.remainingQty,
					createdByVal,
					nowStr,
					nowStr,
				); err != nil {
					return nil, fmt.Errorf("insert split_equally fallback allocation: %w", err)
				}
				for _, mID := range targetMembers {
					if _, err := tx.ExecContext(
						ctx,
						`INSERT INTO expense_item_allocation_members (allocation_id, member_id) VALUES (?, ?)`,
						allocID,
						mID,
					); err != nil {
						return nil, fmt.Errorf("insert split_equally fallback member: %w", err)
					}
				}
			}
		}
	}

	exp.AllocationStatus = domain.AllocationStatusFinalized
	if err := recomputeItemizedExpenseTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit finalize itemized expense tx: %w", err)
	}
	return detail, nil
}

// UnfinalizeItemizedExpense reverts a finalized itemized expense back to pending status
// and clears its compiled expense_splits. Strictly rejects with ErrExpenseHasSettlements
// if any active settlement or settled_minor > 0 exists on the expense.
func (s *Store) UnfinalizeItemizedExpense(ctx context.Context, expenseID string) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin unfinalize itemized expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	hasSettled, err := expenseHasSettledSplits(ctx, tx, exp.ID, exp.Splits)
	if err != nil {
		return nil, err
	}
	if hasSettled {
		return nil, ErrExpenseHasSettlements
	}

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(ctx, `DELETE FROM expense_splits WHERE expense_id = ?`, exp.ID); err != nil {
		return nil, fmt.Errorf("clear expense splits on unfinalize: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expenses SET allocation_status = 'pending', updated_at = ? WHERE id = ?`,
		formatStoreTime(now),
		exp.ID,
	); err != nil {
		return nil, fmt.Errorf("mark expense pending on unfinalize: %w", err)
	}

	detail, err := getItemizedDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit unfinalize itemized expense tx: %w", err)
	}
	return detail, nil
}

// recomputeItemizedExpenseTx reloads items/allocations, runs split.ComputeItemized,
// updates expense totals, and (when finalized) reconciles expense_splits in place while
// strictly enforcing active-settlement guards (never silently clamping settled_minor).
func recomputeItemizedExpenseTx(ctx context.Context, tx *sql.Tx, exp *domain.Expense, now time.Time) error {
	items, err := loadExpenseItemsWithAllocations(ctx, tx, exp.ID)
	if err != nil {
		return err
	}

	mode := exp.ExtraChargeMode
	if mode == "" {
		mode = domain.ExtraChargeModeProportional
	}

	calc, err := split.ComputeItemized(split.ItemizedInput{
		Items:           items,
		TaxMinor:        exp.TaxMinor,
		TipMinor:        exp.TipMinor,
		FeeMinor:        exp.FeeMinor,
		DiscountMinor:   exp.DiscountMinor,
		ExtraChargeMode: mode,
	})
	if err != nil {
		return err
	}
	if calc.TotalMinor > domain.MaxAmountMinor {
		return domain.ErrAmountOverflow
	}

	settleAmount := calc.TotalMinor
	paidAmount := exp.PaidAmountMinor
	if exp.FXSource == nil && strings.EqualFold(exp.PaidCurrency, exp.SettleCurrency) {
		paidAmount = settleAmount
	}

	nextStatus := exp.AllocationStatus
	if nextStatus == "" {
		nextStatus = domain.AllocationStatusPending
	}

	if nextStatus == domain.AllocationStatusFinalized {
		if !calc.IsComplete {
			hasSettled, err := expenseHasSettledSplits(ctx, tx, exp.ID, exp.Splits)
			if err != nil {
				return err
			}
			if hasSettled {
				return ErrExpenseHasSettlements
			}
			// No settlements exist; transition back to pending and clear compiled splits.
			nextStatus = domain.AllocationStatusPending
			if _, err := tx.ExecContext(ctx, `DELETE FROM expense_splits WHERE expense_id = ?`, exp.ID); err != nil {
				return fmt.Errorf("clear splits on incomplete itemized edit: %w", err)
			}
		} else {
			if err := reconcileItemizedSplitsTx(ctx, tx, exp.ID, calc.Splits, now); err != nil {
				return err
			}
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expenses
		 SET allocation_status = ?,
		     subtotal_minor = ?,
		     tax_minor = ?,
		     tip_minor = ?,
		     fee_minor = ?,
		     discount_minor = ?,
		     extra_charge_mode = ?,
		     settle_amount_minor = ?,
		     paid_amount_minor = ?,
		     updated_at = ?
		 WHERE id = ? AND deleted_at IS NULL`,
		string(nextStatus),
		calc.ItemsSubtotalMinor,
		exp.TaxMinor,
		exp.TipMinor,
		exp.FeeMinor,
		exp.DiscountMinor,
		string(mode),
		settleAmount,
		paidAmount,
		formatStoreTime(now),
		exp.ID,
	); err != nil {
		return fmt.Errorf("update itemized expense totals: %w", err)
	}

	return nil
}

// reconcileItemizedSplitsTx updates expense_splits in place while strictly enforcing
// active-settlement immutability invariants (never silently clamping settled_minor).
func reconcileItemizedSplitsTx(ctx context.Context, tx *sql.Tx, expenseID string, newSplits []domain.ExpenseSplit, now time.Time) error {
	existingMap, err := loadSplitsForExpenses(ctx, tx, []string{expenseID})
	if err != nil {
		return err
	}
	existingByMember := make(map[string]domain.ExpenseSplit)
	for _, sp := range existingMap[expenseID] {
		existingByMember[sp.MemberID] = sp
	}

	newByMember := make(map[string]domain.ExpenseSplit, len(newSplits))
	for i := range newSplits {
		newSplits[i].ExpenseID = expenseID
		newByMember[newSplits[i].MemberID] = newSplits[i]
	}

	for memberID, oldSp := range existingByMember {
		newSp, keep := newByMember[memberID]
		if !keep {
			if oldSp.SettledMinor > 0 {
				return ErrExpenseHasSettlements
			}
		} else if newSp.ShareMinor < oldSp.SettledMinor {
			return ErrExpenseHasSettlements
		}
	}

	for memberID := range existingByMember {
		if _, keep := newByMember[memberID]; !keep {
			if _, err := tx.ExecContext(
				ctx,
				`DELETE FROM expense_splits WHERE expense_id = ? AND member_id = ?`,
				expenseID,
				memberID,
			); err != nil {
				return fmt.Errorf("delete removed itemized split: %w", err)
			}
		}
	}

	for _, sp := range newSplits {
		if oldSp, existed := existingByMember[sp.MemberID]; existed {
			newSettled := oldSp.SettledMinor
			var settledAt any
			if newSettled >= sp.ShareMinor && sp.ShareMinor > 0 && newSettled > 0 {
				if oldSp.SettledAt != nil {
					settledAt = formatStoreTime(*oldSp.SettledAt)
				} else {
					settledAt = formatStoreTime(now)
				}
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE expense_splits
				 SET share_minor = ?, input_value_minor = NULL, settled_minor = ?, settled_at = ?
				 WHERE expense_id = ? AND member_id = ?`,
				sp.ShareMinor,
				newSettled,
				settledAt,
				expenseID,
				sp.MemberID,
			); err != nil {
				return fmt.Errorf("update itemized expense split: %w", err)
			}
		} else {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO expense_splits (expense_id, member_id, share_minor, input_value_minor, settled_minor, settled_at)
				 VALUES (?, ?, ?, NULL, 0, NULL)`,
				expenseID,
				sp.MemberID,
				sp.ShareMinor,
			); err != nil {
				return fmt.Errorf("insert itemized expense split: %w", err)
			}
		}
	}

	return nil
}

func buildExpenseItemsFromInputs(
	expenseID string,
	inputs []ExpenseItemInput,
	memberSet map[string]struct{},
	actorUserID string,
	now time.Time,
) ([]domain.ExpenseItem, error) {
	if len(inputs) == 0 {
		return nil, &split.ValidationError{
			Code:    split.ErrCodeNoItems,
			Message: "at least one line item is required",
		}
	}

	var createdByPtr *string
	if trimmed := strings.TrimSpace(actorUserID); trimmed != "" {
		createdByPtr = &trimmed
	}

	items := make([]domain.ExpenseItem, len(inputs))
	for i, in := range inputs {
		desc := strings.TrimSpace(in.Description)
		if desc == "" {
			return nil, ErrInvalidItemDescription
		}
		qty := in.QuantityMilli
		if qty == 0 {
			qty = domain.QuantityScale
		}
		if qty < 0 {
			return nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidQuantity,
				Message: "quantity_milli must be greater than zero",
				Details: map[string]any{"quantity_milli": qty},
			}
		}
		if in.AmountMinor < 0 {
			return nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidAmount,
				Message: "amount_minor must not be negative",
				Details: map[string]any{"amount_minor": in.AmountMinor},
			}
		}
		if in.UnitPriceMinor != nil && *in.UnitPriceMinor < 0 {
			return nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidAmount,
				Message: "unit_price_minor must not be negative",
			}
		}

		itemID := NewID("itm")
		var unitPriceCopy *int64
		if in.UnitPriceMinor != nil {
			v := *in.UnitPriceMinor
			unitPriceCopy = &v
		}

		allocs := make([]domain.ExpenseItemAllocation, 0, len(in.Allocations))
		var allocatedQty int64
		for _, aIn := range in.Allocations {
			aQty := aIn.QuantityMilli
			if aQty == 0 && len(in.Allocations) == 1 {
				aQty = qty
			}
			if aQty <= 0 {
				return nil, &split.ValidationError{
					Code:    split.ErrCodeInvalidQuantity,
					Message: "allocation quantity_milli must be greater than zero",
					Details: map[string]any{"quantity_milli": aQty},
				}
			}
			sortedMembers, err := validateAllocationMembers(aIn.MemberIDs, memberSet)
			if err != nil {
				return nil, err
			}
			if allocatedQty+aQty > qty {
				return nil, &OverAllocatedError{
					ItemID:                 itemID,
					ItemQuantityMilli:      qty,
					AllocatedQuantityMilli: allocatedQty,
					RequestedQuantityMilli: aQty,
					RemainingQuantityMilli: qty - allocatedQty,
				}
			}
			allocatedQty += aQty

			allocs = append(allocs, domain.ExpenseItemAllocation{
				ID:            NewID("alc"),
				ExpenseID:     expenseID,
				ItemID:        itemID,
				QuantityMilli: aQty,
				MemberIDs:     sortedMembers,
				CreatedBy:     createdByPtr,
				CreatedAt:     now,
				UpdatedAt:     now,
			})
		}

		items[i] = domain.ExpenseItem{
			ID:             itemID,
			ExpenseID:      expenseID,
			Position:       i,
			Description:    desc,
			QuantityMilli:  qty,
			UnitPriceMinor: unitPriceCopy,
			AmountMinor:    in.AmountMinor,
			CreatedAt:      now,
			UpdatedAt:      now,
			Allocations:    allocs,
		}
	}

	return items, nil
}

func insertExpenseItemsTx(ctx context.Context, tx *sql.Tx, items []domain.ExpenseItem) error {
	for _, it := range items {
		var unitPriceVal any
		if it.UnitPriceMinor != nil {
			unitPriceVal = *it.UnitPriceMinor
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO expense_items (
				id, expense_id, position, description, quantity_milli,
				unit_price_minor, amount_minor, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			it.ID,
			it.ExpenseID,
			it.Position,
			it.Description,
			it.QuantityMilli,
			unitPriceVal,
			it.AmountMinor,
			formatStoreTime(it.CreatedAt),
			formatStoreTime(it.UpdatedAt),
		); err != nil {
			return fmt.Errorf("insert expense item: %w", err)
		}

		for _, a := range it.Allocations {
			var createdByVal any
			if a.CreatedBy != nil && strings.TrimSpace(*a.CreatedBy) != "" {
				createdByVal = *a.CreatedBy
			}
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO expense_item_allocations (
					id, expense_id, item_id, quantity_milli, created_by, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				a.ID,
				a.ExpenseID,
				a.ItemID,
				a.QuantityMilli,
				createdByVal,
				formatStoreTime(a.CreatedAt),
				formatStoreTime(a.UpdatedAt),
			); err != nil {
				return fmt.Errorf("insert expense item allocation: %w", err)
			}
			for _, mID := range a.MemberIDs {
				if _, err := tx.ExecContext(
					ctx,
					`INSERT INTO expense_item_allocation_members (allocation_id, member_id) VALUES (?, ?)`,
					a.ID,
					mID,
				); err != nil {
					return fmt.Errorf("insert expense item allocation member: %w", err)
				}
			}
		}
	}
	return nil
}

func loadExpenseItemsWithAllocations(ctx context.Context, exec queryExecutor, expenseID string) ([]domain.ExpenseItem, error) {
	itemRows, err := exec.QueryContext(
		ctx,
		`SELECT id, expense_id, position, description, quantity_milli, unit_price_minor, amount_minor, created_at, updated_at
		 FROM expense_items
		 WHERE expense_id = ?
		 ORDER BY position ASC, id ASC`,
		expenseID,
	)
	if err != nil {
		return nil, fmt.Errorf("load expense items: %w", err)
	}

	items := make([]domain.ExpenseItem, 0)
	itemIdxByID := make(map[string]int)
	for itemRows.Next() {
		var (
			it           domain.ExpenseItem
			unitPrice    sql.NullInt64
			createdAtRaw any
			updatedAtRaw any
		)
		if err := itemRows.Scan(
			&it.ID,
			&it.ExpenseID,
			&it.Position,
			&it.Description,
			&it.QuantityMilli,
			&unitPrice,
			&it.AmountMinor,
			&createdAtRaw,
			&updatedAtRaw,
		); err != nil {
			_ = itemRows.Close()
			return nil, fmt.Errorf("scan expense item: %w", err)
		}
		if unitPrice.Valid {
			v := unitPrice.Int64
			it.UnitPriceMinor = &v
		}
		it.CreatedAt, err = parseStoreTime(createdAtRaw)
		if err != nil {
			_ = itemRows.Close()
			return nil, fmt.Errorf("parse expense item created_at: %w", err)
		}
		it.UpdatedAt, err = parseStoreTime(updatedAtRaw)
		if err != nil {
			_ = itemRows.Close()
			return nil, fmt.Errorf("parse expense item updated_at: %w", err)
		}
		it.Allocations = []domain.ExpenseItemAllocation{}
		itemIdxByID[it.ID] = len(items)
		items = append(items, it)
	}
	if err := itemRows.Err(); err != nil {
		_ = itemRows.Close()
		return nil, fmt.Errorf("iterate expense items: %w", err)
	}
	_ = itemRows.Close()

	if len(items) == 0 {
		return items, nil
	}

	allocRows, err := exec.QueryContext(
		ctx,
		`SELECT id, expense_id, item_id, quantity_milli, created_by, created_at, updated_at
		 FROM expense_item_allocations
		 WHERE expense_id = ?
		 ORDER BY created_at ASC, id ASC`,
		expenseID,
	)
	if err != nil {
		return nil, fmt.Errorf("load expense item allocations: %w", err)
	}

	allocs := make([]domain.ExpenseItemAllocation, 0)
	allocIdxByID := make(map[string]int)
	for allocRows.Next() {
		var (
			a            domain.ExpenseItemAllocation
			createdBy    sql.NullString
			createdAtRaw any
			updatedAtRaw any
		)
		if err := allocRows.Scan(
			&a.ID,
			&a.ExpenseID,
			&a.ItemID,
			&a.QuantityMilli,
			&createdBy,
			&createdAtRaw,
			&updatedAtRaw,
		); err != nil {
			_ = allocRows.Close()
			return nil, fmt.Errorf("scan expense item allocation: %w", err)
		}
		if createdBy.Valid {
			v := createdBy.String
			a.CreatedBy = &v
		}
		a.CreatedAt, err = parseStoreTime(createdAtRaw)
		if err != nil {
			_ = allocRows.Close()
			return nil, fmt.Errorf("parse allocation created_at: %w", err)
		}
		a.UpdatedAt, err = parseStoreTime(updatedAtRaw)
		if err != nil {
			_ = allocRows.Close()
			return nil, fmt.Errorf("parse allocation updated_at: %w", err)
		}
		a.MemberIDs = []string{}
		allocIdxByID[a.ID] = len(allocs)
		allocs = append(allocs, a)
	}
	if err := allocRows.Err(); err != nil {
		_ = allocRows.Close()
		return nil, fmt.Errorf("iterate expense item allocations: %w", err)
	}
	_ = allocRows.Close()

	if len(allocs) > 0 {
		memRows, err := exec.QueryContext(
			ctx,
			`SELECT m.allocation_id, m.member_id
			 FROM expense_item_allocation_members m
			 JOIN expense_item_allocations a ON a.id = m.allocation_id
			 WHERE a.expense_id = ?
			 ORDER BY m.allocation_id ASC, m.member_id ASC`,
			expenseID,
		)
		if err != nil {
			return nil, fmt.Errorf("load allocation members: %w", err)
		}
		for memRows.Next() {
			var allocID, memberID string
			if err := memRows.Scan(&allocID, &memberID); err != nil {
				_ = memRows.Close()
				return nil, fmt.Errorf("scan allocation member: %w", err)
			}
			if idx, ok := allocIdxByID[allocID]; ok {
				allocs[idx].MemberIDs = append(allocs[idx].MemberIDs, memberID)
			}
		}
		if err := memRows.Err(); err != nil {
			_ = memRows.Close()
			return nil, fmt.Errorf("iterate allocation members: %w", err)
		}
		_ = memRows.Close()

		for _, a := range allocs {
			if itemIdx, ok := itemIdxByID[a.ItemID]; ok {
				items[itemIdx].Allocations = append(items[itemIdx].Allocations, a)
			}
		}
	}

	return items, nil
}

func loadGroupMemberIDSetTx(ctx context.Context, exec queryExecutor, groupID string) (map[string]struct{}, error) {
	rows, err := exec.QueryContext(ctx, `SELECT id FROM group_members WHERE group_id = ?`, groupID)
	if err != nil {
		return nil, fmt.Errorf("load group member IDs: %w", err)
	}
	defer rows.Close()

	set := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan group member ID: %w", err)
		}
		set[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate group member IDs: %w", err)
	}
	return set, nil
}

// loadEligibleSplitMembersForExpenseTx returns full group members UNION any expense_only
// members who already hold a share grant or item allocation on this specific expense.
func loadEligibleSplitMembersForExpenseTx(ctx context.Context, exec queryExecutor, groupID, expenseID string) ([]string, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT id FROM group_members
		 WHERE group_id = ? AND (
			access_scope = 'group'
			OR id IN (SELECT member_id FROM expense_share_grants WHERE expense_id = ?)
			OR id IN (
				SELECT eiam.member_id
				FROM expense_item_allocation_members eiam
				JOIN expense_item_allocations eia ON eia.id = eiam.allocation_id
				WHERE eia.expense_id = ?
			)
		 )
		 ORDER BY id ASC`,
		groupID,
		expenseID,
		expenseID,
	)
	if err != nil {
		return nil, fmt.Errorf("load eligible split members: %w", err)
	}
	defer rows.Close()

	members := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan eligible split member: %w", err)
		}
		members = append(members, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate eligible split members: %w", err)
	}
	return members, nil
}

func validateAllocationMembers(memberIDs []string, memberSet map[string]struct{}) ([]string, error) {
	if len(memberIDs) == 0 {
		return nil, &split.ValidationError{
			Code:    split.ErrCodeNoParticipants,
			Message: "at least one member is required",
		}
	}
	seen := make(map[string]struct{}, len(memberIDs))
	sorted := make([]string, 0, len(memberIDs))
	for _, raw := range memberIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidParticipant,
				Message: "member_id must not be empty",
			}
		}
		if _, dup := seen[id]; dup {
			return nil, &split.ValidationError{
				Code:    split.ErrCodeDuplicateParticipant,
				Message: fmt.Sprintf("duplicate member_id %q", id),
				Details: map[string]any{"member_id": id},
			}
		}
		if _, ok := memberSet[id]; !ok {
			return nil, fmt.Errorf("%w: %s", ErrInvalidMember, id)
		}
		seen[id] = struct{}{}
		sorted = append(sorted, id)
	}
	sort.Strings(sorted)
	return sorted, nil
}

func containsString(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
