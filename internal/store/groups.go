package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Sentinel errors returned by group, member, and invite store operations.
var (
	ErrNotFound                 = errors.New("not found")
	ErrConflict                 = errors.New("conflict")
	ErrInvalidName              = errors.New("name must not be empty")
	ErrInvalidEmoji             = errors.New("invalid group emoji")
	ErrInvalidCurrency          = errors.New("unsupported currency")
	ErrInvalidSplitType         = errors.New("invalid split type")
	ErrInvalidRole              = errors.New("invalid member role")
	ErrCannotPromoteExpenseOnly = fmt.Errorf("%w: cannot promote an expense_only member to group owner", ErrInvalidRole)
	ErrMemberHasActivity        = errors.New("member has existing expenses or settlements")
	ErrAlreadyMember            = errors.New("user is already a member of this group")
	ErrSeatAlreadyClaimed       = errors.New("member seat is already claimed or does not exist")
	ErrSeatMergeConflict        = fmt.Errorf("%w: cannot merge expense_only seat into placeholder due to overlapping expenses or settlements", ErrConflict)
	ErrInvalidInviteToken       = errors.New("invalid invite token")
	ErrCannotRemoveLastOwner    = errors.New("cannot remove the last owner of a group")
)

// CreateGroupInput holds parameters for creating a new expense group.
type CreateGroupInput struct {
	UserID              string
	UserName            string
	Name                string
	Emoji               string
	DefaultCurrency     string
	AvailableCurrencies []string
	DefaultSplitType    domain.SplitType
	InitialMemberNames  []string
}

// GroupPatch specifies optional fields to update on an existing group.
type GroupPatch struct {
	Name                *string
	Emoji               *string
	DefaultCurrency     *string
	AvailableCurrencies *[]string
	DefaultSplitType    *domain.SplitType
}

type groupRowScanner interface {
	Scan(dest ...any) error
}

