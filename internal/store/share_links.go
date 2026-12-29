package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Sentinel error returned when a share token does not match any active expense.
var ErrShareLinkNotFound = errors.New("expense share link not found")

// SharedExpensePreview bundles non-sensitive group metadata with a live itemized expense detail
// for rendering a shared expense link (/e/{token}). Never includes invite_token or share_token.
type SharedExpensePreview struct {
	GroupID   string                 `json:"group_id"`
	GroupName string                 `json:"group_name"`
	Detail    *ItemizedExpenseDetail `json:"detail"`
}

func generateShareToken() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate expense share token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

// GetOrCreateExpenseShareToken returns the durable share_token for an active expense,
// lazily creating a 256-bit crypto/rand base64url token when none exists or when reset is true.
func (s *Store) GetOrCreateExpenseShareToken(ctx context.Context, expenseID string, reset bool) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin get/create share token tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	token, err := getOrCreateExpenseShareTokenTx(ctx, tx, expenseID, reset)
	if err != nil {
		return "", err
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit get/create share token tx: %w", err)
	}
	return token, nil
}

func getOrCreateExpenseShareTokenTx(ctx context.Context, tx *sql.Tx, expenseID string, reset bool) (string, error) {
	expenseID = strings.TrimSpace(expenseID)
	if expenseID == "" {
		return "", ErrExpenseNotFound
	}

	var existing sql.NullString
	if err := tx.QueryRowContext(
		ctx,
		`SELECT share_token FROM expenses WHERE id = ? AND deleted_at IS NULL`,
		expenseID,
	).Scan(&existing); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrExpenseNotFound
		}
		return "", fmt.Errorf("lookup expense share token: %w", err)
	}

	if !reset && existing.Valid && strings.TrimSpace(existing.String) != "" {
		return existing.String, nil
	}

	token, err := generateShareToken()
	if err != nil {
		return "", err
	}

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := tx.ExecContext(
		ctx,
		`UPDATE expenses SET share_token = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		token,
		formatStoreTime(now),
		expenseID,
	); err != nil {
		return "", fmt.Errorf("persist expense share token: %w", err)
	}
	return token, nil
}

// GetExpenseIDByShareToken resolves a durable share_token to its active expenseID and groupID.
func (s *Store) GetExpenseIDByShareToken(ctx context.Context, token string) (expenseID string, groupID string, err error) {
	return getExpenseIDByShareTokenWithExec(ctx, s.db, token)
}

func getExpenseIDByShareTokenWithExec(ctx context.Context, exec queryExecutor, token string) (string, string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", "", ErrShareLinkNotFound
	}

	var expenseID, groupID string
	if err := exec.QueryRowContext(
		ctx,
		`SELECT id, group_id FROM expenses WHERE share_token = ? AND deleted_at IS NULL`,
		token,
	).Scan(&expenseID, &groupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", ErrShareLinkNotFound
		}
		return "", "", fmt.Errorf("lookup expense by share token: %w", err)
	}
	return expenseID, groupID, nil
}

// GetSharedExpensePreview loads the group name, live itemized expense detail, items, claims,
// eligible members, and summary for a valid share token without exposing sensitive tokens.
func (s *Store) GetSharedExpensePreview(ctx context.Context, token string) (*SharedExpensePreview, error) {
	expenseID, groupID, err := getExpenseIDByShareTokenWithExec(ctx, s.db, token)
	if err != nil {
		return nil, err
	}

	var groupName string
	if err := s.db.QueryRowContext(ctx, `SELECT name FROM groups WHERE id = ?`, groupID).Scan(&groupName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrShareLinkNotFound
		}
		return nil, fmt.Errorf("lookup group name for shared preview: %w", err)
	}

	detail, err := getItemizedExpenseDetailWithExec(ctx, s.db, expenseID)
	if err != nil {
		return nil, err
	}

	return &SharedExpensePreview{
		GroupID:   groupID,
		GroupName: groupName,
		Detail:    detail,
	}, nil
}

// GrantExpenseShareAccess binds an authenticated user to a member seat on the expense
// identified by token while enforcing expense_only isolation:
//   - If the user is already a full group member (access_scope='group'), returns that member
//     directly without downgrading access_scope.
//   - If the user already has an expense_only seat in the group, ensures expense_share_grants
//     exists for this expense and returns that member.
//   - If claimMemberID != "", atomically claims that unclaimed placeholder seat (user_id IS NULL)
//     with access_scope='expense_only' and records expense_share_grants.
//   - Otherwise creates a new group_members row with access_scope='expense_only' and records
//     expense_share_grants.
func (s *Store) GrantExpenseShareAccess(
	ctx context.Context,
	token, userID, claimMemberID, displayName string,
) (member *domain.GroupMember, expenseID string, groupID string, err error) {
	userID = strings.TrimSpace(userID)
	claimMemberID = strings.TrimSpace(claimMemberID)
	displayName = strings.TrimSpace(displayName)
	if userID == "" {
		return nil, "", "", ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", "", fmt.Errorf("begin grant expense share access tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	expenseID, groupID, err = getExpenseIDByShareTokenWithExec(ctx, tx, token)
	if err != nil {
		return nil, "", "", err
	}

	var userName string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM users WHERE id = ?`, userID).Scan(&userName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", "", ErrNotFound
		}
		return nil, "", "", fmt.Errorf("lookup user for share grant: %w", err)
	}

	existingMemberID, existingScope, err := lookupAnyMemberIDByUserWithExec(ctx, tx, groupID, userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", fmt.Errorf("check existing group member: %w", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatStoreTime(now)

	var memberID string
	needsGrant := true

	switch {
	case existingMemberID != "" && existingScope == domain.MemberAccessScopeGroup:
		// Full group members keep full group access without downgrading.
		memberID = existingMemberID
		needsGrant = false

	case existingMemberID != "":
		// Existing expense_only member in this group: grant access to this expense as well.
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
			groupID,
		)
		if err != nil {
			return nil, "", "", fmt.Errorf("claim placeholder seat via share token: %w", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return nil, "", "", fmt.Errorf("check claimed seat rows: %w", err)
		}
		if affected == 0 {
			return nil, "", "", ErrSeatAlreadyClaimed
		}
		memberID = claimMemberID

	default:
		name := displayName
		if name == "" {
			name = strings.TrimSpace(userName)
		}
		if name == "" {
			return nil, "", "", ErrInvalidName
		}
		memberID = NewID("mem")
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at)
			 VALUES (?, ?, ?, ?, ?, 'expense_only', ?, ?)`,
			memberID,
			groupID,
			userID,
			name,
			string(domain.MemberRoleMember),
			nowStr,
			nowStr,
		); err != nil {
			return nil, "", "", fmt.Errorf("insert expense_only group member: %w", err)
		}
	}

	if needsGrant {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO expense_share_grants (expense_id, member_id, granted_at)
			 VALUES (?, ?, ?)
			 ON CONFLICT(expense_id, member_id) DO UPDATE SET granted_at = excluded.granted_at`,
			expenseID,
			memberID,
			nowStr,
		); err != nil {
			return nil, "", "", fmt.Errorf("upsert expense share grant: %w", err)
		}
	}

	member, err = getMemberByIDTx(ctx, tx, groupID, memberID)
	if err != nil {
		return nil, "", "", fmt.Errorf("reload granted member: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, "", "", fmt.Errorf("commit grant expense share access tx: %w", err)
	}
	return member, expenseID, groupID, nil
}

