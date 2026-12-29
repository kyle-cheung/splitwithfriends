package split

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Transfer represents a suggested repayment from one member to another in a single currency.
type Transfer struct {
	FromMemberID string `json:"from_member_id"`
	ToMemberID   string `json:"to_member_id"`
	Currency     string `json:"currency"`
	AmountMinor  int64  `json:"amount_minor"`
}

// CurrencyBalanceSummary summarizes spend, conserved per-member net balances,
// and both direct and simplified transfer graphs for a single currency.
type CurrencyBalanceSummary struct {
	Currency            string           `json:"currency"`
	TotalSpendMinor     int64            `json:"total_spend_minor"`
	NetByMember         map[string]int64 `json:"net_by_member"`
	Transfers           []Transfer       `json:"transfers"`
	DirectTransfers     []Transfer       `json:"direct_transfers"`
	SimplifiedTransfers []Transfer       `json:"simplified_transfers"`
}

// Allocation maps part (or all) of a pairwise settlement onto a specific unsettled expense split.
type Allocation struct {
	ExpenseID   string `json:"expense_id"`
	MemberID    string `json:"member_id"`
	AmountMinor int64  `json:"amount_minor"`
}

type pairKey struct {
	a string // lexicographically smaller member ID
	b string // lexicographically larger member ID
}

type currencyAccumulator struct {
	currency        string
	totalSpendMinor int64
	netByMember     map[string]int64
	// pairNet[{a, b}] > 0 means a owes b; < 0 means b owes a.
	pairNet map[pairKey]int64
}

func newCurrencyAccumulator(currency string, members []domain.GroupMember) *currencyAccumulator {
	net := make(map[string]int64, len(members))
	for _, m := range members {
		net[m.ID] = 0
	}
	return &currencyAccumulator{
		currency:    currency,
		netByMember: net,
		pairNet:     make(map[pairKey]int64),
	}
}

func addInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

func subInt64(a, b int64) int64 {
	if b < 0 && a > math.MaxInt64+b {
		return math.MaxInt64
	}
	if b > 0 && a < math.MinInt64+b {
		return math.MinInt64
	}
	return a - b
}

func negInt64(v int64) int64 {
	if v == math.MinInt64 {
		return math.MaxInt64
	}
	return -v
}

func (a *currencyAccumulator) addPairDebt(fromMemberID, toMemberID string, delta int64) {
	if fromMemberID == toMemberID || delta == 0 {
		return
	}
	if fromMemberID < toMemberID {
		k := pairKey{a: fromMemberID, b: toMemberID}
		a.pairNet[k] = addInt64(a.pairNet[k], delta)
	} else {
		k := pairKey{a: toMemberID, b: fromMemberID}
		a.pairNet[k] = subInt64(a.pairNet[k], delta)
	}
}

