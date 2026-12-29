package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Sentinel errors returned by expense share-link operations.
var (
	ErrShareLinkNotFound = errors.New("expense share link not found")
	ErrShareLinkExpired  = errors.New("expense share link has expired")
	ErrShareLinkRevoked  = errors.New("expense share link has been revoked")
)

// CreateExpenseShareLink generates a 128-bit URL-safe scoped share link for an active expense.
func (s *Store) CreateExpenseShareLink(ctx context.Context, expenseID, createdBy string, expiresAt *time.Time) (*domain.ExpenseShareLink, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create share link tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := getExpenseWithExec(ctx, tx, expenseID, false); err != nil {
		return nil, err
	}

	link, err := createExpenseShareLinkTx(ctx, tx, expenseID, createdBy, expiresAt)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit create share link tx: %w", err)
	}
	return link, nil
}

func createExpenseShareLinkTx(ctx context.Context, tx *sql.Tx, expenseID, createdBy string, expiresAt *time.Time) (*domain.ExpenseShareLink, error) {
	token, err := generateInviteToken()
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	link := &domain.ExpenseShareLink{
		ID:        NewID("shl"),
		ExpenseID: expenseID,
		Token:     token,
		CreatedBy: createdBy,
		CreatedAt: now,
	}

	var expiresVal any
	if expiresAt != nil {
		exp := expiresAt.UTC().Truncate(time.Second)
		link.ExpiresAt = &exp
		expiresVal = formatStoreTime(exp)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO expense_share_links (id, expense_id, token, created_by, expires_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		link.ID,
		link.ExpenseID,
		link.Token,
		link.CreatedBy,
		expiresVal,
		formatStoreTime(link.CreatedAt),
	); err != nil {
		return nil, fmt.Errorf("insert expense share link: %w", err)
	}

	return link, nil
}

// ListExpenseShareLinks returns all share links created for an active expense, ordered newest first.
func (s *Store) ListExpenseShareLinks(ctx context.Context, expenseID string) ([]domain.ExpenseShareLink, error) {
	if _, err := getExpenseWithExec(ctx, s.db, expenseID, false); err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, expense_id, token, created_by, expires_at, revoked_at, created_at
		 FROM expense_share_links
		 WHERE expense_id = ?
		 ORDER BY created_at DESC, id DESC`,
		expenseID,
	)
	if err != nil {
		return nil, fmt.Errorf("list expense share links: %w", err)
	}
	defer rows.Close()

	links := make([]domain.ExpenseShareLink, 0)
	for rows.Next() {
		link, err := scanShareLinkRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan expense share link: %w", err)
		}
		links = append(links, *link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expense share links: %w", err)
	}
	return links, nil
}

// RevokeExpenseShareLink marks a share link as revoked so it can no longer be opened or claimed.
func (s *Store) RevokeExpenseShareLink(ctx context.Context, expenseID, linkID string) error {
	expenseID = strings.TrimSpace(expenseID)
	linkID = strings.TrimSpace(linkID)
	if expenseID == "" || linkID == "" {
		return ErrShareLinkNotFound
	}

	var exists int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM expense_share_links WHERE id = ? AND expense_id = ?`,
		linkID,
		expenseID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("check share link exists: %w", err)
	}
	if exists == 0 {
		return ErrShareLinkNotFound
	}

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := s.db.ExecContext(
		ctx,
		`UPDATE expense_share_links
		 SET revoked_at = COALESCE(revoked_at, ?)
		 WHERE id = ? AND expense_id = ?`,
		formatStoreTime(now),
		linkID,
		expenseID,
	); err != nil {
		return fmt.Errorf("revoke expense share link: %w", err)
	}
	return nil
}