// CreateGroup creates a new expense group, inserts the creator as a claimed owner member,
// and creates any initialMemberNames as unclaimed placeholder seats in a single transaction.
func (s *Store) CreateGroup(
	ctx context.Context,
	in CreateGroupInput,
) (*domain.Group, []domain.GroupMember, error) {
	userID := strings.TrimSpace(in.UserID)
	if userID == "" {
		return nil, nil, ErrNotFound
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, nil, ErrInvalidName
	}

	emoji, err := domain.ValidateGroupEmoji(in.Emoji)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidEmoji, err)
	}

	userName := strings.TrimSpace(in.UserName)
	if userName == "" {
		return nil, nil, ErrInvalidName
	}

	defCur, availCurs, err := normalizeCurrencies(in.DefaultCurrency, in.AvailableCurrencies)
	if err != nil {
		return nil, nil, err
	}

	defaultSplit := in.DefaultSplitType
	if defaultSplit == "" {
		defaultSplit = domain.SplitTypeEqual
	}
	if !defaultSplit.IsValidGroupDefault() {
		return nil, nil, fmt.Errorf("%w: %q", ErrInvalidSplitType, defaultSplit)
	}

	availJSON, err := json.Marshal(availCurs)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal available_currencies: %w", err)
	}

	inviteToken, err := generateInviteToken()
	if err != nil {
		return nil, nil, err
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatGroupTime(now)

	group := &domain.Group{
		ID:                  NewID("grp"),
		Name:                name,
		Emoji:               emoji,
		DefaultCurrency:     defCur,
		AvailableCurrencies: availCurs,
		DefaultSplitType:    defaultSplit,
		InviteToken:         inviteToken,
		CreatedBy:           userID,
		CreatedAt:           now,
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("begin create group tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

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
		return nil, nil, fmt.Errorf("insert group: %w", err)
	}

	var ownerPaymentMethod, ownerPaymentHandle string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT payment_method, payment_handle FROM users WHERE id = ?`,
		userID,
	).Scan(&ownerPaymentMethod, &ownerPaymentHandle); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, fmt.Errorf("lookup creator user: %w", err)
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
		PaymentMethod: ownerPaymentMethod,
		PaymentHandle: ownerPaymentHandle,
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
		return nil, nil, fmt.Errorf("insert group owner member: %w", err)
	}

	members := make([]domain.GroupMember, 0, 1+len(in.InitialMemberNames))
	members = append(members, ownerMember)

	for _, rawName := range in.InitialMemberNames {
		displayName := strings.TrimSpace(rawName)
		if displayName == "" {
			continue
		}
		placeholder := domain.GroupMember{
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
			placeholder.ID,
			placeholder.GroupID,
			placeholder.DisplayName,
			string(placeholder.Role),
			nowStr,
		); err != nil {
			return nil, nil, fmt.Errorf("insert initial placeholder member: %w", err)
		}
		members = append(members, placeholder)
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("commit create group tx: %w", err)
	}

	return group, members, nil
}

// ListGroupsForUser returns all groups where userID is a full claimed member (access_scope = 'group'),
// ordered by created_at DESC.
func (s *Store) ListGroupsForUser(ctx context.Context, userID string) ([]domain.Group, error) {
	rows, err := s.readDB.QueryContext(
		ctx,
		`SELECT g.id, g.name, g.emoji, g.default_currency, g.available_currencies, g.default_split_type,
		        g.invite_token, g.created_by, g.created_at
		 FROM groups g
		 INNER JOIN group_members gm ON gm.group_id = g.id
		 WHERE gm.user_id = ? AND gm.access_scope = 'group'
		 ORDER BY g.created_at DESC, g.id DESC`,
		strings.TrimSpace(userID),
	)
	if err != nil {
		return nil, fmt.Errorf("list groups for user: %w", err)
	}
	defer rows.Close()

	groups := make([]domain.Group, 0)
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, fmt.Errorf("scan group: %w", err)
		}
		groups = append(groups, *g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate groups: %w", err)
	}
	return groups, nil
}

// GetGroup retrieves a group by its ID.
func (s *Store) GetGroup(ctx context.Context, groupID string) (*domain.Group, error) {
	return getGroupWithExec(ctx, s.readDB, groupID)
}

func getGroupWithExec(ctx context.Context, exec queryExecutor, groupID string) (*domain.Group, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil, ErrNotFound
	}
	row := exec.QueryRowContext(
		ctx,
		`SELECT id, name, emoji, default_currency, available_currencies, default_split_type,
		        invite_token, created_by, created_at
		 FROM groups
		 WHERE id = ?`,
		groupID,
	)
	g, err := scanGroup(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get group: %w", err)
	}
	return g, nil
}

// GetGroupByInviteToken retrieves a group by its active invite token.
func (s *Store) GetGroupByInviteToken(ctx context.Context, token string) (*domain.Group, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrNotFound
	}
	row := s.readDB.QueryRowContext(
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
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get group by invite token: %w", err)
	}
	return g, nil
}

// UpdateGroup updates mutable settings on a group, guaranteeing default_currency is valid
// and always present in available_currencies.
func (s *Store) UpdateGroup(ctx context.Context, groupID string, patch GroupPatch) (*domain.Group, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil, ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin update group tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(
		ctx,
		`SELECT id, name, emoji, default_currency, available_currencies, default_split_type,
		        invite_token, created_by, created_at
		 FROM groups
		 WHERE id = ?`,
		groupID,
	)
	g, err := scanGroup(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("load group for update: %w", err)
	}

	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" {
			return nil, ErrInvalidName
		}
		g.Name = name
	}

	if patch.Emoji != nil {
		emoji, err := domain.ValidateGroupEmoji(*patch.Emoji)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidEmoji, err)
		}
		g.Emoji = emoji
	}

	if patch.DefaultSplitType != nil {
		if !patch.DefaultSplitType.IsValidGroupDefault() {
			return nil, fmt.Errorf("%w: %q", ErrInvalidSplitType, *patch.DefaultSplitType)
		}
		g.DefaultSplitType = *patch.DefaultSplitType
	}

	if patch.DefaultCurrency != nil || patch.AvailableCurrencies != nil {
		nextDef := g.DefaultCurrency
		if patch.DefaultCurrency != nil {
			nextDef = *patch.DefaultCurrency
		}
		nextAvail := g.AvailableCurrencies
		if patch.AvailableCurrencies != nil {
			nextAvail = *patch.AvailableCurrencies
		}
		defCur, availCurs, err := normalizeCurrencies(nextDef, nextAvail)
		if err != nil {
			return nil, err
		}
		g.DefaultCurrency = defCur
		g.AvailableCurrencies = availCurs
	}

	availJSON, err := json.Marshal(g.AvailableCurrencies)
	if err != nil {
		return nil, fmt.Errorf("marshal available_currencies: %w", err)
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE groups
		 SET name = ?, emoji = ?, default_currency = ?, available_currencies = ?,
		     default_split_type = ?
		 WHERE id = ?`,
		g.Name,
		g.Emoji,
		g.DefaultCurrency,
		string(availJSON),
		string(g.DefaultSplitType),
		g.ID,
	); err != nil {
		return nil, fmt.Errorf("update group: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit update group tx: %w", err)
	}

	return g, nil
}