// CanUserAccessExpense verifies whether userID can access expenseID:
//   - Returns (member, true, nil) for full group members (access_scope='group').
//   - Returns (member, false, nil) for expense_only users with an expense_share_grants row for expenseID.
//   - Returns (nil, false, ErrExpenseNotFound) if the expense does not exist or is soft-deleted.
//   - Returns (nil, false, ErrForbidden) otherwise.
func (s *Store) CanUserAccessExpense(ctx context.Context, expenseID, userID string) (member *domain.GroupMember, isFullGroupMember bool, err error) {
	expenseID = strings.TrimSpace(expenseID)
	userID = strings.TrimSpace(userID)
	if expenseID == "" {
		return nil, false, ErrExpenseNotFound
	}
	if userID == "" {
		return nil, false, ErrForbidden
	}

	var groupID string
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT group_id FROM expenses WHERE id = ? AND deleted_at IS NULL`,
		expenseID,
	).Scan(&groupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrExpenseNotFound
		}
		return nil, false, fmt.Errorf("lookup expense group for access check: %w", err)
	}

	memberID, scope, err := lookupAnyMemberIDByUserWithExec(ctx, s.db, groupID, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrForbidden
		}
		return nil, false, fmt.Errorf("lookup membership for expense access: %w", err)
	}

	if scope == domain.MemberAccessScopeGroup {
		member, err = getMemberByIDWithExec(ctx, s.db, groupID, memberID)
		if err != nil {
			return nil, false, fmt.Errorf("load full group member: %w", err)
		}
		return member, true, nil
	}

	var granted int
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(1) FROM expense_share_grants WHERE expense_id = ? AND member_id = ?`,
		expenseID,
		memberID,
	).Scan(&granted); err != nil {
		return nil, false, fmt.Errorf("check expense share grant: %w", err)
	}
	if granted == 0 {
		return nil, false, ErrForbidden
	}

	member, err = getMemberByIDWithExec(ctx, s.db, groupID, memberID)
	if err != nil {
		return nil, false, fmt.Errorf("load granted expense_only member: %w", err)
	}
	return member, false, nil
}