// ComputeGroupBalances computes per-currency conserved net balances, direct pairwise
// transfers, and greedy minimum-transfer simplified debts for a group.
// Deleted expenses (DeletedAt != nil) and voided settlements (VoidedAt != nil) are ignored.
func ComputeGroupBalances(
	members []domain.GroupMember,
	expenses []domain.Expense,
	settlements []domain.Settlement,
	simplifyDebts bool,
) map[string]CurrencyBalanceSummary {
	accumulators := make(map[string]*currencyAccumulator)
	getAcc := func(rawCurrency string) *currencyAccumulator {
		cur := strings.ToUpper(strings.TrimSpace(rawCurrency))
		acc, ok := accumulators[cur]
		if !ok {
			acc = newCurrencyAccumulator(cur, members)
			accumulators[cur] = acc
		}
		return acc
	}

	for _, exp := range expenses {
		if exp.DeletedAt != nil || exp.IsPending() {
			continue
		}
		acc := getAcc(exp.SettleCurrency)
		acc.totalSpendMinor = addInt64(acc.totalSpendMinor, exp.SettleAmountMinor)
		acc.netByMember[exp.PaidByMemberID] = addInt64(acc.netByMember[exp.PaidByMemberID], exp.SettleAmountMinor)

		for _, sp := range exp.Splits {
			acc.netByMember[sp.MemberID] = subInt64(acc.netByMember[sp.MemberID], sp.ShareMinor)
			if sp.MemberID != exp.PaidByMemberID && sp.ShareMinor != 0 {
				acc.addPairDebt(sp.MemberID, exp.PaidByMemberID, sp.ShareMinor)
			}
		}
	}

	for _, st := range settlements {
		if st.VoidedAt != nil {
			continue
		}
		acc := getAcc(st.Currency)
		acc.netByMember[st.FromMemberID] = addInt64(acc.netByMember[st.FromMemberID], st.AmountMinor)
		acc.netByMember[st.ToMemberID] = subInt64(acc.netByMember[st.ToMemberID], st.AmountMinor)
		acc.addPairDebt(st.FromMemberID, st.ToMemberID, negInt64(st.AmountMinor))
	}

	result := make(map[string]CurrencyBalanceSummary, len(accumulators))
	for cur, acc := range accumulators {
		direct := computeDirectTransfers(cur, acc.pairNet)
		simplified := computeSimplifiedTransfers(cur, acc.netByMember)

		var active []Transfer
		if simplifyDebts {
			active = cloneTransfers(simplified)
		} else {
			active = cloneTransfers(direct)
		}

		result[cur] = CurrencyBalanceSummary{
			Currency:            cur,
			TotalSpendMinor:     acc.totalSpendMinor,
			NetByMember:         acc.netByMember,
			Transfers:           active,
			DirectTransfers:     direct,
			SimplifiedTransfers: simplified,
		}
	}
	return result
}

func computeDirectTransfers(currency string, pairNet map[pairKey]int64) []Transfer {
	transfers := make([]Transfer, 0, len(pairNet))
	for k, net := range pairNet {
		if net > 0 {
			transfers = append(transfers, Transfer{
				FromMemberID: k.a,
				ToMemberID:   k.b,
				Currency:     currency,
				AmountMinor:  net,
			})
		} else if net < 0 {
			transfers = append(transfers, Transfer{
				FromMemberID: k.b,
				ToMemberID:   k.a,
				Currency:     currency,
				AmountMinor:  negInt64(net),
			})
		}
	}
	sort.Slice(transfers, func(i, j int) bool {
		if transfers[i].AmountMinor != transfers[j].AmountMinor {
			return transfers[i].AmountMinor > transfers[j].AmountMinor
		}
		if transfers[i].FromMemberID != transfers[j].FromMemberID {
			return transfers[i].FromMemberID < transfers[j].FromMemberID
		}
		return transfers[i].ToMemberID < transfers[j].ToMemberID
	})
	return transfers
}

type balanceNode struct {
	memberID string
	amount   int64
}

func computeSimplifiedTransfers(currency string, netByMember map[string]int64) []Transfer {
	debtors := make([]balanceNode, 0)
	creditors := make([]balanceNode, 0)

	for id, net := range netByMember {
		if net < 0 {
			debtors = append(debtors, balanceNode{memberID: id, amount: negInt64(net)})
		} else if net > 0 {
			creditors = append(creditors, balanceNode{memberID: id, amount: net})
		}
	}

	transfers := make([]Transfer, 0)
	for len(debtors) > 0 && len(creditors) > 0 {
		dIdx := pickLargestNode(debtors)
		cIdx := pickLargestNode(creditors)

		pay := debtors[dIdx].amount
		if creditors[cIdx].amount < pay {
			pay = creditors[cIdx].amount
		}

		transfers = append(transfers, Transfer{
			FromMemberID: debtors[dIdx].memberID,
			ToMemberID:   creditors[cIdx].memberID,
			Currency:     currency,
			AmountMinor:  pay,
		})

		debtors[dIdx].amount -= pay
		if debtors[dIdx].amount == 0 {
			debtors = append(debtors[:dIdx], debtors[dIdx+1:]...)
		}
		creditors[cIdx].amount -= pay
		if creditors[cIdx].amount == 0 {
			creditors = append(creditors[:cIdx], creditors[cIdx+1:]...)
		}
	}
	return transfers
}