// DeleteGroup removes a group and all associated records cleanly in dependency order.
func (s *Store) DeleteGroup(ctx context.Context, groupID string) error {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete group tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Delete receipt blobs linked to the group or its expenses before deleting expenses/group
	// (expense_receipts FKs use ON DELETE SET NULL, which would otherwise orphan blobs).
	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM expense_receipts
		 WHERE group_id = ?
		    OR expense_id IN (SELECT id FROM expenses WHERE group_id = ?)`,
		groupID,
		groupID,
	); err != nil {
		return fmt.Errorf("delete group receipts: %w", err)
	}

	// Delete settlements and expenses before group_members so foreign key references
	// to group_members(id) never block deletion.
	if _, err := tx.ExecContext(ctx, `DELETE FROM settlements WHERE group_id = ?`, groupID); err != nil {
		return fmt.Errorf("delete group settlements: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM expenses WHERE group_id = ?`, groupID); err != nil {
		return fmt.Errorf("delete group expenses: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE group_id = ?`, groupID); err != nil {
		return fmt.Errorf("delete group members: %w", err)
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM groups WHERE id = ?`, groupID)
	if err != nil {
		return fmt.Errorf("delete group: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted group rows: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete group tx: %w", err)
	}
	return nil
}

// ListGroupMembers returns all members of groupID, LEFT JOINing users to populate
// PaymentMethod and PaymentHandle on claimed members (empty strings for unclaimed placeholders).
func (s *Store) ListGroupMembers(ctx context.Context, groupID string) ([]domain.GroupMember, error) {
	rows, err := s.readDB.QueryContext(
		ctx,
		`SELECT gm.id, gm.group_id, gm.user_id, gm.display_name, gm.role, gm.access_scope,
		        COALESCE(u.payment_method, ''), COALESCE(u.payment_handle, ''),
		        gm.joined_at, gm.claimed_at
		 FROM group_members gm
		 LEFT JOIN users u ON u.id = gm.user_id
		 WHERE gm.group_id = ?
		 ORDER BY CASE WHEN gm.role = 'owner' THEN 0 ELSE 1 END, gm.joined_at ASC, gm.id ASC`,
		strings.TrimSpace(groupID),
	)
	if err != nil {
		return nil, fmt.Errorf("list group members: %w", err)
	}
	defer rows.Close()

	members := make([]domain.GroupMember, 0)
	for rows.Next() {
		m, err := scanGroupMember(rows)
		if err != nil {
			return nil, fmt.Errorf("scan group member: %w", err)
		}
		members = append(members, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate group members: %w", err)
	}
	return members, nil
}

// GetMemberByUserID retrieves a user's full group membership record (access_scope = 'group'),
// or ErrNotFound.
func (s *Store) GetMemberByUserID(ctx context.Context, groupID, userID string) (*domain.GroupMember, error) {
	groupID = strings.TrimSpace(groupID)
	userID = strings.TrimSpace(userID)
	if groupID == "" || userID == "" {
		return nil, ErrNotFound
	}
	row := s.readDB.QueryRowContext(
		ctx,
		`SELECT gm.id, gm.group_id, gm.user_id, gm.display_name, gm.role, gm.access_scope,
		        COALESCE(u.payment_method, ''), COALESCE(u.payment_handle, ''),
		        gm.joined_at, gm.claimed_at
		 FROM group_members gm
		 LEFT JOIN users u ON u.id = gm.user_id
		 WHERE gm.group_id = ? AND gm.user_id = ? AND gm.access_scope = 'group'`,
		groupID,
		userID,
	)
	m, err := scanGroupMember(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get member by user_id: %w", err)
	}
	return m, nil
}

// GetMemberByID retrieves a group member by groupID and memberID, or ErrNotFound.
func (s *Store) GetMemberByID(ctx context.Context, groupID, memberID string) (*domain.GroupMember, error) {
	groupID = strings.TrimSpace(groupID)
	memberID = strings.TrimSpace(memberID)
	if groupID == "" || memberID == "" {
		return nil, ErrNotFound
	}
	row := s.readDB.QueryRowContext(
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
	m, err := scanGroupMember(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get member by id: %w", err)
	}
	return m, nil
}

// AddPlaceholderMember creates an unclaimed placeholder member seat in groupID.
func (s *Store) AddPlaceholderMember(ctx context.Context, groupID, displayName string) (*domain.GroupMember, error) {
	m, _, err := s.AddPlaceholderMemberWithBackfill(ctx, groupID, displayName, false)
	return m, err
}

// AddPlaceholderMemberWithBackfill atomically creates an unclaimed placeholder member seat
// in groupID and, when backfillHistorical is true, recalculates eligible historical
// all_group equal expenses (with zero non-payer settlements) in the same transaction.
func (s *Store) AddPlaceholderMemberWithBackfill(
	ctx context.Context,
	groupID, displayName string,
	backfillHistorical bool,
) (*domain.GroupMember, int, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil, 0, ErrNotFound
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return nil, 0, ErrInvalidName
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("begin add placeholder member tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM groups WHERE id = ?`, groupID).Scan(&exists); err != nil {
		return nil, 0, fmt.Errorf("check group exists: %w", err)
	}
	if exists == 0 {
		return nil, 0, ErrNotFound
	}

	now := time.Now().UTC().Truncate(time.Second)
	nowStr := formatGroupTime(now)
	m := &domain.GroupMember{
		ID:          NewID("mem"),
		GroupID:     groupID,
		DisplayName: displayName,
		Role:        domain.MemberRoleMember,
		AccessScope: domain.MemberAccessScopeGroup,
		JoinedAt:    now,
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO group_members (id, group_id, user_id, display_name, role, access_scope, joined_at, claimed_at)
		 VALUES (?, ?, NULL, ?, ?, 'group', ?, NULL)`,
		m.ID,
		m.GroupID,
		m.DisplayName,
		string(m.Role),
		nowStr,
	); err != nil {
		return nil, 0, fmt.Errorf("insert placeholder member: %w", err)
	}

	backfilledCount := 0
	if backfillHistorical {
		actor, _ := AuditActorFromContext(ctx)
		backfilledCount, err = backfillEligibleExpensesTx(ctx, tx, groupID, m.ID, m.DisplayName, "placeholder_add", actor, now)
		if err != nil {
			return nil, 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, 0, fmt.Errorf("commit add placeholder member tx: %w", err)
	}

	return m, backfilledCount, nil
}

// UpdateMember updates a group member's display name.
func (s *Store) UpdateMember(ctx context.Context, groupID, memberID, displayName string) (*domain.GroupMember, error) {
	groupID = strings.TrimSpace(groupID)
	memberID = strings.TrimSpace(memberID)
	if groupID == "" || memberID == "" {
		return nil, ErrNotFound
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return nil, ErrInvalidName
	}

	res, err := s.db.ExecContext(
		ctx,
		`UPDATE group_members
		 SET display_name = ?
		 WHERE id = ? AND group_id = ?`,
		displayName,
		memberID,
		groupID,
	)
	if err != nil {
		return nil, fmt.Errorf("update member: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("check updated member rows: %w", err)
	}
	if affected == 0 {
		return nil, ErrNotFound
	}

	return s.GetMemberByID(ctx, groupID, memberID)
}

// UpdateMemberRole updates a member's role inside a group while preventing removal of the last owner.
func (s *Store) UpdateMemberRole(ctx context.Context, groupID, memberID string, role domain.MemberRole) (*domain.GroupMember, error) {
	groupID = strings.TrimSpace(groupID)
	memberID = strings.TrimSpace(memberID)
	if groupID == "" || memberID == "" {
		return nil, ErrNotFound
	}
	if role != domain.MemberRoleOwner && role != domain.MemberRoleMember {
		return nil, fmt.Errorf("%w: %q", ErrInvalidRole, role)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin update member role tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var currentRole, accessScope string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT role, access_scope FROM group_members WHERE id = ? AND group_id = ?`,
		memberID,
		groupID,
	).Scan(&currentRole, &accessScope); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("load member role: %w", err)
	}

	if role == domain.MemberRoleOwner && accessScope == string(domain.MemberAccessScopeExpenseOnly) {
		return nil, ErrCannotPromoteExpenseOnly
	}

	if currentRole == string(domain.MemberRoleOwner) && role != domain.MemberRoleOwner && accessScope == string(domain.MemberAccessScopeGroup) {
		var ownerCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM group_members WHERE group_id = ? AND role = 'owner' AND access_scope = 'group'`,
			groupID,
		).Scan(&ownerCount); err != nil {
			return nil, fmt.Errorf("count group owners: %w", err)
		}
		if ownerCount <= 1 {
			return nil, ErrCannotRemoveLastOwner
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE group_members SET role = ? WHERE id = ? AND group_id = ?`,
		string(role),
		memberID,
		groupID,
	); err != nil {
		return nil, fmt.Errorf("update member role: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit update member role tx: %w", err)
	}

	return s.GetMemberByID(ctx, groupID, memberID)
}

