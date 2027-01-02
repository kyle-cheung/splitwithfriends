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

// RotateInviteToken replaces a group's invite_token with a freshly generated 128-bit URL-safe token.
func (s *Store) RotateInviteToken(ctx context.Context, groupID string) (string, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return "", ErrNotFound
	}

	token, err := generateInviteToken()
	if err != nil {
		return "", err
	}

	res, err := s.db.ExecContext(
		ctx,
		`UPDATE groups SET invite_token = ? WHERE id = ?`,
		token,
		groupID,
	)
	if err != nil {
		return "", fmt.Errorf("rotate invite token: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("check rotated group rows: %w", err)
	}
	if affected == 0 {
		return "", ErrNotFound
	}

	return token, nil
}

// CountBackfillEligibleExpenses counts non-deleted expenses in groupID with split_type='equal',
// split_scope='all_group', and no payments made for that expense.
func (s *Store) CountBackfillEligibleExpenses(ctx context.Context, groupID string) (int, error) {
	var count int
	err := s.readDB.QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM expenses e
		 WHERE e.group_id = ?
		   AND e.deleted_at IS NULL
		   AND e.split_type = 'equal'
		   AND e.split_scope = 'all_group'
		   AND NOT EXISTS (
		       SELECT 1
		       FROM settlements s
		       WHERE s.expense_id = e.id AND s.voided_at IS NULL
		   )`,
		strings.TrimSpace(groupID),
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count backfill eligible expenses: %w", err)
	}
	return count, nil
}

// JoinGroupClaimSeat atomically claims an unclaimed placeholder seat in the group
// identified by token. Returns ErrSeatAlreadyClaimed if the seat does not exist or was already claimed.
func (s *Store) JoinGroupClaimSeat(ctx context.Context, token, userID, memberID string) (*domain.Group, *domain.GroupMember, error) {
	token = strings.TrimSpace(token)
	userID = strings.TrimSpace(userID)
	memberID = strings.TrimSpace(memberID)
	if token == "" {
		return nil, nil, ErrInvalidInviteToken
	}
	if userID == "" {
		return nil, nil, ErrNotFound
	}
	if memberID == "" {
		return nil, nil, ErrSeatAlreadyClaimed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin claim seat tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	group, err := getGroupByTokenTx(ctx, tx, token)
	if err != nil {
		return nil, nil, err
	}

	existingID, existingScope, err := lookupExistingMembershipTx(ctx, tx, group.ID, userID)
	if err != nil {
		return nil, nil, err
	}
	if existingID != "" && existingScope == domain.MemberAccessScopeGroup {
		return nil, nil, ErrAlreadyMember
	}

	nowStr := formatGroupTime(time.Now().UTC().Truncate(time.Second))
	if err := claimSeatTx(ctx, tx, group.ID, userID, memberID, existingID, existingScope, nowStr); err != nil {
		return nil, nil, err
	}

	member, err := getMemberByIDTx(ctx, tx, group.ID, memberID)
	if err != nil {
		return nil, nil, fmt.Errorf("reload claimed member: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit claim seat tx: %w", err)
	}

	return group, member, nil
}

// JoinGroupAsNewMember atomically adds userID as a new claimed member of the group identified
// by token. When backfillHistorical is true, eligible historical all_group equal expenses are
// recalculated via split.BackfillEqualExpense and updated in the same transaction.
func (s *Store) JoinGroupAsNewMember(
	ctx context.Context,
	token, userID, displayName string,
	backfillHistorical bool,
) (*domain.Group, *domain.GroupMember, int, error) {
	token = strings.TrimSpace(token)
	userID = strings.TrimSpace(userID)
	displayName = strings.TrimSpace(displayName)
	if token == "" {
		return nil, nil, 0, ErrInvalidInviteToken
	}
	if userID == "" {
		return nil, nil, 0, ErrNotFound
	}
	if displayName == "" {
		return nil, nil, 0, ErrInvalidName
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("begin join new member tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	group, err := getGroupByTokenTx(ctx, tx, token)
	if err != nil {
		return nil, nil, 0, err
	}

	existingID, existingScope, err := lookupExistingMembershipTx(ctx, tx, group.ID, userID)
	if err != nil {
		return nil, nil, 0, err
	}
	if existingID != "" && existingScope == domain.MemberAccessScopeGroup {
		return nil, nil, 0, ErrAlreadyMember
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatGroupTime(now)
	memberID, err := joinAsNewMemberTx(ctx, tx, group.ID, userID, displayName, existingID, existingScope, nowStr)
	if err != nil {
		return nil, nil, 0, err
	}

	backfilledCount := 0
	if backfillHistorical {
		actor, _ := AuditActorFromContext(ctx)
		if strings.TrimSpace(actor.UserID) == "" {
			actor.UserID = userID
		}
		actor.MemberID = memberID
		if strings.TrimSpace(actor.Name) == "" {
			actor.Name = displayName
		}
		backfilledCount, err = backfillEligibleExpensesTx(ctx, tx, group.ID, memberID, displayName, "invite_join", actor, now)
		if err != nil {
			return nil, nil, 0, err
		}
	}

	member, err := getMemberByIDTx(ctx, tx, group.ID, memberID)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("reload joined member: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, 0, fmt.Errorf("commit join new member tx: %w", err)
	}

	return group, member, backfilledCount, nil
}

func getGroupByTokenTx(ctx context.Context, tx *sql.Tx, token string) (*domain.Group, error) {
	row := tx.QueryRowContext(
		ctx,
		`SELECT id, name, emoji, default_currency, available_currencies, default_split_type,
		        invite_token, created_by, created_at
		 FROM groups
		 WHERE invite_token = ?`,
		token,
	)
	g, err := scanGroup(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrInvalidInviteToken
		}
		return nil, fmt.Errorf("lookup group by invite token: %w", err)
	}
	return g, nil
}

func lookupExistingMembershipTx(ctx context.Context, tx *sql.Tx, groupID, userID string) (string, domain.MemberAccessScope, error) {
	var memberID, scopeRaw string
	err := tx.QueryRowContext(
		ctx,
		`SELECT id, access_scope FROM group_members WHERE group_id = ? AND user_id = ?`,
		groupID,
		userID,
	).Scan(&memberID, &scopeRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", nil
		}
		return "", "", fmt.Errorf("check existing membership: %w", err)
	}
	return memberID, domain.MemberAccessScope(scopeRaw), nil
}

// claimSeatTx gives userID the unclaimed seat memberID with full group access. It is shared by the
// invite and bill-link joins; callers handle users who are already full members first. A bill-only
// (expense_only) seat the user already holds is upgraded in place when it is the picked seat, and
// otherwise merged into the picked seat (ErrSeatMergeConflict when both are on the same expense or
// settlement). Returns ErrSeatAlreadyClaimed when the seat is taken or not in the group.
func claimSeatTx(
	ctx context.Context,
	tx *sql.Tx,
	groupID, userID, memberID, existingID string,
	existingScope domain.MemberAccessScope,
	nowStr string,
) error {
	if existingID != "" && existingScope == domain.MemberAccessScopeExpenseOnly {
		if existingID == memberID {
			return upgradeExpenseOnlyMemberTx(ctx, tx, groupID, existingID, "", nowStr)
		}
		var placeholderCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM group_members WHERE id = ? AND group_id = ? AND user_id IS NULL`,
			memberID,
			groupID,
		).Scan(&placeholderCount); err != nil {
			return fmt.Errorf("check placeholder seat: %w", err)
		}
		if placeholderCount == 0 {
			return ErrSeatAlreadyClaimed
		}
		merged, err := tryMergeExpenseOnlySeatTx(ctx, tx, existingID, memberID)
		if err != nil {
			return err
		}
		if !merged {
			return ErrSeatMergeConflict
		}
	}

	res, err := tx.ExecContext(
		ctx,
		`UPDATE group_members
		 SET user_id = ?, claimed_at = ?, access_scope = 'group'
		 WHERE id = ? AND group_id = ? AND user_id IS NULL`,
		userID,
		nowStr,
		memberID,
		groupID,
	)
	if err != nil {
		return fmt.Errorf("claim placeholder seat: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check claimed seat rows: %w", err)
	}
	if affected == 0 {
		return ErrSeatAlreadyClaimed
	}
	return nil
}

