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
	ErrSettlementNotFound      = errors.New("settlement not found")
	ErrAlreadySettled          = errors.New("nothing left to pay")
	ErrOverpayment             = errors.New("settlement amount exceeds the maximum allowed")
	ErrSettlementAlreadyVoided = errors.New("settlement is already voided")
	ErrSettlementSplitNotFound = errors.New("member split not found on expense")
	ErrSettlementSelfPayment   = errors.New("cannot record a settlement from a member to themselves")
	ErrSettlementFieldMismatch = errors.New("settlement field does not match target expense")
)

// OverpaymentError reports a settlement exceeding the authoritative maximum.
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

// CreateSettlementInput carries validated parameters for recording a payment.
type CreateSettlementInput struct {
	GroupID       string
	ExpenseID     string // optional; names the expense this payment is for
	FromMemberID  string
	ToMemberID    string // optional with ExpenseID, where it must match the payer
	Currency      string // optional with ExpenseID, where it must match settle_currency
	AmountMinor   *int64 // optional; defaults to the maximum allowed
	PaymentMethod string
	Note          *string
	CreatedBy     string
}

// ListSettlements returns settlements for groupID (excluding voided by default).
func (s *Store) ListSettlements(ctx context.Context, groupID string, includeVoided bool) ([]domain.Settlement, error) {
	return listSettlementsWithExec(ctx, s.readDB, groupID, includeVoided)
}

// ListSettlementsTx returns settlements for groupID within an existing transaction.
func (s *Store) ListSettlementsTx(ctx context.Context, tx *sql.Tx, groupID string, includeVoided bool) ([]domain.Settlement, error) {
	return listSettlementsWithExec(ctx, tx, groupID, includeVoided)
}

func listSettlementsWithExec(ctx context.Context, exec queryExecutor, groupID string, includeVoided bool) ([]domain.Settlement, error) {
	query := `SELECT id, group_id, from_member_id, to_member_id, currency, amount_minor,
	                 expense_id, payment_method, note, created_by, created_at, voided_at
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
	for rows.Next() {
		st, err := scanSettlementRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan settlement: %w", err)
		}
		settlements = append(settlements, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate settlements: %w", err)
	}

	return settlements, nil
}

// GetSettlement fetches a single settlement.
func (s *Store) GetSettlement(ctx context.Context, settlementID string) (*domain.Settlement, error) {
	return getSettlementWithExec(ctx, s.readDB, settlementID)
}

func getSettlementWithExec(ctx context.Context, exec queryExecutor, settlementID string) (*domain.Settlement, error) {
	row := exec.QueryRowContext(
		ctx,
		`SELECT id, group_id, from_member_id, to_member_id, currency, amount_minor,
		        expense_id, payment_method, note, created_by, created_at, voided_at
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

	return &st, nil
}

