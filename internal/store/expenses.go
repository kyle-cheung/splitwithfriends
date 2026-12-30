package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

// Sentinel errors returned by expense store operations.
var (
	ErrExpenseNotFound           = errors.New("expense not found")
	ErrExpenseGroupNotFound      = errors.New("group not found")
	ErrExpenseForbidden          = errors.New("user is not a member of this group")
	ErrExpenseSplitSettled       = errors.New("cannot remove a member with already settled splits")
	ErrExpenseHasSettlements     = errors.New("expense has active settlements")
	ErrCurrencyNotAllowed        = errors.New("currency is not allowed for this group")
	ErrCannotBulkConvertItemized = errors.New("cannot bulk change split_type on itemized expenses")
	// ErrCurrencyPrecisionMismatch: bulk currency changes keep the stored *_minor integers,
	// so they may only switch between currencies with the same decimal places.
	ErrCurrencyPrecisionMismatch = errors.New("cannot bulk change to a currency with different decimal places")
)

// CurrencyNotAllowedError reports a currency that is not enabled in group.available_currencies.
type CurrencyNotAllowedError struct {
	Currency            string
	AvailableCurrencies []string
}

func (e *CurrencyNotAllowedError) Error() string {
	return fmt.Sprintf("currency %s is not allowed for this group", e.Currency)
}

func (e *CurrencyNotAllowedError) Unwrap() error {
	return ErrCurrencyNotAllowed
}

// ExpenseFilter constrains results returned by ListExpenses.
type ExpenseFilter struct {
	MemberID       string
	PaidByMemberID string
	Currency       string
	Status         string // "", "all", "unsettled", "settled"
	FromDate       string // YYYY-MM-DD inclusive
	ToDate         string // YYYY-MM-DD inclusive
	Query          string // case-insensitive title substring
	Limit          int
	Offset         int
	IncludeDeleted bool
}

// BulkUpdateExpensePatch describes fields applied across a batch of group expenses.
type BulkUpdateExpensePatch struct {
	ExpenseIDs     []string
	PaidCurrency   *string
	SettleCurrency *string
	PaidByMemberID *string
	SplitType      *domain.SplitType
	SplitScope     *domain.SplitScope
	GroupMemberIDs []string
}

// MissingExpensesError reports requested expense IDs that do not exist in the target group.
type MissingExpensesError struct {
	MissingIDs []string
}

func (e *MissingExpensesError) Error() string {
	return fmt.Sprintf("expenses not found in group: %s", strings.Join(e.MissingIDs, ", "))
}

type queryExecutor interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// LookupMemberIDByUser returns the group_members.id for userID in groupID with full
// group access (access_scope = 'group'), or sql.ErrNoRows if not a full group member.
func (s *Store) LookupMemberIDByUser(ctx context.Context, groupID, userID string) (string, error) {
	var memberID string
	err := s.db.QueryRowContext(
		ctx,
		`SELECT id FROM group_members WHERE group_id = ? AND user_id = ? AND access_scope = 'group'`,
		groupID,
		userID,
	).Scan(&memberID)
	if err != nil {
		return "", err
	}
	return memberID, nil
}

// LookupAnyMemberIDByUser returns the group_members.id and access_scope for userID in groupID
// regardless of whether access_scope is 'group' or 'expense_only', or sql.ErrNoRows if none.
func (s *Store) LookupAnyMemberIDByUser(ctx context.Context, groupID, userID string) (string, domain.MemberAccessScope, error) {
	return lookupAnyMemberIDByUserWithExec(ctx, s.db, groupID, userID)
}

func lookupAnyMemberIDByUserWithExec(ctx context.Context, exec queryExecutor, groupID, userID string) (string, domain.MemberAccessScope, error) {
	var memberID, scopeRaw string
	err := exec.QueryRowContext(
		ctx,
		`SELECT id, access_scope FROM group_members WHERE group_id = ? AND user_id = ?`,
		groupID,
		userID,
	).Scan(&memberID, &scopeRaw)
	if err != nil {
		return "", "", err
	}
	return memberID, domain.MemberAccessScope(scopeRaw), nil
}

// GroupExistsByID reports whether a group row exists for groupID.
func (s *Store) GroupExistsByID(ctx context.Context, groupID string) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM groups WHERE id = ?`, groupID).Scan(&count); err != nil {
		return false, fmt.Errorf("check group exists: %w", err)
	}
	return count > 0, nil
}

// LoadGroupSummary fetches a group's metadata directly from the groups table.
func (s *Store) LoadGroupSummary(ctx context.Context, groupID string) (*domain.Group, error) {
	return loadGroupSummaryWithExec(ctx, s.db, groupID)
}

// LoadGroupSummaryTx fetches a group's metadata within an existing transaction.
func (s *Store) LoadGroupSummaryTx(ctx context.Context, tx *sql.Tx, groupID string) (*domain.Group, error) {
	return loadGroupSummaryWithExec(ctx, tx, groupID)
}

func loadGroupSummaryWithExec(ctx context.Context, exec queryExecutor, groupID string) (*domain.Group, error) {
	var (
		g                domain.Group
		currenciesRaw    string
		simplifyInt      int
		createdAtRaw     any
		defaultSplitType string
	)
	err := exec.QueryRowContext(
		ctx,
		`SELECT id, name, emoji, default_currency, available_currencies, default_split_type, simplify_debts, invite_token, created_by, created_at
		 FROM groups
		 WHERE id = ?`,
		groupID,
	).Scan(
		&g.ID,
		&g.Name,
		&g.Emoji,
		&g.DefaultCurrency,
		&currenciesRaw,
		&defaultSplitType,
		&simplifyInt,
		&g.InviteToken,
		&g.CreatedBy,
		&createdAtRaw,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrExpenseGroupNotFound
		}
		return nil, fmt.Errorf("load group summary: %w", err)
	}
	g.DefaultSplitType = domain.SplitType(defaultSplitType)
	g.SimplifyDebts = simplifyInt != 0
	if err := json.Unmarshal([]byte(currenciesRaw), &g.AvailableCurrencies); err != nil {
		g.AvailableCurrencies = []string{g.DefaultCurrency}
	}
	g.CreatedAt, err = parseStoreTime(createdAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse group created_at: %w", err)
	}
	return &g, nil
}

// LoadUserGroups returns all groups to which userID belongs.
func (s *Store) LoadUserGroups(ctx context.Context, userID string) ([]domain.Group, error) {
	return loadUserGroupsWithExec(ctx, s.db, userID)
}

// LoadUserGroupsTx returns all groups to which userID belongs within an existing transaction.
func (s *Store) LoadUserGroupsTx(ctx context.Context, tx *sql.Tx, userID string) ([]domain.Group, error) {
	return loadUserGroupsWithExec(ctx, tx, userID)
}

func loadUserGroupsWithExec(ctx context.Context, exec queryExecutor, userID string) ([]domain.Group, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT g.id, g.name, g.emoji, g.default_currency, g.available_currencies, g.default_split_type,
		        g.simplify_debts, g.invite_token, g.created_by, g.created_at
		 FROM groups g
		 JOIN group_members gm ON gm.group_id = g.id
		 WHERE gm.user_id = ? AND gm.access_scope = 'group'
		 ORDER BY g.created_at DESC, g.id ASC`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("load user groups: %w", err)
	}
	defer rows.Close()

	groups := make([]domain.Group, 0)
	for rows.Next() {
		var (
			g                domain.Group
			currenciesRaw    string
			simplifyInt      int
			createdAtRaw     any
			defaultSplitType string
		)
		if err := rows.Scan(
			&g.ID,
			&g.Name,
			&g.Emoji,
			&g.DefaultCurrency,
			&currenciesRaw,
			&defaultSplitType,
			&simplifyInt,
			&g.InviteToken,
			&g.CreatedBy,
			&createdAtRaw,
		); err != nil {
			return nil, fmt.Errorf("scan user group: %w", err)
		}
		g.DefaultSplitType = domain.SplitType(defaultSplitType)
		g.SimplifyDebts = simplifyInt != 0
		if err := json.Unmarshal([]byte(currenciesRaw), &g.AvailableCurrencies); err != nil {
			g.AvailableCurrencies = []string{g.DefaultCurrency}
		}
		g.CreatedAt, err = parseStoreTime(createdAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse user group created_at: %w", err)
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user groups: %w", err)
	}
	return groups, nil
}

