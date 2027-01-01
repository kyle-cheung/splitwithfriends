package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/auth"
)

// ledgerScenario drives a three-person USD group through the public HTTP API. Alice is the
// authenticated owner; Bob and Carol are placeholder seats.
type ledgerScenario struct {
	t       *testing.T
	env     *ledgerTestEnv
	groupID string
	token   string
	ids     map[string]string
	names   map[string]string
}

type scenarioSplit struct {
	MemberID   string `json:"member_id"`
	ShareMinor int64  `json:"share_minor"`
	PaidMinor  int64  `json:"paid_minor"`
}

type scenarioExpense struct {
	ID     string          `json:"id"`
	Splits []scenarioSplit `json:"splits"`
}

type scenarioPayment struct {
	ID          string  `json:"id"`
	ExpenseID   *string `json:"expense_id"`
	AmountMinor int64   `json:"amount_minor"`
}

type scenarioError struct {
	Error struct {
		Code    string         `json:"code"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

type scenarioTransfer struct {
	From, To string
	Amount   int64
}

func newLedgerScenario(t *testing.T) *ledgerScenario {
	t.Helper()
	env := newLedgerTestEnv(t)
	alice, token := env.createUserWithToken(t, "Alice", "alice@example.com", "", "", auth.AllScopes)
	groupID := env.seedGroup(t, "Trip", "USD", alice.ID)
	s := &ledgerScenario{t: t, env: env, groupID: groupID, token: token, ids: map[string]string{}, names: map[string]string{}}
	s.ids["Alice"] = env.seedMember(t, groupID, &alice.ID, "Alice", "owner")
	s.ids["Bob"] = env.seedMember(t, groupID, nil, "Bob", "member")
	s.ids["Carol"] = env.seedMember(t, groupID, nil, "Carol", "member")
	for name, id := range s.ids {
		s.names[id] = name
	}
	return s
}

func (s *ledgerScenario) call(method, path string, body, dst any, wantStatus int) {
	s.t.Helper()
	rec := doJSONReq(s.t, s.env.handler, method, path, body, authHeaders(s.token))
	if rec.Code != wantStatus {
		s.t.Fatalf("%s %s: status = %d, want %d: %s", method, path, rec.Code, wantStatus, rec.Body.String())
	}
	if dst != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			s.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
}

func (s *ledgerScenario) splitsBody(shares map[string]int64) []map[string]any {
	out := make([]map[string]any, 0, len(shares))
	for name, share := range shares {
		out = append(out, map[string]any{"member_id": s.ids[name], "share_minor": share})
	}
	return out
}

func (s *ledgerScenario) expense(title, payer string, shares map[string]int64) string {
	s.t.Helper()
	var total int64
	for _, share := range shares {
		total += share
	}
	var exp scenarioExpense
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/expenses", map[string]any{
		"title":             title,
		"paid_amount_minor": total,
		"paid_by_member_id": s.ids[payer],
		"split_type":        "exact",
		"splits":            s.splitsBody(shares),
	}, &exp, http.StatusCreated)
	return exp.ID
}

func (s *ledgerScenario) settleUp(from, to string, amount int64) scenarioPayment {
	s.t.Helper()
	var p scenarioPayment
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/settlements", s.settleUpBody(from, to, amount), &p, http.StatusCreated)
	return p
}

func (s *ledgerScenario) settleUpBody(from, to string, amount int64) map[string]any {
	return map[string]any{"from_member_id": s.ids[from], "to_member_id": s.ids[to], "currency": "USD", "amount_minor": amount}
}

func (s *ledgerScenario) payFor(expenseID, from string, amount int64) scenarioPayment {
	s.t.Helper()
	var p scenarioPayment
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/settlements", map[string]any{
		"expense_id": expenseID, "from_member_id": s.ids[from], "amount_minor": amount,
	}, &p, http.StatusCreated)
	return p
}

func (s *ledgerScenario) rejectPayment(body map[string]any, wantCode string) scenarioError {
	s.t.Helper()
	var e scenarioError
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/settlements", body, &e, http.StatusConflict)
	if e.Error.Code != wantCode {
		s.t.Fatalf("error code = %q, want %q", e.Error.Code, wantCode)
	}
	return e
}

func (s *ledgerScenario) paidToward(expenseID, member string) int64 {
	s.t.Helper()
	var exp scenarioExpense
	s.call(http.MethodGet, "/api/v1/expenses/"+expenseID, nil, &exp, http.StatusOK)
	for _, sp := range exp.Splits {
		if sp.MemberID == s.ids[member] {
			return sp.PaidMinor
		}
	}
	s.t.Fatalf("%s is not on expense %s", member, expenseID)
	return 0
}

// assertLedger checks every member's net, that nets sum to zero, and the suggested transfers.
func (s *ledgerScenario) assertLedger(wantNets map[string]int64, wantTransfers ...scenarioTransfer) {
	s.t.Helper()
	var resp struct {
		Currencies []struct {
			MemberBalances []struct {
				MemberID string `json:"member_id"`
				NetMinor int64  `json:"net_minor"`
			} `json:"member_balances"`
			Transfers []struct {
				FromMemberID string `json:"from_member_id"`
				ToMemberID   string `json:"to_member_id"`
				AmountMinor  int64  `json:"amount_minor"`
			} `json:"transfers"`
		} `json:"currencies"`
	}
	s.call(http.MethodGet, "/api/v1/groups/"+s.groupID+"/balances", nil, &resp, http.StatusOK)
	if len(resp.Currencies) != 1 {
		s.t.Fatalf("currencies = %d, want 1", len(resp.Currencies))
	}
	var sum int64
	for _, mb := range resp.Currencies[0].MemberBalances {
		sum += mb.NetMinor
		if got, want := mb.NetMinor, wantNets[s.names[mb.MemberID]]; got != want {
			s.t.Errorf("net[%s] = %d, want %d", s.names[mb.MemberID], got, want)
		}
	}
	if sum != 0 {
		s.t.Errorf("nets sum to %d, want 0", sum)
	}
	got := make(map[scenarioTransfer]bool)
	for _, tr := range resp.Currencies[0].Transfers {
		got[scenarioTransfer{s.names[tr.FromMemberID], s.names[tr.ToMemberID], tr.AmountMinor}] = true
	}
	if len(got) != len(wantTransfers) {
		s.t.Errorf("transfers = %v, want %v", got, wantTransfers)
	}
	for _, want := range wantTransfers {
		if !got[want] {
			s.t.Errorf("missing transfer %v in %v", want, got)
		}
	}
}

func TestLedger_MutualDebtsNettedByOnePaymentLeaveNoExpensePartPaid(t *testing.T) {
	s := newLedgerScenario(t)
	dinner := s.expense("Dinner", "Alice", map[string]int64{"Bob": 3000})
	taxi := s.expense("Taxi", "Bob", map[string]int64{"Alice": 2000})

	p := s.settleUp("Bob", "Alice", 1000)

	if p.ExpenseID != nil {
		t.Errorf("general settle-up carries expense_id %q", *p.ExpenseID)
	}
	s.assertLedger(map[string]int64{})
	// Dinner must not claim that $10 of it was paid: the payment was for the balance.
	if got := s.paidToward(dinner, "Bob"); got != 0 {
		t.Errorf("dinner paid_minor = %d, want 0", got)
	}
	if got := s.paidToward(taxi, "Alice"); got != 0 {
		t.Errorf("taxi paid_minor = %d, want 0", got)
	}
}

func TestLedger_MemberOwedMoneyOverallCanStillPayForOneExpense(t *testing.T) {
	s := newLedgerScenario(t)
	hotel := s.expense("Hotel", "Alice", map[string]int64{"Carol": 23000})
	dinner := s.expense("Dinner", "Bob", map[string]int64{"Alice": 3000})
	s.assertLedger(map[string]int64{"Alice": 20000, "Bob": 3000, "Carol": -23000},
		scenarioTransfer{"Carol", "Alice", 20000}, scenarioTransfer{"Carol", "Bob", 3000})

	p := s.payFor(dinner, "Alice", 3000)

	if p.ExpenseID == nil || *p.ExpenseID != dinner {
		t.Errorf("payment expense_id = %v, want %s", p.ExpenseID, dinner)
	}
	if got := s.paidToward(dinner, "Alice"); got != 3000 {
		t.Errorf("dinner paid_minor = %d, want 3000", got)
	}
	if got := s.paidToward(hotel, "Carol"); got != 0 {
		t.Errorf("hotel paid_minor = %d, want 0", got)
	}
	s.assertLedger(map[string]int64{"Alice": 23000, "Carol": -23000}, scenarioTransfer{"Carol", "Alice", 23000})
}

func TestLedger_PartialPaymentsForOneExpenseStopAtTheShare(t *testing.T) {
	s := newLedgerScenario(t)
	dinner := s.expense("Dinner", "Bob", map[string]int64{"Alice": 3000})
	s.payFor(dinner, "Alice", 1000)

	e := s.rejectPayment(map[string]any{"expense_id": dinner, "from_member_id": s.ids["Alice"], "amount_minor": 2001}, "OVERPAYMENT")
	if got := e.Error.Details["max_allowed_minor"]; got != float64(2000) {
		t.Errorf("max_allowed_minor = %v, want 2000", got)
	}

	// Omitting the amount pays whatever is left of the share.
	var p scenarioPayment
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/settlements", map[string]any{
		"expense_id": dinner, "from_member_id": s.ids["Alice"],
	}, &p, http.StatusCreated)
	if p.AmountMinor != 2000 {
		t.Errorf("default amount = %d, want 2000", p.AmountMinor)
	}
	s.rejectPayment(map[string]any{"expense_id": dinner, "from_member_id": s.ids["Alice"]}, "ALREADY_SETTLED")
}

func TestLedger_SettledChainCannotBePaidTwice(t *testing.T) {
	s := newLedgerScenario(t)
	s.expense("Dinner", "Bob", map[string]int64{"Alice": 3000})
	s.expense("Taxi", "Carol", map[string]int64{"Bob": 3000})
	s.assertLedger(map[string]int64{"Alice": -3000, "Carol": 3000}, scenarioTransfer{"Alice", "Carol", 3000})

	s.settleUp("Alice", "Carol", 3000)
	s.assertLedger(map[string]int64{})

	s.rejectPayment(s.settleUpBody("Alice", "Bob", 3000), "ALREADY_SETTLED")
	s.assertLedger(map[string]int64{})

	var searchResp balanceSearchResponse
	s.call(http.MethodGet, "/api/v1/balances/search", nil, &searchResp, http.StatusOK)
	if len(searchResp.Items) != 0 {
		t.Fatalf("expected empty /balances/search after settling chain, got %+v", searchResp.Items)
	}
}

func TestLedger_SettleUpNeverFlipsEitherSide(t *testing.T) {
	tests := []struct {
		name     string
		hotel    map[string]int64 // paid by Alice
		lunch    map[string]int64 // paid by Bob
		from, to string
		amount   int64
		wantCode string
		wantMax  any
	}{
		{"capped at what the recipient is owed", map[string]int64{"Carol": 5000}, map[string]int64{"Carol": 1000}, "Carol", "Bob", 1001, "OVERPAYMENT", float64(1000)},
		{"capped at what the sender owes", map[string]int64{"Carol": 5000, "Bob": 3000}, map[string]int64{"Carol": 1000}, "Bob", "Alice", 2001, "OVERPAYMENT", float64(2000)},
		{"sender is owed money", map[string]int64{"Carol": 5000}, map[string]int64{"Carol": 1000}, "Alice", "Bob", 1, "ALREADY_SETTLED", nil},
		{"recipient owes money", map[string]int64{"Carol": 5000, "Bob": 3000}, map[string]int64{"Carol": 1000}, "Carol", "Bob", 1, "ALREADY_SETTLED", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newLedgerScenario(t)
			s.expense("Hotel", "Alice", tt.hotel)
			s.expense("Lunch", "Bob", tt.lunch)
			e := s.rejectPayment(s.settleUpBody(tt.from, tt.to, tt.amount), tt.wantCode)
			if got := e.Error.Details["max_allowed_minor"]; got != tt.wantMax {
				t.Errorf("max_allowed_minor = %v, want %v", got, tt.wantMax)
			}
		})
	}
	t.Run("currency with no balance", func(t *testing.T) {
		s := newLedgerScenario(t)
		s.expense("Hotel", "Alice", map[string]int64{"Carol": 5000})
		s.rejectPayment(map[string]any{"from_member_id": s.ids["Carol"], "to_member_id": s.ids["Alice"], "currency": "CAD", "amount_minor": 100}, "ALREADY_SETTLED")
	})
}

func TestLedger_PaidExpenseStaysEditable(t *testing.T) {
	tests := []struct {
		name     string
		change   func(s *ledgerScenario, dinner string)
		wantNets map[string]int64
		wantPaid int64 // paid toward dinner by Alice; -1 when she is no longer on it
	}{
		{
			name: "share goes up",
			change: func(s *ledgerScenario, dinner string) {
				s.call(http.MethodPatch, "/api/v1/expenses/"+dinner, map[string]any{
					"paid_amount_minor": 4000, "split_type": "exact", "splits": s.splitsBody(map[string]int64{"Alice": 4000}),
				}, nil, http.StatusOK)
			},
			wantNets: map[string]int64{"Alice": -1000, "Bob": 1000},
			wantPaid: 3000,
		},
		{
			name: "share goes below what was paid",
			change: func(s *ledgerScenario, dinner string) {
				s.call(http.MethodPatch, "/api/v1/expenses/"+dinner, map[string]any{
					"paid_amount_minor": 2000, "split_type": "exact", "splits": s.splitsBody(map[string]int64{"Alice": 2000}),
				}, nil, http.StatusOK)
			},
			wantNets: map[string]int64{"Alice": 1000, "Bob": -1000},
			wantPaid: 3000,
		},
		{
			name: "payer corrected: money already sent to Bob does not count toward Carol",
			change: func(s *ledgerScenario, dinner string) {
				s.call(http.MethodPatch, "/api/v1/expenses/"+dinner, map[string]any{"paid_by_member_id": s.ids["Carol"]}, nil, http.StatusOK)
			},
			wantNets: map[string]int64{"Carol": 3000, "Bob": -3000},
			wantPaid: 0,
		},
		{
			name: "payer corrected in bulk",
			change: func(s *ledgerScenario, dinner string) {
				s.call(http.MethodPatch, "/api/v1/groups/"+s.groupID+"/expenses/bulk", map[string]any{
					"expense_ids": []string{dinner}, "paid_by_member_id": s.ids["Carol"],
				}, nil, http.StatusOK)
			},
			wantNets: map[string]int64{"Carol": 3000, "Bob": -3000},
			wantPaid: 0,
		},
		{
			name: "participant removed",
			change: func(s *ledgerScenario, dinner string) {
				s.call(http.MethodPatch, "/api/v1/expenses/"+dinner, map[string]any{
					"split_type": "exact", "splits": s.splitsBody(map[string]int64{"Carol": 3000}),
				}, nil, http.StatusOK)
			},
			wantNets: map[string]int64{"Alice": 3000, "Carol": -3000},
			wantPaid: -1,
		},
		{
			name: "deleted",
			change: func(s *ledgerScenario, dinner string) {
				s.call(http.MethodDelete, "/api/v1/expenses/"+dinner, nil, nil, http.StatusNoContent)
			},
			wantNets: map[string]int64{"Alice": 3000, "Bob": -3000},
			wantPaid: -1,
		},
		{
			name: "bulk deleted",
			change: func(s *ledgerScenario, dinner string) {
				s.call(http.MethodDelete, "/api/v1/groups/"+s.groupID+"/expenses/bulk", map[string]any{"expense_ids": []string{dinner}}, nil, http.StatusOK)
			},
			wantNets: map[string]int64{"Alice": 3000, "Bob": -3000},
			wantPaid: -1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newLedgerScenario(t)
			dinner := s.expense("Dinner", "Bob", map[string]int64{"Alice": 3000})
			s.payFor(dinner, "Alice", 3000)

			tt.change(s, dinner)

			var transfers []scenarioTransfer
			for from, fromNet := range tt.wantNets {
				for to, toNet := range tt.wantNets {
					if fromNet < 0 && toNet > 0 {
						transfers = append(transfers, scenarioTransfer{from, to, toNet})
					}
				}
			}
			s.assertLedger(tt.wantNets, transfers...)
			if tt.wantPaid >= 0 {
				if got := s.paidToward(dinner, "Alice"); got != tt.wantPaid {
					t.Errorf("paid_minor = %d, want %d", got, tt.wantPaid)
				}
			}
		})
	}
}

// A payment stays in the currency it was made in, so moving the expense to another currency leaves
// the USD payment standing and the CAD share unpaid.
func TestLedger_PaidExpenseCanChangeCurrency(t *testing.T) {
	s := newLedgerScenario(t)
	if _, err := s.env.st.DB().Exec(`UPDATE groups SET available_currencies = '["USD","CAD"]' WHERE id = ?`, s.groupID); err != nil {
		t.Fatalf("allow CAD: %v", err)
	}
	dinner := s.expense("Dinner", "Bob", map[string]int64{"Alice": 3000})
	s.payFor(dinner, "Alice", 3000)

	s.call(http.MethodPatch, "/api/v1/expenses/"+dinner, map[string]any{"paid_currency": "CAD", "settle_currency": "CAD"}, nil, http.StatusOK)

	var bal groupBalancesResponse
	s.call(http.MethodGet, "/api/v1/groups/"+s.groupID+"/balances", nil, &bal, http.StatusOK)
	got := map[string]int64{}
	for _, cur := range bal.Currencies {
		for _, mb := range cur.MemberBalances {
			if mb.MemberID == s.ids["Alice"] {
				got[cur.Currency] = mb.NetMinor
			}
		}
	}
	if len(got) != 2 || got["USD"] != 3000 || got["CAD"] != -3000 {
		t.Fatalf("Alice nets = %v, want USD 3000 and CAD -3000", got)
	}
	if paid := s.paidToward(dinner, "Alice"); paid != 0 {
		t.Fatalf("paid_minor = %d, want 0 in the new currency", paid)
	}
}

func TestLedger_UndoingAPaymentRestoresBalanceAndPaidAmount(t *testing.T) {
	s := newLedgerScenario(t)
	dinner := s.expense("Dinner", "Bob", map[string]int64{"Alice": 3000})
	p := s.payFor(dinner, "Alice", 3000)

	s.call(http.MethodPost, "/api/v1/settlements/"+p.ID+"/void", nil, nil, http.StatusOK)

	if got := s.paidToward(dinner, "Alice"); got != 0 {
		t.Errorf("paid_minor after undo = %d, want 0", got)
	}
	s.assertLedger(map[string]int64{"Alice": -3000, "Bob": 3000}, scenarioTransfer{"Alice", "Bob", 3000})
	s.payFor(dinner, "Alice", 3000)
}
