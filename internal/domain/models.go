package domain

import "time"

// SplitType determines how an expense is divided among participating members.
type SplitType string

const (
	SplitTypeEqual      SplitType = "equal"
	SplitTypeExact      SplitType = "exact"
	SplitTypePercentage SplitType = "percentage"
	SplitTypeItemized   SplitType = "itemized"
)

// IsValid reports whether s is a supported SplitType.
func (s SplitType) IsValid() bool {
	switch s {
	case SplitTypeEqual, SplitTypeExact, SplitTypePercentage, SplitTypeItemized:
		return true
	default:
		return false
	}
}

// IsValidGroupDefault reports whether s is allowed as a group's default_split_type.
func (s SplitType) IsValidGroupDefault() bool {
	switch s {
	case SplitTypeEqual, SplitTypeExact, SplitTypePercentage:
		return true
	default:
		return false
	}
}

// MemberAccessScope isolates expense-only share-link claimers from full group access.
type MemberAccessScope string

const (
	MemberAccessScopeGroup       MemberAccessScope = "group"
	MemberAccessScopeExpenseOnly MemberAccessScope = "expense_only"
)

// IsValid reports whether s is a supported MemberAccessScope.
func (s MemberAccessScope) IsValid() bool {
	switch s {
	case MemberAccessScopeGroup, MemberAccessScopeExpenseOnly:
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
	ID            string `json:"id"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	PasswordHash  string `json:"-"`
	PaymentMethod string `json:"payment_method"`
	PaymentHandle string `json:"payment_handle"`
	// DefaultCurrency prefills new groups the user creates (ISO 4217 code).
	DefaultCurrency string    `json:"default_currency"`
	CreatedAt       time.Time `json:"created_at"`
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
	Emoji               string    `json:"emoji"`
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
	ID            string            `json:"id"`
	GroupID       string            `json:"group_id"`
	UserID        *string           `json:"user_id,omitempty"`
	DisplayName   string            `json:"display_name"`
	Role          MemberRole        `json:"role"`
	AccessScope   MemberAccessScope `json:"access_scope,omitempty"`
	PaymentMethod string            `json:"payment_method"`
	PaymentHandle string            `json:"payment_handle"`
	JoinedAt      time.Time         `json:"joined_at"`
	ClaimedAt     *time.Time        `json:"claimed_at,omitempty"`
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
	SubtotalMinor     int64          `json:"subtotal_minor,omitempty"`
	TaxMinor          int64          `json:"tax_minor,omitempty"`
	TipMinor          int64          `json:"tip_minor,omitempty"`
	FeeMinor          int64          `json:"fee_minor,omitempty"`
	DiscountMinor     int64          `json:"discount_minor,omitempty"`
	ItemCount         int            `json:"item_count,omitempty"`
	UnclaimedMinor    int64          `json:"unclaimed_minor,omitempty"`
	HasShareToken     bool           `json:"has_share_token,omitempty"`
	ReceiptID         *string        `json:"receipt_id,omitempty"`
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

// ExpenseItem represents a single line item on an itemized expense.
type ExpenseItem struct {
	ID             string             `json:"id"`
	ExpenseID      string             `json:"expense_id"`
	Position       int                `json:"position"`
	Description    string             `json:"description"`
	Quantity       int                `json:"quantity"`
	UnitPriceMinor *int64             `json:"unit_price_minor,omitempty"`
	AmountMinor    int64              `json:"amount_minor"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
	Claims         []ExpenseItemClaim `json:"claims,omitempty"`
}

// ExpenseItemClaim assigns one discrete unit (1..Quantity) of an ExpenseItem to a member.
type ExpenseItemClaim struct {
	ItemID    string `json:"item_id"`
	UnitIndex int    `json:"unit_index"`
	MemberID  string `json:"member_id"`
}

// ExpenseReceipt stores a receipt image blob and optional AI extraction JSON.
type ExpenseReceipt struct {
	ID             string    `json:"id"`
	ExpenseID      *string   `json:"expense_id,omitempty"`
	GroupID        *string   `json:"group_id,omitempty"`
	UploadedBy     string    `json:"uploaded_by"`
	ContentType    string    `json:"content_type"`
	SizeBytes      int64     `json:"size_bytes"`
	ImageData      []byte    `json:"-"`
	ExtractionJSON *string   `json:"extraction_json,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// ExpenseShareGrant records expense-scoped access granted to a member via an expense share token.
type ExpenseShareGrant struct {
	ExpenseID string    `json:"expense_id"`
	MemberID  string    `json:"member_id"`
	GrantedAt time.Time `json:"granted_at"`
}