// LoadGroupMembersWithPayout fetches all members of groupID, joining users to populate
// payment_method and payment_handle for claimed seats.
func (s *Store) LoadGroupMembersWithPayout(ctx context.Context, groupID string) ([]domain.GroupMember, error) {
	return loadGroupMembersWithPayoutWithExec(ctx, s.db, groupID)
}

// LoadGroupMembersWithPayoutTx fetches all members of groupID within an existing transaction.
func (s *Store) LoadGroupMembersWithPayoutTx(ctx context.Context, tx *sql.Tx, groupID string) ([]domain.GroupMember, error) {
	return loadGroupMembersWithPayoutWithExec(ctx, tx, groupID)
}

func loadGroupMembersWithPayoutWithExec(ctx context.Context, exec queryExecutor, groupID string) ([]domain.GroupMember, error) {
	rows, err := exec.QueryContext(
		ctx,
		`SELECT gm.id, gm.group_id, gm.user_id, gm.display_name, gm.role, gm.access_scope,
		        COALESCE(u.payment_method, ''), COALESCE(u.payment_handle, ''),
		        gm.joined_at, gm.claimed_at
		 FROM group_members gm
		 LEFT JOIN users u ON u.id = gm.user_id
		 WHERE gm.group_id = ?
		 ORDER BY gm.joined_at ASC, gm.id ASC`,
		groupID,
	)
	if err != nil {
		return nil, fmt.Errorf("load group members: %w", err)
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
			return nil, fmt.Errorf("scan group member: %w", err)
		}
		if userID.Valid {
			v := userID.String
			m.UserID = &v
		}
		m.Role = domain.MemberRole(roleRaw)
		m.AccessScope = domain.MemberAccessScope(scopeRaw)
		m.JoinedAt, err = parseStoreTime(joinedAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse member joined_at: %w", err)
		}
		m.ClaimedAt, err = parseNullableStoreTime(claimedRaw)
		if err != nil {
			return nil, fmt.Errorf("parse member claimed_at: %w", err)
		}
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate group members: %w", err)
	}
	return members, nil
}

// ListExpenses returns group expenses matching filter with their splits populated,
// ordered by expense_date DESC, created_at DESC, id DESC.
func (s *Store) ListExpenses(ctx context.Context, groupID string, filter ExpenseFilter) ([]domain.Expense, error) {
	return listExpensesWithExec(ctx, s.db, groupID, filter)
}

// ListExpensesTx returns group expenses matching filter within an existing transaction.
func (s *Store) ListExpensesTx(ctx context.Context, tx *sql.Tx, groupID string, filter ExpenseFilter) ([]domain.Expense, error) {
	return listExpensesWithExec(ctx, tx, groupID, filter)
}

func listExpensesWithExec(ctx context.Context, exec queryExecutor, groupID string, filter ExpenseFilter) ([]domain.Expense, error) {
	var where []string
	var args []any

	where = append(where, "e.group_id = ?")
	args = append(args, groupID)

	if !filter.IncludeDeleted {
		where = append(where, "e.deleted_at IS NULL")
	}
	if filter.MemberID != "" {
		where = append(where, `(e.paid_by_member_id = ?
			OR EXISTS (SELECT 1 FROM expense_splits es WHERE es.expense_id = e.id AND es.member_id = ?)
			OR EXISTS (SELECT 1 FROM expense_item_claims eic JOIN expense_items ei ON ei.id = eic.item_id WHERE ei.expense_id = e.id AND eic.member_id = ?))`)
		args = append(args, filter.MemberID, filter.MemberID, filter.MemberID)
	}
	if filter.PaidByMemberID != "" {
		where = append(where, "e.paid_by_member_id = ?")
		args = append(args, filter.PaidByMemberID)
	}
	if filter.Currency != "" {
		cur := strings.ToUpper(strings.TrimSpace(filter.Currency))
		where = append(where, "(UPPER(e.paid_currency) = ? OR UPPER(e.settle_currency) = ?)")
		args = append(args, cur, cur)
	}
	switch strings.ToLower(strings.TrimSpace(filter.Status)) {
	case "unsettled":
		where = append(where, `EXISTS (SELECT 1 FROM expense_splits es WHERE es.expense_id = e.id AND es.member_id != e.paid_by_member_id AND es.settled_minor < es.share_minor)`)
	case "settled":
		where = append(where, `NOT EXISTS (SELECT 1 FROM expense_splits es WHERE es.expense_id = e.id AND es.member_id != e.paid_by_member_id AND es.settled_minor < es.share_minor)`)
	}
	if filter.FromDate != "" {
		where = append(where, "e.expense_date >= ?")
		args = append(args, filter.FromDate)
	}
	if filter.ToDate != "" {
		where = append(where, "e.expense_date <= ?")
		args = append(args, filter.ToDate)
	}
	if filter.Query != "" {
		where = append(where, "instr(LOWER(e.title), LOWER(?)) > 0")
		args = append(args, filter.Query)
	}

	query := `SELECT e.id, e.group_id, e.title, e.paid_currency, e.paid_amount_minor,
	                 e.settle_currency, e.settle_amount_minor, e.fx_rate_micros, e.fx_source,
	                 e.paid_by_member_id, e.split_type, e.split_scope,
	                 e.subtotal_minor, e.tax_minor, e.tip_minor,
	                 e.fee_minor, e.discount_minor,
	                 CASE WHEN e.share_token IS NOT NULL AND e.share_token != '' THEN 1 ELSE 0 END,
	                 e.expense_date, e.created_by, e.created_at, e.updated_at, e.deleted_at
	          FROM expenses e
	          WHERE ` + strings.Join(where, " AND ") + `
	          ORDER BY e.expense_date DESC, e.created_at DESC, e.id DESC`

	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
		if filter.Offset > 0 {
			query += " OFFSET ?"
			args = append(args, filter.Offset)
		}
	}

	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list expenses: %w", err)
	}
	defer rows.Close()

	expenses := make([]domain.Expense, 0)
	expenseIDs := make([]string, 0)
	for rows.Next() {
		exp, err := scanExpenseRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan expense: %w", err)
		}
		exp.Splits = []domain.ExpenseSplit{}
		expenses = append(expenses, exp)
		expenseIDs = append(expenseIDs, exp.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expenses: %w", err)
	}

	if len(expenseIDs) == 0 {
		return expenses, nil
	}

	splitsByExpense, err := loadSplitsForExpenses(ctx, exec, expenseIDs)
	if err != nil {
		return nil, err
	}
	for i := range expenses {
		if sp, ok := splitsByExpense[expenses[i].ID]; ok {
			expenses[i].Splits = sp
		}
	}

	if err := enrichItemizedExpenseSummaries(ctx, exec, expenses); err != nil {
		return nil, err
	}

	return expenses, nil
}

