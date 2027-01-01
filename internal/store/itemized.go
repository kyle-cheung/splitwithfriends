package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

const (
	maxItemQuantity    = 999
	maxItemsPerExpense = 200
)

// Sentinel errors returned by itemized expense store operations.
var (
	ErrForbidden              = errors.New("forbidden")
	ErrInvalidInput           = errors.New("invalid input")
	ErrNotItemizedExpense     = errors.New("expense is not itemized")
	ErrExpenseItemNotFound    = errors.New("expense item not found")
	ErrInvalidMember          = errors.New("member does not belong to this group")
	ErrInvalidItemDescription = errors.New("item description must not be empty")
)

// ExpenseItemInput describes a line item to create on an itemized expense.
type ExpenseItemInput struct {
	Description    string
	Quantity       int // defaults to 1 when 0; must be >= 1
	UnitPriceMinor *int64
	AmountMinor    int64
	// Optional initial claims:
	// - UnitClaimants maps 1-indexed unit_index (1..Quantity) -> member IDs.
	// - MemberIDs (shorthand when UnitClaimants is nil) applies to all units 1..Quantity.
	UnitClaimants map[int][]string
	MemberIDs     []string
	Position      *int // AddExpenseItem only; nil appends the item.
}

// CreateItemizedExpenseInput carries validated parameters to create a live itemized expense.
type CreateItemizedExpenseInput struct {
	GroupID           string
	Title             string
	PaidCurrency      string
	SettleCurrency    string
	FXRateMicros      *int64
	FXSource          *domain.FXSource
	PaidAmountMinor   *int64
	SettleAmountMinor *int64
	PaidByMemberID    string
	ExpenseDate       string
	CreatedBy         string
	TaxMinor          int64
	TipMinor          int64
	FeeMinor          int64
	DiscountMinor     int64
	Items             []ExpenseItemInput
	ReceiptID         *string
}

// CreateReceiptFirstExpenseInput supports creating a live itemized expense (and optionally
// auto-creating a new group and durable share token) atomically in a single transaction.
type CreateReceiptFirstExpenseInput struct {
	GroupID            string
	GroupName          string
	GroupEmoji         string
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
	Items              []ExpenseItemInput
	ReceiptID          *string
	CreateShareToken   bool
}

// ReceiptFirstExpenseResult returns the created/target group, members, itemized detail,
// and optional durable share token produced by CreateReceiptFirstExpense.
type ReceiptFirstExpenseResult struct {
	Group      *domain.Group          `json:"group"`
	Members    []domain.GroupMember   `json:"members"`
	Detail     *ItemizedExpenseDetail `json:"detail"`
	ShareToken string                 `json:"share_token,omitempty"`
}

// ItemizedExpenseDetail bundles a live itemized expense with its line items, claims,
// eligible members, deterministic compilation summary, and receipt metadata.
type ItemizedExpenseDetail struct {
	Expense    *domain.Expense             `json:"expense"`
	Items      []domain.ExpenseItem        `json:"items"`
	Members    []domain.GroupMember        `json:"members"`
	Summary    split.ItemizedCompileResult `json:"summary"`
	HasReceipt bool                        `json:"has_receipt"`
	ReceiptID  *string                     `json:"receipt_id,omitempty"`
}

// UpdateItemizedExpenseInput updates metadata, extra charges, and/or replaces items on an itemized expense.
type UpdateItemizedExpenseInput struct {
	Title          *string
	ExpenseDate    *string
	PaidByMemberID *string
	TaxMinor       *int64
	TipMinor       *int64
	FeeMinor       *int64
	DiscountMinor  *int64
	Items          *[]ExpenseItemInput
	ReceiptID      *string
	ActorUserID    string
}

// UpdateExpenseItemInput updates mutable fields on a single line item.
type UpdateExpenseItemInput struct {
	Description    *string
	Quantity       *int
	UnitPriceMinor *int64
	ClearUnitPrice bool
	AmountMinor    *int64
	Position       *int
}

// SetItemClaimsInput updates claims on all units (UnitIndex == nil) or a specific unit (1..Quantity).
type SetItemClaimsInput struct {
	// UnitIndex nil means apply to ALL units 1..item.Quantity; non-nil (1..Quantity) applies to that single unit.
	UnitIndex *int
	// Mode A: toggle a single member on/off. When On is nil, toggles based on current state.
	MemberID string
	On       *bool
	// Mode B: replace the exact set of claimants (for Clear, + picker, or explicit subset).
	// Used when MemberID == "" and !All (MemberIDs may be empty slice to clear all claims on target unit(s)).
	MemberIDs []string
	// Mode C: when All is true, resolves all currently eligible active members for the expense
	// inside the write transaction so concurrently-joined guests are never wiped.
	All bool
}

// ItemClaimUpdate is one explicit toggle, replacement, or assign-all operation in a batch.
type ItemClaimUpdate struct {
	ItemID    string
	UnitIndex *int
	MemberID  *string
	On        *bool
	MemberIDs []string
	All       bool
}

// CreateItemizedExpense atomically creates a live itemized expense, inserts its items and
// optional initial claims, links an optional receipt, and immediately compiles expense_splits.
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