// RemoveMember removes a member from a group, refusing with ErrMemberHasActivity if the member
// paid or participates in any non-deleted expense or non-voided settlement.
func (s *Store) RemoveMember(ctx context.Context, groupID, memberID string) error {
	groupID = strings.TrimSpace(groupID)
	memberID = strings.TrimSpace(memberID)
	if groupID == "" || memberID == "" {
		return ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin remove member tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var role, accessScope string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT role, access_scope FROM group_members WHERE id = ? AND group_id = ?`,
		memberID,
		groupID,
	).Scan(&role, &accessScope); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("check member exists: %w", err)
	}

	var paidCount int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM expenses
		 WHERE group_id = ? AND deleted_at IS NULL AND paid_by_member_id = ?`,
		groupID,
		memberID,
	).Scan(&paidCount); err != nil {
		return fmt.Errorf("check member paid expenses: %w", err)
	}
	if paidCount > 0 {
		return ErrMemberHasActivity
	}

	var splitCount int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM expense_splits es
		 INNER JOIN expenses e ON e.id = es.expense_id
		 WHERE e.group_id = ? AND e.deleted_at IS NULL AND es.member_id = ?`,
		groupID,
		memberID,
	).Scan(&splitCount); err != nil {
		return fmt.Errorf("check member expense splits: %w", err)
	}
	if splitCount > 0 {
		return ErrMemberHasActivity
	}

	var claimCount int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM expense_item_claims eic
		 INNER JOIN expense_items ei ON ei.id = eic.item_id
		 INNER JOIN expenses e ON e.id = ei.expense_id
		 WHERE e.group_id = ? AND e.deleted_at IS NULL AND eic.member_id = ?`,
		groupID,
		memberID,
	).Scan(&claimCount); err != nil {
		return fmt.Errorf("check member item claims: %w", err)
	}
	if claimCount > 0 {
		return ErrMemberHasActivity
	}

	var settlementCount int
	if err := tx.QueryRowContext(
		ctx,
		`SELECT COUNT(1)
		 FROM settlements
		 WHERE group_id = ? AND voided_at IS NULL
		   AND (from_member_id = ? OR to_member_id = ?)`,
		groupID,
		memberID,
		memberID,
	).Scan(&settlementCount); err != nil {
		return fmt.Errorf("check member settlements: %w", err)
	}
	if settlementCount > 0 {
		return ErrMemberHasActivity
	}

	if role == string(domain.MemberRoleOwner) && accessScope == string(domain.MemberAccessScopeGroup) {
		var ownerCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM group_members WHERE group_id = ? AND role = 'owner' AND access_scope = 'group'`,
			groupID,
		).Scan(&ownerCount); err != nil {
			return fmt.Errorf("count group owners: %w", err)
		}
		if ownerCount <= 1 {
			return ErrCannotRemoveLastOwner
		}
	}

	res, err := tx.ExecContext(
		ctx,
		`DELETE FROM group_members WHERE id = ? AND group_id = ?`,
		memberID,
		groupID,
	)
	if err != nil {
		if isGroupForeignKeyErr(err) {
			return ErrMemberHasActivity
		}
		return fmt.Errorf("delete member: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted member rows: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit remove member tx: %w", err)
	}
	return nil
}

// ReleaseSeat unclaims a member seat back to an unclaimed placeholder (user_id = NULL,
// claimed_at = NULL), revokes its expense_share_grants, and restores access_scope = 'group'
// if the seat has group activity. Refuses releasing the last full group owner.
func (s *Store) ReleaseSeat(ctx context.Context, groupID, targetMemberID string) error {
	groupID = strings.TrimSpace(groupID)
	targetMemberID = strings.TrimSpace(targetMemberID)
	if groupID == "" || targetMemberID == "" {
		return ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin release seat tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var role, accessScope string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT role, access_scope FROM group_members WHERE id = ? AND group_id = ?`,
		targetMemberID,
		groupID,
	).Scan(&role, &accessScope); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("load member for release seat: %w", err)
	}

	if role == string(domain.MemberRoleOwner) && accessScope == string(domain.MemberAccessScopeGroup) {
		var ownerCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(1) FROM group_members WHERE group_id = ? AND role = 'owner' AND access_scope = 'group' AND user_id IS NOT NULL`,
			groupID,
		).Scan(&ownerCount); err != nil {
			return fmt.Errorf("count claimed group owners: %w", err)
		}
		if ownerCount <= 1 {
			return ErrCannotRemoveLastOwner
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM expense_share_grants WHERE member_id = ?`, targetMemberID); err != nil {
		return fmt.Errorf("delete member share grants on release seat: %w", err)
	}

	nextScope := accessScope
	if nextScope != string(domain.MemberAccessScopeGroup) {
		var hasActivity int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT CASE WHEN
				EXISTS (SELECT 1 FROM expenses WHERE group_id = ? AND deleted_at IS NULL AND paid_by_member_id = ?)
				OR EXISTS (SELECT 1 FROM expense_splits es JOIN expenses e ON e.id = es.expense_id WHERE e.group_id = ? AND e.deleted_at IS NULL AND es.member_id = ?)
				OR EXISTS (SELECT 1 FROM expense_item_claims eic JOIN expense_items ei ON ei.id = eic.item_id JOIN expenses e ON e.id = ei.expense_id WHERE e.group_id = ? AND e.deleted_at IS NULL AND eic.member_id = ?)
				OR EXISTS (SELECT 1 FROM settlements WHERE group_id = ? AND voided_at IS NULL AND (from_member_id = ? OR to_member_id = ?))
			THEN 1 ELSE 0 END`,
			groupID, targetMemberID,
			groupID, targetMemberID,
			groupID, targetMemberID,
			groupID, targetMemberID, targetMemberID,
		).Scan(&hasActivity); err != nil {
			return fmt.Errorf("check member group activity on release seat: %w", err)
		}
		if hasActivity != 0 {
			nextScope = string(domain.MemberAccessScopeGroup)
		}
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE group_members
		 SET user_id = NULL, claimed_at = NULL, role = 'member', access_scope = ?, archived = NULL
		 WHERE id = ? AND group_id = ?`,
		nextScope,
		targetMemberID,
		groupID,
	); err != nil {
		return fmt.Errorf("release member seat: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit release seat tx: %w", err)
	}
	return nil
}