// GetExpense fetches a single expense with its splits.
func (s *Store) GetExpense(ctx context.Context, expenseID string, includeDeleted bool) (*domain.Expense, error) {
	return getExpenseWithExec(ctx, s.db, expenseID, includeDeleted)
}

func getExpenseWithExec(ctx context.Context, exec queryExecutor, expenseID string, includeDeleted bool) (*domain.Expense, error) {
	query := `SELECT id, group_id, title, paid_currency, paid_amount_minor,
	                 settle_currency, settle_amount_minor, fx_rate_micros, fx_source,
	                 paid_by_member_id, split_type, split_scope,
	                 subtotal_minor, tax_minor, tip_minor,
	                 fee_minor, discount_minor,
	                 CASE WHEN share_token IS NOT NULL AND share_token != '' THEN 1 ELSE 0 END,
	                 expense_date, created_by, created_at, updated_at, deleted_at
	          FROM expenses
	          WHERE id = ?`
	if !includeDeleted {
		query += " AND deleted_at IS NULL"
	}

	row := exec.QueryRowContext(ctx, query, expenseID)
	exp, err := scanExpenseRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrExpenseNotFound
		}
		return nil, fmt.Errorf("get expense: %w", err)
	}

	splitsMap, err := loadSplitsForExpenses(ctx, exec, []string{exp.ID})
	if err != nil {
		return nil, err
	}
	if sp, ok := splitsMap[exp.ID]; ok {
		exp.Splits = sp
	} else {
		exp.Splits = []domain.ExpenseSplit{}
	}

	single := []domain.Expense{exp}
	if err := enrichItemizedExpenseSummaries(ctx, exec, single); err != nil {
		return nil, err
	}
	exp = single[0]
	return &exp, nil
}