// CreateReceiptFirstExpense atomically creates a live itemized expense, optionally auto-creating
// a new group (with owner + placeholder members) when GroupID is empty, linking an optional
// receipt, and optionally generating a durable share token on the expense.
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
		groupEmoji, err := domain.ValidateGroupEmoji(in.GroupEmoji)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidEmoji, err)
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
			Emoji:               groupEmoji,
			DefaultCurrency:     defCur,
			AvailableCurrencies: availCurs,
			DefaultSplitType:    domain.SplitTypeEqual,
			InviteToken:         inviteToken,
			CreatedBy:           userID,
			CreatedAt:           now,
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO groups (
				id, name, emoji, default_currency, available_currencies,
				default_split_type, invite_token, created_by, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			group.ID,
			group.Name,
			group.Emoji,
			group.DefaultCurrency,
			string(availJSON),
			string(group.DefaultSplitType),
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
		GroupID:        group.ID,
		Title:          in.Title,
		PaidCurrency:   currency,
		SettleCurrency: currency,
		PaidByMemberID: paidByMemberID,
		ExpenseDate:    expDate,
		CreatedBy:      userID,
		TaxMinor:       in.TaxMinor,
		TipMinor:       in.TipMinor,
		FeeMinor:       in.FeeMinor,
		DiscountMinor:  in.DiscountMinor,
		Items:          in.Items,
		ReceiptID:      in.ReceiptID,
	})
	if err != nil {
		return nil, err
	}

	var shareToken string
	if in.CreateShareToken {
		shareToken, err = getOrCreateExpenseShareTokenTx(ctx, tx, detail.Expense.ID, false)
		if err != nil {
			return nil, err
		}
		detail.Expense.HasShareToken = true
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create receipt-first expense tx: %w", err)
	}

	return &ReceiptFirstExpenseResult{
		Group:      group,
		Members:    members,
		Detail:     detail,
		ShareToken: shareToken,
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

	memberSet, err := loadFullGroupMemberIDSetTx(ctx, tx, group.ID)
	if err != nil {
		return nil, err
	}
	if _, ok := memberSet[in.PaidByMemberID]; !ok {
		return nil, ErrInvalidMember
	}

	now := time.Now().UTC().Truncate(time.Second)
	expID := NewID("exp")
	builtItems, err := buildExpenseItemsFromInputs(expID, in.Items, memberSet, now)
	if err != nil {
		return nil, err
	}

	var targetSettleMinor int64
	if in.SettleAmountMinor != nil {
		if *in.SettleAmountMinor <= 0 {
			return nil, domain.ErrAmountNotPositive
		}
		if *in.SettleAmountMinor > domain.MaxAmountMinor {
			return nil, domain.ErrAmountOverflow
		}
		targetSettleMinor = *in.SettleAmountMinor
	}

	summary, err := compileItemsForExpense(in.PaidByMemberID, builtItems, in.TaxMinor, in.TipMinor, in.FeeMinor, in.DiscountMinor, targetSettleMinor)
	if err != nil {
		return nil, err
	}

	paidAmount := summary.TotalMinor
	if in.PaidAmountMinor != nil {
		if *in.PaidAmountMinor <= 0 {
			return nil, domain.ErrAmountNotPositive
		}
		if *in.PaidAmountMinor > domain.MaxAmountMinor {
			return nil, domain.ErrAmountOverflow
		}
		paidAmount = *in.PaidAmountMinor
	}
	settleAmount := summary.SettleTotalMinor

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
			subtotal_minor, tax_minor, tip_minor, fee_minor, discount_minor,
			expense_date, created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'itemized', 'selected_members', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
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
		summary.ItemsSubtotalMinor,
		in.TaxMinor,
		in.TipMinor,
		in.FeeMinor,
		in.DiscountMinor,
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

	exp, err := getExpenseWithExec(ctx, tx, expID, false)
	if err != nil {
		return nil, err
	}
	if err := recompileItemizedSplitsTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}

	detail, err := getItemizedExpenseDetailWithExec(ctx, tx, expID)
	if err != nil {
		return nil, err
	}

	memberNames, err := loadMemberNameMapTx(ctx, tx, group.ID)
	if err != nil {
		return nil, err
	}
	actor := auditActorForMutation(ctx, in.CreatedBy)
	if err := insertAuditEventTx(
		ctx,
		tx,
		group.ID,
		expID,
		actor,
		domain.AuditActionCreated,
		buildCreatedAuditChanges(detail.Expense, memberNames),
		detail.Expense.CreatedAt,
	); err != nil {
		return nil, err
	}

	return detail, nil
}

// GetItemizedExpenseDetail loads a live itemized expense with its items, claims,
// eligible members, deterministic summary breakdown, and receipt metadata inside a
// consistent read-only transaction snapshot.
func (s *Store) GetItemizedExpenseDetail(ctx context.Context, expenseID string) (*ItemizedExpenseDetail, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin read itemized expense detail tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	return getItemizedExpenseDetailWithExec(ctx, tx, expenseID)
}

func getItemizedExpenseDetailWithExec(ctx context.Context, exec queryExecutor, expenseID string) (*ItemizedExpenseDetail, error) {
	exp, err := getExpenseWithExec(ctx, exec, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}

	items, err := loadExpenseItemsWithClaims(ctx, exec, expenseID)
	if err != nil {
		return nil, err
	}

	members, err := loadEligibleMembersForExpenseWithExec(ctx, exec, exp.GroupID, exp.ID)
	if err != nil {
		return nil, err
	}

	var settleOverride int64
	if isFXExpense(exp) {
		settleOverride = exp.SettleAmountMinor
	}
	summary, err := compileItemsForExpense(exp.PaidByMemberID, items, exp.TaxMinor, exp.TipMinor, exp.FeeMinor, exp.DiscountMinor, settleOverride)
	if err != nil {
		return nil, err
	}

	summary.Splits = exp.Splits // the stored shares, which carry paid_minor

	hasReceipt := exp.ReceiptID != nil && strings.TrimSpace(*exp.ReceiptID) != ""
	return &ItemizedExpenseDetail{
		Expense:    exp,
		Items:      items,
		Members:    members,
		Summary:    summary,
		HasReceipt: hasReceipt,
		ReceiptID:  exp.ReceiptID,
	}, nil
}

