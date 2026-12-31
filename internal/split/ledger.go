package split

import (
	"math"
	"strings"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// Transfer represents a suggested repayment from one member to another in a single currency.
type Transfer struct {
	FromMemberID string `json:"from_member_id"`
	ToMemberID   string `json:"to_member_id"`
	Currency     string `json:"currency"`
	AmountMinor  int64  `json:"amount_minor"`
}

// CurrencyBalanceSummary summarizes spend, conserved per-member net balances, and the
// suggested transfers that settle them for a single currency.
type CurrencyBalanceSummary struct {
	Currency        string           `json:"currency"`
	TotalSpendMinor int64            `json:"total_spend_minor"`
	NetByMember     map[string]int64 `json:"net_by_member"`
	Transfers       []Transfer       `json:"transfers"`
}

type currencyAccumulator struct {
	currency        string
	totalSpendMinor int64
	netByMember     map[string]int64
}

func newCurrencyAccumulator(currency string, members []domain.GroupMember) *currencyAccumulator {
	net := make(map[string]int64, len(members))
	for _, m := range members {
		net[m.ID] = 0
	}
	return &currencyAccumulator{
		currency:    currency,
		netByMember: net,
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

// ComputeGroupBalances computes per-currency net balances and the suggested transfers that settle
// them. It is the only answer to "who owes whom": net = paid - shares + sent - received.
// Deleted expenses (DeletedAt != nil) and voided settlements (VoidedAt != nil) are ignored.
func ComputeGroupBalances(
	members []domain.GroupMember,
	expenses []domain.Expense,
	settlements []domain.Settlement,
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
		if exp.DeletedAt != nil {
			continue
		}
		acc := getAcc(exp.SettleCurrency)
		acc.totalSpendMinor = addInt64(acc.totalSpendMinor, exp.SettleAmountMinor)
		acc.netByMember[exp.PaidByMemberID] = addInt64(acc.netByMember[exp.PaidByMemberID], exp.SettleAmountMinor)

		for _, sp := range exp.Splits {
			acc.netByMember[sp.MemberID] = subInt64(acc.netByMember[sp.MemberID], sp.ShareMinor)
		}
	}

	for _, st := range settlements {
		if st.VoidedAt != nil {
			continue
		}
		acc := getAcc(st.Currency)
		acc.netByMember[st.FromMemberID] = addInt64(acc.netByMember[st.FromMemberID], st.AmountMinor)
		acc.netByMember[st.ToMemberID] = subInt64(acc.netByMember[st.ToMemberID], st.AmountMinor)
	}

	result := make(map[string]CurrencyBalanceSummary, len(accumulators))
	for cur, acc := range accumulators {
		result[cur] = CurrencyBalanceSummary{
			Currency:        cur,
			TotalSpendMinor: acc.totalSpendMinor,
			NetByMember:     acc.netByMember,
			Transfers:       computeTransfers(cur, acc.netByMember),
		}
	}
	return result
}

type balanceNode struct {
	memberID string
	amount   int64
}

// computeTransfers greedily matches the largest debtor with the largest creditor, producing at most
// N-1 transfers.
func computeTransfers(currency string, netByMember map[string]int64) []Transfer {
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

// ComputeCurrencyDateWeights returns, for each currency with a non-zero net balance, the expense
// dates and amounts used to weight the historical FX rate for converted estimates. Currencies with
// settlements but no active expenses fall back to settlement dates. Fully settled currencies are
// omitted so they trigger no FX lookups.
func ComputeCurrencyDateWeights(
	expenses []domain.Expense,
	settlements []domain.Settlement,
	balancesByCur map[string]CurrencyBalanceSummary,
) map[string]map[string]int64 {
	expenseWeights := make(map[string]map[string]int64)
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
		if exp.DeletedAt == nil {
			cur := strings.ToUpper(strings.TrimSpace(exp.SettleCurrency))
			addWeight(expenseWeights, cur, strings.TrimSpace(exp.ExpenseDate), exp.SettleAmountMinor)
		}
	}
	for _, st := range settlements {
		if st.VoidedAt == nil && !st.CreatedAt.IsZero() {
			cur := strings.ToUpper(strings.TrimSpace(st.Currency))
			addWeight(settlementWeights, cur, st.CreatedAt.UTC().Format("2006-01-02"), st.AmountMinor)
		}
	}

	out := make(map[string]map[string]int64)
	for cur, summary := range balancesByCur {
		if !hasNonZeroNet(summary.NetByMember) {
			continue
		}
		if len(expenseWeights[cur]) > 0 {
			out[cur] = expenseWeights[cur]
		} else if len(settlementWeights[cur]) > 0 {
			out[cur] = settlementWeights[cur]
		}
	}
	return out
}

func hasNonZeroNet(netByMember map[string]int64) bool {
	for _, net := range netByMember {
		if net != 0 {
			return true
		}
	}
	return false
}