// GetActiveShareLinkByToken validates token and returns the active share link and its non-deleted expense.
// Returns ErrShareLinkNotFound, ErrShareLinkRevoked, or ErrShareLinkExpired when invalid.
func (s *Store) GetActiveShareLinkByToken(ctx context.Context, token string) (*domain.ExpenseShareLink, *domain.Expense, error) {
	return getActiveShareLinkByTokenWithExec(ctx, s.db, token)
}

func getActiveShareLinkByTokenWithExec(ctx context.Context, exec queryExecutor, token string) (*domain.ExpenseShareLink, *domain.Expense, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil, ErrShareLinkNotFound
	}

	row := exec.QueryRowContext(
		ctx,
		`SELECT id, expense_id, token, created_by, expires_at, revoked_at, created_at
		 FROM expense_share_links
		 WHERE token = ?`,
		token,
	)
	link, err := scanShareLinkRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrShareLinkNotFound
		}
		return nil, nil, fmt.Errorf("lookup expense share link: %w", err)
	}

	if link.RevokedAt != nil {
		return nil, nil, ErrShareLinkRevoked
	}
	if link.ExpiresAt != nil && !link.ExpiresAt.After(time.Now().UTC()) {
		return nil, nil, ErrShareLinkExpired
	}

	exp, err := getExpenseWithExec(ctx, exec, link.ExpenseID, false)
	if err != nil {
		if errors.Is(err, ErrExpenseNotFound) {
			return nil, nil, ErrShareLinkNotFound
		}
		return nil, nil, err
	}

	return link, exp, nil
}