// UpdateItemizedExpense updates title, date, payer, extra charges, optional items replacement,
// and/or receipt link on an itemized expense, and recompiles live splits atomically.
func (s *Store) UpdateItemizedExpense(ctx context.Context, expenseID string, in UpdateItemizedExpenseInput) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin update itemized expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}
	origExp := *exp

	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		if trimmed == "" {
			return nil, ErrInvalidInput
		}
		exp.Title = trimmed
	}
	if in.ExpenseDate != nil {
		trimmed := strings.TrimSpace(*in.ExpenseDate)
		if trimmed == "" {
			return nil, ErrInvalidInput
		}
		exp.ExpenseDate = trimmed
	}
	if in.PaidByMemberID != nil {
		newPayer := strings.TrimSpace(*in.PaidByMemberID)
		if newPayer != exp.PaidByMemberID {
			eligibleSet, err := loadActiveEligibleMemberIDSetForExpenseTx(ctx, tx, exp.GroupID, exp.ID)
			if err != nil {
				return nil, err
			}
			if _, ok := eligibleSet[newPayer]; !ok {
				return nil, ErrInvalidMember
			}
			exp.PaidByMemberID = newPayer
		}
	}
	if in.TaxMinor != nil {
		exp.TaxMinor = *in.TaxMinor
	}
	if in.TipMinor != nil {
		exp.TipMinor = *in.TipMinor
	}
	if in.FeeMinor != nil {
		exp.FeeMinor = *in.FeeMinor
	}
	if in.DiscountMinor != nil {
		exp.DiscountMinor = *in.DiscountMinor
	}

	now := time.Now().UTC().Truncate(time.Second)

	if in.Items != nil {
		eligibleSet, err := loadActiveEligibleMemberIDSetForExpenseTx(ctx, tx, exp.GroupID, exp.ID)
		if err != nil {
			return nil, err
		}
		builtItems, err := buildExpenseItemsFromInputs(exp.ID, *in.Items, eligibleSet, now)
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

	if in.ReceiptID != nil && strings.TrimSpace(*in.ReceiptID) != "" {
		if err := attachReceiptToExpenseTx(ctx, tx, *in.ReceiptID, exp.ID, exp.GroupID, in.ActorUserID); err != nil {
			return nil, err
		}
	}

	detail, err := applyItemizedChangeTx(ctx, tx, &origExp, exp, in.ActorUserID, now)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit update itemized expense tx: %w", err)
	}
	return detail, nil
}

// AddExpenseItem adds a new line item (with optional initial claims) to a live itemized
// expense and recompiles expense_splits in the same transaction.
func (s *Store) AddExpenseItem(ctx context.Context, expenseID string, in ExpenseItemInput) (*domain.ExpenseItem, *ItemizedExpenseDetail, error) {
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

	eligibleSet, err := loadActiveEligibleMemberIDSetForExpenseTx(ctx, tx, exp.GroupID, exp.ID)
	if err != nil {
		return nil, nil, err
	}

	var itemCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM expense_items WHERE expense_id = ?`, exp.ID).Scan(&itemCount); err != nil {
		return nil, nil, fmt.Errorf("count expense items: %w", err)
	}
	if itemCount >= maxItemsPerExpense {
		return nil, nil, &split.ValidationError{
			Code:    split.ErrCodeInvalidItem,
			Message: fmt.Sprintf("an expense may have at most %d line items", maxItemsPerExpense),
			Details: map[string]any{"count": itemCount + 1, "max_items": maxItemsPerExpense},
		}
	}

	var position int
	if in.Position != nil {
		position = *in.Position
	} else if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position) + 1, 0) FROM expense_items WHERE expense_id = ?`, exp.ID).Scan(&position); err != nil {
		return nil, nil, fmt.Errorf("query next item position: %w", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	built, err := buildExpenseItemsFromInputs(exp.ID, []ExpenseItemInput{in}, eligibleSet, now)
	if err != nil {
		return nil, nil, err
	}
	built[0].Position = position

	if err := insertExpenseItemsTx(ctx, tx, built); err != nil {
		return nil, nil, err
	}

	detail, err := applyItemizedChangeTx(ctx, tx, exp, exp, "", now)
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
// If quantity shrinks, claims on unit_index > newQuantity are deleted before recompiling live splits.
func (s *Store) UpdateExpenseItem(ctx context.Context, expenseID, itemID string, in UpdateExpenseItemInput) (*domain.ExpenseItem, *ItemizedExpenseDetail, error) {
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
		desc          string
		qty           int
		unitPriceNull sql.NullInt64
		amountMinor   int64
		position      int
	)
	err = tx.QueryRowContext(
		ctx,
		`SELECT description, quantity, unit_price_minor, amount_minor, position
		 FROM expense_items
		 WHERE id = ? AND expense_id = ?`,
		itemID,
		exp.ID,
	).Scan(&desc, &qty, &unitPriceNull, &amountMinor, &position)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrExpenseItemNotFound
		}
		return nil, nil, fmt.Errorf("load expense item: %w", err)
	}

	oldQty := qty
	if in.Description != nil {
		trimmed := strings.TrimSpace(*in.Description)
		if trimmed == "" {
			return nil, nil, ErrInvalidItemDescription
		}
		desc = trimmed
	}
	if in.Quantity != nil {
		if *in.Quantity < 1 || *in.Quantity > maxItemQuantity {
			return nil, nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidQuantity,
				Message: fmt.Sprintf("quantity must be between 1 and %d", maxItemQuantity),
				Details: map[string]any{"quantity": *in.Quantity, "max_quantity": maxItemQuantity},
			}
		}
		qty = *in.Quantity
	}
	if in.ClearUnitPrice {
		unitPriceNull = sql.NullInt64{}
	} else if in.UnitPriceMinor != nil {
		if *in.UnitPriceMinor < 0 {
			return nil, nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidAmount,
				Message: "unit_price_minor must not be negative",
				Details: map[string]any{"unit_price_minor": *in.UnitPriceMinor},
			}
		}
		unitPriceNull = sql.NullInt64{Int64: *in.UnitPriceMinor, Valid: true}
	}
	if in.AmountMinor != nil {
		if *in.AmountMinor < 0 {
			return nil, nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidAmount,
				Message: "amount_minor must not be negative",
				Details: map[string]any{"amount_minor": *in.AmountMinor},
			}
		}
		amountMinor = *in.AmountMinor
	}
	if in.Position != nil {
		position = *in.Position
	}

	now := time.Now().UTC().Truncate(time.Second)
	var unitPriceVal any
	if unitPriceNull.Valid {
		unitPriceVal = unitPriceNull.Int64
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expense_items
		 SET description = ?, quantity = ?, unit_price_minor = ?, amount_minor = ?, position = ?, updated_at = ?
		 WHERE id = ? AND expense_id = ?`,
		desc,
		qty,
		unitPriceVal,
		amountMinor,
		position,
		formatStoreTime(now),
		itemID,
		exp.ID,
	); err != nil {
		return nil, nil, fmt.Errorf("update expense item: %w", err)
	}

	if qty < oldQty {
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM expense_item_claims WHERE item_id = ? AND unit_index > ?`,
			itemID,
			qty,
		); err != nil {
			return nil, nil, fmt.Errorf("prune excess unit claims: %w", err)
		}
	}

	detail, err := applyItemizedChangeTx(ctx, tx, exp, exp, "", now)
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