// CreateExpense atomically inserts an expense and all of its splits in a single SQLite transaction.
func (s *Store) CreateExpense(ctx context.Context, exp *domain.Expense) (*domain.Expense, error) {
	if exp.ID == "" {
		exp.ID = NewID("exp")
	}
	now := time.Now().UTC().Truncate(time.Second)
	if exp.CreatedAt.IsZero() {
		exp.CreatedAt = now
	}
	if exp.UpdatedAt.IsZero() {
		exp.UpdatedAt = exp.CreatedAt
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	group, err := loadGroupSummaryWithExec(ctx, tx, exp.GroupID)
	if err != nil {
		return nil, err
	}
	if err := validateExpenseCurrencies(group, exp.PaidCurrency, exp.SettleCurrency, exp.FXSource); err != nil {
		return nil, err
	}
	if err := validateExpenseParticipantsTx(ctx, tx, exp.GroupID, "", exp.PaidByMemberID, exp.Splits, nil, ""); err != nil {
		return nil, err
	}

	var fxRate any
	if exp.FXRateMicros != nil {
		fxRate = *exp.FXRateMicros
	}
	var fxSource any
	if exp.FXSource != nil {
		fxSource = string(*exp.FXSource)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO expenses (
			id, group_id, title, paid_currency, paid_amount_minor,
			settle_currency, settle_amount_minor, fx_rate_micros, fx_source,
			paid_by_member_id, split_type, split_scope,
			subtotal_minor, tax_minor, tip_minor,
			fee_minor, discount_minor,
			expense_date, created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		exp.ID,
		exp.GroupID,
		exp.Title,
		exp.PaidCurrency,
		exp.PaidAmountMinor,
		exp.SettleCurrency,
		exp.SettleAmountMinor,
		fxRate,
		fxSource,
		exp.PaidByMemberID,
		string(exp.SplitType),
		string(exp.SplitScope),
		exp.SubtotalMinor,
		exp.TaxMinor,
		exp.TipMinor,
		exp.FeeMinor,
		exp.DiscountMinor,
		exp.ExpenseDate,
		exp.CreatedBy,
		formatStoreTime(exp.CreatedAt),
		formatStoreTime(exp.UpdatedAt),
	); err != nil {
		return nil, fmt.Errorf("insert expense: %w", err)
	}

	for i := range exp.Splits {
		exp.Splits[i].ExpenseID = exp.ID
		var inputVal any
		if exp.Splits[i].InputValueMinor != nil {
			inputVal = *exp.Splits[i].InputValueMinor
		}
		var settledAt any
		if exp.Splits[i].SettledAt != nil {
			settledAt = formatStoreTime(*exp.Splits[i].SettledAt)
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO expense_splits (expense_id, member_id, share_minor, input_value_minor, settled_minor, settled_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			exp.ID,
			exp.Splits[i].MemberID,
			exp.Splits[i].ShareMinor,
			inputVal,
			exp.Splits[i].SettledMinor,
			settledAt,
		); err != nil {
			return nil, fmt.Errorf("insert expense split: %w", err)
		}
	}

	created, err := getExpenseWithExec(ctx, tx, exp.ID, false)
	if err != nil {
		return nil, err
	}

	memberNames, err := loadMemberNameMapTx(ctx, tx, exp.GroupID)
	if err != nil {
		return nil, err
	}
	actor := auditActorForMutation(ctx, exp.CreatedBy)
	if err := insertAuditEventTx(
		ctx,
		tx,
		exp.GroupID,
		exp.ID,
		actor,
		domain.AuditActionCreated,
		buildCreatedAuditChanges(created, memberNames),
		created.CreatedAt,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create expense tx: %w", err)
	}

	return created, nil
}

// PatchExpense atomically reloads the live expense, group, and members inside a single
// SQLite transaction, invokes apply to produce the updated expense, enforces currency
// and active-settlement invariants, and persists the changes.
func (s *Store) PatchExpense(
	ctx context.Context,
	expenseID string,
	checkCurrencies bool,
	apply func(existing *domain.Expense, group *domain.Group, members []domain.GroupMember) (*domain.Expense, error),
) (*domain.Expense, []domain.GroupMember, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin patch expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, nil, err
	}
	group, err := loadGroupSummaryWithExec(ctx, tx, existing.GroupID)
	if err != nil {
		return nil, nil, err
	}
	members, err := loadGroupMembersWithPayoutWithExec(ctx, tx, existing.GroupID)
	if err != nil {
		return nil, nil, err
	}

	updated, err := apply(existing, group, members)
	if err != nil {
		return nil, nil, err
	}

	currencyChanged := updated.PaidCurrency != existing.PaidCurrency ||
		updated.SettleCurrency != existing.SettleCurrency ||
		!fxSourceEqual(updated.FXSource, existing.FXSource)
	if checkCurrencies || currencyChanged {
		if err := validateExpenseCurrencies(group, updated.PaidCurrency, updated.SettleCurrency, updated.FXSource); err != nil {
			return nil, nil, err
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	updated.UpdatedAt = now
	if err := updateExpenseInTx(ctx, tx, existing, updated, now, domain.AuditActionUpdated); err != nil {
		return nil, nil, err
	}

	fresh, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit patch expense tx: %w", err)
	}

	return fresh, members, nil
}

// UpdateExpense updates an active expense and reconciles its splits in a single transaction,
// enforcing group currency allowlists and active-settlement immutability invariants.
func (s *Store) UpdateExpense(ctx context.Context, exp *domain.Expense) (*domain.Expense, error) {
	now := time.Now().UTC().Truncate(time.Second)
	exp.UpdatedAt = now

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin update expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := getExpenseWithExec(ctx, tx, exp.ID, false)
	if err != nil {
		return nil, err
	}

	group, err := loadGroupSummaryWithExec(ctx, tx, existing.GroupID)
	if err != nil {
		return nil, err
	}
	if err := validateExpenseCurrencies(group, exp.PaidCurrency, exp.SettleCurrency, exp.FXSource); err != nil {
		return nil, err
	}

	if err := updateExpenseInTx(ctx, tx, existing, exp, now, domain.AuditActionUpdated); err != nil {
		return nil, err
	}

	fresh, err := getExpenseWithExec(ctx, tx, exp.ID, false)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit update expense tx: %w", err)
	}

	return fresh, nil
}

func updateExpenseInTx(ctx context.Context, tx *sql.Tx, existing *domain.Expense, exp *domain.Expense, now time.Time, auditAction string) error {
	existingMap, err := loadSplitsForExpenses(ctx, tx, []string{exp.ID})
	if err != nil {
		return err
	}
	existingByMember := make(map[string]domain.ExpenseSplit)
	hasSettledSplit := false
	for _, sp := range existingMap[exp.ID] {
		existingByMember[sp.MemberID] = sp
		if sp.SettledMinor > 0 {
			hasSettledSplit = true
		}
	}

	hasActiveSettlements, err := expenseHasActiveSettlements(ctx, tx, exp.ID)
	if err != nil {
		return err
	}
	hasSettlements := hasActiveSettlements || hasSettledSplit

	if hasSettlements {
		if exp.PaidByMemberID != existing.PaidByMemberID || exp.SettleCurrency != existing.SettleCurrency {
			return ErrExpenseHasSettlements
		}
	}

	if err := validateExpenseParticipantsTx(ctx, tx, existing.GroupID, exp.ID, exp.PaidByMemberID, exp.Splits, existingByMember, existing.PaidByMemberID); err != nil {
		return err
	}

	newByMember := make(map[string]domain.ExpenseSplit, len(exp.Splits))
	if exp.SplitType != domain.SplitTypeItemized {
		for i := range exp.Splits {
			exp.Splits[i].ExpenseID = exp.ID
			newByMember[exp.Splits[i].MemberID] = exp.Splits[i]
		}

		// Refuse to remove any participant with settled amounts or reduce any share below settled_minor.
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
	}

	var fxRate any
	if exp.FXRateMicros != nil {
		fxRate = *exp.FXRateMicros
	}
	var fxSource any
	if exp.FXSource != nil {
		fxSource = string(*exp.FXSource)
	}

	subtotalMinor := exp.SubtotalMinor
	taxMinor := exp.TaxMinor
	tipMinor := exp.TipMinor
	feeMinor := exp.FeeMinor
	discountMinor := exp.DiscountMinor
	if existing.SplitType == domain.SplitTypeItemized && exp.SplitType == domain.SplitTypeItemized &&
		subtotalMinor == 0 && taxMinor == 0 && tipMinor == 0 && feeMinor == 0 && discountMinor == 0 {
		subtotalMinor = existing.SubtotalMinor
		taxMinor = existing.TaxMinor
		tipMinor = existing.TipMinor
		feeMinor = existing.FeeMinor
		discountMinor = existing.DiscountMinor
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expenses
		 SET title = ?, paid_currency = ?, paid_amount_minor = ?,
		     settle_currency = ?, settle_amount_minor = ?,
		     fx_rate_micros = ?, fx_source = ?,
		     paid_by_member_id = ?, split_type = ?, split_scope = ?,
		     subtotal_minor = ?, tax_minor = ?, tip_minor = ?,
		     fee_minor = ?, discount_minor = ?,
		     expense_date = ?, updated_at = ?
		 WHERE id = ? AND deleted_at IS NULL`,
		exp.Title,
		exp.PaidCurrency,
		exp.PaidAmountMinor,
		exp.SettleCurrency,
		exp.SettleAmountMinor,
		fxRate,
		fxSource,
		exp.PaidByMemberID,
		string(exp.SplitType),
		string(exp.SplitScope),
		subtotalMinor,
		taxMinor,
		tipMinor,
		feeMinor,
		discountMinor,
		exp.ExpenseDate,
		formatStoreTime(now),
		exp.ID,
	); err != nil {
		return fmt.Errorf("update expense row: %w", err)
	}

	if exp.SplitType == domain.SplitTypeItemized {
		fresh, err := getExpenseWithExec(ctx, tx, exp.ID, false)
		if err != nil {
			return err
		}
		return recompileItemizedSplitsTx(ctx, tx, fresh, now)
	}

	for memberID := range existingByMember {
		if _, keep := newByMember[memberID]; !keep {
			if _, err := tx.ExecContext(
				ctx,
				`DELETE FROM expense_splits WHERE expense_id = ? AND member_id = ?`,
				exp.ID,
				memberID,
			); err != nil {
				return fmt.Errorf("delete removed expense split: %w", err)
			}
		}
	}

	// Update kept splits in place (preserving settlement_splits foreign keys) and insert new ones.
	for i := range exp.Splits {
		sp := exp.Splits[i]
		var inputVal any
		if sp.InputValueMinor != nil {
			inputVal = *sp.InputValueMinor
		}

		if oldSp, existed := existingByMember[sp.MemberID]; existed {
			// Never silently clamp settled_minor; we already rejected sp.ShareMinor < oldSp.SettledMinor above.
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
				 SET share_minor = ?, input_value_minor = ?, settled_minor = ?, settled_at = ?
				 WHERE expense_id = ? AND member_id = ?`,
				sp.ShareMinor,
				inputVal,
				newSettled,
				settledAt,
				exp.ID,
				sp.MemberID,
			); err != nil {
				return fmt.Errorf("update expense split: %w", err)
			}
		} else {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO expense_splits (expense_id, member_id, share_minor, input_value_minor, settled_minor, settled_at)
				 VALUES (?, ?, ?, ?, 0, NULL)`,
				exp.ID,
				sp.MemberID,
				sp.ShareMinor,
				inputVal,
			); err != nil {
				return fmt.Errorf("insert new expense split: %w", err)
			}
		}
	}

	memberNames, err := loadMemberNameMapTx(ctx, tx, existing.GroupID)
	if err != nil {
		return err
	}
	changes, changed := computeExpenseUpdateChanges(existing, existingMap[exp.ID], exp, exp.Splits, memberNames)
	if changed {
		actor, _ := AuditActorFromContext(ctx)
		if auditAction == "" {
			auditAction = domain.AuditActionUpdated
		}
		if err := insertAuditEventTx(ctx, tx, existing.GroupID, existing.ID, actor, auditAction, changes, now); err != nil {
			return err
		}
	}

	return nil
}

// SoftDeleteExpense marks an active expense as deleted unless it has active non-voided settlements.
func (s *Store) SoftDeleteExpense(ctx context.Context, expenseID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin soft delete expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return err
	}

	hasActive, err := expenseHasActiveSettlements(ctx, tx, expenseID)
	if err != nil {
		return err
	}
	if hasActive {
		return ErrExpenseHasSettlements
	}

	now := time.Now().UTC().Truncate(time.Second)
	res, err := tx.ExecContext(
		ctx,
		`UPDATE expenses SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		formatStoreTime(now),
		formatStoreTime(now),
		expenseID,
	)
	if err != nil {
		return fmt.Errorf("soft delete expense: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted expense rows: %w", err)
	}
	if affected == 0 {
		return ErrExpenseNotFound
	}

	actor, _ := AuditActorFromContext(ctx)
	if err := insertAuditEventTx(
		ctx,
		tx,
		exp.GroupID,
		exp.ID,
		actor,
		domain.AuditActionDeleted,
		auditExpenseDeletedChanges{
			Bulk:              false,
			Title:             exp.Title,
			SettleAmountMinor: exp.SettleAmountMinor,
			SettleCurrency:    exp.SettleCurrency,
		},
		now,
	); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit soft delete expense tx: %w", err)
	}
	return nil
}

