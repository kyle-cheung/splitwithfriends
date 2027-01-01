package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// GroupSnapshot holds the group screen's data from a single read transaction.
type GroupSnapshot struct {
	Group        *domain.Group
	ArchiveState *GroupArchiveState
	Members      []domain.GroupMember // Ordered by joined_at, then id.
	Expenses     []domain.Expense
	Settlements  []domain.Settlement
}

// LoadGroupSnapshot checks full membership and loads the group screen's data.
// ErrNotFound indicates a missing group and ErrForbidden indicates missing full membership.
func (s *Store) LoadGroupSnapshot(ctx context.Context, groupID, userID string) (*GroupSnapshot, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin group snapshot: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	group, err := getGroupWithExec(ctx, tx, groupID)
	if err != nil {
		return nil, err
	}
	archiveState, err := getGroupArchiveStateWithExec(ctx, tx, group.ID, userID)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	members, err := s.LoadGroupMembersWithPayoutTx(ctx, tx, group.ID)
	if err != nil {
		return nil, err
	}
	expenses, err := s.ListExpensesTx(ctx, tx, group.ID, ExpenseFilter{})
	if err != nil {
		return nil, err
	}
	settlements, err := s.ListSettlementsTx(ctx, tx, group.ID, false)
	if err != nil {
		return nil, err
	}
	return &GroupSnapshot{
		Group:        group,
		ArchiveState: archiveState,
		Members:      members,
		Expenses:     expenses,
		Settlements:  settlements,
	}, nil
}
