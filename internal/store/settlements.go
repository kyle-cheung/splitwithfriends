package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
	"github.com/kyle-cheung/splitwithfriends/internal/split"
)

// Sentinel errors returned by settlement store operations.
var (
	ErrSettlementNotFound         = errors.New("settlement not found")
	ErrSettlementAlreadySettled   = errors.New("expense split is already fully settled")
	ErrAlreadySettled             = errors.New("balance is already settled")
	ErrMemberNetSettled           = errors.New("member has no remaining net balance owed in this currency")
	ErrOverpayment                = errors.New("settlement amount exceeds balance owed")
	ErrSettlementAlreadyVoided    = errors.New("settlement is already voided")
	ErrSettlementSplitNotFound    = errors.New("member split not found on expense")
	ErrSettlementExceedsRemaining = errors.New("settlement amount exceeds remaining unsettled share")
	ErrSettlementSelfPayment      = errors.New("cannot record a settlement from a member to themselves")
	ErrSettlementFieldMismatch    = errors.New("settlement field does not match target expense")
)

// OverpaymentError reports a balance_total or partial settlement exceeding the authoritative amount owed.
type OverpaymentError struct {
	MaxAllowedMinor int64
	RequestedMinor  int64
}

func (e *OverpaymentError) Error() string {
	return fmt.Sprintf("settlement amount %d exceeds maximum allowed %d", e.RequestedMinor, e.MaxAllowedMinor)
}

func (e *OverpaymentError) Unwrap() error {
	return ErrOverpayment
}

// CreateExpenseSplitSettlementInput carries validated parameters for a single-expense-split settlement.
type CreateExpenseSplitSettlementInput struct {
	GroupID       string
	ExpenseID     string
	FromMemberID  string
	ToMemberID    string // optional; if set, must match expense.PaidByMemberID
	Currency      string // optional; if set, must match expense.SettleCurrency
	AmountMinor   *int64 // optional; defaults to remaining unsettled share
	PaymentMethod string
	Note          *string
	CreatedBy     string
}

// CreateBalanceSettlementInput carries validated parameters for a balance_total or partial settlement.
type CreateBalanceSettlementInput struct {
	GroupID       string
	FromMemberID  string
	ToMemberID    string
	Currency      string
	AmountMinor   int64
	Mode          domain.SettlementMode // balance_total or partial
	PaymentMethod string
	Note          *string
	CreatedBy     string
}

// ListSettlements returns settlements for groupID (excluding voided by default) with split allocations.
func (s *Store) ListSettlements(ctx context.Context, groupID string, includeVoided bool) ([]domain.Settlement, error) {
	return listSettlementsWithExec(ctx, s.db, groupID, includeVoided)
}

// ListSettlementsTx returns settlements for groupID within an existing transaction.
func (s *Store) ListSettlementsTx(ctx context.Context, tx *sql.Tx, groupID string, includeVoided bool) ([]domain.Settlement, error) {
	return listSettlementsWithExec(ctx, tx, groupID, includeVoided)
}

func listSettlementsWithExec(ctx context.Context, exec queryExecutor, groupID string, includeVoided bool) ([]domain.Settlement, error) {
	query := `SELECT id, group_id, from_member_id, to_member_id, currency, amount_minor,
	                 mode, payment_method, note, created_by, created_at, voided_at
	          FROM settlements
	          WHERE group_id = ?`
	if !includeVoided {
		query += " AND voided_at IS NULL"
	}
	query += " ORDER BY created_at DESC, id DESC"

	rows, err := exec.QueryContext(ctx, query, groupID)
	if err != nil {
		return nil, fmt.Errorf("list settlements: %w", err)
	}
	defer rows.Close()

	settlements := make([]domain.Settlement, 0)
	ids := make([]string, 0)
	for rows.Next() {
		st, err := scanSettlementRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan settlement: %w", err)
		}
		st.Splits = []domain.SettlementSplit{}
		settlements = append(settlements, st)
		ids = append(ids, st.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate settlements: %w", err)
	}

	if len(ids) == 0 {
		return settlements, nil
	}

	allocsBySettlement, err := loadSettlementSplits(ctx, exec, ids)
	if err != nil {
		return nil, err
	}
	for i := range settlements {
		if allocs, ok := allocsBySettlement[settlements[i].ID]; ok {
			settlements[i].Splits = allocs
		}
	}
	return settlements, nil
}