// CreateSettlement atomically records a payment. The payment always counts in the ledger; only the
// limit depends on what it is for:
//   - for an expense: the member's share minus what they already paid toward it, whatever their net;
//   - otherwise: what the sender owes the group, up to what the recipient is owed.
func (s *Store) CreateSettlement(ctx context.Context, in CreateSettlementInput) (*domain.Settlement, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin settlement tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	var (
		exp        *domain.Expense
		paidBefore int64
		shareMinor int64
		maxAllowed int64
	)
	if in.ExpenseID != "" {
		exp, err = getExpenseWithExec(ctx, tx, in.ExpenseID, false)
		if err != nil {
			return nil, err
		}
		if exp.GroupID != in.GroupID {
			return nil, ErrExpenseNotFound
		}
		if in, err = resolveExpensePayment(in, exp); err != nil {
			return nil, err
		}
		sp, ok := findSplit(exp.Splits, in.FromMemberID)
		if !ok {
			return nil, ErrSettlementSplitNotFound
		}
		shareMinor, paidBefore = sp.ShareMinor, sp.PaidMinor
		maxAllowed = shareMinor - paidBefore
	} else {
		if in.FromMemberID == in.ToMemberID {
			return nil, ErrSettlementSelfPayment
		}
		balances, err := loadGroupBalancesWithExec(ctx, tx, in.GroupID)
		if err != nil {
			return nil, err
		}
		nets := balances[in.Currency].NetByMember
		maxAllowed = min(-nets[in.FromMemberID], nets[in.ToMemberID])
	}

	if maxAllowed <= 0 {
		return nil, ErrAlreadySettled
	}
	amountMinor := maxAllowed
	if in.AmountMinor != nil {
		amountMinor = *in.AmountMinor
	}
	if amountMinor > maxAllowed {
		return nil, &OverpaymentError{MaxAllowedMinor: maxAllowed, RequestedMinor: amountMinor}
	}

	now := time.Now().UTC().Truncate(time.Second)
	settlementID := NewID("stl")
	var expenseVal, noteVal any
	if exp != nil {
		expenseVal = exp.ID
	}
	if in.Note != nil {
		noteVal = *in.Note
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO settlements (
			id, group_id, from_member_id, to_member_id, currency, amount_minor,
			expense_id, payment_method, note, created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		settlementID,
		in.GroupID,
		in.FromMemberID,
		in.ToMemberID,
		in.Currency,
		amountMinor,
		expenseVal,
		in.PaymentMethod,
		noteVal,
		in.CreatedBy,
		formatStoreTime(now),
	); err != nil {
		return nil, fmt.Errorf("insert settlement: %w", err)
	}

	st, err := getSettlementWithExec(ctx, tx, settlementID)
	if err != nil {
		return nil, err
	}
	if exp != nil {
		actor := auditActorForMutation(ctx, in.CreatedBy)
		paidAfter := paidBefore + amountMinor
		change := auditExpensePaymentChanges{
			SplitSettledBeforeMinor: &paidBefore,
			SplitSettledAfterMinor:  &paidAfter,
			SplitShareMinor:         &shareMinor,
			IsFullySettled:          paidAfter >= shareMinor,
		}
		if err := recordExpensePaymentTx(ctx, tx, st, domain.AuditActionSplitSettled, change, actor, now); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit settlement tx: %w", err)
	}
	return st, nil
}

// resolveExpensePayment fills in the recipient and currency from the expense and rejects any
// explicitly supplied value that contradicts it.
func resolveExpensePayment(in CreateSettlementInput, exp *domain.Expense) (CreateSettlementInput, error) {
	currency := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
	if in.ToMemberID != "" && in.ToMemberID != exp.PaidByMemberID {
		return in, fmt.Errorf("%w: to_member_id must match expense payer %s", ErrSettlementFieldMismatch, exp.PaidByMemberID)
	}
	if in.Currency != "" && in.Currency != currency {
		return in, fmt.Errorf("%w: currency must match expense settle_currency %s", ErrSettlementFieldMismatch, currency)
	}
	if in.FromMemberID == exp.PaidByMemberID {
		return in, ErrSettlementSelfPayment
	}
	in.ToMemberID = exp.PaidByMemberID
	in.Currency = currency
	return in, nil
}

func findSplit(splits []domain.ExpenseSplit, memberID string) (domain.ExpenseSplit, bool) {
	for _, sp := range splits {
		if sp.MemberID == memberID {
			return sp, true
		}
	}
	return domain.ExpenseSplit{}, false
}

// VoidSettlement atomically marks a settlement as voided. Balances and the amount paid toward an
// expense both ignore voided settlements, so nothing else needs reversing.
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

	var change auditExpensePaymentChanges
	if st.ExpenseID != nil {
		exp, err := getExpenseWithExec(ctx, tx, *st.ExpenseID, true)
		if err != nil {
			return nil, err
		}
		// A payment to a previous payer, or in a previous currency, doesn't count toward the split,
		// so the split's figures have nothing to do with this void.
		sp, ok := findSplit(exp.Splits, st.FromMemberID)
		if ok && st.ToMemberID == exp.PaidByMemberID && st.Currency == exp.SettleCurrency {
			paidAfter := sp.PaidMinor - st.AmountMinor
			change.SplitSettledBeforeMinor = &sp.PaidMinor
			change.SplitSettledAfterMinor = &paidAfter
			change.SplitShareMinor = &sp.ShareMinor
		}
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
	if st.ExpenseID != nil {
		// Actor is the caller who voided the settlement (never fall back to st.CreatedBy).
		actor, _ := AuditActorFromContext(ctx)
		if err := recordExpensePaymentTx(ctx, tx, st, domain.AuditActionSettlementVoided, change, actor, now); err != nil {
			return nil, err
		}
	}

	voided, err := getSettlementWithExec(ctx, tx, settlementID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit void settlement tx: %w", err)
	}
	return voided, nil
}

// recordExpensePaymentTx adds a payment made for (or undone from) an expense to that expense's
// history and touches its updated_at. change supplies the split figures, if any.
func recordExpensePaymentTx(
	ctx context.Context,
	tx *sql.Tx,
	st *domain.Settlement,
	action string,
	change auditExpensePaymentChanges,
	actor domain.AuditActor,
	now time.Time,
) error {
	memberNames, err := loadMemberNameMapTx(ctx, tx, st.GroupID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expenses SET updated_at = ? WHERE id = ?`,
		formatStoreTime(now),
		*st.ExpenseID,
	); err != nil {
		return fmt.Errorf("touch expense updated_at for settlement: %w", err)
	}

	change.SettlementID = st.ID
	change.FromMemberID = st.FromMemberID
	change.FromMemberName = memberNames[st.FromMemberID]
	change.ToMemberID = st.ToMemberID
	change.ToMemberName = memberNames[st.ToMemberID]
	change.AmountMinor = st.AmountMinor
	change.Currency = st.Currency
	change.PaymentMethod = st.PaymentMethod
	if st.Note != nil {
		change.Note = *st.Note
	}
	return insertAuditEventTx(ctx, tx, st.GroupID, *st.ExpenseID, actor, action, change, now)
}

// loadGroupBalancesWithExec computes the group's current balances from its expenses and payments.
func loadGroupBalancesWithExec(ctx context.Context, exec queryExecutor, groupID string) (map[string]split.CurrencyBalanceSummary, error) {
	members, err := loadGroupMembersWithPayoutWithExec(ctx, exec, groupID)
	if err != nil {
		return nil, err
	}
	expenses, err := listExpensesWithExec(ctx, exec, groupID, ExpenseFilter{})
	if err != nil {
		return nil, err
	}
	settlements, err := listSettlementsWithExec(ctx, exec, groupID, false)
	if err != nil {
		return nil, err
	}
	return split.ComputeGroupBalances(members, expenses, settlements), nil
}

// viewerExpenseFiguresWithExec returns how much to suggest viewerMemberID pays the payer of exp, and
// the viewer's net in its settle currency (positive when the group owes them). Unlike
// CreateSettlement's limit, a suggestion never exceeds what the viewer owes the group or what the
// payer is owed.
func viewerExpenseFiguresWithExec(
	ctx context.Context,
	exec queryExecutor,
	exp *domain.Expense,
	viewerMemberID string,
) (payableMinor, netMinor int64, err error) {
	balances, err := loadGroupBalancesWithExec(ctx, exec, exp.GroupID)
	if err != nil {
		return 0, 0, err
	}
	nets := balances[strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))].NetByMember
	netMinor = nets[viewerMemberID]
	sp, _ := findSplit(exp.Splits, viewerMemberID)
	return max(0, min(sp.ShareMinor-sp.PaidMinor, -netMinor, nets[exp.PaidByMemberID])), netMinor, nil
}

func scanSettlementRow(scanner expenseScanner) (domain.Settlement, error) {
	var (
		st           domain.Settlement
		expenseID    sql.NullString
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
		&expenseID,
		&st.PaymentMethod,
		&note,
		&st.CreatedBy,
		&createdAtRaw,
		&voidedAtRaw,
	); err != nil {
		return domain.Settlement{}, err
	}
	if expenseID.Valid {
		v := expenseID.String
		st.ExpenseID = &v
	}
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