// DeleteExpenseItem removes a line item and its claims, then recompiles live splits.
// Rejects cleanly if removing the item leaves 0 items or total <= 0.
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
	detail, err := applyItemizedChangeTx(ctx, tx, exp, exp, "", now)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit delete expense item tx: %w", err)
	}
	return detail, nil
}

// SetItemClaims toggles a single member or replaces the claimant set on one unit
// (UnitIndex != nil) or all units (UnitIndex == nil) of an itemized expense line item,
// then immediately recompiles live splits inside the same transaction.
//
// viewer is the seat the caller's access check returned. It is checked again inside the write
// transaction, so a seat released or rescoped after that check cannot still claim. A viewer
// without full group access may only toggle their own member.
func (s *Store) SetItemClaims(ctx context.Context, expenseID, itemID string, viewer *domain.GroupMember, in SetItemClaimsInput) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin set item claims tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	canAssignOthers, err := recheckClaimViewerTx(ctx, tx, exp, viewer)
	if err != nil {
		return nil, err
	}
	if !canAssignOthers && (in.All || in.MemberIDs != nil || strings.TrimSpace(in.MemberID) != viewer.ID) {
		return nil, ErrForbidden
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}
	activeEligibleSet, err := loadActiveEligibleMemberIDSetForExpenseTx(ctx, tx, exp.GroupID, exp.ID)
	if err != nil {
		return nil, err
	}
	if err := setItemClaimsTx(ctx, tx, exp, itemID, in, activeEligibleSet); err != nil {
		return nil, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	detail, err := applyItemizedChangeTx(ctx, tx, exp, exp, "", now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit set item claims tx: %w", err)
	}
	return detail, nil
}

// SetExpenseClaims applies the ordered batch, recompiles splits, and records a single audit event.
func (s *Store) SetExpenseClaims(ctx context.Context, expenseID string, viewer *domain.GroupMember, updates []ItemClaimUpdate) (*ItemizedExpenseDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin set expense claims tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	canAssignOthers, err := recheckClaimViewerTx(ctx, tx, exp, viewer)
	if err != nil {
		return nil, err
	}
	if exp.SplitType != domain.SplitTypeItemized {
		return nil, ErrNotItemizedExpense
	}
	if len(updates) == 0 {
		return nil, fmt.Errorf("%w: items must contain at least one change", ErrInvalidInput)
	}

	beforeItems, err := loadExpenseItemsWithClaims(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}
	activeEligibleSet, err := loadActiveEligibleMemberIDSetForExpenseTx(ctx, tx, exp.GroupID, exp.ID)
	if err != nil {
		return nil, err
	}
	for _, update := range updates {
		itemID := strings.TrimSpace(update.ItemID)
		if itemID == "" {
			return nil, fmt.Errorf("%w: item_id is required", ErrInvalidInput)
		}
		var memberID string
		if update.MemberID != nil {
			memberID = strings.TrimSpace(*update.MemberID)
		}
		if !canAssignOthers && (update.All || (memberID != "" && memberID != viewer.ID) ||
			slices.ContainsFunc(update.MemberIDs, func(id string) bool { return strings.TrimSpace(id) != viewer.ID })) {
			return nil, ErrForbidden
		}
		in := SetItemClaimsInput{UnitIndex: update.UnitIndex, MemberIDs: update.MemberIDs, All: update.All}
		switch {
		case update.MemberID != nil || update.On != nil:
			if memberID == "" || update.On == nil || update.All || update.MemberIDs != nil {
				return nil, fmt.Errorf("%w: specify member_id and on by themselves for a single-member claim", ErrInvalidInput)
			}
			in.MemberID, in.On = memberID, update.On
		case update.All == (update.MemberIDs != nil):
			return nil, fmt.Errorf("%w: specify member_id and on, member_ids, or all: true for each item", ErrInvalidInput)
		case !canAssignOthers:
			on := len(update.MemberIDs) > 0
			in.MemberID, in.On, in.MemberIDs = viewer.ID, &on, nil
		}
		if err := setItemClaimsTx(ctx, tx, exp, itemID, in, activeEligibleSet); err != nil {
			return nil, err
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	if err := recompileItemizedSplitsTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}
	detail, err := getItemizedExpenseDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}
	actor := auditActorForMutation(ctx, *viewer.UserID)
	claims := diffItemClaims(beforeItems, detail.Items)
	if err := auditExpenseUpdateTx(ctx, tx, exp, exp.Splits, detail.Expense, actor, domain.AuditActionUpdated, now, claims); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit set expense claims tx: %w", err)
	}
	return detail, nil
}

// recheckClaimViewerTx confirms, inside the write transaction, that viewer still holds the same
// seat with the same scope on exp. The caller's earlier access check may have read an older
// snapshot (from the reader pool) before a concurrent ReleaseSeat or rescope committed.
// It reports whether the viewer is a full group member and so may assign claims to others.
func recheckClaimViewerTx(ctx context.Context, tx *sql.Tx, exp *domain.Expense, viewer *domain.GroupMember) (bool, error) {
	if viewer == nil || viewer.UserID == nil {
		return false, ErrForbidden
	}
	current, canAssignOthers, err := canUserAccessExpenseWithExec(ctx, tx, exp.ID, exp.GroupID, *viewer.UserID)
	if err != nil {
		return false, err
	}
	if current.ID != viewer.ID || current.AccessScope != viewer.AccessScope {
		return false, ErrForbidden
	}
	return canAssignOthers, nil
}

// Claim updates leave the item list and its ordering intact.
func diffItemClaims(before, after []domain.ExpenseItem) []auditItemClaimsDiff {
	var changes []auditItemClaimsDiff
	for i, item := range after {
		if slices.Equal(before[i].Claims, item.Claims) {
			continue
		}
		from := split.BuildUnitClaimants(before[i].Claims)
		if from == nil {
			from = map[int][]string{}
		}
		to := split.BuildUnitClaimants(item.Claims)
		if to == nil {
			to = map[int][]string{}
		}
		changes = append(changes, auditItemClaimsDiff{
			ItemID: item.ID, Description: item.Description, Before: from, After: to,
		})
	}
	return changes
}

