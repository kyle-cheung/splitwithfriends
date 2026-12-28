package domain

import "time"

// SplitType determines how an expense is divided among participating members.
type SplitType string

const (
	SplitTypeEqual      SplitType = "equal"
	SplitTypeExact      SplitType = "exact"
	SplitTypePercentage SplitType = "percentage"
)

// IsValid reports whether s is a supported SplitType.
func (s SplitType) IsValid() bool {
	switch s {
	case SplitTypeEqual, SplitTypeExact, SplitTypePercentage:
		return true
	default:
		return false
	}
}

// SplitScope determines whether an expense applies to all group members or a selected subset.
type SplitScope string

const (
	SplitScopeAllGroup        SplitScope = "all_group"
	SplitScopeSelectedMembers SplitScope = "selected_members"
)

// IsValid reports whether s is a supported SplitScope.
func (s SplitScope) IsValid() bool {
	switch s {
	case SplitScopeAllGroup, SplitScopeSelectedMembers:
		return true
	default:
		return false
	}
}

// SettlementMode describes how a settlement was initiated.
type SettlementMode string

const (
	SettlementModeExpenseSplit SettlementMode = "expense_split"
	SettlementModeBalanceTotal SettlementMode = "balance_total"
	SettlementModePartial      SettlementMode = "partial"
)

// IsValid reports whether m is a supported SettlementMode.
func (m SettlementMode) IsValid() bool {
	switch m {
	case SettlementModeExpenseSplit, SettlementModeBalanceTotal, SettlementModePartial:
		return true
	default:
		return false
	}
}

// MemberRole represents a member's authorization role inside a group.
type MemberRole string

const (
	MemberRoleOwner  MemberRole = "owner"
	MemberRoleMember MemberRole = "member"
)

// FXSource indicates how an FX conversion rate was obtained.
type FXSource string

const (
	FXSourceManual FXSource = "manual"
	FXSourceAuto   FXSource = "auto"
)

// Supported payment method identifiers for user payout info and settlements.
const (
	PaymentMethodNone      = ""
	PaymentMethodETransfer = "etransfer"
	PaymentMethodVenmo     = "venmo"
	PaymentMethodZelle     = "zelle"
	PaymentMethodCashApp   = "cashapp"
	PaymentMethodCash      = "cash"
)

// IsValidPaymentMethod reports whether m is a supported payment method.
// When allowEmpty is true, "" is also accepted (for unset user payment preferences).
func IsValidPaymentMethod(m string, allowEmpty bool) bool {
	if m == "" {
		return allowEmpty
	}
	switch m {
	case PaymentMethodETransfer, PaymentMethodVenmo, PaymentMethodZelle, PaymentMethodCashApp, PaymentMethodCash:
		return true
	default:
		return false
	}
}

// Money represents an integer minor-unit monetary value with currency metadata.
type Money struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
	Formatted   string `json:"formatted"`
}

// User represents a registered account.
type User struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Email         string    `json:"email"`
	PasswordHash  string    `json:"-"`
	PaymentMethod string    `json:"payment_method"`
	PaymentHandle string    `json:"payment_handle"`
	CreatedAt     time.Time `json:"created_at"`
}

// APIToken represents a personal access token for programmatic/CLI/agent API access.
type APIToken struct {
	ID          string     `json:"id"`
	UserID      string     `json:"user_id"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	TokenHash   string     `json:"-"`
	Scopes      []string   `json:"scopes"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

// Group represents a shared expense group.
type Group struct {
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	DefaultCurrency     string    `json:"default_currency"`
	AvailableCurrencies []string  `json:"available_currencies"`
	DefaultSplitType    SplitType `json:"default_split_type"`
	SimplifyDebts       bool      `json:"simplify_debts"`
	InviteToken         string    `json:"invite_token"`
	CreatedBy           string    `json:"created_by"`
	CreatedAt           time.Time `json:"created_at"`
}

// GroupMember represents either a registered user or an unclaimed placeholder member in a group.
type GroupMember struct {
	ID            string     `json:"id"`
	GroupID       string     `json:"group_id"`
	UserID        *string    `json:"user_id,omitempty"`
	DisplayName   string     `json:"display_name"`
	Role          MemberRole `json:"role"`
	PaymentMethod string     `json:"payment_method"`
	PaymentHandle string     `json:"payment_handle"`
	JoinedAt      time.Time  `json:"joined_at"`
	ClaimedAt     *time.Time `json:"claimed_at,omitempty"`
}

// Expense represents a single group expense entry.
type Expense struct {
	ID                string         `json:"id"`
	GroupID           string         `json:"group_id"`
	Title             string         `json:"title"`
	PaidCurrency      string         `json:"paid_currency"`
	PaidAmountMinor   int64          `json:"paid_amount_minor"`
	SettleCurrency    string         `json:"settle_currency"`
	SettleAmountMinor int64          `json:"settle_amount_minor"`
	FXRateMicros      *int64         `json:"fx_rate_micros,omitempty"`
	FXSource          *FXSource      `json:"fx_source,omitempty"`
	PaidByMemberID    string         `json:"paid_by_member_id"`
	SplitType         SplitType      `json:"split_type"`
	SplitScope        SplitScope     `json:"split_scope"`
	ExpenseDate       string         `json:"expense_date"`
	CreatedBy         string         `json:"created_by"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	DeletedAt         *time.Time     `json:"deleted_at,omitempty"`
	Splits            []ExpenseSplit `json:"splits,omitempty"`
}

// ExpenseSplit represents one member's share of an expense and how much has been settled.
type ExpenseSplit struct {
	ExpenseID       string     `json:"expense_id"`
	MemberID        string     `json:"member_id"`
	ShareMinor      int64      `json:"share_minor"`
	InputValueMinor *int64     `json:"input_value_minor,omitempty"`
	SettledMinor    int64      `json:"settled_minor"`
	SettledAt       *time.Time `json:"settled_at,omitempty"`
}

// Settlement represents a repayment recorded between two group members.
type Settlement struct {
	ID            string            `json:"id"`
	GroupID       string            `json:"group_id"`
	FromMemberID  string            `json:"from_member_id"`
	ToMemberID    string            `json:"to_member_id"`
	Currency      string            `json:"currency"`
	AmountMinor   int64             `json:"amount_minor"`
	Mode          SettlementMode    `json:"mode"`
	PaymentMethod string            `json:"payment_method"`
	Note          *string           `json:"note,omitempty"`
	CreatedBy     string            `json:"created_by"`
	CreatedAt     time.Time         `json:"created_at"`
	VoidedAt      *time.Time        `json:"voided_at,omitempty"`
	Splits        []SettlementSplit `json:"splits,omitempty"`
}

// SettlementSplit allocates part of a settlement toward a specific expense split.
type SettlementSplit struct {
	SettlementID string `json:"settlement_id"`
	ExpenseID    string `json:"expense_id"`
	MemberID     string `json:"member_id"`
	AmountMinor  int64  `json:"amount_minor"`
}
