package split

import (
	"fmt"
	"math"
	"math/bits"
	"sort"
	"strings"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// TotalBasisPoints represents 100.00% in basis points (1 bp = 0.01%).
const TotalBasisPoints int64 = 10000

// Machine-readable validation error codes returned by the split engine.
const (
	ErrCodeInvalidAmount         = "INVALID_AMOUNT"
	ErrCodeNoParticipants        = "NO_PARTICIPANTS"
	ErrCodeDuplicateParticipant  = "DUPLICATE_PARTICIPANT"
	ErrCodeInvalidParticipant    = "INVALID_PARTICIPANT"
	ErrCodeInvalidSplitType      = "INVALID_SPLIT_TYPE"
	ErrCodeSplitSumMismatch      = "SPLIT_SUM_MISMATCH"
	ErrCodePercentageSumMismatch = "PERCENTAGE_SUM_MISMATCH"
)

// ValidationError is a structured, machine-readable error returned for invalid split inputs.
type ValidationError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func newValidationError(code, message string, details map[string]any) *ValidationError {
	return &ValidationError{
		Code:    code,
		Message: message,
		Details: details,
	}
}

func validateAndSortMemberIDs(memberIDs []string) ([]string, error) {
	if len(memberIDs) == 0 {
		return nil, newValidationError(
			ErrCodeNoParticipants,
			"at least one participant is required",
			nil,
		)
	}
	seen := make(map[string]struct{}, len(memberIDs))
	sorted := make([]string, 0, len(memberIDs))
	for _, id := range memberIDs {
		if strings.TrimSpace(id) == "" {
			return nil, newValidationError(
				ErrCodeInvalidParticipant,
				"participant member_id must not be empty",
				nil,
			)
		}
		if _, dup := seen[id]; dup {
			return nil, newValidationError(
				ErrCodeDuplicateParticipant,
				fmt.Sprintf("duplicate participant %q", id),
				map[string]any{"member_id": id},
			)
		}
		seen[id] = struct{}{}
		sorted = append(sorted, id)
	}
	sort.Strings(sorted)
	return sorted, nil
}

// ComputeEqual divides totalMinor evenly across memberIDs in deterministic sorted
// memberID order, allocating +1 minor unit to the first (totalMinor % N) members
// so SUM(share_minor) == totalMinor always holds.
func ComputeEqual(totalMinor int64, memberIDs []string) ([]domain.ExpenseSplit, error) {
	if totalMinor <= 0 {
		return nil, newValidationError(
			ErrCodeInvalidAmount,
			"total amount must be greater than zero",
			map[string]any{"total_minor": totalMinor},
		)
	}
	sorted, err := validateAndSortMemberIDs(memberIDs)
	if err != nil {
		return nil, err
	}

	n := int64(len(sorted))
	base := totalMinor / n
	rem := totalMinor % n

	splits := make([]domain.ExpenseSplit, len(sorted))
	for i, id := range sorted {
		share := base
		if int64(i) < rem {
			share++
		}
		splits[i] = domain.ExpenseSplit{
			MemberID:   id,
			ShareMinor: share,
		}
	}
	return splits, nil
}

// ComputeExact validates exact per-member minor-unit shares and returns deterministic
// splits sorted by memberID. Every share must be >= 0 and SUM(share) == totalMinor.
func ComputeExact(totalMinor int64, exactByMember map[string]int64) ([]domain.ExpenseSplit, error) {
	if totalMinor <= 0 {
		return nil, newValidationError(
			ErrCodeInvalidAmount,
			"total amount must be greater than zero",
			map[string]any{"total_minor": totalMinor},
		)
	}
	if len(exactByMember) == 0 {
		return nil, newValidationError(
			ErrCodeNoParticipants,
			"at least one participant is required",
			nil,
		)
	}

	ids := make([]string, 0, len(exactByMember))
	for id := range exactByMember {
		if strings.TrimSpace(id) == "" {
			return nil, newValidationError(
				ErrCodeInvalidParticipant,
				"participant member_id must not be empty",
				nil,
			)
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var sum int64
	for _, id := range ids {
		share := exactByMember[id]
		if share < 0 {
			return nil, newValidationError(
				ErrCodeInvalidAmount,
				fmt.Sprintf("exact share for %q must not be negative", id),
				map[string]any{"member_id": id, "share_minor": share},
			)
		}
		if share > math.MaxInt64-sum {
			return nil, newValidationError(
				ErrCodeInvalidAmount,
				"sum of exact shares exceeds supported range",
				nil,
			)
		}
		sum += share
	}

	if sum != totalMinor {
		return nil, newValidationError(
			ErrCodeSplitSumMismatch,
			fmt.Sprintf("exact splits sum to %d, expected %d", sum, totalMinor),
			map[string]any{
				"expected_minor": totalMinor,
				"actual_minor":   sum,
				"diff_minor":     totalMinor - sum,
			},
		)
	}

	splits := make([]domain.ExpenseSplit, len(ids))
	for i, id := range ids {
		val := exactByMember[id]
		splits[i] = domain.ExpenseSplit{
			MemberID:        id,
			ShareMinor:      val,
			InputValueMinor: &val,
		}
	}
	return splits, nil
}

// ComputePercentage divides totalMinor according to per-member basis points
// (10000 == 100.00%) using the largest-remainder (Hamilton) method with
// deterministic tie-breaking by memberID ascending.
func ComputePercentage(totalMinor int64, bpsByMember map[string]int64) ([]domain.ExpenseSplit, error) {
	if totalMinor <= 0 {
		return nil, newValidationError(
			ErrCodeInvalidAmount,
			"total amount must be greater than zero",
			map[string]any{"total_minor": totalMinor},
		)
	}
	if len(bpsByMember) == 0 {
		return nil, newValidationError(
			ErrCodeNoParticipants,
			"at least one participant is required",
			nil,
		)
	}

	ids := make([]string, 0, len(bpsByMember))
	for id := range bpsByMember {
		if strings.TrimSpace(id) == "" {
			return nil, newValidationError(
				ErrCodeInvalidParticipant,
				"participant member_id must not be empty",
				nil,
			)
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var sumBps int64
	for _, id := range ids {
		bps := bpsByMember[id]
		if bps < 0 {
			return nil, newValidationError(
				ErrCodeInvalidAmount,
				fmt.Sprintf("percentage for %q must not be negative", id),
				map[string]any{"member_id": id, "bps": bps},
			)
		}
		if bps > math.MaxInt64-sumBps {
			return nil, newValidationError(
				ErrCodePercentageSumMismatch,
				"percentage sum exceeds supported range",
				map[string]any{"expected_bps": TotalBasisPoints},
			)
		}
		sumBps += bps
	}

	if sumBps != TotalBasisPoints {
		return nil, newValidationError(
			ErrCodePercentageSumMismatch,
			fmt.Sprintf("percentages sum to %d bps, expected %d bps (100.00%%)", sumBps, TotalBasisPoints),
			map[string]any{
				"expected_bps": TotalBasisPoints,
				"actual_bps":   sumBps,
				"diff_bps":     TotalBasisPoints - sumBps,
			},
		)
	}

	type allocationItem struct {
		index     int
		memberID  string
		bps       int64
		floor     int64
		remainder uint64
	}

	items := make([]allocationItem, len(ids))
	var distributed int64
	for i, id := range ids {
		bps := bpsByMember[id]
		// Exact 128-bit multiplication and division avoids overflow for any int64 totalMinor.
		hi, lo := bits.Mul64(uint64(totalMinor), uint64(bps))
		quo, rem := bits.Div64(hi, lo, uint64(TotalBasisPoints))
		floorShare := int64(quo)
		distributed += floorShare
		items[i] = allocationItem{
			index:     i,
			memberID:  id,
			bps:       bps,
			floor:     floorShare,
			remainder: rem,
		}
	}

	leftover := totalMinor - distributed
	order := make([]int, len(items))
	for i := range items {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		ia, ib := items[order[a]], items[order[b]]
		if ia.remainder != ib.remainder {
			return ia.remainder > ib.remainder
		}
		return ia.memberID < ib.memberID
	})

	for i := int64(0); i < leftover; i++ {
		items[order[i]].floor++
	}

	splits := make([]domain.ExpenseSplit, len(items))
	for i, item := range items {
		bps := item.bps
		splits[i] = domain.ExpenseSplit{
			MemberID:        item.memberID,
			ShareMinor:      item.floor,
			InputValueMinor: &bps,
		}
	}
	return splits, nil
}

// ComputeSplits is the unified entrypoint for equal, exact, and percentage split calculation.
func ComputeSplits(totalMinor int64, splitType domain.SplitType, memberIDs []string, inputs map[string]int64) ([]domain.ExpenseSplit, error) {
	switch splitType {
	case domain.SplitTypeEqual:
		return ComputeEqual(totalMinor, memberIDs)

	case domain.SplitTypeExact:
		resolved, err := resolveParticipantInputs(memberIDs, inputs)
		if err != nil {
			return nil, err
		}
		return ComputeExact(totalMinor, resolved)

	case domain.SplitTypePercentage:
		resolved, err := resolveParticipantInputs(memberIDs, inputs)
		if err != nil {
			return nil, err
		}
		return ComputePercentage(totalMinor, resolved)

	default:
		return nil, newValidationError(
			ErrCodeInvalidSplitType,
			fmt.Sprintf("unsupported split type %q", splitType),
			map[string]any{"split_type": string(splitType)},
		)
	}
}

func resolveParticipantInputs(memberIDs []string, inputs map[string]int64) (map[string]int64, error) {
	if len(memberIDs) == 0 {
		return inputs, nil
	}
	sorted, err := validateAndSortMemberIDs(memberIDs)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]struct{}, len(sorted))
	resolved := make(map[string]int64, len(sorted))
	for _, id := range sorted {
		allowed[id] = struct{}{}
		resolved[id] = inputs[id]
	}
	for id := range inputs {
		if _, ok := allowed[id]; !ok {
			return nil, newValidationError(
				ErrCodeInvalidParticipant,
				fmt.Sprintf("input provided for non-participating member %q", id),
				map[string]any{"member_id": id},
			)
		}
	}
	return resolved, nil
}

// BackfillEqualExpense recalculates splits for an eligible historical all-group equal
// expense when a new member joins the group. Returns (updatedSplits, true, nil) if
// eligible, or (clonedOriginalSplits, false, nil) if not eligible.
func BackfillEqualExpense(expense domain.Expense, newMemberID string) ([]domain.ExpenseSplit, bool, error) {
	if strings.TrimSpace(newMemberID) == "" {
		return cloneSplits(expense.Splits), false, newValidationError(
			ErrCodeInvalidParticipant,
			"new member_id must not be empty",
			nil,
		)
	}

	if expense.DeletedAt != nil ||
		expense.SplitType != domain.SplitTypeEqual ||
		expense.SplitScope != domain.SplitScopeAllGroup {
		return cloneSplits(expense.Splits), false, nil
	}

	members := make([]string, 0, len(expense.Splits)+1)
	seen := make(map[string]struct{}, len(expense.Splits)+1)
	var payerOldSplit *domain.ExpenseSplit

	for i := range expense.Splits {
		sp := expense.Splits[i]
		if sp.MemberID == newMemberID {
			return cloneSplits(expense.Splits), false, nil
		}
		if sp.MemberID != expense.PaidByMemberID && sp.SettledMinor > 0 {
			return cloneSplits(expense.Splits), false, nil
		}
		if sp.MemberID == expense.PaidByMemberID {
			cp := sp
			payerOldSplit = &cp
		}
		if _, dup := seen[sp.MemberID]; !dup {
			seen[sp.MemberID] = struct{}{}
			members = append(members, sp.MemberID)
		}
	}
	members = append(members, newMemberID)

	recalculated, err := ComputeEqual(expense.SettleAmountMinor, members)
	if err != nil {
		return cloneSplits(expense.Splits), false, err
	}

	for i := range recalculated {
		recalculated[i].ExpenseID = expense.ID
		if payerOldSplit != nil && recalculated[i].MemberID == expense.PaidByMemberID && payerOldSplit.SettledMinor > 0 {
			if payerOldSplit.ShareMinor > 0 && payerOldSplit.SettledMinor >= payerOldSplit.ShareMinor {
				recalculated[i].SettledMinor = recalculated[i].ShareMinor
				if payerOldSplit.SettledAt != nil {
					t := *payerOldSplit.SettledAt
					recalculated[i].SettledAt = &t
				}
			} else if payerOldSplit.SettledMinor <= recalculated[i].ShareMinor {
				recalculated[i].SettledMinor = payerOldSplit.SettledMinor
			} else {
				recalculated[i].SettledMinor = recalculated[i].ShareMinor
			}
		}
	}

	return recalculated, true, nil
}

func cloneSplits(src []domain.ExpenseSplit) []domain.ExpenseSplit {
	if src == nil {
		return nil
	}
	dst := make([]domain.ExpenseSplit, len(src))
	for i, sp := range src {
		dst[i] = sp
		if sp.InputValueMinor != nil {
			v := *sp.InputValueMinor
			dst[i].InputValueMinor = &v
		}
		if sp.SettledAt != nil {
			t := *sp.SettledAt
			dst[i].SettledAt = &t
		}
	}
	return dst
}