// RestoreExpense clears deleted_at on a soft-deleted expense and returns it.
func (s *Store) RestoreExpense(ctx context.Context, expenseID string) (*domain.Expense, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin restore expense tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, true)
	if err != nil {
		return nil, err
	}
	if exp.DeletedAt != nil {
		now := time.Now().UTC().Truncate(time.Second)
		res, err := tx.ExecContext(
			ctx,
			`UPDATE expenses SET deleted_at = NULL, updated_at = ? WHERE id = ? AND deleted_at IS NOT NULL`,
			formatStoreTime(now),
			expenseID,
		)
		if err != nil {
			return nil, fmt.Errorf("restore expense: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("check restored expense rows: %w", err)
		}
		if affected > 0 {
			actor, _ := AuditActorFromContext(ctx)
			if err := insertAuditEventTx(
				ctx,
				tx,
				exp.GroupID,
				exp.ID,
				actor,
				domain.AuditActionRestored,
				auditExpenseRestoredChanges{
					Title:             exp.Title,
					SettleAmountMinor: exp.SettleAmountMinor,
					SettleCurrency:    exp.SettleCurrency,
				},
				now,
			); err != nil {
				return nil, err
			}
		}
	}

	fresh, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit restore expense tx: %w", err)
	}
	return fresh, nil
}