// GetSettlement fetches a single settlement and its split allocations.
func (s *Store) GetSettlement(ctx context.Context, settlementID string) (*domain.Settlement, error) {
	return getSettlementWithExec(ctx, s.db, settlementID)
}

func getSettlementWithExec(ctx context.Context, exec queryExecutor, settlementID string) (*domain.Settlement, error) {
	row := exec.QueryRowContext(
		ctx,
		`SELECT id, group_id, from_member_id, to_member_id, currency, amount_minor,
		        mode, payment_method, note, created_by, created_at, voided_at
		 FROM settlements
		 WHERE id = ?`,
		settlementID,
	)
	st, err := scanSettlementRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrSettlementNotFound
		}
		return nil, fmt.Errorf("get settlement: %w", err)
	}

	allocsMap, err := loadSettlementSplits(ctx, exec, []string{st.ID})
	if err != nil {
		return nil, err
	}
	if allocs, ok := allocsMap[st.ID]; ok {
		st.Splits = allocs
	} else {
		st.Splits = []domain.SettlementSplit{}
	}
	return &st, nil
}

// CreateExpenseSplitSettlement atomically settles all or part of a single member's share of one expense.
// On ErrSettlementExceedsRemaining, the second return value holds the remaining unsettled minor units.
func (s *Store) CreateExpenseSplitSettlement(ctx context.Context, in CreateExpenseSplitSettlementInput) (*domain.Settlement, int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("begin expense split settlement tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, in.ExpenseID, false)
	if err != nil {
		return nil, 0, err
	}
	if exp.GroupID != in.GroupID {
		return nil, 0, ErrExpenseNotFound
	}

	toMemberID := exp.PaidByMemberID
	if in.ToMemberID != "" && in.ToMemberID != toMemberID {
		return nil, 0, fmt.Errorf("%w: to_member_id must match expense payer %s", ErrSettlementFieldMismatch, toMemberID)
	}
	if in.FromMemberID == toMemberID {
		return nil, 0, ErrSettlementSelfPayment
	}

	currency := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
	if in.Currency != "" && strings.ToUpper(strings.TrimSpace(in.Currency)) != currency {
		return nil, 0, fmt.Errorf("%w: currency must match expense settle_currency %s", ErrSettlementFieldMismatch, currency)
	}

	var shareMinor, settledMinor int64
	err = tx.QueryRowContext(
		ctx,
		`SELECT share_minor, settled_minor
		 FROM expense_splits
		 WHERE expense_id = ? AND member_id = ?`,
		exp.ID,
		in.FromMemberID,
	).Scan(&shareMinor, &settledMinor)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, ErrSettlementSplitNotFound
		}
		return nil, 0, fmt.Errorf("query expense split for settlement: %w", err)
	}

	remaining := shareMinor - settledMinor
	if remaining <= 0 {
		return nil, 0, ErrSettlementAlreadySettled
	}

	// Compute authoritative group balances inside the transaction to prevent double-paying
	// splits already cleared by simplified settlements.
	group, err := loadGroupSummaryWithExec(ctx, tx, in.GroupID)
	if err != nil {
		return nil, 0, err
	}
	members, err := loadGroupMembersWithPayoutWithExec(ctx, tx, in.GroupID)
	if err != nil {
		return nil, 0, err
	}
	groupExpenses, err := listExpensesWithExec(ctx, tx, in.GroupID, ExpenseFilter{})
	if err != nil {
		return nil, 0, err
	}
	groupSettlements, err := listSettlementsWithExec(ctx, tx, in.GroupID, false)
	if err != nil {
		return nil, 0, err
	}

	balancesByCur := split.ComputeGroupBalances(members, groupExpenses, groupSettlements, group.SimplifyDebts)
	summary := balancesByCur[currency]
	netFrom := summary.NetByMember[in.FromMemberID]
	netTo := summary.NetByMember[toMemberID]

	var unallocatedPaidFrom int64
	for _, existingStl := range groupSettlements {
		if existingStl.VoidedAt != nil || !strings.EqualFold(strings.TrimSpace(existingStl.Currency), currency) {
			continue
		}
		if existingStl.FromMemberID != in.FromMemberID {
			continue
		}
		var allocated int64
		for _, alloc := range existingStl.Splits {
			allocated += alloc.AmountMinor
		}
		if existingStl.AmountMinor > allocated {
			unallocatedPaidFrom += existingStl.AmountMinor - allocated
		}
	}

	if netFrom >= 0 && (netTo <= 0 || unallocatedPaidFrom > 0) {
		return nil, 0, ErrMemberNetSettled
	}

	maxPayable := remaining
	if netFrom < 0 {
		netOwed := -netFrom
		if netOwed < maxPayable {
			maxPayable = netOwed
		}
	}

	amountMinor := maxPayable
	if in.AmountMinor != nil {
		amountMinor = *in.AmountMinor
	}
	if amountMinor > maxPayable {
		return nil, maxPayable, ErrSettlementExceedsRemaining
	}

	now := time.Now().UTC().Truncate(time.Second)
	settlementID := NewID("stl")

	var noteVal any
	if in.Note != nil {
		noteVal = *in.Note
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO settlements (
			id, group_id, from_member_id, to_member_id, currency, amount_minor,
			mode, payment_method, note, created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		settlementID,
		in.GroupID,
		in.FromMemberID,
		toMemberID,
		currency,
		amountMinor,
		string(domain.SettlementModeExpenseSplit),
		in.PaymentMethod,
		noteVal,
		in.CreatedBy,
		formatStoreTime(now),
	); err != nil {
		return nil, 0, fmt.Errorf("insert settlement: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO settlement_splits (settlement_id, expense_id, member_id, amount_minor)
		 VALUES (?, ?, ?, ?)`,
		settlementID,
		exp.ID,
		in.FromMemberID,
		amountMinor,
	); err != nil {
		return nil, 0, fmt.Errorf("insert settlement split: %w", err)
	}

	newSettled := settledMinor + amountMinor
	var settledAtVal any
	if newSettled >= shareMinor {
		settledAtVal = formatStoreTime(now)
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expense_splits
		 SET settled_minor = ?, settled_at = COALESCE(?, settled_at)
		 WHERE expense_id = ? AND member_id = ?`,
		newSettled,
		settledAtVal,
		exp.ID,
		in.FromMemberID,
	); err != nil {
		return nil, 0, fmt.Errorf("update expense split settled_minor: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expenses SET updated_at = ? WHERE id = ?`,
		formatStoreTime(now),
		exp.ID,
	); err != nil {
		return nil, 0, fmt.Errorf("touch expense updated_at on split settlement: %w", err)
	}

	memberNames := make(map[string]string, len(members))
	for _, m := range members {
		memberNames[m.ID] = m.DisplayName
	}
	var noteStr string
	if in.Note != nil {
		noteStr = *in.Note
	}
	actor := auditActorForMutation(ctx, in.CreatedBy)
	if err := insertAuditEventTx(
		ctx,
		tx,
		in.GroupID,
		exp.ID,
		actor,
		domain.AuditActionSplitSettled,
		auditSplitSettledChanges{
			SettlementID:            settlementID,
			SettlementMode:          string(domain.SettlementModeExpenseSplit),
			FromMemberID:            in.FromMemberID,
			FromMemberName:          memberNames[in.FromMemberID],
			ToMemberID:              toMemberID,
			ToMemberName:            memberNames[toMemberID],
			AmountMinor:             amountMinor,
			SettlementTotalMinor:    amountMinor,
			Currency:                currency,
			PaymentMethod:           in.PaymentMethod,
			Note:                    noteStr,
			SplitSettledBeforeMinor: settledMinor,
			SplitSettledAfterMinor:  newSettled,
			SplitShareMinor:         shareMinor,
			IsFullySettled:          newSettled >= shareMinor,
		},
		now,
	); err != nil {
		return nil, 0, err
	}

	st, err := getSettlementWithExec(ctx, tx, settlementID)
	if err != nil {
		return nil, 0, err
	}

	if err := tx.Commit(); err != nil {
		return nil, 0, fmt.Errorf("commit expense split settlement tx: %w", err)
	}

	return st, maxPayable - amountMinor, nil
}

// CreateBalanceSettlement atomically records a balance_total or partial settlement
// and FIFO-allocates it across unsettled pairwise expense splits in the group.
func (s *Store) CreateBalanceSettlement(ctx context.Context, in CreateBalanceSettlementInput) (*domain.Settlement, error) {
	if in.FromMemberID == in.ToMemberID {
		return nil, ErrSettlementSelfPayment
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin balance settlement tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	currency := strings.ToUpper(strings.TrimSpace(in.Currency))

	group, err := loadGroupSummaryWithExec(ctx, tx, in.GroupID)
	if err != nil {
		return nil, err
	}
	members, err := loadGroupMembersWithPayoutWithExec(ctx, tx, in.GroupID)
	if err != nil {
		return nil, err
	}
	groupExpenses, err := listExpensesWithExec(ctx, tx, in.GroupID, ExpenseFilter{})
	if err != nil {
		return nil, err
	}
	groupSettlements, err := listSettlementsWithExec(ctx, tx, in.GroupID, false)
	if err != nil {
		return nil, err
	}

	balancesByCur := split.ComputeGroupBalances(members, groupExpenses, groupSettlements, group.SimplifyDebts)
	var maxOwed int64
	if summary, ok := balancesByCur[currency]; ok {
		for _, tr := range summary.DirectTransfers {
			if tr.FromMemberID == in.FromMemberID && tr.ToMemberID == in.ToMemberID && tr.AmountMinor > maxOwed {
				maxOwed = tr.AmountMinor
			}
		}
		if group.SimplifyDebts {
			for _, tr := range summary.SimplifiedTransfers {
				if tr.FromMemberID == in.FromMemberID && tr.ToMemberID == in.ToMemberID && tr.AmountMinor > maxOwed {
					maxOwed = tr.AmountMinor
				}
			}
		}
	}

	if maxOwed <= 0 {
		return nil, ErrAlreadySettled
	}
	if in.AmountMinor > maxOwed {
		return nil, &OverpaymentError{
			MaxAllowedMinor: maxOwed,
			RequestedMinor:  in.AmountMinor,
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	settlementID := NewID("stl")

	var noteVal any
	if in.Note != nil {
		noteVal = *in.Note
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO settlements (
			id, group_id, from_member_id, to_member_id, currency, amount_minor,
			mode, payment_method, note, created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		settlementID,
		in.GroupID,
		in.FromMemberID,
		in.ToMemberID,
		currency,
		in.AmountMinor,
		string(in.Mode),
		in.PaymentMethod,
		noteVal,
		in.CreatedBy,
		formatStoreTime(now),
	); err != nil {
		return nil, fmt.Errorf("insert balance settlement: %w", err)
	}

	allocations := split.AllocatePairwiseSettlement(
		groupExpenses,
		in.FromMemberID,
		in.ToMemberID,
		currency,
		in.AmountMinor,
	)

	touchedExpenses := make(map[string]struct{}, len(allocations))
	memberNames := make(map[string]string, len(members))
	for _, m := range members {
		memberNames[m.ID] = m.DisplayName
	}
	var noteStr string
	if in.Note != nil {
		noteStr = *in.Note
	}
	actor := auditActorForMutation(ctx, in.CreatedBy)
	for _, alloc := range allocations {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO settlement_splits (settlement_id, expense_id, member_id, amount_minor)
			 VALUES (?, ?, ?, ?)`,
			settlementID,
			alloc.ExpenseID,
			alloc.MemberID,
			alloc.AmountMinor,
		); err != nil {
			return nil, fmt.Errorf("insert balance settlement split: %w", err)
		}

		var shareMinor, settledMinor int64
		if err := tx.QueryRowContext(
			ctx,
			`SELECT share_minor, settled_minor FROM expense_splits WHERE expense_id = ? AND member_id = ?`,
			alloc.ExpenseID,
			alloc.MemberID,
		).Scan(&shareMinor, &settledMinor); err != nil {
			return nil, fmt.Errorf("read expense split for allocation: %w", err)
		}

		newSettled := settledMinor + alloc.AmountMinor
		if newSettled > shareMinor {
			newSettled = shareMinor
		}
		var settledAtVal any
		if newSettled >= shareMinor {
			settledAtVal = formatStoreTime(now)
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE expense_splits
			 SET settled_minor = ?, settled_at = COALESCE(?, settled_at)
			 WHERE expense_id = ? AND member_id = ?`,
			newSettled,
			settledAtVal,
			alloc.ExpenseID,
			alloc.MemberID,
		); err != nil {
			return nil, fmt.Errorf("increment expense split settled_minor: %w", err)
		}
		touchedExpenses[alloc.ExpenseID] = struct{}{}

		if err := insertAuditEventTx(
			ctx,
			tx,
			in.GroupID,
			alloc.ExpenseID,
			actor,
			domain.AuditActionSplitSettled,
			auditSplitSettledChanges{
				SettlementID:            settlementID,
				SettlementMode:          string(in.Mode),
				FromMemberID:            in.FromMemberID,
				FromMemberName:          memberNames[in.FromMemberID],
				ToMemberID:              in.ToMemberID,
				ToMemberName:            memberNames[in.ToMemberID],
				AmountMinor:             alloc.AmountMinor,
				SettlementTotalMinor:    in.AmountMinor,
				Currency:                currency,
				PaymentMethod:           in.PaymentMethod,
				Note:                    noteStr,
				SplitSettledBeforeMinor: settledMinor,
				SplitSettledAfterMinor:  newSettled,
				SplitShareMinor:         shareMinor,
				IsFullySettled:          newSettled >= shareMinor,
			},
			now,
		); err != nil {
			return nil, err
		}
	}

	for expenseID := range touchedExpenses {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE expenses SET updated_at = ? WHERE id = ?`,
			formatStoreTime(now),
			expenseID,
		); err != nil {
			return nil, fmt.Errorf("touch expense updated_at on balance settlement: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit balance settlement tx: %w", err)
	}

	return s.GetSettlement(ctx, settlementID)
}

// VoidSettlement atomically marks a settlement as voided and reverses every
// linked settlement_splits allocation from expense_splits.settled_minor.
func (s *Store) VoidSettlement(ctx context.Context, settlementID string) (*domain.Settlement, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin void settlement tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	st, err := getSettlementWithExec(ctx, tx, settlementID)
	if err != nil {
		return nil, err
	}
	if st.VoidedAt != nil {
		return nil, ErrSettlementAlreadyVoided
	}

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE settlements SET voided_at = ? WHERE id = ?`,
		formatStoreTime(now),
		settlementID,
	); err != nil {
		return nil, fmt.Errorf("mark settlement voided: %w", err)
	}

	touchedExpenses := make(map[string]struct{}, len(st.Splits))
	memberNames, err := loadMemberNameMapTx(ctx, tx, st.GroupID)
	if err != nil {
		return nil, err
	}
	// Actor is the caller who voided the settlement (never fall back to st.CreatedBy).
	actor, _ := AuditActorFromContext(ctx)
	for _, alloc := range st.Splits {
		var (
			shareMinor   int64
			settledMinor int64
			settledAtRaw any
		)
		err := tx.QueryRowContext(
			ctx,
			`SELECT share_minor, settled_minor, settled_at
			 FROM expense_splits
			 WHERE expense_id = ? AND member_id = ?`,
			alloc.ExpenseID,
			alloc.MemberID,
		).Scan(&shareMinor, &settledMinor, &settledAtRaw)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return nil, fmt.Errorf("read expense split for void rollback: %w", err)
		}

		newSettled := settledMinor - alloc.AmountMinor
		if newSettled < 0 {
			newSettled = 0
		}

		var settledAtVal any
		if newSettled >= shareMinor && shareMinor > 0 && settledAtRaw != nil {
			if parsed, parseErr := parseStoreTime(settledAtRaw); parseErr == nil {
				settledAtVal = formatStoreTime(parsed)
			}
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE expense_splits
			 SET settled_minor = ?, settled_at = ?
			 WHERE expense_id = ? AND member_id = ?`,
			newSettled,
			settledAtVal,
			alloc.ExpenseID,
			alloc.MemberID,
		); err != nil {
			return nil, fmt.Errorf("rollback expense split settled_minor: %w", err)
		}
		touchedExpenses[alloc.ExpenseID] = struct{}{}

		if err := insertAuditEventTx(
			ctx,
			tx,
			st.GroupID,
			alloc.ExpenseID,
			actor,
			domain.AuditActionSettlementVoided,
			auditSettlementVoidedChanges{
				SettlementID:            st.ID,
				SettlementMode:          string(st.Mode),
				FromMemberID:            st.FromMemberID,
				FromMemberName:          memberNames[st.FromMemberID],
				ToMemberID:              st.ToMemberID,
				ToMemberName:            memberNames[st.ToMemberID],
				AmountMinor:             alloc.AmountMinor,
				SettlementTotalMinor:    st.AmountMinor,
				Currency:                st.Currency,
				PaymentMethod:           st.PaymentMethod,
				SplitSettledBeforeMinor: settledMinor,
				SplitSettledAfterMinor:  newSettled,
				SplitShareMinor:         shareMinor,
			},
			now,
		); err != nil {
			return nil, err
		}
	}

	for expenseID := range touchedExpenses {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE expenses SET updated_at = ? WHERE id = ?`,
			formatStoreTime(now),
			expenseID,
		); err != nil {
			return nil, fmt.Errorf("touch expense updated_at on void settlement: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit void settlement tx: %w", err)
	}

	return s.GetSettlement(ctx, settlementID)
}

// ComputeViewerExpensePayable returns the net-aware payable minor amount for viewerMemberID
// on expenseID, capping at min(expenseRemainingMinor, max(0, -viewerNetMinor)) and marking
// viewerNetSettled=true when the viewer's net group balance in the expense's settle currency
// is already >= 0 despite an unsettled individual split.
func (s *Store) ComputeViewerExpensePayable(ctx context.Context, groupID, expenseID, viewerMemberID string) (*int64, bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, fmt.Errorf("begin compute viewer payable tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	exp, err := getExpenseWithExec(ctx, tx, expenseID, false)
	if err != nil {
		return nil, false, err
	}
	if exp.GroupID != groupID {
		return nil, false, ErrExpenseNotFound
	}
	return computeViewerExpensePayableWithExec(ctx, tx, groupID, exp, viewerMemberID)
}

func computeViewerExpensePayableWithExec(
	ctx context.Context,
	exec queryExecutor,
	groupID string,
	exp *domain.Expense,
	viewerMemberID string,
) (*int64, bool, error) {
	viewerMemberID = strings.TrimSpace(viewerMemberID)
	if exp == nil || viewerMemberID == "" {
		return nil, false, nil
	}
	if viewerMemberID == exp.PaidByMemberID {
		zero := int64(0)
		return &zero, false, nil
	}

	var remaining int64
	for _, sp := range exp.Splits {
		if sp.MemberID == viewerMemberID {
			if sp.ShareMinor > sp.SettledMinor {
				remaining = sp.ShareMinor - sp.SettledMinor
			}
			break
		}
	}
	if remaining <= 0 {
		zero := int64(0)
		return &zero, false, nil
	}

	group, err := loadGroupSummaryWithExec(ctx, exec, groupID)
	if err != nil {
		return nil, false, err
	}
	members, err := loadGroupMembersWithPayoutWithExec(ctx, exec, groupID)
	if err != nil {
		return nil, false, err
	}
	groupExpenses, err := listExpensesWithExec(ctx, exec, groupID, ExpenseFilter{})
	if err != nil {
		return nil, false, err
	}
	groupSettlements, err := listSettlementsWithExec(ctx, exec, groupID, false)
	if err != nil {
		return nil, false, err
	}

	currency := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
	balancesByCur := split.ComputeGroupBalances(members, groupExpenses, groupSettlements, group.SimplifyDebts)
	viewerNetMinor := balancesByCur[currency].NetByMember[viewerMemberID]
	if viewerNetMinor >= 0 {
		zero := int64(0)
		return &zero, true, nil
	}

	netOwed := -viewerNetMinor
	payable := remaining
	if netOwed < payable {
		payable = netOwed
	}
	return &payable, false, nil
}

func scanSettlementRow(scanner expenseScanner) (domain.Settlement, error) {
	var (
		st           domain.Settlement
		modeRaw      string
		note         sql.NullString
		createdAtRaw any
		voidedAtRaw  any
	)
	if err := scanner.Scan(
		&st.ID,
		&st.GroupID,
		&st.FromMemberID,
		&st.ToMemberID,
		&st.Currency,
		&st.AmountMinor,
		&modeRaw,
		&st.PaymentMethod,
		&note,
		&st.CreatedBy,
		&createdAtRaw,
		&voidedAtRaw,
	); err != nil {
		return domain.Settlement{}, err
	}
	st.Mode = domain.SettlementMode(modeRaw)
	if note.Valid {
		v := note.String
		st.Note = &v
	}
	var err error
	st.CreatedAt, err = parseStoreTime(createdAtRaw)
	if err != nil {
		return domain.Settlement{}, fmt.Errorf("parse settlement created_at: %w", err)
	}
	st.VoidedAt, err = parseNullableStoreTime(voidedAtRaw)
	if err != nil {
		return domain.Settlement{}, fmt.Errorf("parse settlement voided_at: %w", err)
	}
	return st, nil
}

func loadSettlementSplits(ctx context.Context, exec queryExecutor, settlementIDs []string) (map[string][]domain.SettlementSplit, error) {
	result := make(map[string][]domain.SettlementSplit, len(settlementIDs))
	if len(settlementIDs) == 0 {
		return result, nil
	}

	placeholders := make([]string, len(settlementIDs))
	args := make([]any, len(settlementIDs))
	for i, id := range settlementIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := `SELECT settlement_id, expense_id, member_id, amount_minor
	          FROM settlement_splits
	          WHERE settlement_id IN (` + strings.Join(placeholders, ",") + `)
	          ORDER BY settlement_id ASC, expense_id ASC, member_id ASC`

	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("load settlement splits: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var sp domain.SettlementSplit
		if err := rows.Scan(&sp.SettlementID, &sp.ExpenseID, &sp.MemberID, &sp.AmountMinor); err != nil {
			return nil, fmt.Errorf("scan settlement split: %w", err)
		}
		result[sp.SettlementID] = append(result[sp.SettlementID], sp)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate settlement splits: %w", err)
	}
	return result, nil
}
