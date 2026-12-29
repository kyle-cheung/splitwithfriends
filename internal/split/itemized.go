package split

import (
	"fmt"
	"math"
	"math/bits"
	"sort"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Machine-readable validation error codes specific to itemized expense calculation.
const (
	ErrCodeNoItems                = "NO_ITEMS"
	ErrCodeInvalidItem            = "INVALID_ITEM"
	ErrCodeInvalidQuantity        = "INVALID_QUANTITY"
	ErrCodeOverAllocated          = "OVER_ALLOCATED"
	ErrCodeInvalidExtraChargeMode = "INVALID_EXTRA_CHARGE_MODE"
	ErrCodeInvalidDiscount        = "INVALID_DISCOUNT"
)

// ItemizedInput describes the line items, allocations, and extra charges of an itemized expense.
type ItemizedInput struct {
	Items           []domain.ExpenseItem
	TaxMinor        int64
	TipMinor        int64
	FeeMinor        int64
	DiscountMinor   int64
	ExtraChargeMode domain.ExtraChargeMode
}

// ComputeItemized deterministically calculates per-item allocation amounts, per-member
// subtotals, tax/tip/fee/discount distributions, and (when fully allocated) canonical
// expense_splits summing strictly to TotalMinor using 100% integer arithmetic.
func ComputeItemized(in ItemizedInput) (*domain.ItemizedCalculation, error) {
	if len(in.Items) == 0 {
		return nil, newValidationError(
			ErrCodeNoItems,
			"at least one line item is required",
			nil,
		)
	}

	mode := in.ExtraChargeMode
	if mode == "" {
		mode = domain.ExtraChargeModeProportional
	}
	if !mode.IsValid() {
		return nil, newValidationError(
			ErrCodeInvalidExtraChargeMode,
			fmt.Sprintf("unsupported extra_charge_mode %q", mode),
			map[string]any{"extra_charge_mode": string(mode)},
		)
	}

	if in.TaxMinor < 0 {
		return nil, newValidationError(ErrCodeInvalidAmount, "tax_minor must not be negative", map[string]any{"field": "tax_minor", "value": in.TaxMinor})
	}
	if in.TipMinor < 0 {
		return nil, newValidationError(ErrCodeInvalidAmount, "tip_minor must not be negative", map[string]any{"field": "tip_minor", "value": in.TipMinor})
	}
	if in.FeeMinor < 0 {
		return nil, newValidationError(ErrCodeInvalidAmount, "fee_minor must not be negative", map[string]any{"field": "fee_minor", "value": in.FeeMinor})
	}
	if in.DiscountMinor < 0 {
		return nil, newValidationError(ErrCodeInvalidAmount, "discount_minor must not be negative", map[string]any{"field": "discount_minor", "value": in.DiscountMinor})
	}

	itemSummaries := make(map[string]domain.ItemAllocationSummary, len(in.Items))
	seenItemIDs := make(map[string]struct{}, len(in.Items))
	memberSubtotals := make(map[string]int64)

	var (
		itemsSubtotal       int64
		allocatedSubtotal   int64
		unallocatedSubtotal int64
		unallocatedItems    int
	)

	type validatedAlloc struct {
		key       string
		id        string
		pos       int
		qtyMilli  int64
		memberIDs []string
	}

	for itemIdx, item := range in.Items {
		itemKey := item.ID
		if itemKey == "" {
			itemKey = fmt.Sprintf("item_%d", itemIdx)
		} else {
			if _, dup := seenItemIDs[itemKey]; dup {
				return nil, newValidationError(
					ErrCodeInvalidItem,
					fmt.Sprintf("duplicate item id %q", itemKey),
					map[string]any{"item_id": itemKey},
				)
			}
			seenItemIDs[itemKey] = struct{}{}
		}

		if item.QuantityMilli <= 0 {
			return nil, newValidationError(
				ErrCodeInvalidQuantity,
				fmt.Sprintf("item %q quantity_milli must be greater than zero", itemKey),
				map[string]any{"item_id": itemKey, "quantity_milli": item.QuantityMilli},
			)
		}
		if item.AmountMinor < 0 {
			return nil, newValidationError(
				ErrCodeInvalidAmount,
				fmt.Sprintf("item %q amount_minor must not be negative", itemKey),
				map[string]any{"item_id": itemKey, "amount_minor": item.AmountMinor},
			)
		}
		if item.AmountMinor > math.MaxInt64-itemsSubtotal {
			return nil, newValidationError(ErrCodeInvalidAmount, "sum of item amounts exceeds supported range", nil)
		}
		itemsSubtotal += item.AmountMinor

		allocs := make([]validatedAlloc, 0, len(item.Allocations))
		var allocatedQty int64
		for allocIdx, alloc := range item.Allocations {
			if alloc.QuantityMilli <= 0 {
				return nil, newValidationError(
					ErrCodeInvalidQuantity,
					fmt.Sprintf("allocation quantity_milli on item %q must be greater than zero", itemKey),
					map[string]any{"item_id": itemKey, "allocation_id": alloc.ID, "quantity_milli": alloc.QuantityMilli},
				)
			}
			sortedMembers, err := validateAndSortMemberIDs(alloc.MemberIDs)
			if err != nil {
				return nil, err
			}
			if alloc.QuantityMilli > math.MaxInt64-allocatedQty {
				return nil, newValidationError(
					ErrCodeOverAllocated,
					fmt.Sprintf("allocations on item %q exceed supported quantity range", itemKey),
					map[string]any{"item_id": itemKey, "item_quantity_milli": item.QuantityMilli},
				)
			}
			allocatedQty += alloc.QuantityMilli

			allocKey := alloc.ID
			if allocKey == "" {
				allocKey = fmt.Sprintf("%s_alloc_%d", itemKey, allocIdx)
			}
			allocs = append(allocs, validatedAlloc{
				key:       allocKey,
				id:        alloc.ID,
				pos:       allocIdx,
				qtyMilli:  alloc.QuantityMilli,
				memberIDs: sortedMembers,
			})
		}

		if allocatedQty > item.QuantityMilli {
			return nil, newValidationError(
				ErrCodeOverAllocated,
				fmt.Sprintf("item %q allocated quantity %d exceeds item quantity %d", itemKey, allocatedQty, item.QuantityMilli),
				map[string]any{
					"item_id":                  itemKey,
					"item_quantity_milli":      item.QuantityMilli,
					"allocated_quantity_milli": allocatedQty,
					"excess_quantity_milli":    allocatedQty - item.QuantityMilli,
				},
			)
		}

		remainingQty := item.QuantityMilli - allocatedQty
		if remainingQty > 0 {
			unallocatedItems++
		}

		// Partition item.AmountMinor across [alloc_0..alloc_{k-1}, unallocated_bucket]
		// proportionally to quantity_milli / item.QuantityMilli.
		weights := make([]int64, len(allocs)+1)
		for i, a := range allocs {
			weights[i] = a.qtyMilli
		}
		unallocBucketIdx := len(allocs)
		weights[unallocBucketIdx] = remainingQty

		bucketAmounts := distributeHamilton(item.AmountMinor, weights, item.QuantityMilli, func(i, j int) bool {
			iUnalloc := i == unallocBucketIdx
			jUnalloc := j == unallocBucketIdx
			if iUnalloc != jUnalloc {
				return !iUnalloc // allocations always win tie-breaks over unallocated bucket
			}
			if iUnalloc {
				return false
			}
			if allocs[i].id != allocs[j].id {
				return allocs[i].id < allocs[j].id
			}
			return allocs[i].pos < allocs[j].pos
		})

		allocAmounts := make(map[string]int64, len(allocs))
		var itemAllocatedAmount int64
		for i, a := range allocs {
			amt := bucketAmounts[i]
			allocAmounts[a.key] = amt
			itemAllocatedAmount += amt

			// Split amt equally across sorted a.memberIDs (canonical ComputeEqual remainder rule).
			n := int64(len(a.memberIDs))
			base := amt / n
			rem := amt % n
			for mIdx, memberID := range a.memberIDs {
				share := base
				if int64(mIdx) < rem {
					share++
				}
				memberSubtotals[memberID] += share
			}
		}

		itemUnallocAmount := bucketAmounts[unallocBucketIdx]
		allocatedSubtotal += itemAllocatedAmount
		unallocatedSubtotal += itemUnallocAmount

		itemSummaries[itemKey] = domain.ItemAllocationSummary{
			ItemID:                 itemKey,
			QuantityMilli:          item.QuantityMilli,
			AllocatedQuantityMilli: allocatedQty,
			RemainingQuantityMilli: remainingQty,
			AllocatedAmountMinor:   itemAllocatedAmount,
			UnallocatedAmountMinor: itemUnallocAmount,
			AllocationAmounts:      allocAmounts,
		}
	}

	// Validate aggregate totals without int64 overflow.
	grossTotal := itemsSubtotal
	for _, add := range []int64{in.TaxMinor, in.TipMinor, in.FeeMinor} {
		if add > math.MaxInt64-grossTotal {
			return nil, newValidationError(ErrCodeInvalidAmount, "total expense amount exceeds supported range", nil)
		}
		grossTotal += add
	}
	if in.DiscountMinor > grossTotal {
		return nil, newValidationError(
			ErrCodeInvalidDiscount,
			fmt.Sprintf("discount_minor (%d) exceeds gross total (%d)", in.DiscountMinor, grossTotal),
			map[string]any{"discount_minor": in.DiscountMinor, "gross_total_minor": grossTotal},
		)
	}
	computedTotal := grossTotal - in.DiscountMinor
	if computedTotal <= 0 {
		if in.DiscountMinor > 0 && grossTotal > 0 {
			return nil, newValidationError(
				ErrCodeInvalidDiscount,
				"discount reduces expense total to zero",
				map[string]any{"discount_minor": in.DiscountMinor, "gross_total_minor": grossTotal},
			)
		}
		return nil, newValidationError(
			ErrCodeInvalidAmount,
			"computed expense total must be greater than zero",
			map[string]any{"total_minor": computedTotal},
		)
	}

	activeMembers := make([]string, 0, len(memberSubtotals))
	for memberID := range memberSubtotals {
		activeMembers = append(activeMembers, memberID)
	}
	sort.Strings(activeMembers)

	isComplete := unallocatedItems == 0
	memberShares := make([]domain.ItemizedMemberShare, len(activeMembers))

	var (
		taxDist      []int64
		tipDist      []int64
		feeDist      []int64
		discountDist []int64
	)

	if len(activeMembers) > 0 {
		if isComplete {
			weights, totalWeight := buildMemberWeights(activeMembers, memberSubtotals, mode, allocatedSubtotal)
			tieBreak := func(i, j int) bool { return activeMembers[i] < activeMembers[j] }
			taxDist = distributeHamilton(in.TaxMinor, weights, totalWeight, tieBreak)
			tipDist = distributeHamilton(in.TipMinor, weights, totalWeight, tieBreak)
			feeDist = distributeHamilton(in.FeeMinor, weights, totalWeight, tieBreak)
			discountDist = distributeHamilton(in.DiscountMinor, weights, totalWeight, tieBreak)
		} else {
			if mode == domain.ExtraChargeModeProportional && itemsSubtotal > 0 {
				// Include an implicit unallocated bucket weighted by unallocatedSubtotal so early
				// claimers see realistic proportional tax/tip instead of 100% of table extras.
				n := len(activeMembers)
				weights := make([]int64, n+1)
				for i, id := range activeMembers {
					weights[i] = memberSubtotals[id]
				}
				weights[n] = unallocatedSubtotal
				tieBreak := func(i, j int) bool {
					if (i == n) != (j == n) {
						return i != n // members beat unallocated on tie
					}
					if i == n {
						return false
					}
					return activeMembers[i] < activeMembers[j]
				}
				taxDist = distributeHamilton(in.TaxMinor, weights, itemsSubtotal, tieBreak)
				tipDist = distributeHamilton(in.TipMinor, weights, itemsSubtotal, tieBreak)
				feeDist = distributeHamilton(in.FeeMinor, weights, itemsSubtotal, tieBreak)
				discountDist = distributeHamilton(in.DiscountMinor, weights, itemsSubtotal, tieBreak)
			} else {
				// Equal mode (or all-$0 items with non-zero extras): split equally across current active claimants.
				n := len(activeMembers)
				weights := make([]int64, n)
				for i := range weights {
					weights[i] = 1
				}
				tieBreak := func(i, j int) bool { return activeMembers[i] < activeMembers[j] }
				taxDist = distributeHamilton(in.TaxMinor, weights, int64(n), tieBreak)
				tipDist = distributeHamilton(in.TipMinor, weights, int64(n), tieBreak)
				feeDist = distributeHamilton(in.FeeMinor, weights, int64(n), tieBreak)
				discountDist = distributeHamilton(in.DiscountMinor, weights, int64(n), tieBreak)
			}
		}
	}

	var sumMemberTotals int64
	for i, memberID := range activeMembers {
		sub := memberSubtotals[memberID]
		tax := taxDist[i]
		tip := tipDist[i]
		fee := feeDist[i]
		disc := discountDist[i]
		total := sub + tax + tip + fee - disc
		if isComplete && total < 0 {
			return nil, newValidationError(
				ErrCodeInvalidDiscount,
				fmt.Sprintf("discount causes negative total (%d) for member %q", total, memberID),
				map[string]any{"member_id": memberID, "total_minor": total},
			)
		}
		memberShares[i] = domain.ItemizedMemberShare{
			MemberID:      memberID,
			SubtotalMinor: sub,
			TaxMinor:      tax,
			TipMinor:      tip,
			FeeMinor:      fee,
			DiscountMinor: disc,
			TotalMinor:    total,
		}
		sumMemberTotals += total
	}

	var (
		splits                []domain.ExpenseSplit
		unallocatedTotalMinor int64
	)
	if isComplete {
		splits = make([]domain.ExpenseSplit, len(memberShares))
		for i, ms := range memberShares {
			splits[i] = domain.ExpenseSplit{
				MemberID:   ms.MemberID,
				ShareMinor: ms.TotalMinor,
			}
		}
		unallocatedTotalMinor = 0
	} else {
		unallocatedTotalMinor = computedTotal - sumMemberTotals
	}

	return &domain.ItemizedCalculation{
		ItemsSubtotalMinor:       itemsSubtotal,
		AllocatedSubtotalMinor:   allocatedSubtotal,
		UnallocatedSubtotalMinor: unallocatedSubtotal,
		TaxMinor:                 in.TaxMinor,
		TipMinor:                 in.TipMinor,
		FeeMinor:                 in.FeeMinor,
		DiscountMinor:            in.DiscountMinor,
		TotalMinor:               computedTotal,
		UnallocatedTotalMinor:    unallocatedTotalMinor,
		TotalItems:               len(in.Items),
		UnallocatedItems:         unallocatedItems,
		IsComplete:               isComplete,
		ItemSummaries:            itemSummaries,
		MemberShares:             memberShares,
		Splits:                   splits,
	}, nil
}

func buildMemberWeights(activeMembers []string, subtotals map[string]int64, mode domain.ExtraChargeMode, allocatedSubtotal int64) ([]int64, int64) {
	n := len(activeMembers)
	weights := make([]int64, n)
	if mode == domain.ExtraChargeModeProportional && allocatedSubtotal > 0 {
		for i, id := range activeMembers {
			weights[i] = subtotals[id]
		}
		return weights, allocatedSubtotal
	}
	for i := range weights {
		weights[i] = 1
	}
	return weights, int64(n)
}

// distributeHamilton partitions totalMinor (>= 0) across buckets proportional to
// non-negative weights summing to totalWeight (> 0) using exact 128-bit arithmetic
// and the Hamilton largest-remainder method with caller-provided deterministic tie-breaking.
func distributeHamilton(totalMinor int64, weights []int64, totalWeight int64, lessTie func(i, j int) bool) []int64 {
	n := len(weights)
	floors := make([]int64, n)
	if n == 0 || totalMinor <= 0 || totalWeight <= 0 {
		return floors
	}

	rems := make([]uint64, n)
	var distributed int64
	denom := uint64(totalWeight)
	totalU := uint64(totalMinor)

	for i, w := range weights {
		if w <= 0 {
			continue
		}
		hi, lo := bits.Mul64(totalU, uint64(w))
		quo, rem := bits.Div64(hi, lo, denom)
		floors[i] = int64(quo)
		rems[i] = rem
		distributed += int64(quo)
	}

	leftover := totalMinor - distributed
	if leftover <= 0 {
		return floors
	}

	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		if rems[ia] != rems[ib] {
			return rems[ia] > rems[ib]
		}
		return lessTie(ia, ib)
	})

	for i := int64(0); i < leftover; i++ {
		floors[order[i]]++
	}
	return floors
}