// BulkUpdateExpenses atomically applies patch to all selected expenses in groupID.
func (s *Store) BulkUpdateExpenses(ctx context.Context, groupID string, patch BulkUpdateExpensePatch) ([]domain.Expense, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin bulk update expenses tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	group, err := loadGroupSummaryWithExec(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	members, err := loadGroupMembersWithPayoutWithExec(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	fullGroupSet := make(map[string]struct{}, len(members))
	groupMemberIDs := make([]string, 0, len(members))
	for _, m := range members {
		if m.AccessScope == "" || m.AccessScope == domain.MemberAccessScopeGroup {
			fullGroupSet[m.ID] = struct{}{}
			groupMemberIDs = append(groupMemberIDs, m.ID)
		}
	}
	if len(groupMemberIDs) == 0 {
		for _, id := range patch.GroupMemberIDs {
			if _, ok := fullGroupSet[id]; ok {
				groupMemberIDs = append(groupMemberIDs, id)
			}
		}
	}

	loaded := make([]*domain.Expense, 0, len(patch.ExpenseIDs))
	var missing []string
	for _, id := range patch.ExpenseIDs {
		exp, err := getExpenseWithExec(ctx, tx, id, false)
		if err != nil {
			if errors.Is(err, ErrExpenseNotFound) {
				missing = append(missing, id)
				continue
			}
			return nil, err
		}
		if exp.GroupID != groupID {
			missing = append(missing, id)
			continue
		}
		loaded = append(loaded, exp)
	}
	if len(missing) > 0 {
		return nil, &MissingExpensesError{MissingIDs: missing}
	}

	now := time.Now().UTC().Truncate(time.Second)
	for _, exp := range loaded {
		orig := *exp
		orig.Splits = append([]domain.ExpenseSplit(nil), exp.Splits...)

		hasSettled, err := expenseHasSettledSplits(ctx, tx, exp.ID, orig.Splits)
		if err != nil {
			return nil, err
		}
		if hasSettled && (patch.PaidByMemberID != nil || patch.SettleCurrency != nil || patch.SplitType != nil) {
			return nil, ErrExpenseHasSettlements
		}
		if patch.SplitType != nil && (exp.SplitType == domain.SplitTypeItemized || *patch.SplitType == domain.SplitTypeItemized) {
			return nil, ErrCannotBulkConvertItemized
		}

		if patch.PaidCurrency != nil {
			cur := strings.ToUpper(strings.TrimSpace(*patch.PaidCurrency))
			exp.PaidCurrency = cur
			if patch.SettleCurrency == nil && exp.FXSource == nil {
				exp.SettleCurrency = cur
			}
		}
		if patch.SettleCurrency != nil {
			cur := strings.ToUpper(strings.TrimSpace(*patch.SettleCurrency))
			exp.SettleCurrency = cur
			if exp.SettleCurrency == exp.PaidCurrency {
				exp.FXSource = nil
				exp.FXRateMicros = nil
			} else if exp.FXSource == nil {
				manual := domain.FXSourceManual
				exp.FXSource = &manual
			}
		}
		if hasSettled && exp.SettleCurrency != orig.SettleCurrency {
			return nil, ErrExpenseHasSettlements
		}
		if patch.PaidCurrency != nil || patch.SettleCurrency != nil {
			if err := validateExpenseCurrencies(group, exp.PaidCurrency, exp.SettleCurrency, exp.FXSource); err != nil {
				return nil, err
			}
		}
		if !sameCurrencyDecimals(orig.PaidCurrency, exp.PaidCurrency) ||
			!sameCurrencyDecimals(orig.SettleCurrency, exp.SettleCurrency) {
			return nil, ErrCurrencyPrecisionMismatch
		}
		if patch.PaidByMemberID != nil {
			exp.PaidByMemberID = *patch.PaidByMemberID
		}
		recomputeSplits := false
		if patch.SplitScope != nil {
			exp.SplitScope = *patch.SplitScope
			recomputeSplits = true
		}
		if patch.SplitType != nil {
			exp.SplitType = *patch.SplitType
			recomputeSplits = true
		}

		if recomputeSplits && exp.SplitType == domain.SplitTypeEqual {
			var memberIDs []string
			if exp.SplitScope == domain.SplitScopeAllGroup && len(groupMemberIDs) > 0 {
				memberIDs = groupMemberIDs
			} else {
				memberIDs = make([]string, 0, len(exp.Splits))
				for _, sp := range exp.Splits {
					memberIDs = append(memberIDs, sp.MemberID)
				}
				if len(memberIDs) == 0 {
					memberIDs = groupMemberIDs
				}
			}
			newSplits, err := split.ComputeEqual(exp.SettleAmountMinor, memberIDs)
			if err != nil {
				return nil, err
			}
			exp.Splits = newSplits
		}

		if err := updateExpenseInTx(ctx, tx, &orig, exp, now, domain.AuditActionBulkUpdated); err != nil {
			return nil, err
		}
	}

	updated := make([]domain.Expense, 0, len(loaded))
	for _, exp := range loaded {
		fresh, err := getExpenseWithExec(ctx, tx, exp.ID, false)
		if err != nil {
			return nil, err
		}
		updated = append(updated, *fresh)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit bulk update expenses tx: %w", err)
	}

	return updated, nil
}

// BulkSoftDeleteExpenses atomically soft-deletes all selected active expenses belonging to groupID,
// rejecting the batch if any targeted expense has active non-voided settlements.
func (s *Store) BulkSoftDeleteExpenses(ctx context.Context, groupID string, expenseIDs []string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin bulk delete expenses tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var missing []string
	loaded := make([]*domain.Expense, 0, len(expenseIDs))
	for _, id := range expenseIDs {
		exp, err := getExpenseWithExec(ctx, tx, id, false)
		if err != nil {
			if errors.Is(err, ErrExpenseNotFound) {
				missing = append(missing, id)
				continue
			}
			return 0, err
		}
		if exp.GroupID != groupID {
			missing = append(missing, id)
			continue
		}
		hasActive, err := expenseHasActiveSettlements(ctx, tx, id)
		if err != nil {
			return 0, err
		}
		if hasActive {
			return 0, ErrExpenseHasSettlements
		}
		loaded = append(loaded, exp)
	}
	if len(missing) > 0 {
		return 0, &MissingExpensesError{MissingIDs: missing}
	}

	nowTime := time.Now().UTC().Truncate(time.Second)
	now := formatStoreTime(nowTime)
	actor, _ := AuditActorFromContext(ctx)
	var deletedCount int64
	for _, exp := range loaded {
		res, err := tx.ExecContext(
			ctx,
			`UPDATE expenses SET deleted_at = ?, updated_at = ? WHERE id = ? AND group_id = ? AND deleted_at IS NULL`,
			now,
			now,
			exp.ID,
			groupID,
		)
		if err != nil {
			return 0, fmt.Errorf("bulk soft delete expense %s: %w", exp.ID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n > 0 {
			if err := insertAuditEventTx(
				ctx,
				tx,
				exp.GroupID,
				exp.ID,
				actor,
				domain.AuditActionDeleted,
				auditExpenseDeletedChanges{
					Bulk:              true,
					Title:             exp.Title,
					SettleAmountMinor: exp.SettleAmountMinor,
					SettleCurrency:    exp.SettleCurrency,
				},
				nowTime,
			); err != nil {
				return 0, err
			}
		}
		deletedCount += n
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit bulk delete expenses tx: %w", err)
	}
	return deletedCount, nil
}

func expenseHasActiveSettlements(ctx context.Context, exec queryExecutor, expenseID string) (bool, error) {
	var exists int
	if err := exec.QueryRowContext(
		ctx,
		`SELECT CASE WHEN EXISTS (
			SELECT 1
			FROM settlement_splits ss
			JOIN settlements s ON s.id = ss.settlement_id
			WHERE ss.expense_id = ? AND s.voided_at IS NULL
		) THEN 1 ELSE 0 END`,
		expenseID,
	).Scan(&exists); err != nil {
		return false, fmt.Errorf("check active settlements for expense %s: %w", expenseID, err)
	}
	return exists != 0, nil
}

func expenseHasSettledSplits(ctx context.Context, exec queryExecutor, expenseID string, splits []domain.ExpenseSplit) (bool, error) {
	for _, sp := range splits {
		if sp.SettledMinor > 0 {
			return true, nil
		}
	}
	return expenseHasActiveSettlements(ctx, exec, expenseID)
}

// validateExpenseParticipantsTx ensures paidByMemberID and all split participants belong
// to groupID and rejects any expense_only member who does not hold an active
// expense_share_grants row for expenseID (unless already present unchanged on an existing expense).
func validateExpenseParticipantsTx(
	ctx context.Context,
	exec queryExecutor,
	groupID, expenseID, paidByMemberID string,
	splits []domain.ExpenseSplit,
	existingByMember map[string]domain.ExpenseSplit,
	existingPaidByMemberID string,
) error {
	rows, err := exec.QueryContext(ctx, `SELECT id, access_scope FROM group_members WHERE group_id = ?`, groupID)
	if err != nil {
		return fmt.Errorf("load group member scopes: %w", err)
	}
	memberScope := make(map[string]domain.MemberAccessScope)
	for rows.Next() {
		var id, scopeRaw string
		if err := rows.Scan(&id, &scopeRaw); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan group member scope: %w", err)
		}
		memberScope[id] = domain.MemberAccessScope(scopeRaw)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate group member scopes: %w", err)
	}
	_ = rows.Close()

	granted := make(map[string]struct{})
	if expenseID != "" {
		gRows, err := exec.QueryContext(ctx, `SELECT member_id FROM expense_share_grants WHERE expense_id = ?`, expenseID)
		if err != nil {
			return fmt.Errorf("load expense share grants: %w", err)
		}
		for gRows.Next() {
			var mid string
			if err := gRows.Scan(&mid); err != nil {
				_ = gRows.Close()
				return fmt.Errorf("scan expense share grant: %w", err)
			}
			granted[mid] = struct{}{}
		}
		if err := gRows.Err(); err != nil {
			_ = gRows.Close()
			return fmt.Errorf("iterate expense share grants: %w", err)
		}
		_ = gRows.Close()
	}

	checkMember := func(memberID string, alreadyPresent bool) error {
		scope, ok := memberScope[memberID]
		if !ok {
			return ErrInvalidMember
		}
		if scope == domain.MemberAccessScopeExpenseOnly {
			if _, hasGrant := granted[memberID]; !hasGrant && !alreadyPresent {
				return ErrInvalidMember
			}
		}
		return nil
	}

	if err := checkMember(paidByMemberID, existingPaidByMemberID != "" && paidByMemberID == existingPaidByMemberID); err != nil {
		return err
	}
	for _, sp := range splits {
		_, existed := existingByMember[sp.MemberID]
		if err := checkMember(sp.MemberID, existed); err != nil {
			return err
		}
	}
	return nil
}

func validateExpenseCurrencies(group *domain.Group, paidCurrency, settleCurrency string, fxSource *domain.FXSource) error {
	allowedList := make([]string, 0, len(group.AvailableCurrencies))
	allowedSet := make(map[string]struct{}, len(group.AvailableCurrencies))
	for _, raw := range group.AvailableCurrencies {
		cur := strings.ToUpper(strings.TrimSpace(raw))
		if cur == "" {
			continue
		}
		if _, dup := allowedSet[cur]; !dup {
			allowedSet[cur] = struct{}{}
			allowedList = append(allowedList, cur)
		}
	}
	if len(allowedList) == 0 && strings.TrimSpace(group.DefaultCurrency) != "" {
		def := strings.ToUpper(strings.TrimSpace(group.DefaultCurrency))
		allowedSet[def] = struct{}{}
		allowedList = append(allowedList, def)
	}

	settleCur := strings.ToUpper(strings.TrimSpace(settleCurrency))
	if _, ok := allowedSet[settleCur]; !ok {
		return &CurrencyNotAllowedError{
			Currency:            settleCur,
			AvailableCurrencies: allowedList,
		}
	}

	paidCur := strings.ToUpper(strings.TrimSpace(paidCurrency))
	isManualFX := fxSource != nil && *fxSource == domain.FXSourceManual
	if isManualFX {
		if !domain.IsValidCurrency(paidCur) {
			return domain.ErrUnsupportedCurrency
		}
		return nil
	}

	if _, ok := allowedSet[paidCur]; !ok {
		return &CurrencyNotAllowedError{
			Currency:            paidCur,
			AvailableCurrencies: allowedList,
		}
	}
	return nil
}

func fxSourceEqual(a, b *domain.FXSource) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

type expenseScanner interface {
	Scan(dest ...any) error
}

func scanExpenseRow(scanner expenseScanner) (domain.Expense, error) {
	var (
		exp          domain.Expense
		fxRate       sql.NullInt64
		fxSource     sql.NullString
		splitType    string
		splitScope   string
		hasShareInt  int
		createdAtRaw any
		updatedAtRaw any
		deletedAtRaw any
	)
	if err := scanner.Scan(
		&exp.ID,
		&exp.GroupID,
		&exp.Title,
		&exp.PaidCurrency,
		&exp.PaidAmountMinor,
		&exp.SettleCurrency,
		&exp.SettleAmountMinor,
		&fxRate,
		&fxSource,
		&exp.PaidByMemberID,
		&splitType,
		&splitScope,
		&exp.SubtotalMinor,
		&exp.TaxMinor,
		&exp.TipMinor,
		&exp.FeeMinor,
		&exp.DiscountMinor,
		&hasShareInt,
		&exp.ExpenseDate,
		&exp.CreatedBy,
		&createdAtRaw,
		&updatedAtRaw,
		&deletedAtRaw,
	); err != nil {
		return domain.Expense{}, err
	}
	if fxRate.Valid {
		v := fxRate.Int64
		exp.FXRateMicros = &v
	}
	if fxSource.Valid {
		v := domain.FXSource(fxSource.String)
		exp.FXSource = &v
	}
	exp.SplitType = domain.SplitType(splitType)
	exp.SplitScope = domain.SplitScope(splitScope)
	exp.HasShareToken = hasShareInt != 0

	var err error
	exp.CreatedAt, err = parseStoreTime(createdAtRaw)
	if err != nil {
		return domain.Expense{}, fmt.Errorf("parse expense created_at: %w", err)
	}
	exp.UpdatedAt, err = parseStoreTime(updatedAtRaw)
	if err != nil {
		return domain.Expense{}, fmt.Errorf("parse expense updated_at: %w", err)
	}
	exp.DeletedAt, err = parseNullableStoreTime(deletedAtRaw)
	if err != nil {
		return domain.Expense{}, fmt.Errorf("parse expense deleted_at: %w", err)
	}
	return exp, nil
}

// enrichItemizedExpenseSummaries batch-populates ItemCount, UnclaimedMinor,
// and ReceiptID on a slice of expenses without N+1 queries.
func enrichItemizedExpenseSummaries(ctx context.Context, exec queryExecutor, expenses []domain.Expense) error {
	if len(expenses) == 0 {
		return nil
	}

	allIDs := make([]string, len(expenses))
	itemizedIDs := make([]string, 0)
	for i := range expenses {
		allIDs[i] = expenses[i].ID
		if expenses[i].SplitType == domain.SplitTypeItemized {
			itemizedIDs = append(itemizedIDs, expenses[i].ID)
		}
	}

	// 1. Batch-load item counts and exact unclaimed item amounts for itemized expenses.
	type itemMeta struct {
		id          string
		expenseID   string
		quantity    int
		amountMinor int64
	}
	itemCountByExp := make(map[string]int, len(itemizedIDs))
	unclaimedByExp := make(map[string]int64, len(itemizedIDs))
	if len(itemizedIDs) > 0 {
		placeholders := make([]string, len(itemizedIDs))
		args := make([]any, len(itemizedIDs))
		for i, id := range itemizedIDs {
			placeholders[i] = "?"
			args[i] = id
		}

		itemsQuery := `SELECT id, expense_id, quantity, amount_minor
		               FROM expense_items
		               WHERE expense_id IN (` + strings.Join(placeholders, ",") + `)`
		itemRows, err := exec.QueryContext(ctx, itemsQuery, args...)
		if err != nil {
			return fmt.Errorf("batch load itemized items: %w", err)
		}
		items := make([]itemMeta, 0)
		for itemRows.Next() {
			var it itemMeta
			if err := itemRows.Scan(&it.id, &it.expenseID, &it.quantity, &it.amountMinor); err != nil {
				_ = itemRows.Close()
				return fmt.Errorf("scan itemized item meta: %w", err)
			}
			items = append(items, it)
			itemCountByExp[it.expenseID]++
		}
		if err := itemRows.Err(); err != nil {
			_ = itemRows.Close()
			return fmt.Errorf("iterate itemized items: %w", err)
		}
		_ = itemRows.Close()

		if len(items) > 0 {
			claimsQuery := `SELECT DISTINCT c.item_id, c.unit_index
			                FROM expense_item_claims c
			                JOIN expense_items i ON i.id = c.item_id
			                WHERE i.expense_id IN (` + strings.Join(placeholders, ",") + `)`
			claimRows, err := exec.QueryContext(ctx, claimsQuery, args...)
			if err != nil {
				return fmt.Errorf("batch load claimed units: %w", err)
			}
			claimedUnits := make(map[string]map[int]struct{})
			for claimRows.Next() {
				var itemID string
				var unitIdx int
				if err := claimRows.Scan(&itemID, &unitIdx); err != nil {
					_ = claimRows.Close()
					return fmt.Errorf("scan claimed unit: %w", err)
				}
				if claimedUnits[itemID] == nil {
					claimedUnits[itemID] = make(map[int]struct{})
				}
				claimedUnits[itemID][unitIdx] = struct{}{}
			}
			if err := claimRows.Err(); err != nil {
				_ = claimRows.Close()
				return fmt.Errorf("iterate claimed units: %w", err)
			}
			_ = claimRows.Close()

			for _, it := range items {
				if it.quantity < 1 || it.amountMinor <= 0 {
					continue
				}
				claimed := claimedUnits[it.id]
				if len(claimed) == 0 {
					unclaimedByExp[it.expenseID] += it.amountMinor
					continue
				}
				if len(claimed) >= it.quantity {
					continue
				}
				qty := int64(it.quantity)
				base := it.amountMinor / qty
				rem := it.amountMinor % qty
				for u := 1; u <= it.quantity; u++ {
					if _, ok := claimed[u]; ok {
						continue
					}
					unitMinor := base
					if int64(u) <= rem {
						unitMinor++
					}
					unclaimedByExp[it.expenseID] += unitMinor
				}
			}
		}
	}

	// 2. Batch-load latest receipt_id attached to any expense.
	receiptByExp := make(map[string]string, len(allIDs))
	{
		placeholders := make([]string, len(allIDs))
		args := make([]any, len(allIDs))
		for i, id := range allIDs {
			placeholders[i] = "?"
			args[i] = id
		}
		q := `SELECT expense_id, id
		      FROM expense_receipts
		      WHERE expense_id IN (` + strings.Join(placeholders, ",") + `)
		      ORDER BY created_at DESC, id DESC`
		rows, err := exec.QueryContext(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("batch load expense receipts: %w", err)
		}
		for rows.Next() {
			var expID, rcpID string
			if err := rows.Scan(&expID, &rcpID); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan expense receipt summary: %w", err)
			}
			if _, exists := receiptByExp[expID]; !exists {
				receiptByExp[expID] = rcpID
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("iterate expense receipt summaries: %w", err)
		}
		_ = rows.Close()
	}

	for i := range expenses {
		if c, ok := itemCountByExp[expenses[i].ID]; ok {
			expenses[i].ItemCount = c
		}
		if u, ok := unclaimedByExp[expenses[i].ID]; ok {
			expenses[i].UnclaimedMinor = u
		}
		if rcpID, ok := receiptByExp[expenses[i].ID]; ok {
			v := rcpID
			expenses[i].ReceiptID = &v
		}
	}
	return nil
}

func loadSplitsForExpenses(ctx context.Context, exec queryExecutor, expenseIDs []string) (map[string][]domain.ExpenseSplit, error) {
	result := make(map[string][]domain.ExpenseSplit, len(expenseIDs))
	if len(expenseIDs) == 0 {
		return result, nil
	}

	placeholders := make([]string, len(expenseIDs))
	args := make([]any, len(expenseIDs))
	for i, id := range expenseIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := `SELECT expense_id, member_id, share_minor, input_value_minor, settled_minor, settled_at
	          FROM expense_splits
	          WHERE expense_id IN (` + strings.Join(placeholders, ",") + `)
	          ORDER BY expense_id ASC, member_id ASC`

	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load expense splits: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			sp           domain.ExpenseSplit
			inputVal     sql.NullInt64
			settledAtRaw any
		)
		if err := rows.Scan(
			&sp.ExpenseID,
			&sp.MemberID,
			&sp.ShareMinor,
			&inputVal,
			&sp.SettledMinor,
			&settledAtRaw,
		); err != nil {
			return nil, fmt.Errorf("scan expense split: %w", err)
		}
		if inputVal.Valid {
			v := inputVal.Int64
			sp.InputValueMinor = &v
		}
		sp.SettledAt, err = parseNullableStoreTime(settledAtRaw)
		if err != nil {
			return nil, fmt.Errorf("parse expense split settled_at: %w", err)
		}
		result[sp.ExpenseID] = append(result[sp.ExpenseID], sp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expense splits: %w", err)
	}
	return result, nil
}

func formatStoreTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func parseNullableStoreTime(v any) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	t, err := parseStoreTime(v)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func parseStoreTime(v any) (time.Time, error) {
	switch val := v.(type) {
	case time.Time:
		return val.UTC(), nil
	case string:
		return parseStoreTimeString(val)
	case []byte:
		return parseStoreTimeString(string(val))
	default:
		return time.Time{}, fmt.Errorf("unsupported time value %T", v)
	}
}

func parseStoreTimeString(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp format %q", s)
}

// sameCurrencyDecimals reports whether amounts stored in minor units of currency a mean
// the same thing in currency b (unknown codes are left to currency validation).
func sameCurrencyDecimals(a, b string) bool {
	infoA, okA := domain.LookupCurrency(a)
	infoB, okB := domain.LookupCurrency(b)
	return !okA || !okB || infoA.Decimals == infoB.Decimals
}