// joinAsNewMemberTx adds userID to the group with full access under displayName, shared by the
// invite and bill-link joins. A bill-only (expense_only) seat the user already holds is upgraded in
// place instead, keeping its claims, splits and settlements. Returns the member ID.
func joinAsNewMemberTx(
	ctx context.Context,
	tx *sql.Tx,
	groupID, userID, displayName, existingID string,
	existingScope domain.MemberAccessScope,
	nowStr string,
) (string, error) {
	if existingID != "" && existingScope == domain.MemberAccessScopeExpenseOnly {
		return existingID, upgradeExpenseOnlyMemberTx(ctx, tx, groupID, existingID, displayName, nowStr)
	}
	memberID := NewID("mem")
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at)
		 VALUES (?, ?, ?, ?, ?, 'group', ?, ?)`,
		memberID,
		groupID,
		userID,
		displayName,
		string(domain.MemberRoleMember),
		nowStr,
		nowStr,
	); err != nil {
		return "", fmt.Errorf("insert joined member: %w", err)
	}
	return memberID, nil
}

// upgradeExpenseOnlyMemberTx gives a bill-only seat full group access in place. An empty
// displayName keeps the seat's current name.
func upgradeExpenseOnlyMemberTx(ctx context.Context, tx *sql.Tx, groupID, memberID, displayName, nowStr string) error {
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE group_members
		 SET access_scope = 'group',
		     display_name = COALESCE(NULLIF(?, ''), display_name),
		     claimed_at = COALESCE(claimed_at, ?)
		 WHERE id = ? AND group_id = ?`,
		displayName,
		nowStr,
		memberID,
		groupID,
	); err != nil {
		return fmt.Errorf("upgrade expense_only member to full group access: %w", err)
	}
	return nil
}