// GroupArchiveState holds the inputs needed to compute a member's group archive status.
type GroupArchiveState struct {
	Choice        *bool
	MemberSince   time.Time
	LastExpenseAt *time.Time
}

// GetGroupArchiveState loads a full group member's personal archive choice, membership start time
// (COALESCE(claimed_at, joined_at)), and the newest expense creation time in the group (including
// soft-deleted expenses). Returns ErrNotFound if the user is not a full member of the group.
func (s *Store) GetGroupArchiveState(ctx context.Context, groupID, userID string) (*GroupArchiveState, error) {
	return getGroupArchiveStateWithExec(ctx, s.readDB, groupID, userID)
}

func getGroupArchiveStateWithExec(ctx context.Context, exec queryExecutor, groupID, userID string) (*GroupArchiveState, error) {
	groupID = strings.TrimSpace(groupID)
	userID = strings.TrimSpace(userID)
	if groupID == "" || userID == "" {
		return nil, ErrNotFound
	}

	var (
		archivedRaw    sql.NullInt64
		memberSinceRaw any
		lastExpenseRaw any
	)
	err := exec.QueryRowContext(
		ctx,
		`SELECT gm.archived,
		        COALESCE(gm.claimed_at, gm.joined_at),
		        (SELECT MAX(datetime(e.created_at)) FROM expenses e WHERE e.group_id = gm.group_id)
		 FROM group_members gm
		 WHERE gm.group_id = ? AND gm.user_id = ? AND gm.access_scope = 'group'`,
		groupID,
		userID,
	).Scan(&archivedRaw, &memberSinceRaw, &lastExpenseRaw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get group archive state: %w", err)
	}

	memberSince, err := parseGroupTime(memberSinceRaw)
	if err != nil {
		return nil, fmt.Errorf("parse member since time: %w", err)
	}
	lastExpenseAt, err := parseNullableGroupTime(lastExpenseRaw)
	if err != nil {
		return nil, fmt.Errorf("parse last expense time: %w", err)
	}

	state := &GroupArchiveState{
		MemberSince:   memberSince,
		LastExpenseAt: lastExpenseAt,
	}
	if archivedRaw.Valid {
		v := archivedRaw.Int64 != 0
		state.Choice = &v
	}
	return state, nil
}

