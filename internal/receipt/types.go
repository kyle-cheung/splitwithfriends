package receipt

import (
	"context"
	"errors"
)

const (
	// QuantityScale is the fixed-point multiplier for item quantities (1.000 = 1000).
	QuantityScale int64 = 1000

	// MaxQuantityMilli caps line item quantities at 999 units (matching split.MaxItemQuantity).
	MaxQuantityMilli int64 = 999 * QuantityScale

	// DefaultMaxUploadBytes is the default 5 MiB limit for uploaded receipt images.
	DefaultMaxUploadBytes int64 = 5 * 1024 * 1024

	// MaxImageDimensionPx caps single-side receipt image width/height to prevent decode bombs.
	MaxImageDimensionPx = 12000

	// MaxImagePixels caps total receipt image pixel area (width * height).
	MaxImagePixels int64 = 50_000_000
)

// Discrepancy codes emitted by ValidateAndReconcile.
const (
	DiscrepancySubtotalMismatch      = "SUBTOTAL_MISMATCH"
	DiscrepancyTotalMismatch         = "TOTAL_MISMATCH"
	DiscrepancyItemPriceMismatch     = "ITEM_PRICE_MISMATCH"
	DiscrepancyNoItemsExtracted      = "NO_ITEMS_EXTRACTED"
	DiscrepancyMissingCurrency       = "MISSING_CURRENCY"
	DiscrepancyUnsupportedCurrency   = "UNSUPPORTED_CURRENCY"
	DiscrepancyMissingDate           = "MISSING_DATE"
	DiscrepancyInvalidAmountField    = "INVALID_AMOUNT_FIELD"
	DiscrepancyLowConfidence         = "LOW_CONFIDENCE"
	DiscrepancyNegativeComputedTotal = "NEGATIVE_COMPUTED_TOTAL"
)

// Discrepancy severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
)

// Confidence levels reported by extraction providers.
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// Sentinel errors returned by receipt validation and extraction providers.
var (
	ErrUnavailable       = errors.New("receipt scanning provider is not configured")
	ErrInvalidImage      = errors.New("invalid or unsupported receipt image")
	ErrImageTooLarge     = errors.New("receipt image exceeds maximum allowed size")
	ErrProviderFailed    = errors.New("receipt extraction provider request failed")
	ErrInvalidExtraction = errors.New("receipt extraction provider returned invalid payload")
)

// Extractor abstracts multimodal AI receipt extraction providers.
type Extractor interface {
	ProviderName() string
	Extract(ctx context.Context, imageBytes []byte, contentType string) (*RawExtraction, error)
}

// RawLineItem is a single receipt line item returned by an AI provider.
// All numeric fields are decimal strings so backend parsing avoids floating-point math.
type RawLineItem struct {
	Description string `json:"description"`
	Quantity    string `json:"quantity"`
	UnitPrice   string `json:"unit_price"`
	TotalPrice  string `json:"total_price"`
}

// RawExtraction is the structured JSON schema returned by multimodal AI providers.
// Monetary amounts and quantities are always exact decimal strings, never floats.
type RawExtraction struct {
	Merchant    string        `json:"merchant"`
	Description string        `json:"description"`
	ExpenseDate string        `json:"expense_date"`
	Currency    string        `json:"currency"`
	Items       []RawLineItem `json:"items"`
	Subtotal    string        `json:"subtotal"`
	Tax         string        `json:"tax"`
	Tip         string        `json:"tip"`
	Fee         string        `json:"fee"`
	Discount    string        `json:"discount"`
	Total       string        `json:"total"`
	Confidence  string        `json:"confidence"`
	Notes       string        `json:"notes"`
}

// ValidatedItem is a deterministically parsed receipt line item in integer minor units.
type ValidatedItem struct {
	Description    string `json:"description"`
	QuantityMilli  int64  `json:"quantity_milli"`
	UnitPriceMinor *int64 `json:"unit_price_minor,omitempty"`
	AmountMinor    int64  `json:"amount_minor"`
}

// Discrepancy describes a math mismatch, missing field, or parsing warning
// detected while reconciling an AI receipt extraction.
type Discrepancy struct {
	Code     string         `json:"code"`
	Severity string         `json:"severity"`
	Field    string         `json:"field,omitempty"`
	Message  string         `json:"message"`
	Details  map[string]any `json:"details,omitempty"`
}

// ValidatedExtraction is the deterministically reconciled receipt extraction result.
// Extracted totals are preserved alongside computed totals; amounts are never silently modified.
type ValidatedExtraction struct {
	Provider               string          `json:"provider"`
	Merchant               string          `json:"merchant"`
	Description            string          `json:"description"`
	ExpenseDate            string          `json:"expense_date"`
	Currency               string          `json:"currency"`
	DetectedCurrency       string          `json:"detected_currency,omitempty"`
	Items                  []ValidatedItem `json:"items"`
	ExtractedSubtotalMinor *int64          `json:"extracted_subtotal_minor,omitempty"`
	ComputedSubtotalMinor  int64           `json:"computed_subtotal_minor"`
	TaxMinor               int64           `json:"tax_minor"`
	TipMinor               int64           `json:"tip_minor"`
	FeeMinor               int64           `json:"fee_minor"`
	DiscountMinor          int64           `json:"discount_minor"`
	ExtractedTotalMinor    *int64          `json:"extracted_total_minor,omitempty"`
	ComputedTotalMinor     int64           `json:"computed_total_minor"`
	Confidence             string          `json:"confidence"`
	Notes                  string          `json:"notes"`
	Discrepancies          []Discrepancy   `json:"discrepancies"`
}