// pickLargestNode selects the node with the largest remaining amount, breaking
// ties deterministically by lexicographically smallest memberID.
func pickLargestNode(nodes []balanceNode) int {
	best := 0
	for i := 1; i < len(nodes); i++ {
		if nodes[i].amount > nodes[best].amount ||
			(nodes[i].amount == nodes[best].amount && nodes[i].memberID < nodes[best].memberID) {
			best = i
		}
	}
	return best
}

func cloneTransfers(src []Transfer) []Transfer {
	out := make([]Transfer, len(src))
	copy(out, src)
	return out
}

// AllocatePairwiseSettlement allocates up to amountMinor from fromMemberID to toMemberID
// across unsettled expense splits in the given currency, ordered FIFO by
// (expense.ExpenseDate ASC, expense.CreatedAt ASC, expense.ID ASC), without over-allocating.
func AllocatePairwiseSettlement(
	expenses []domain.Expense,
	fromMemberID, toMemberID, currency string,
	amountMinor int64,
) []Allocation {
	if amountMinor <= 0 || fromMemberID == "" || toMemberID == "" || fromMemberID == toMemberID {
		return []Allocation{}
	}

	normCurrency := strings.ToUpper(strings.TrimSpace(currency))

	type candidate struct {
		expenseID   string
		memberID    string
		expenseDate string
		createdAt   time.Time
		remaining   int64
	}

	candidates := make([]candidate, 0)
	for _, exp := range expenses {
		if exp.DeletedAt != nil || exp.IsPending() {
			continue
		}
		if strings.ToUpper(strings.TrimSpace(exp.SettleCurrency)) != normCurrency {
			continue
		}
		if exp.PaidByMemberID != toMemberID {
			continue
		}
		for _, sp := range exp.Splits {
			if sp.MemberID != fromMemberID {
				continue
			}
			remaining := subInt64(sp.ShareMinor, sp.SettledMinor)
			if remaining <= 0 {
				continue
			}
			candidates = append(candidates, candidate{
				expenseID:   exp.ID,
				memberID:    sp.MemberID,
				expenseDate: exp.ExpenseDate,
				createdAt:   exp.CreatedAt,
				remaining:   remaining,
			})
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].expenseDate != candidates[j].expenseDate {
			return candidates[i].expenseDate < candidates[j].expenseDate
		}
		if !candidates[i].createdAt.Equal(candidates[j].createdAt) {
			return candidates[i].createdAt.Before(candidates[j].createdAt)
		}
		return candidates[i].expenseID < candidates[j].expenseID
	})

	allocations := make([]Allocation, 0, len(candidates))
	budget := amountMinor
	for _, c := range candidates {
		if budget <= 0 {
			break
		}
		alloc := c.remaining
		if budget < alloc {
			alloc = budget
		}
		allocations = append(allocations, Allocation{
			ExpenseID:   c.expenseID,
			MemberID:    c.memberID,
			AmountMinor: alloc,
		})
		budget -= alloc
	}
	return allocations
}

// ComputeUnallocatedPaidByCurrency computes, per currency and debtor member ID,
// the sum of active settlement amounts not explicitly allocated to specific expense splits
// (for example, cross-party simplified settlements).
func ComputeUnallocatedPaidByCurrency(settlements []domain.Settlement) map[string]map[string]int64 {
	out := make(map[string]map[string]int64)
	for _, st := range settlements {
		if st.VoidedAt != nil {
			continue
		}
		var allocated int64
		for _, alloc := range st.Splits {
			allocated += alloc.AmountMinor
		}
		if st.AmountMinor <= allocated {
			continue
		}
		cur := strings.ToUpper(strings.TrimSpace(st.Currency))
		if out[cur] == nil {
			out[cur] = make(map[string]int64)
		}
		out[cur][st.FromMemberID] += st.AmountMinor - allocated
	}
	return out
}