// IdentifyViaShareLink binds an authenticated user to a member seat on the share link's expense:
//   - If the user already belongs to the group, their existing access_scope ('group' or 'expense_only') is preserved.
//   - Otherwise, if claimMemberID is specified, that unclaimed placeholder seat is claimed with access_scope='expense_only'.
//   - Otherwise, a new group_members row is created with access_scope='expense_only'.
//
// In all cases an expense_share_grants row is recorded for (expense_id, member_id).
func (s *Store) IdentifyViaShareLink(
	ctx context.Context,
	token, userID, claimMemberID, displayName, paymentMethod, paymentHandle string,
) (*domain.GroupMember, *domain.ExpenseShareLink, error) {
	userID = strings.TrimSpace(userID)
	claimMemberID = strings.TrimSpace(claimMemberID)
	displayName = strings.TrimSpace(displayName)
	paymentMethod = strings.ToLower(strings.TrimSpace(paymentMethod))
	paymentHandle = strings.TrimSpace(paymentHandle)

	if userID == "" {
		return nil, nil, ErrNotFound
	}
	if paymentMethod != "" && !domain.IsValidPaymentMethod(paymentMethod, true) {
		return nil, nil, fmt.Errorf("invalid payment method %q", paymentMethod)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin identify via share link tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	link, exp, err := getActiveShareLinkByTokenWithExec(ctx, tx, token)
	if err != nil {
		return nil, nil, err
	}

	var userName string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, userID).Scan(&userName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, fmt.Errorf("lookup user for share link identify: %w", err)
	}

	if paymentMethod != "" || paymentHandle != "" {
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE users SET payment_method = ?, payment_handle = ? WHERE id = ?`,
			paymentMethod,
			paymentHandle,
			userID,
		); err != nil {
			return nil, nil, fmt.Errorf("update user payout info: %w", err)
		}
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatStoreTime(now)

	existingMemberID, _, err := lookupAnyMemberIDByUserWithExec(ctx, tx, exp.GroupID, userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, fmt.Errorf("check existing group member: %w", err)
	}

	var memberID string
	switch {
	case existingMemberID != "":
		// Preserve existing access_scope ('group' stays 'group', 'expense_only' stays 'expense_only').
		memberID = existingMemberID

	case claimMemberID != "":
		res, err := tx.ExecContext(
			ctx,
			`UPDATE group_members
			 SET user_id = ?, claimed_at = ?, access_scope = 'expense_only'
			 WHERE id = ? AND group_id = ? AND user_id IS NULL`,
			userID,
			nowStr,
			claimMemberID,
			exp.GroupID,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("claim placeholder seat via share link: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return nil, nil, fmt.Errorf("check claimed seat rows: %w", err)
		}
		if affected == 0 {
			return nil, nil, ErrSeatAlreadyClaimed
		}
		memberID = claimMemberID

	default:
		name := displayName
		if name == "" {
			name = strings.TrimSpace(userName)
		}
		if name == "" {
			return nil, nil, ErrInvalidName
		}
		memberID = NewID("mem")
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at)
			 VALUES (?, ?, ?, ?, ?, 'expense_only', ?, ?)`,
			memberID,
			exp.GroupID,
			userID,
			name,
			string(domain.MemberRoleMember),
			nowStr,
			nowStr,
		); err != nil {
			return nil, nil, fmt.Errorf("insert expense_only group member: %w", err)
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO expense_share_grants (expense_id, member_id, share_link_id, granted_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(expense_id, member_id) DO UPDATE SET
			share_link_id = excluded.share_link_id,
			granted_at = excluded.granted_at`,
		exp.ID,
		memberID,
		link.ID,
		nowStr,
	); err != nil {
		return nil, nil, fmt.Errorf("upsert expense share grant: %w", err)
	}

	member, err := getMemberByIDTx(ctx, tx, exp.GroupID, memberID)
	if err != nil {
		return nil, nil, fmt.Errorf("reload identified member: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit identify via share link tx: %w", err)
	}

	return member, link, nil
}

// HasExpenseShareGrant reports whether userID has access to expenseID either as a full
// group member (access_scope='group') or via an expense_share_grants row (access_scope='expense_only').
func (s *Store) HasExpenseShareGrant(ctx context.Context, expenseID, userID string) (string, domain.MemberAccessScope, bool, error) {
	expenseID = strings.TrimSpace(expenseID)
	userID = strings.TrimSpace(userID)
	if expenseID == "" || userID == "" {
		return "", "", false, nil
	}

	var groupID string
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT group_id FROM expenses WHERE id = ? AND deleted_at IS NULL`,
		expenseID,
	).Scan(&groupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", false, nil
		}
		return "", "", false, fmt.Errorf("lookup expense group for share grant: %w", err)
	}

	memberID, scope, err := lookupAnyMemberIDByUserWithExec(ctx, s.db, groupID, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", false, nil
		}
		return "", "", false, fmt.Errorf("lookup membership for share grant: %w", err)
	}

	if scope == domain.MemberAccessScopeGroup {
		return memberID, domain.MemberAccessScopeGroup, true, nil
	}

	var count int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM expense_share_grants WHERE expense_id = ? AND member_id = ?`,
		expenseID,
		memberID,
	).Scan(&count); err != nil {
		return "", "", false, fmt.Errorf("check expense share grant: %w", err)
	}
	if count == 0 {
		return "", "", false, nil
	}
	return memberID, domain.MemberAccessScopeExpenseOnly, true, nil
}

func scanShareLinkRow(scanner expenseScanner) (*domain.ExpenseShareLink, error) {
	var (
		link         domain.ExpenseShareLink
		expiresAtRaw any
		revokedAtRaw any
		createdAtRaw any
	)
	if err := scanner.Scan(
		&link.ID,
		&link.ExpenseID,
		&link.Token,
		&link.CreatedBy,
		&expiresAtRaw,
		&revokedAtRaw,
		&createdAtRaw,
	); err != nil {
		return nil, err
	}
	var err error
	link.ExpiresAt, err = parseNullableStoreTime(expiresAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse share link expires_at: %w", err)
	}
	link.RevokedAt, err = parseNullableStoreTime(revokedAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse share link revoked_at: %w", err)
	}
	link.CreatedAt, err = parseStoreTime(createdAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse share link created_at: %w", err)
	}
	return &link, nil
}