func setItemClaimsTx(ctx context.Context, tx *sql.Tx, exp *domain.Expense, itemID string, in SetItemClaimsInput, activeEligibleSet map[string]struct{}) error {
	var qty int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT quantity FROM expense_items WHERE id = ? AND expense_id = ?`,
		itemID,
		exp.ID,
	).Scan(&qty); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrExpenseItemNotFound
		}
		return fmt.Errorf("load item quantity: %w", err)
	}
	if qty < 1 || qty > maxItemQuantity {
		return &split.ValidationError{
			Code:    split.ErrCodeInvalidQuantity,
			Message: fmt.Sprintf("quantity must be between 1 and %d", maxItemQuantity),
			Details: map[string]any{"quantity": qty, "max_quantity": maxItemQuantity},
		}
	}

	var targetUnits []int
	if in.UnitIndex != nil {
		u := *in.UnitIndex
		if u < 1 || u > qty {
			return &split.ValidationError{
				Code:    split.ErrCodeInvalidUnitIndex,
				Message: fmt.Sprintf("unit_index %d out of range 1..%d", u, qty),
				Details: map[string]any{"unit_index": u, "quantity": qty},
			}
		}
		targetUnits = []int{u}
	} else {
		targetUnits = make([]int, qty)
		for i := 0; i < qty; i++ {
			targetUnits[i] = i + 1
		}
	}

	memberID := strings.TrimSpace(in.MemberID)
	if memberID != "" {
		if in.All {
			return ErrInvalidInput
		}
		// Mode A: toggle a single member on/off.
		turnOn := true
		if in.On != nil {
			turnOn = *in.On
		} else {
			// Smart toggle: if member is already claimed on all target units, turn off; else turn on.
			var claimedCount int
			if in.UnitIndex != nil {
				if err := tx.QueryRowContext(
					ctx,
					`SELECT COUNT(1) FROM expense_item_claims WHERE item_id = ? AND unit_index = ? AND member_id = ?`,
					itemID,
					*in.UnitIndex,
					memberID,
				).Scan(&claimedCount); err != nil {
					return fmt.Errorf("check existing unit claim: %w", err)
				}
				turnOn = claimedCount == 0
			} else {
				if err := tx.QueryRowContext(
					ctx,
					`SELECT COUNT(1) FROM expense_item_claims WHERE item_id = ? AND member_id = ?`,
					itemID,
					memberID,
				).Scan(&claimedCount); err != nil {
					return fmt.Errorf("check existing item claims: %w", err)
				}
				turnOn = claimedCount < qty
			}
		}

		if turnOn {
			if _, ok := activeEligibleSet[memberID]; !ok {
				return ErrInvalidMember
			}
			for _, u := range targetUnits {
				if _, err := tx.ExecContext(
					ctx,
					`INSERT OR IGNORE INTO expense_item_claims (item_id, unit_index, member_id) VALUES (?, ?, ?)`,
					itemID,
					u,
					memberID,
				); err != nil {
					return fmt.Errorf("insert item claim: %w", err)
				}
			}
		} else {
			eligibleSet, err := loadEligibleMemberIDSetForExpenseTx(ctx, tx, exp.GroupID, exp.ID)
			if err != nil {
				return err
			}
			if _, ok := eligibleSet[memberID]; !ok {
				return ErrInvalidMember
			}
			for _, u := range targetUnits {
				if _, err := tx.ExecContext(
					ctx,
					`DELETE FROM expense_item_claims WHERE item_id = ? AND unit_index = ? AND member_id = ?`,
					itemID,
					u,
					memberID,
				); err != nil {
					return fmt.Errorf("delete item claim: %w", err)
				}
			}
		}
		return nil
	}

	// Replace the target claims with either the specified set or all active eligible members.
	var memberIDs []string
	if in.All {
		memberIDs = make([]string, 0, len(activeEligibleSet))
		for id := range activeEligibleSet {
			memberIDs = append(memberIDs, id)
		}
		sort.Strings(memberIDs)
	} else {
		uniqueMembers, err := validateClaimMemberIDs(in.MemberIDs, activeEligibleSet)
		if err != nil {
			return err
		}
		memberIDs = uniqueMembers
	}
	for _, u := range targetUnits {
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM expense_item_claims WHERE item_id = ? AND unit_index = ?`,
			itemID,
			u,
		); err != nil {
			return fmt.Errorf("clear unit claims: %w", err)
		}
		for _, id := range memberIDs {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO expense_item_claims (item_id, unit_index, member_id) VALUES (?, ?, ?)`,
				itemID,
				u,
				id,
			); err != nil {
				return fmt.Errorf("insert replacement unit claim: %w", err)
			}
		}
	}

	return nil
}

// applyItemizedChangeTx recompiles live splits after exp or its items changed, records how the
// result differs from before, and returns the refreshed detail.
func applyItemizedChangeTx(ctx context.Context, tx *sql.Tx, before, exp *domain.Expense, actorUserID string, now time.Time) (*ItemizedExpenseDetail, error) {
	if err := recompileItemizedSplitsTx(ctx, tx, exp, now); err != nil {
		return nil, err
	}
	detail, err := getItemizedExpenseDetailWithExec(ctx, tx, exp.ID)
	if err != nil {
		return nil, err
	}
	actor := auditActorForMutation(ctx, actorUserID)
	if err := auditExpenseUpdateTx(ctx, tx, before, before.Splits, detail.Expense, actor, domain.AuditActionUpdated, now, nil); err != nil {
		return nil, err
	}
	return detail, nil
}

// recompileItemizedSplitsTx reloads items & claims, runs split.CompileItemized,
// replaces expense_splits, and updates
// expense totals inside tx.
func recompileItemizedSplitsTx(ctx context.Context, tx *sql.Tx, exp *domain.Expense, now time.Time) error {
	items, err := loadExpenseItemsWithClaims(ctx, tx, exp.ID)
	if err != nil {
		return err
	}

	var settleOverride int64
	if isFXExpense(exp) {
		settleOverride = exp.SettleAmountMinor
		if newPaidMinor, ok := computeItemsPaidTotalBig(items, exp.TaxMinor, exp.TipMinor, exp.FeeMinor, exp.DiscountMinor); ok && newPaidMinor != exp.PaidAmountMinor {
			if exp.FXRateMicros != nil && *exp.FXRateMicros > 0 {
				settleOverride, err = convertMinorByFXMicrosBig(newPaidMinor, exp.PaidCurrency, exp.SettleCurrency, *exp.FXRateMicros)
				if err != nil {
					return err
				}
			} else if exp.PaidAmountMinor > 0 && exp.SettleAmountMinor > 0 {
				settleOverride, err = scaleMinorProportionallyBig(newPaidMinor, exp.SettleAmountMinor, exp.PaidAmountMinor)
				if err != nil {
					return err
				}
			}
		}
		if settleOverride > domain.MaxAmountMinor {
			return domain.ErrAmountOverflow
		}
	}

	summary, err := compileItemsForExpense(exp.PaidByMemberID, items, exp.TaxMinor, exp.TipMinor, exp.FeeMinor, exp.DiscountMinor, settleOverride)
	if err != nil {
		return err
	}

	if err := replaceExpenseSplitsTx(ctx, tx, exp.ID, summary.Splits); err != nil {
		return err
	}

	paidAmount := summary.TotalMinor
	settleAmount := summary.SettleTotalMinor

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expenses
		 SET title = ?,
		     expense_date = ?,
		     paid_by_member_id = ?,
		     subtotal_minor = ?,
		     tax_minor = ?,
		     tip_minor = ?,
		     fee_minor = ?,
		     discount_minor = ?,
		     paid_amount_minor = ?,
		     settle_amount_minor = ?,
		     updated_at = ?
		 WHERE id = ? AND deleted_at IS NULL`,
		exp.Title,
		exp.ExpenseDate,
		exp.PaidByMemberID,
		summary.ItemsSubtotalMinor,
		exp.TaxMinor,
		exp.TipMinor,
		exp.FeeMinor,
		exp.DiscountMinor,
		paidAmount,
		settleAmount,
		formatStoreTime(now),
		exp.ID,
	); err != nil {
		return fmt.Errorf("update itemized expense totals: %w", err)
	}

	return nil
}