func tryMergeExpenseOnlySeatTx(ctx context.Context, tx *sql.Tx, fromMemberID, toMemberID string) (bool, error) {
	// Refuse merge if fromMemberID has overlapping expense_splits or expense_item_claims
	// on the same expense with toMemberID, or settlements between the two seats.
	var conflictCount int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT (
			SELECT COUNT(1) FROM expense_splits a
			INNER JOIN expense_splits b ON b.expense_id = a.expense_id AND b.member_id = ?
			WHERE a.member_id = ?
		) + (
			SELECT COUNT(1) FROM expense_item_claims a
			INNER JOIN expense_items ia ON ia.id = a.item_id
			INNER JOIN expense_item_claims b ON b.member_id = ?
			INNER JOIN expense_items ib ON ib.id = b.item_id AND ib.expense_id = ia.expense_id
			WHERE a.member_id = ?
		) + (
			SELECT COUNT(1) FROM settlements
			WHERE (from_member_id = ? AND to_member_id = ?)
			   OR (from_member_id = ? AND to_member_id = ?)
		)`,
		toMemberID,
		fromMemberID,
		toMemberID,
		fromMemberID,
		fromMemberID,
		toMemberID,
		toMemberID,
		fromMemberID,
	).Scan(&conflictCount); err != nil {
		return false, fmt.Errorf("check seat merge conflicts: %w", err)
	}
	if conflictCount > 0 {
		return false, nil
	}

	if _, err := tx.ExecContext(ctx, `UPDATE expenses SET paid_by_member_id = ? WHERE paid_by_member_id = ?`, toMemberID, fromMemberID); err != nil {
		return false, fmt.Errorf("reassign expenses during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE expense_splits SET member_id = ? WHERE member_id = ?`, toMemberID, fromMemberID); err != nil {
		return false, fmt.Errorf("reassign expense_splits during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE settlements SET from_member_id = ? WHERE from_member_id = ?`, toMemberID, fromMemberID); err != nil {
		return false, fmt.Errorf("reassign settlement from_member_id during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE settlements SET to_member_id = ? WHERE to_member_id = ?`, toMemberID, fromMemberID); err != nil {
		return false, fmt.Errorf("reassign settlement to_member_id during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO expense_item_claims (item_id, unit_index, member_id)
		 SELECT item_id, unit_index, ? FROM expense_item_claims WHERE member_id = ?`,
		toMemberID,
		fromMemberID,
	); err != nil {
		return false, fmt.Errorf("reassign item claims during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM expense_item_claims WHERE member_id = ?`, fromMemberID); err != nil {
		return false, fmt.Errorf("cleanup old item claims during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT OR IGNORE INTO expense_share_grants (expense_id, member_id, granted_at)
		 SELECT expense_id, ?, granted_at FROM expense_share_grants WHERE member_id = ?`,
		toMemberID,
		fromMemberID,
	); err != nil {
		return false, fmt.Errorf("reassign share grants during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM expense_share_grants WHERE member_id = ?`, fromMemberID); err != nil {
		return false, fmt.Errorf("cleanup old share grants during seat merge: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE id = ?`, fromMemberID); err != nil {
		return false, fmt.Errorf("delete merged expense_only seat: %w", err)
	}
	return true, nil
}

func getMemberByIDTx(ctx context.Context, tx *sql.Tx, groupID, memberID string) (*domain.GroupMember, error) {
	return getMemberByIDWithExec(ctx, tx, groupID, memberID)
}

func getMemberByIDWithExec(ctx context.Context, exec queryExecutor, groupID, memberID string) (*domain.GroupMember, error) {
	row := exec.QueryRowContext(
		ctx,
		`SELECT gm.id, gm.group_id, gm.user_id, gm.display_name, gm.role, gm.access_scope,
		        COALESCE(u.payment_method, ''), COALESCE(u.payment_handle, ''),
		        gm.joined_at, gm.claimed_at
		 FROM group_members gm
		 LEFT JOIN users u ON u.id = gm.user_id
		 WHERE gm.group_id = ? AND gm.id = ?`,
		groupID,
		memberID,
	)
	return scanGroupMember(row)
}

func backfillEligibleExpensesTx(
	ctx context.Context,
	tx *sql.Tx,
	groupID, newMemberID, addedMemberName, source string,
	actor domain.AuditActor,
	now time.Time,
) (int, error) {
	nowStr := formatGroupTime(now)
	rows, err := tx.QueryContext(
		ctx,
		`SELECT e.id, e.group_id, e.title, e.paid_currency, e.paid_amount_minor,
		        e.settle_currency, e.settle_amount_minor, e.fx_rate_micros, e.fx_source,
		        e.paid_by_member_id, e.split_type, e.split_scope, e.expense_date,
		        e.created_by, e.created_at, e.updated_at, e.deleted_at
		 FROM expenses e
		 WHERE e.group_id = ?
		   AND e.deleted_at IS NULL
		   AND e.split_type = 'equal'
		   AND e.split_scope = 'all_group'
		   AND NOT EXISTS (
		       SELECT 1
		       FROM settlements s
		       WHERE s.expense_id = e.id AND s.voided_at IS NULL
		   )
		 ORDER BY e.expense_date ASC, e.id ASC`,
		groupID,
	)
	if err != nil {
		return 0, fmt.Errorf("query backfill eligible expenses: %w", err)
	}

	var expenses []domain.Expense
	for rows.Next() {
		exp, err := scanExpenseForBackfill(rows)
		if err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan backfill eligible expense: %w", err)
		}
		expenses = append(expenses, exp)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("iterate backfill eligible expenses: %w", err)
	}
	_ = rows.Close()

	memberNames, err := loadMemberNameMapTx(ctx, tx, groupID)
	if err != nil {
		return 0, err
	}
	if addedMemberName == "" {
		addedMemberName = memberNames[newMemberID]
	}

	backfilledCount := 0
	for i := range expenses {
		exp := &expenses[i]
		existing, err := loadSplitsForExpenses(ctx, tx, []string{exp.ID})
		if err != nil {
			return 0, err
		}
		exp.Splits = existing[exp.ID]

		recalculated, changed, err := split.BackfillEqualExpense(*exp, newMemberID)
		if err != nil {
			return 0, fmt.Errorf("recalculate backfill splits for expense %s: %w", exp.ID, err)
		}
		if !changed {
			continue
		}

		if err := replaceExpenseSplitsTx(ctx, tx, exp.ID, recalculated); err != nil {
			return 0, fmt.Errorf("save backfilled splits for expense %s: %w", exp.ID, err)
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE expenses SET updated_at = ? WHERE id = ?`,
			nowStr,
			exp.ID,
		); err != nil {
			return 0, fmt.Errorf("touch backfilled expense %s updated_at: %w", exp.ID, err)
		}

		splitDiffs, _ := computeSplitDiffs(exp.Splits, recalculated, memberNames)
		if err := insertAuditEventTx(
			ctx,
			tx,
			groupID,
			exp.ID,
			actor,
			domain.AuditActionBackfilled,
			auditExpenseBackfilledChanges{
				AddedMemberID:   newMemberID,
				AddedMemberName: addedMemberName,
				Source:          source,
				SettleCurrency:  exp.SettleCurrency,
				Splits:          splitDiffs,
			},
			now,
		); err != nil {
			return 0, err
		}

		backfilledCount++
	}

	return backfilledCount, nil
}

func scanExpenseForBackfill(row groupRowScanner) (domain.Expense, error) {
	var (
		exp           domain.Expense
		fxRateMicros  sql.NullInt64
		fxSource      sql.NullString
		splitTypeRaw  string
		splitScopeRaw string
		createdAtRaw  any
		updatedAtRaw  any
		deletedAtRaw  any
	)
	if err := row.Scan(
		&exp.ID,
		&exp.GroupID,
		&exp.Title,
		&exp.PaidCurrency,
		&exp.PaidAmountMinor,
		&exp.SettleCurrency,
		&exp.SettleAmountMinor,
		&fxRateMicros,
		&fxSource,
		&exp.PaidByMemberID,
		&splitTypeRaw,
		&splitScopeRaw,
		&exp.ExpenseDate,
		&exp.CreatedBy,
		&createdAtRaw,
		&updatedAtRaw,
		&deletedAtRaw,
	); err != nil {
		return domain.Expense{}, err
	}

	if fxRateMicros.Valid {
		v := fxRateMicros.Int64
		exp.FXRateMicros = &v
	}
	if fxSource.Valid {
		src := domain.FXSource(fxSource.String)
		exp.FXSource = &src
	}
	exp.SplitType = domain.SplitType(splitTypeRaw)
	exp.SplitScope = domain.SplitScope(splitScopeRaw)

	var err error
	exp.CreatedAt, err = parseGroupTime(createdAtRaw)
	if err != nil {
		return domain.Expense{}, fmt.Errorf("parse expense created_at: %w", err)
	}
	exp.UpdatedAt, err = parseGroupTime(updatedAtRaw)
	if err != nil {
		return domain.Expense{}, fmt.Errorf("parse expense updated_at: %w", err)
	}
	exp.DeletedAt, err = parseNullableGroupTime(deletedAtRaw)
	if err != nil {
		return domain.Expense{}, fmt.Errorf("parse expense deleted_at: %w", err)
	}
	return exp, nil
}