// IsSplitClearedByLedger reports whether a split owed by fromMemberID to toMemberID
// in currency has already been cleared at the net ledger level (e.g., via simplified settlements).
func IsSplitClearedByLedger(
	currency, fromMemberID, toMemberID string,
	balancesByCur map[string]CurrencyBalanceSummary,
	unallocatedByCur map[string]map[string]int64,
) bool {
	summary, ok := balancesByCur[currency]
	if !ok {
		return false
	}
	netFrom := summary.NetByMember[fromMemberID]
	netTo := summary.NetByMember[toMemberID]
	if netFrom >= 0 && (netTo <= 0 || unallocatedByCur[currency][fromMemberID] > 0) {
		return true
	}
	return false
}

// ComputeCurrencyDateWeights returns, for each currency that has at least one member with a
// non-zero net balance, a map of YYYY-MM-DD date -> positive integer minor-unit weight used to
// compute historical FX rates.
//
// Weight selection priority per currency:
//  1. Unsettled active expense splits (remaining = share_minor - settled_minor) not cleared by ledger,
//     grouped by expense.ExpenseDate (so settled historical expenses do not skew FX conversion).
//  2. Fallback: all active expenses in that currency weighted by SettleAmountMinor (by ExpenseDate).
//  3. Fallback: active settlements in that currency weighted by AmountMinor (by CreatedAt UTC date).
//
// Currencies where every member has net == 0 are omitted so fully settled currencies produce zero
// FX lookups and zero ghost FX balances.
func ComputeCurrencyDateWeights(
	expenses []domain.Expense,
	settlements []domain.Settlement,
	balancesByCur map[string]CurrencyBalanceSummary,
) map[string]map[string]int64 {
	unallocatedByCur := ComputeUnallocatedPaidByCurrency(settlements)

	activeCur := make(map[string]bool, len(balancesByCur))
	for cur, summary := range balancesByCur {
		for _, net := range summary.NetByMember {
			if net != 0 {
				activeCur[cur] = true
				break
			}
		}
	}
	if len(activeCur) == 0 {
		return map[string]map[string]int64{}
	}

	unsettledWeights := make(map[string]map[string]int64)
	allExpenseWeights := make(map[string]map[string]int64)
	settlementWeights := make(map[string]map[string]int64)

	addWeight := func(m map[string]map[string]int64, cur, date string, amount int64) {
		if amount <= 0 || date == "" {
			return
		}
		if m[cur] == nil {
			m[cur] = make(map[string]int64)
		}
		m[cur][date] = addInt64(m[cur][date], amount)
	}

	for _, exp := range expenses {
		if exp.DeletedAt != nil || exp.IsPending() {
			continue
		}
		cur := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
		if !activeCur[cur] {
			continue
		}
		date := strings.TrimSpace(exp.ExpenseDate)
		addWeight(allExpenseWeights, cur, date, exp.SettleAmountMinor)

		for _, sp := range exp.Splits {
			if sp.MemberID == exp.PaidByMemberID {
				continue
			}
			remaining := subInt64(sp.ShareMinor, sp.SettledMinor)
			if remaining <= 0 {
				continue
			}
			if IsSplitClearedByLedger(cur, sp.MemberID, exp.PaidByMemberID, balancesByCur, unallocatedByCur) {
				continue
			}
			addWeight(unsettledWeights, cur, date, remaining)
		}
	}

	for _, st := range settlements {
		if st.VoidedAt != nil {
			continue
		}
		cur := strings.ToUpper(strings.TrimSpace(st.Currency))
		if !activeCur[cur] {
			continue
		}
		if !st.CreatedAt.IsZero() {
			addWeight(settlementWeights, cur, st.CreatedAt.UTC().Format("2006-01-02"), st.AmountMinor)
		}
	}

	out := make(map[string]map[string]int64, len(activeCur))
	for cur := range activeCur {
		switch {
		case len(unsettledWeights[cur]) > 0:
			out[cur] = unsettledWeights[cur]
		case len(allExpenseWeights[cur]) > 0:
			out[cur] = allExpenseWeights[cur]
		case len(settlementWeights[cur]) > 0:
			out[cur] = settlementWeights[cur]
		}
	}
	return out
}
