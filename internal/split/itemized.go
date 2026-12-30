package split

import (
	"fmt"
	"math/bits"
	"sort"
	"strings"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Itemized expense compilation bounds.
const (
	MaxItemQuantity    = 999
	MaxItemsPerExpense = 200
)

// Machine-readable validation error codes specific to itemized expense compilation.
const (
	ErrCodeNoItems          = "NO_ITEMS"
	ErrCodeInvalidItem      = "INVALID_ITEM"
	ErrCodeInvalidQuantity  = "INVALID_QUANTITY"
	ErrCodeInvalidUnitIndex = "INVALID_UNIT_INDEX"
	ErrCodeInvalidDiscount  = "INVALID_DISCOUNT"
)

// ItemizedItemInput describes one line item and its per-unit member claims.
type ItemizedItemInput struct {
	ID          string
	Quantity    int   // >= 1
	AmountMinor int64 // >= 0
	// UnitClaimants maps 1-indexed unit_index (1..Quantity) -> slice of member IDs.
	UnitClaimants map[int][]string
}

// ItemizedCompileInput holds all inputs needed to compile a live itemized expense into exact splits.
type ItemizedCompileInput struct {
	PaidByMemberID string
	Items          []ItemizedItemInput
	TaxMinor       int64
	TipMinor       int64
	FeeMinor       int64
	DiscountMinor  int64
	// Optional SettleAmountMinor: if > 0 and != TotalMinor (FX), also proportionally apportion
	// settle amount with the payer absorbing any rounding remainder.
	SettleAmountMinor int64
}

// ItemizedMemberBreakdown reports one member's claimed item subtotal, proportional extras,
// paid-currency total, and settle-currency share.
type ItemizedMemberBreakdown struct {
	MemberID          string `json:"member_id"`
	ItemSubtotalMinor int64  `json:"item_subtotal_minor"`
	ExtrasMinor       int64  `json:"extras_minor"`
	TotalMinor        int64  `json:"total_minor"`
	SettleMinor       int64  `json:"settle_minor"`
}

// ItemizedCompileResult is the deterministic output of CompileItemized.
type ItemizedCompileResult struct {
	ItemsSubtotalMinor       int64                     `json:"items_subtotal_minor"`
	UnclaimedMinor           int64                     `json:"unclaimed_minor"`
	UnclaimedWithExtrasMinor int64                     `json:"unclaimed_with_extras_minor"`
	TaxMinor                 int64                     `json:"tax_minor"`
	TipMinor                 int64                     `json:"tip_minor"`
	FeeMinor                 int64                     `json:"fee_minor"`
	DiscountMinor            int64                     `json:"discount_minor"`
	ExtrasNetMinor           int64                     `json:"extras_net_minor"`
	TotalMinor               int64                     `json:"total_minor"`
	SettleTotalMinor         int64                     `json:"settle_total_minor"`
	Members                  []ItemizedMemberBreakdown `json:"members"`
	Splits                   []domain.ExpenseSplit     `json:"splits"`
}

// BuildUnitClaimants groups a slice of ExpenseItemClaim into a map[unit_index][]member_id.
func BuildUnitClaimants(claims []domain.ExpenseItemClaim) map[int][]string {
	if len(claims) == 0 {
		return nil
	}
	out := make(map[int][]string)
	for _, c := range claims {
		out[c.UnitIndex] = append(out[c.UnitIndex], c.MemberID)
	}
	return out
}

// CompileItemized deterministically compiles an itemized expense into live per-member
// breakdowns and conserved expense_splits using exact 128-bit integer arithmetic.
//
// Invariants:
//   - Zero floating-point arithmetic; overflow-safe up to domain.MaxAmountMinor on every component.
//   - Unclaimed units default financially to PaidByMemberID.
//   - Every non-payer claimant receives floored unit shares and single-pass
//     floor(total * memberItems / itemsSubtotal), and PaidByMemberID absorbs all
//     rounding remainder cents (whether or not the payer co-claimed the unit) so
//     another member claiming, editing, or changing IDs never perturbs an already-settled
//     member's share.
//   - sum(Members[i].TotalMinor) == TotalMinor and sum(Splits[i].ShareMinor) == SettleTotalMinor.
func CompileItemized(input ItemizedCompileInput) (ItemizedCompileResult, error) {
	payerID := strings.TrimSpace(input.PaidByMemberID)
	if payerID == "" {
		return ItemizedCompileResult{}, newValidationError(
			ErrCodeInvalidParticipant,
			"paid_by_member_id must not be empty",
			nil,
		)
	}
	if len(input.Items) == 0 {
		return ItemizedCompileResult{}, newValidationError(
			ErrCodeNoItems,
			"at least one line item is required",
			nil,
		)
	}
	if len(input.Items) > MaxItemsPerExpense {
		return ItemizedCompileResult{}, newValidationError(
			ErrCodeInvalidItem,
			fmt.Sprintf("too many line items (%d): maximum is %d", len(input.Items), MaxItemsPerExpense),
			map[string]any{"count": len(input.Items), "max_items": MaxItemsPerExpense},
		)
	}
	if err := validateComponentAmount("tax_minor", input.TaxMinor); err != nil {
		return ItemizedCompileResult{}, err
	}
	if err := validateComponentAmount("tip_minor", input.TipMinor); err != nil {
		return ItemizedCompileResult{}, err
	}
	if err := validateComponentAmount("fee_minor", input.FeeMinor); err != nil {
		return ItemizedCompileResult{}, err
	}
	if err := validateComponentAmount("discount_minor", input.DiscountMinor); err != nil {
		return ItemizedCompileResult{}, err
	}
	if err := validateComponentAmount("settle_amount_minor", input.SettleAmountMinor); err != nil {
		return ItemizedCompileResult{}, err
	}

	var (
		itemsSubtotal       int64
		unclaimedItemsMinor int64
	)
	memberItems := make(map[string]int64)
	activeMembers := map[string]struct{}{
		payerID: {},
	}
	seenItemIDs := make(map[string]struct{}, len(input.Items))

	for idx, item := range input.Items {
		itemKey := item.ID
		if itemKey == "" {
			itemKey = fmt.Sprintf("item_%d", idx)
		} else {
			if _, dup := seenItemIDs[itemKey]; dup {
				return ItemizedCompileResult{}, newValidationError(
					ErrCodeInvalidItem,
					fmt.Sprintf("duplicate item id %q", itemKey),
					map[string]any{"item_id": itemKey},
				)
			}
			seenItemIDs[itemKey] = struct{}{}
		}

		if item.Quantity < 1 || item.Quantity > MaxItemQuantity {
			return ItemizedCompileResult{}, newValidationError(
				ErrCodeInvalidQuantity,
				fmt.Sprintf("item %q quantity must be between 1 and %d", itemKey, MaxItemQuantity),
				map[string]any{"item_id": itemKey, "quantity": item.Quantity, "max_quantity": MaxItemQuantity},
			)
		}
		if item.AmountMinor < 0 {
			return ItemizedCompileResult{}, newValidationError(
				ErrCodeInvalidAmount,
				fmt.Sprintf("item %q amount_minor must not be negative", itemKey),
				map[string]any{"item_id": itemKey, "amount_minor": item.AmountMinor},
			)
		}
		if item.AmountMinor > domain.MaxAmountMinor {
			return ItemizedCompileResult{}, newValidationError(
				ErrCodeInvalidAmount,
				fmt.Sprintf("item %q amount_minor exceeds maximum supported amount", itemKey),
				map[string]any{"item_id": itemKey, "amount_minor": item.AmountMinor},
			)
		}
		if item.AmountMinor > domain.MaxAmountMinor-itemsSubtotal {
			return ItemizedCompileResult{}, newValidationError(
				ErrCodeInvalidAmount,
				"sum of item amounts exceeds maximum supported amount",
				nil,
			)
		}
		itemsSubtotal += item.AmountMinor

		// Validate all unit keys in UnitClaimants deterministically before processing claims.
		unitIndices := make([]int, 0, len(item.UnitClaimants))
		for unitIdx := range item.UnitClaimants {
			unitIndices = append(unitIndices, unitIdx)
		}
		sort.Ints(unitIndices)
		for _, unitIdx := range unitIndices {
			if unitIdx < 1 || unitIdx > item.Quantity {
				return ItemizedCompileResult{}, newValidationError(
					ErrCodeInvalidUnitIndex,
					fmt.Sprintf("unit_index %d out of range 1..%d for item %q", unitIdx, item.Quantity, itemKey),
					map[string]any{"item_id": itemKey, "unit_index": unitIdx, "quantity": item.Quantity},
				)
			}
		}

		qty := int64(item.Quantity)
		base := item.AmountMinor / qty
		rem := item.AmountMinor % qty

		// Process only claimed units sparsely and derive unclaimed amount in O(1)
		// from (item.AmountMinor - claimedItemMinor) when unclaimedUnits > 0.
		claimedUnits := 0
		var claimedItemMinor int64

		for _, u := range unitIndices {
			claimants, err := dedupeAndSortClaimants(item.UnitClaimants[u])
			if err != nil {
				return ItemizedCompileResult{}, err
			}
			if len(claimants) == 0 {
				continue
			}

			unitMinor := base
			if int64(u) <= rem {
				unitMinor++
			}
			claimedUnits++
			claimedItemMinor += unitMinor

			n := int64(len(claimants))
			uBase := unitMinor / n
			uRem := unitMinor % n

			// Settlement-stable rounding: every non-payer claimant always receives
			// floor(unitMinor / n); the payer absorbs any 0..(n-1) rounding residue
			// whether or not the payer co-claimed this unit.
			for _, m := range claimants {
				activeMembers[m] = struct{}{}
				memberItems[m] += uBase
			}
			if uRem > 0 {
				memberItems[payerID] += uRem
			}
		}

		if unclaimedUnits := item.Quantity - claimedUnits; unclaimedUnits > 0 {
			unclaimedItemsMinor += item.AmountMinor - claimedItemMinor
		}
	}

	// Compute gross and net totals with domain.MaxAmountMinor cap so offsetting
	// huge extras and huge discount cannot bypass bounds.
	grossTotal := itemsSubtotal
	for _, add := range []int64{input.TaxMinor, input.TipMinor, input.FeeMinor} {
		if add > domain.MaxAmountMinor-grossTotal {
			return ItemizedCompileResult{}, newValidationError(
				ErrCodeInvalidAmount,
				"gross expense total exceeds maximum supported amount",
				nil,
			)
		}
		grossTotal += add
	}
	if input.DiscountMinor > grossTotal {
		return ItemizedCompileResult{}, newValidationError(
			ErrCodeInvalidDiscount,
			fmt.Sprintf("discount_minor (%d) exceeds gross total (%d)", input.DiscountMinor, grossTotal),
			map[string]any{"discount_minor": input.DiscountMinor, "gross_total_minor": grossTotal},
		)
	}
	totalMinor := grossTotal - input.DiscountMinor
	if totalMinor <= 0 {
		if input.DiscountMinor > 0 && grossTotal > 0 {
			return ItemizedCompileResult{}, newValidationError(
				ErrCodeInvalidDiscount,
				"discount reduces expense total to zero",
				map[string]any{"discount_minor": input.DiscountMinor, "gross_total_minor": grossTotal},
			)
		}
		return ItemizedCompileResult{}, newValidationError(
			ErrCodeInvalidAmount,
			"computed expense total must be greater than zero",
			map[string]any{"total_minor": totalMinor},
		)
	}
	if totalMinor > domain.MaxAmountMinor {
		return ItemizedCompileResult{}, newValidationError(
			ErrCodeInvalidAmount,
			fmt.Sprintf("computed expense total (%d) exceeds maximum supported amount", totalMinor),
			map[string]any{"total_minor": totalMinor},
		)
	}

	targetTotal := totalMinor
	if input.SettleAmountMinor > 0 {
		targetTotal = input.SettleAmountMinor
	}

	sortedMembers := make([]string, 0, len(activeMembers))
	for m := range activeMembers {
		sortedMembers = append(sortedMembers, m)
	}
	sort.Strings(sortedMembers)

	paidShares := make(map[string]int64, len(sortedMembers))
	settleShares := make(map[string]int64, len(sortedMembers))
	var sumNonPayerPaid, sumNonPayerSettle int64

	for _, m := range sortedMembers {
		if m == payerID {
			continue
		}
		sub := memberItems[m]
		if sub <= 0 || itemsSubtotal <= 0 {
			paidShares[m] = 0
			settleShares[m] = 0
			continue
		}
		pShare := floorMulDiv64(totalMinor, sub, itemsSubtotal)
		var sShare int64
		if targetTotal == totalMinor {
			sShare = pShare
		} else {
			sShare = floorMulDiv64(targetTotal, sub, itemsSubtotal)
		}
		paidShares[m] = pShare
		settleShares[m] = sShare
		sumNonPayerPaid += pShare
		sumNonPayerSettle += sShare
	}

	// Payer absorbs all remaining cents (unclaimed items + proportional extras + rounding).
	paidShares[payerID] = totalMinor - sumNonPayerPaid
	settleShares[payerID] = targetTotal - sumNonPayerSettle

	breakdowns := make([]ItemizedMemberBreakdown, 0, len(sortedMembers))
	splits := make([]domain.ExpenseSplit, 0, len(sortedMembers))

	for _, m := range sortedMembers {
		sub := memberItems[m]
		pShare := paidShares[m]
		sShare := settleShares[m]
		var extras int64
		if m == payerID {
			extras = pShare - sub - unclaimedItemsMinor
		} else {
			extras = pShare - sub
		}
		breakdowns = append(breakdowns, ItemizedMemberBreakdown{
			MemberID:          m,
			ItemSubtotalMinor: sub,
			ExtrasMinor:       extras,
			TotalMinor:        pShare,
			SettleMinor:       sShare,
		})
		if sShare > 0 {
			splits = append(splits, domain.ExpenseSplit{
				MemberID:   m,
				ShareMinor: sShare,
			})
		}
	}

	var unclaimedWithExtras int64
	if unclaimedItemsMinor > 0 && itemsSubtotal > 0 {
		unclaimedWithExtras = floorMulDiv64(totalMinor, unclaimedItemsMinor, itemsSubtotal)
	}

	extrasNet := (input.TaxMinor + input.TipMinor + input.FeeMinor) - input.DiscountMinor

	return ItemizedCompileResult{
		ItemsSubtotalMinor:       itemsSubtotal,
		UnclaimedMinor:           unclaimedItemsMinor,
		UnclaimedWithExtrasMinor: unclaimedWithExtras,
		TaxMinor:                 input.TaxMinor,
		TipMinor:                 input.TipMinor,
		FeeMinor:                 input.FeeMinor,
		DiscountMinor:            input.DiscountMinor,
		ExtrasNetMinor:           extrasNet,
		TotalMinor:               totalMinor,
		SettleTotalMinor:         targetTotal,
		Members:                  breakdowns,
		Splits:                   splits,
	}, nil
}

func validateComponentAmount(field string, val int64) error {
	if val < 0 {
		return newValidationError(
			ErrCodeInvalidAmount,
			fmt.Sprintf("%s must not be negative", field),
			map[string]any{"field": field, "value": val},
		)
	}
	if val > domain.MaxAmountMinor {
		return newValidationError(
			ErrCodeInvalidAmount,
			fmt.Sprintf("%s exceeds maximum supported amount", field),
			map[string]any{"field": field, "value": val},
		)
	}
	return nil
}

// floorMulDiv64 computes floor((a * b) / denom) using exact 128-bit unsigned arithmetic.
// Preconditions: a >= 0, b >= 0, denom > 0, and b <= denom (so quotient <= a <= math.MaxInt64).
func floorMulDiv64(a, b, denom int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if b == denom {
		return a
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	quo, _ := bits.Div64(hi, lo, uint64(denom))
	return int64(quo)
}

func dedupeAndSortClaimants(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			return nil, newValidationError(
				ErrCodeInvalidParticipant,
				"claimant member_id must not be empty",
				nil,
			)
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out, nil
}
