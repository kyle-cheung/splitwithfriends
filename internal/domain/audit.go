package domain

import (
	"encoding/json"
	"time"
)

// Audit action identifiers recorded in expense_audit_events.
const (
	AuditActionCreated          = "created"
	AuditActionUpdated          = "updated"
	AuditActionBulkUpdated      = "bulk_updated"
	AuditActionDeleted          = "deleted"
	AuditActionRestored         = "restored"
	AuditActionBackfilled       = "backfilled"
	AuditActionSplitSettled     = "split_settled"
	AuditActionSettlementVoided = "settlement_voided"
)

// AuditActor identifies the authenticated actor performing an audited mutation.
type AuditActor struct {
	UserID     string
	MemberID   string
	Name       string
	AuthMethod string // "session" or "bearer"; defaults to "session" if empty
}

// ExpenseAuditEvent represents a single immutable entry in an expense's audit history.
type ExpenseAuditEvent struct {
	Seq           int64           `json:"seq"`
	ID            string          `json:"id"`
	GroupID       string          `json:"group_id"`
	ExpenseID     string          `json:"expense_id"`
	ActorUserID   *string         `json:"actor_user_id"`
	ActorMemberID *string         `json:"actor_member_id"`
	ActorName     string          `json:"actor_name"`
	AuthMethod    string          `json:"auth_method"`
	Action        string          `json:"action"`
	Changes       json.RawMessage `json:"changes"`
	CreatedAt     time.Time       `json:"created_at"`
}