func compileItemsForExpense(
	paidByMemberID string,
	items []domain.ExpenseItem,
	taxMinor, tipMinor, feeMinor, discountMinor, settleAmountMinor int64,
) (split.ItemizedCompileResult, error) {
	inputs := make([]split.ItemizedItemInput, len(items))
	for i, it := range items {
		inputs[i] = split.ItemizedItemInput{
			ID:            it.ID,
			Quantity:      it.Quantity,
			AmountMinor:   it.AmountMinor,
			UnitClaimants: split.BuildUnitClaimants(it.Claims),
		}
	}
	return split.CompileItemized(split.ItemizedCompileInput{
		PaidByMemberID:    paidByMemberID,
		Items:             inputs,
		TaxMinor:          taxMinor,
		TipMinor:          tipMinor,
		FeeMinor:          feeMinor,
		DiscountMinor:     discountMinor,
		SettleAmountMinor: settleAmountMinor,
	})
}

func isFXExpense(exp *domain.Expense) bool {
	if exp == nil {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(exp.PaidCurrency), strings.TrimSpace(exp.SettleCurrency))
}

func computeItemsPaidTotalBig(items []domain.ExpenseItem, taxMinor, tipMinor, feeMinor, discountMinor int64) (int64, bool) {
	if len(items) == 0 || taxMinor < 0 || tipMinor < 0 || feeMinor < 0 || discountMinor < 0 {
		return 0, false
	}
	total := big.NewInt(0)
	for _, it := range items {
		if it.AmountMinor < 0 {
			return 0, false
		}
		total.Add(total, big.NewInt(it.AmountMinor))
	}
	total.Add(total, big.NewInt(taxMinor))
	total.Add(total, big.NewInt(tipMinor))
	total.Add(total, big.NewInt(feeMinor))
	total.Sub(total, big.NewInt(discountMinor))
	if !total.IsInt64() {
		return 0, false
	}
	v := total.Int64()
	if v <= 0 || v > domain.MaxAmountMinor {
		return 0, false
	}
	return v, true
}

func convertMinorByFXMicrosBig(paidMinor int64, paidCurrency, settleCurrency string, fxRateMicros int64) (int64, error) {
	if paidMinor <= 0 || fxRateMicros <= 0 {
		return 0, domain.ErrAmountNotPositive
	}
	paidInfo, ok1 := domain.LookupCurrency(paidCurrency)
	settleInfo, ok2 := domain.LookupCurrency(settleCurrency)
	if !ok1 || !ok2 {
		return 0, domain.ErrUnsupportedCurrency
	}

	num := new(big.Int).Mul(big.NewInt(paidMinor), big.NewInt(fxRateMicros))
	den := big.NewInt(1_000_000)

	scaleDiff := settleInfo.Decimals - paidInfo.Decimals
	if scaleDiff > 0 {
		num.Mul(num, pow10Big(scaleDiff))
	} else if scaleDiff < 0 {
		den.Mul(den, pow10Big(-scaleDiff))
	}
	return divRoundHalfUpMinOneBig(num, den)
}

func scaleMinorProportionallyBig(newPaidMinor, oldSettleMinor, oldPaidMinor int64) (int64, error) {
	if newPaidMinor <= 0 || oldSettleMinor <= 0 || oldPaidMinor <= 0 {
		return 0, domain.ErrAmountNotPositive
	}
	num := new(big.Int).Mul(big.NewInt(newPaidMinor), big.NewInt(oldSettleMinor))
	den := big.NewInt(oldPaidMinor)
	return divRoundHalfUpMinOneBig(num, den)
}

