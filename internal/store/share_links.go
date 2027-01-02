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

// ErrShareLinkNotFound is returned when a share token is unknown, reset, or its expense is deleted.
var ErrShareLinkNotFound = errors.New("expense share link not found")

// SharedExpensePreview bundles non-sensitive group metadata with a live itemized expense detail
// for rendering a shared expense link (/e/{token}). Never includes invite_token or share_token.
type SharedExpensePreview struct {
	GroupID            string                 `json:"group_id"`
	GroupName          string                 `json:"group_name"`
	Detail             *ItemizedExpenseDetail `json:"detail"`
	ClaimableMemberIDs []string               `json:"claimable_member_ids"`
	ViewerPayableMinor *int64                 `json:"viewer_payable_minor,omitempty"`
	ViewerNetMinor     *int64                 `json:"viewer_net_minor,omitempty"`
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

// ResetExpenseShareToken rotates an expense's durable share_token and revokes
// expense_share_grants for legacy expense_only guests on that expense. People who already
// joined the group through the link keep their membership.
func (s *Store) ResetExpenseShareToken(ctx context.Context, expenseID string) (string, error) {
	return s.GetOrCreateExpenseShareToken(ctx, expenseID, true)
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

	if reset {
		if _, err := tx.ExecContext(
			ctx,
			`DELETE FROM expense_share_grants
			 WHERE expense_id = ?
			   AND member_id IN (
			       SELECT id FROM group_members WHERE access_scope = 'expense_only'
			   )`,
			expenseID,
		); err != nil {
			return "", fmt.Errorf("revoke expense_only grants on share token reset: %w", err)
		}
	}

	return token, nil
}

// GetExpenseIDByShareToken resolves a durable share_token to its active expenseID and groupID.
func (s *Store) GetExpenseIDByShareToken(ctx context.Context, token string) (expenseID string, groupID string, err error) {
	return getExpenseIDByShareTokenWithExec(ctx, s.readDB, token)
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
// eligible members, claimable placeholder IDs, and summary for a valid share token inside a
// consistent read-only snapshot without exposing sensitive tokens.
func (s *Store) GetSharedExpensePreview(ctx context.Context, token string) (*SharedExpensePreview, error) {
	return s.GetSharedExpensePreviewForUser(ctx, token, "")
}

// GetSharedExpensePreviewForUser loads a consistent read-only snapshot of the shared expense
// preview and, when viewerUserID has access to the expense, populates ViewerPayableMinor and
// ViewerNetMinor so guests who are already square are never prompted to pay again.
func (s *Store) GetSharedExpensePreviewForUser(ctx context.Context, token, viewerUserID string) (*SharedExpensePreview, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin shared preview read tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	expenseID, groupID, err := getExpenseIDByShareTokenWithExec(ctx, tx, token)
	if err != nil {
		return nil, err
	}

	var groupName string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM groups WHERE id = ?`, groupID).Scan(&groupName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrShareLinkNotFound
		}
		return nil, fmt.Errorf("lookup group name for shared preview: %w", err)
	}

	detail, err := getItemizedExpenseDetailWithExec(ctx, tx, expenseID)
	if err != nil {
		return nil, err
	}

	// Every unclaimed seat can be picked, as on an invite link. The preview carries only the
	// seat's name, never anything about its activity on other expenses.
	claimableIDs := make([]string, 0)
	for _, m := range detail.Members {
		if m.UserID == nil {
			claimableIDs = append(claimableIDs, m.ID)
		}
	}

	preview := &SharedExpensePreview{
		GroupID:            groupID,
		GroupName:          groupName,
		Detail:             detail,
		ClaimableMemberIDs: claimableIDs,
	}

	viewerUserID = strings.TrimSpace(viewerUserID)
	if viewerUserID != "" {
		viewerMember, _, accessErr := canUserAccessExpenseWithExec(ctx, tx, expenseID, groupID, viewerUserID)
		if accessErr == nil && viewerMember != nil {
			payable, net, err := viewerExpenseFiguresWithExec(ctx, tx, detail.Expense, viewerMember.ID)
			if err != nil {
				return nil, err
			}
			preview.ViewerPayableMinor = &payable
			preview.ViewerNetMinor = &net
		} else if accessErr != nil && !errors.Is(accessErr, ErrForbidden) {
			return nil, accessErr
		}
	}

	return preview, nil
}

// GrantExpenseShareAccess joins an authenticated user to the group of the expense identified by
// token, with the same access an invite link gives (access_scope='group'):
//   - A full group member is returned unchanged.
//   - claimMemberID != "" atomically claims that unclaimed seat (ErrSeatAlreadyClaimed if taken).
//   - Otherwise a new seat is created, named displayName or the user's name.
//
// A legacy bill-only (expense_only) guest is upgraded in place, keeping claims, splits and
// settlements; if they pick a different unclaimed seat, their seat is merged into it as on an
// invite join (ErrSeatMergeConflict when both seats are on the same expense or settlement).
// No expense_only seats are created.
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

	existingID, existingScope, err := lookupExistingMembershipTx(ctx, tx, groupID, userID)
	if err != nil {
		return nil, "", "", err
	}

	nowStr := formatStoreTime(time.Now().UTC().Truncate(time.Second))
	memberID := existingID
	switch {
	case existingID != "" && existingScope == domain.MemberAccessScopeGroup:
		// Full group members are unchanged.
	case claimMemberID != "":
		if err := claimSeatTx(ctx, tx, groupID, userID, claimMemberID, existingID, existingScope, nowStr); err != nil {
			return nil, "", "", err
		}
		memberID = claimMemberID
	default:
		name := displayName
		if name == "" && existingID == "" {
			name = strings.TrimSpace(userName)
			if name == "" {
				return nil, "", "", ErrInvalidName
			}
		}
		memberID, err = joinAsNewMemberTx(ctx, tx, groupID, userID, name, existingID, existingScope, nowStr)
		if err != nil {
			return nil, "", "", err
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

	// One read snapshot, so the expense lookup and the membership checks agree.
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, fmt.Errorf("begin expense access read tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var groupID string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT group_id FROM expenses WHERE id = ? AND deleted_at IS NULL`,
		expenseID,
	).Scan(&groupID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrExpenseNotFound
		}
		return nil, false, fmt.Errorf("lookup expense group for access check: %w", err)
	}

	return canUserAccessExpenseWithExec(ctx, tx, expenseID, groupID, userID)
}

func canUserAccessExpenseWithExec(ctx context.Context, exec queryExecutor, expenseID, groupID, userID string) (*domain.GroupMember, bool, error) {
	memberID, scope, err := lookupAnyMemberIDByUserWithExec(ctx, exec, groupID, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrForbidden
		}
		return nil, false, fmt.Errorf("lookup membership for expense access: %w", err)
	}

	if scope == domain.MemberAccessScopeGroup {
		member, err := getMemberByIDWithExec(ctx, exec, groupID, memberID)
		if err != nil {
			return nil, false, fmt.Errorf("load full group member: %w", err)
		}
		return member, true, nil
	}

	var granted int
	if err := exec.QueryRowContext(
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

	member, err := getMemberByIDWithExec(ctx, exec, groupID, memberID)
	if err != nil {
		return nil, false, fmt.Errorf("load granted expense_only member: %w", err)
	}
	return member, false, nil
}
