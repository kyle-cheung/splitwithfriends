package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SharedBillLinkPreview is what a chat app may show for a live /e/{token} link: the bill's
// title and the payer's display name. It deliberately carries nothing else (no amounts,
// items, members or ids).
type SharedBillLinkPreview struct {
	Title     string
	PayerName string
}

// GetSharedBillLinkPreview resolves a share token to the fields a link preview needs, on the
// read pool. It fails with ErrNotFound in exactly the cases GET /api/v1/shared/{token} treats
// the link as dead (unknown or rotated token, deleted or no longer itemized expense), so a
// preview never reveals more about a dead link than an unknown one.
func (s *Store) GetSharedBillLinkPreview(ctx context.Context, token string) (*SharedBillLinkPreview, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrNotFound
	}
	var p SharedBillLinkPreview
	err := s.readDB.QueryRowContext(ctx,
		`SELECT e.title, m.display_name
		 FROM expenses e
		 JOIN group_members m ON m.id = e.paid_by_member_id
		 WHERE e.share_token = ? AND e.deleted_at IS NULL AND e.split_type = 'itemized'`,
		token,
	).Scan(&p.Title, &p.PayerName)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lookup shared bill link preview: %w", err)
	}
	return &p, nil
}

// GetInviteLinkPreviewGroupName resolves an invite token to its group's name, on the read
// pool, failing with ErrNotFound for unknown or rotated tokens.
func (s *Store) GetInviteLinkPreviewGroupName(ctx context.Context, token string) (string, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", ErrNotFound
	}
	var name string
	err := s.readDB.QueryRowContext(ctx, `SELECT name FROM groups WHERE invite_token = ?`, token).Scan(&name)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("lookup invite link preview: %w", err)
	}
	return name, nil
}