func divRoundHalfUpMinOneBig(num, den *big.Int) (int64, error) {
	q, r := new(big.Int).QuoRem(num, den, new(big.Int))
	if new(big.Int).Lsh(r, 1).Cmp(den) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, domain.ErrAmountOverflow
	}
	res := q.Int64()
	if res > domain.MaxAmountMinor {
		return 0, domain.ErrAmountOverflow
	}
	if res < 1 {
		res = 1
	}
	return res, nil
}

func pow10Big(exp int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exp)), nil)
}

func buildExpenseItemsFromInputs(
	expenseID string,
	inputs []ExpenseItemInput,
	eligibleMembers map[string]struct{},
	now time.Time,
) ([]domain.ExpenseItem, error) {
	if len(inputs) == 0 {
		return nil, &split.ValidationError{
			Code:    split.ErrCodeNoItems,
			Message: "at least one line item is required",
		}
	}
	if len(inputs) > maxItemsPerExpense {
		return nil, &split.ValidationError{
			Code:    split.ErrCodeInvalidItem,
			Message: fmt.Sprintf("an expense may have at most %d line items", maxItemsPerExpense),
			Details: map[string]any{"count": len(inputs), "max_items": maxItemsPerExpense},
		}
	}

	items := make([]domain.ExpenseItem, len(inputs))
	for i, in := range inputs {
		desc := strings.TrimSpace(in.Description)
		if desc == "" {
			return nil, ErrInvalidItemDescription
		}
		qty := in.Quantity
		if qty == 0 {
			qty = 1
		}
		if qty < 1 || qty > maxItemQuantity {
			return nil, &split.ValidationError{
				Code:    split.ErrCodeInvalidQuantity,
				Message: fmt.Sprintf("quantity must be between 1 and %d", maxItemQuantity),
				Details: map[string]any{"quantity": qty, "max_quantity": maxItemQuantity},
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

		claims := make([]domain.ExpenseItemClaim, 0)
		if len(in.UnitClaimants) > 0 {
			units := make([]int, 0, len(in.UnitClaimants))
			for u := range in.UnitClaimants {
				if u < 1 || u > qty {
					return nil, &split.ValidationError{
						Code:    split.ErrCodeInvalidUnitIndex,
						Message: fmt.Sprintf("unit_index %d out of range 1..%d", u, qty),
						Details: map[string]any{"unit_index": u, "quantity": qty},
					}
				}
				units = append(units, u)
			}
			sort.Ints(units)
			for _, u := range units {
				validMembers, err := validateClaimMemberIDs(in.UnitClaimants[u], eligibleMembers)
				if err != nil {
					return nil, err
				}
				for _, mID := range validMembers {
					claims = append(claims, domain.ExpenseItemClaim{
						ItemID:    itemID,
						UnitIndex: u,
						MemberID:  mID,
					})
				}
			}
		} else if len(in.MemberIDs) > 0 {
			validMembers, err := validateClaimMemberIDs(in.MemberIDs, eligibleMembers)
			if err != nil {
				return nil, err
			}
			for u := 1; u <= qty; u++ {
				for _, mID := range validMembers {
					claims = append(claims, domain.ExpenseItemClaim{
						ItemID:    itemID,
						UnitIndex: u,
						MemberID:  mID,
					})
				}
			}
		}

		items[i] = domain.ExpenseItem{
			ID:             itemID,
			ExpenseID:      expenseID,
			Position:       i,
			Description:    desc,
			Quantity:       qty,
			UnitPriceMinor: unitPriceCopy,
			AmountMinor:    in.AmountMinor,
			CreatedAt:      now,
			UpdatedAt:      now,
			Claims:         claims,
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
				id, expense_id, position, description, quantity,
				unit_price_minor, amount_minor, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			it.ID,
			it.ExpenseID,
			it.Position,
			it.Description,
			it.Quantity,
			unitPriceVal,
			it.AmountMinor,
			formatStoreTime(it.CreatedAt),
			formatStoreTime(it.UpdatedAt),
		); err != nil {
			return fmt.Errorf("insert expense item: %w", err)
		}

		for _, c := range it.Claims {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT OR IGNORE INTO expense_item_claims (item_id, unit_index, member_id) VALUES (?, ?, ?)`,
				it.ID,
				c.UnitIndex,
				c.MemberID,
			); err != nil {
				return fmt.Errorf("insert expense item claim: %w", err)
			}
		}
	}
	return nil
}

func loadExpenseItemsWithClaims(ctx context.Context, exec queryExecutor, expenseID string) ([]domain.ExpenseItem, error) {
	itemRows, err := exec.QueryContext(
		ctx,
		`SELECT id, expense_id, position, description, quantity, unit_price_minor, amount_minor, created_at, updated_at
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
			&it.Quantity,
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
		it.Claims = []domain.ExpenseItemClaim{}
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

	claimRows, err := exec.QueryContext(
		ctx,
		`SELECT c.item_id, c.unit_index, c.member_id
		 FROM expense_item_claims c
		 JOIN expense_items i ON i.id = c.item_id
		 WHERE i.expense_id = ?
		 ORDER BY c.item_id ASC, c.unit_index ASC, c.member_id ASC`,
		expenseID,
	)
	if err != nil {
		return nil, fmt.Errorf("load expense item claims: %w", err)
	}
	for claimRows.Next() {
		var c domain.ExpenseItemClaim
		if err := claimRows.Scan(&c.ItemID, &c.UnitIndex, &c.MemberID); err != nil {
			_ = claimRows.Close()
			return nil, fmt.Errorf("scan expense item claim: %w", err)
		}
		if idx, ok := itemIdxByID[c.ItemID]; ok {
			items[idx].Claims = append(items[idx].Claims, c)
		}
	}
	if err := claimRows.Err(); err != nil {
		_ = claimRows.Close()
		return nil, fmt.Errorf("iterate expense item claims: %w", err)
	}
	_ = claimRows.Close()

	return items, nil
}

func loadFullGroupMemberIDSetTx(ctx context.Context, exec queryExecutor, groupID string) (map[string]struct{}, error) {
	rows, err := exec.QueryContext(ctx, `SELECT id FROM group_members WHERE group_id = ? AND access_scope = 'group'`, groupID)
	if err != nil {
		return nil, fmt.Errorf("load full group member IDs: %w", err)
	}
	defer rows.Close()

	set := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan full group member ID: %w", err)
		}
		set[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate full group member IDs: %w", err)
	}
	return set, nil
}

// loadActiveEligibleMembersForExpenseWithExec returns all full group members plus any
// expense_only members holding an active expense_share_grants row for expenseID.
func loadActiveEligibleMembersForExpenseWithExec(ctx context.Context, exec queryExecutor, groupID, expenseID string) ([]domain.GroupMember, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT gm.id, gm.group_id, gm.user_id, gm.display_name, gm.role, gm.access_scope,
		        COALESCE(u.payment_method, ''), COALESCE(u.payment_handle, ''),
		        gm.joined_at, gm.claimed_at
		 FROM group_members gm
		 LEFT JOIN users u ON u.id = gm.user_id
		 WHERE gm.group_id = ?
		   AND (
		       gm.access_scope = 'group'
		       OR gm.id IN (SELECT member_id FROM expense_share_grants WHERE expense_id = ?)
		   )
		 ORDER BY gm.joined_at ASC, gm.id ASC`,
		groupID,
		expenseID,
	)
	if err != nil {
		return nil, fmt.Errorf("load active eligible expense members: %w", err)
	}
	defer rows.Close()

	members := make([]domain.GroupMember, 0)
	for rows.Next() {
		var (
			m           domain.GroupMember
			userID      sql.NullString
			roleRaw     string
			scopeRaw    string
			joinedAtRaw any
			claimedRaw  any
		)
		if err := rows.Scan(
			&m.ID,
			&m.GroupID,
			&userID,
			&m.DisplayName,
			&roleRaw,
			&scopeRaw,
			&m.PaymentMethod,
			&m.PaymentHandle,
			&joinedAtRaw,
			&claimedRaw,
		); err != nil {
			return nil, fmt.Errorf("scan active eligible expense member: %w", err)
		}
		if userID.Valid {
			v := userID.String
			m.UserID = &v
		}
		m.Role = domain.MemberRole(roleRaw)
		m.AccessScope = domain.MemberAccessScope(scopeRaw)
		m.JoinedAt, err = parseStoreTime(joinedAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse active eligible member joined_at: %w", err)
		}
		m.ClaimedAt, err = parseNullableStoreTime(claimedRaw)
		if err != nil {
			return nil, fmt.Errorf("parse active eligible member claimed_at: %w", err)
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active eligible expense members: %w", err)
	}
	return members, nil
}

func loadActiveEligibleMemberIDSetForExpenseTx(ctx context.Context, exec queryExecutor, groupID, expenseID string) (map[string]struct{}, error) {
	members, err := loadActiveEligibleMembersForExpenseWithExec(ctx, exec, groupID, expenseID)
	if err != nil {
		return nil, err
	}
	set := make(map[string]struct{}, len(members))
	for _, m := range members {
		set[m.ID] = struct{}{}
	}
	return set, nil
}

// loadEligibleMembersForExpenseWithExec returns all full group members plus any expense_only
// members granted access to (or participating in) expenseID, ordered cleanly by joined_at ASC, id ASC.
func loadEligibleMembersForExpenseWithExec(ctx context.Context, exec queryExecutor, groupID, expenseID string) ([]domain.GroupMember, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT gm.id, gm.group_id, gm.user_id, gm.display_name, gm.role, gm.access_scope,
		        COALESCE(u.payment_method, ''), COALESCE(u.payment_handle, ''),
		        gm.joined_at, gm.claimed_at
		 FROM group_members gm
		 LEFT JOIN users u ON u.id = gm.user_id
		 WHERE gm.group_id = ?
		   AND (
		       gm.access_scope = 'group'
		       OR gm.id IN (SELECT member_id FROM expense_share_grants WHERE expense_id = ?)
		       OR gm.id IN (
		           SELECT c.member_id
		           FROM expense_item_claims c
		           JOIN expense_items i ON i.id = c.item_id
		           WHERE i.expense_id = ?
		       )
		       OR gm.id IN (SELECT member_id FROM expense_splits WHERE expense_id = ?)
		   )
		 ORDER BY gm.joined_at ASC, gm.id ASC`,
		groupID,
		expenseID,
		expenseID,
		expenseID,
	)
	if err != nil {
		return nil, fmt.Errorf("load eligible expense members: %w", err)
	}
	defer rows.Close()

	members := make([]domain.GroupMember, 0)
	for rows.Next() {
		var (
			m           domain.GroupMember
			userID      sql.NullString
			roleRaw     string
			scopeRaw    string
			joinedAtRaw any
			claimedRaw  any
		)
		if err := rows.Scan(
			&m.ID,
			&m.GroupID,
			&userID,
			&m.DisplayName,
			&roleRaw,
			&scopeRaw,
			&m.PaymentMethod,
			&m.PaymentHandle,
			&joinedAtRaw,
			&claimedRaw,
		); err != nil {
			return nil, fmt.Errorf("scan eligible expense member: %w", err)
		}
		if userID.Valid {
			v := userID.String
			m.UserID = &v
		}
		m.Role = domain.MemberRole(roleRaw)
		m.AccessScope = domain.MemberAccessScope(scopeRaw)
		m.JoinedAt, err = parseStoreTime(joinedAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse eligible member joined_at: %w", err)
		}
		m.ClaimedAt, err = parseNullableStoreTime(claimedRaw)
		if err != nil {
			return nil, fmt.Errorf("parse eligible member claimed_at: %w", err)
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate eligible expense members: %w", err)
	}
	return members, nil
}

func loadEligibleMemberIDSetForExpenseTx(ctx context.Context, exec queryExecutor, groupID, expenseID string) (map[string]struct{}, error) {
	members, err := loadEligibleMembersForExpenseWithExec(ctx, exec, groupID, expenseID)
	if err != nil {
		return nil, err
	}
	set := make(map[string]struct{}, len(members))
	for _, m := range members {
		set[m.ID] = struct{}{}
	}
	return set, nil
}

func validateClaimMemberIDs(raw []string, eligible map[string]struct{}) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			return nil, ErrInvalidMember
		}
		if _, ok := eligible[trimmed]; !ok {
			return nil, ErrInvalidMember
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out, nil
}