// SetMemberArchived stores a full group member's personal archive preference (true = archived, false = active).
// Returns ErrNotFound if the user is not a full member of the group.
func (s *Store) SetMemberArchived(ctx context.Context, groupID, userID string, archived bool) error {
	groupID = strings.TrimSpace(groupID)
	userID = strings.TrimSpace(userID)
	if groupID == "" || userID == "" {
		return ErrNotFound
	}

	val := 0
	if archived {
		val = 1
	}

	res, err := s.db.ExecContext(
		ctx,
		`UPDATE group_members
		 SET archived = ?
		 WHERE group_id = ? AND user_id = ? AND access_scope = 'group'`,
		val,
		groupID,
		userID,
	)
	if err != nil {
		return fmt.Errorf("set member archived: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check updated archive rows: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// GetTotalSpendByCurrency returns total non-deleted expense settle_amount_minor
// grouped by settle_currency for the specified group.
func (s *Store) GetTotalSpendByCurrency(ctx context.Context, groupID string) (map[string]int64, error) {
	rows, err := s.readDB.QueryContext(
		ctx,
		`SELECT settle_currency, COALESCE(SUM(settle_amount_minor), 0)
		 FROM expenses
		 WHERE group_id = ? AND deleted_at IS NULL
		 GROUP BY settle_currency`,
		strings.TrimSpace(groupID),
	)
	if err != nil {
		return nil, fmt.Errorf("sum group spend by currency: %w", err)
	}
	defer rows.Close()

	totals := make(map[string]int64)
	for rows.Next() {
		var cur string
		var total int64
		if err := rows.Scan(&cur, &total); err != nil {
			return nil, fmt.Errorf("scan group spend: %w", err)
		}
		totals[cur] = total
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate group spend: %w", err)
	}
	return totals, nil
}

// UpdateUserPaymentInfo updates a user's payment_method and payment_handle on the users table.
func (s *Store) UpdateUserPaymentInfo(ctx context.Context, userID, paymentMethod, paymentHandle string) error {
	paymentMethod = strings.ToLower(strings.TrimSpace(paymentMethod))
	if !domain.IsValidPaymentMethod(paymentMethod, true) {
		return fmt.Errorf("invalid payment method %q", paymentMethod)
	}
	paymentHandle = strings.TrimSpace(paymentHandle)
	_, err := s.db.ExecContext(
		ctx,
		`UPDATE users SET payment_method = ?, payment_handle = ? WHERE id = ?`,
		paymentMethod,
		paymentHandle,
		strings.TrimSpace(userID),
	)
	if err != nil {
		return fmt.Errorf("update user payment info: %w", err)
	}
	return nil
}

func normalizeCurrencies(defaultCurrency string, available []string) (string, []string, error) {
	def := strings.ToUpper(strings.TrimSpace(defaultCurrency))
	if !domain.IsValidCurrency(def) {
		return "", nil, fmt.Errorf("%w: %q", ErrInvalidCurrency, defaultCurrency)
	}

	seen := make(map[string]struct{}, len(available)+1)
	out := make([]string, 0, len(available)+1)

	for _, raw := range available {
		code := strings.ToUpper(strings.TrimSpace(raw))
		if !domain.IsValidCurrency(code) {
			return "", nil, fmt.Errorf("%w: %q", ErrInvalidCurrency, raw)
		}
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}

	if _, ok := seen[def]; !ok {
		out = append([]string{def}, out...)
	}

	return def, out, nil
}

func generateInviteToken() (string, error) {
	var buf [16]byte // 128 bits
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate invite token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

func scanGroup(row groupRowScanner) (*domain.Group, error) {
	var (
		g               domain.Group
		availRaw        string
		defaultSplitRaw string
		createdAtRaw    any
	)
	if err := row.Scan(
		&g.ID,
		&g.Name,
		&g.Emoji,
		&g.DefaultCurrency,
		&availRaw,
		&defaultSplitRaw,
		&g.InviteToken,
		&g.CreatedBy,
		&createdAtRaw,
	); err != nil {
		return nil, err
	}

	if err := json.Unmarshal([]byte(availRaw), &g.AvailableCurrencies); err != nil {
		return nil, fmt.Errorf("unmarshal available_currencies: %w", err)
	}
	if len(g.AvailableCurrencies) == 0 {
		g.AvailableCurrencies = []string{g.DefaultCurrency}
	}
	g.DefaultSplitType = domain.SplitType(defaultSplitRaw)

	createdAt, err := parseGroupTime(createdAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse group created_at: %w", err)
	}
	g.CreatedAt = createdAt
	return &g, nil
}

func scanGroupMember(row groupRowScanner) (*domain.GroupMember, error) {
	var (
		m            domain.GroupMember
		userID       sql.NullString
		roleRaw      string
		scopeRaw     string
		joinedAtRaw  any
		claimedAtRaw any
	)
	if err := row.Scan(
		&m.ID,
		&m.GroupID,
		&userID,
		&m.DisplayName,
		&roleRaw,
		&scopeRaw,
		&m.PaymentMethod,
		&m.PaymentHandle,
		&joinedAtRaw,
		&claimedAtRaw,
	); err != nil {
		return nil, err
	}

	if userID.Valid {
		uid := userID.String
		m.UserID = &uid
	}
	m.Role = domain.MemberRole(roleRaw)
	m.AccessScope = domain.MemberAccessScope(scopeRaw)

	joinedAt, err := parseGroupTime(joinedAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse member joined_at: %w", err)
	}
	m.JoinedAt = joinedAt

	claimedAt, err := parseNullableGroupTime(claimedAtRaw)
	if err != nil {
		return nil, fmt.Errorf("parse member claimed_at: %w", err)
	}
	m.ClaimedAt = claimedAt
	return &m, nil
}

func formatGroupTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func parseNullableGroupTime(v any) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	t, err := parseGroupTime(v)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func parseGroupTime(v any) (time.Time, error) {
	switch val := v.(type) {
	case time.Time:
		return val.UTC(), nil
	case string:
		return parseGroupTimeString(val)
	case []byte:
		return parseGroupTimeString(string(val))
	default:
		return time.Time{}, fmt.Errorf("unsupported time value %T", v)
	}
}

func parseGroupTimeString(s string) (time.Time, error) {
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

func isGroupForeignKeyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "FOREIGN KEY constraint failed") ||
		strings.Contains(msg, "constraint failed: FOREIGN KEY")
}
