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

// Sentinel errors returned by expense share link operations.
var (
	ErrShareLinkNotFound       = errors.New("expense share link not found")
	ErrSeatRequiresGroupInvite = fmt.Errorf("%w: seat has activity on other group expenses and requires a group invite link to claim", ErrConflict)
)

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
// expense_share_grants for expense_only guests on that expense while preserving
// full group members' access.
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

	participatingOnExpense := make(map[string]struct{})
	if detail.Expense != nil {
		participatingOnExpense[detail.Expense.PaidByMemberID] = struct{}{}
		for _, sp := range detail.Expense.Splits {
			participatingOnExpense[sp.MemberID] = struct{}{}
		}
	}
	for _, it := range detail.Items {
		for _, c := range it.Claims {
			participatingOnExpense[c.MemberID] = struct{}{}
		}
	}

	claimableIDs := make([]string, 0)
	filteredMembers := make([]domain.GroupMember, 0, len(detail.Members))
	for _, m := range detail.Members {
		if m.UserID != nil {
			filteredMembers = append(filteredMembers, m)
			continue
		}
		hasOtherActivity, err := placeholderHasOtherGroupActivityTx(ctx, tx, groupID, m.ID, expenseID)
		if err != nil {
			return nil, err
		}
		if !hasOtherActivity {
			claimableIDs = append(claimableIDs, m.ID)
			filteredMembers = append(filteredMembers, m)
		} else if _, onThisExpense := participatingOnExpense[m.ID]; onThisExpense {
			// Keep display metadata for placeholders already participating on this expense,
			// but omit them from ClaimableMemberIDs and reject claiming them via share link.
			filteredMembers = append(filteredMembers, m)
		}
	}
	detail.Members = filteredMembers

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
		var placeholderCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM group_members WHERE id = ? AND group_id = ? AND user_id IS NULL`,
			claimMemberID,
			groupID,
		).Scan(&placeholderCount); err != nil {
			return nil, "", "", fmt.Errorf("check placeholder seat via share token: %w", err)
		}
		if placeholderCount == 0 {
			return nil, "", "", ErrSeatAlreadyClaimed
		}

		hasOtherActivity, err := placeholderHasOtherGroupActivityTx(ctx, tx, groupID, claimMemberID, expenseID)
		if err != nil {
			return nil, "", "", err
		}
		if hasOtherActivity {
			return nil, "", "", ErrSeatRequiresGroupInvite
		}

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

// placeholderHasOtherGroupActivityTx reports whether memberID has any activity (payer, split
// participant, item claimant, or settlement party) on any other non-deleted expense or
// non-voided settlement in groupID outside excludeExpenseID.
func placeholderHasOtherGroupActivityTx(ctx context.Context, exec queryExecutor, groupID, memberID, excludeExpenseID string) (bool, error) {
	var hasActivity int
	err := exec.QueryRowContext(
		ctx,
		`SELECT CASE WHEN
			EXISTS (
				SELECT 1 FROM expenses
				WHERE group_id = ? AND deleted_at IS NULL AND id != ? AND paid_by_member_id = ?
			)
			OR EXISTS (
				SELECT 1 FROM expense_splits es
				JOIN expenses e ON e.id = es.expense_id
				WHERE e.group_id = ? AND e.deleted_at IS NULL AND e.id != ? AND es.member_id = ?
			)
			OR EXISTS (
				SELECT 1 FROM expense_item_claims eic
				JOIN expense_items ei ON ei.id = eic.item_id
				JOIN expenses e ON e.id = ei.expense_id
				WHERE e.group_id = ? AND e.deleted_at IS NULL AND e.id != ? AND eic.member_id = ?
			)
			OR EXISTS (
				SELECT 1 FROM settlements s
				WHERE s.group_id = ? AND s.voided_at IS NULL
				  AND (s.from_member_id = ? OR s.to_member_id = ?)
				  AND (s.expense_id IS NULL OR s.expense_id != ?)
			)
		THEN 1 ELSE 0 END`,
		groupID, excludeExpenseID, memberID,
		groupID, excludeExpenseID, memberID,
		groupID, excludeExpenseID, memberID,
		groupID, memberID, memberID, excludeExpenseID,
	).Scan(&hasActivity)
	if err != nil {
		return false, fmt.Errorf("check placeholder other group activity: %w", err)
	}
	return hasActivity != 0, nil
}
