package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/config"
	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// newFXScenario is a ledger scenario whose group allows USD, JPY and EUR and serves itemized routes.
func newFXScenario(t *testing.T) *ledgerScenario {
	t.Helper()
	s := newLedgerScenario(t)
	NewItemizedHandlers(s.env.st, config.Config{}, nil).RegisterRoutes(s.env.mux)
	if _, err := s.env.st.DB().Exec(`UPDATE groups SET available_currencies = '["USD","JPY","EUR"]' WHERE id = ?`, s.groupID); err != nil {
		t.Fatalf("allow currencies: %v", err)
	}
	return s
}

func (s *ledgerScenario) getExpense(id string) expenseResponse {
	s.t.Helper()
	var exp expenseResponse
	s.call(http.MethodGet, "/api/v1/expenses/"+id, nil, &exp, http.StatusOK)
	return exp
}

func (s *ledgerScenario) assertShares(exp expenseResponse, want map[string]int64) {
	s.t.Helper()
	if len(exp.Splits) != len(want) {
		s.t.Errorf("splits = %+v, want %v", exp.Splits, want)
	}
	for _, sp := range exp.Splits {
		if got := sp.ShareMinor; got != want[s.names[sp.MemberID]] {
			s.t.Errorf("share[%s] = %d, want %d", s.names[sp.MemberID], got, want[s.names[sp.MemberID]])
		}
	}
}

func (s *ledgerScenario) itemized(title, payer string, amount int64, claimants []string, extra map[string]any) itemizedDetailResponse {
	s.t.Helper()
	ids := make([]string, len(claimants))
	for i, name := range claimants {
		ids[i] = s.ids[name]
	}
	body := map[string]any{
		"title":             title,
		"paid_currency":     "USD",
		"paid_by_member_id": s.ids[payer],
		"items":             []map[string]any{{"description": "Ramen", "amount_minor": amount, "member_ids": ids}},
	}
	for k, v := range extra {
		body[k] = v
	}
	var detail itemizedDetailResponse
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/expenses/itemized", body, &detail, http.StatusCreated)
	return detail
}

func TestRemovingFXSettlesForThePaidAmount(t *testing.T) {
	single := func(s *ledgerScenario, id string, dst any, status int) {
		s.call(http.MethodPatch, "/api/v1/expenses/"+id, map[string]any{"settle_currency": "USD"}, dst, status)
	}
	bulk := func(s *ledgerScenario, id string, dst any, status int) {
		s.call(http.MethodPatch, "/api/v1/groups/"+s.groupID+"/expenses/bulk", map[string]any{
			"expense_ids": []string{id}, "paid_currency": "USD", "settle_currency": "USD",
		}, dst, status)
	}
	splits := []struct {
		name       string
		body       func(s *ledgerScenario) map[string]any
		wantShares map[string]int64 // nil when the edit must be rejected
	}{
		{"equal", func(s *ledgerScenario) map[string]any {
			return map[string]any{"split_type": "equal", "splits": []map[string]any{{"member_id": s.ids["Bob"]}}}
		}, map[string]int64{"Bob": 10000}},
		{"percentage", func(s *ledgerScenario) map[string]any {
			return map[string]any{"split_type": "percentage", "splits": []map[string]any{
				{"member_id": s.ids["Bob"], "input_value_minor": 7500},
				{"member_id": s.ids["Alice"], "input_value_minor": 2500},
			}}
		}, map[string]int64{"Bob": 7500, "Alice": 2500}},
		{"exact shares no longer sum", func(s *ledgerScenario) map[string]any {
			return map[string]any{"split_type": "exact", "splits": s.splitsBody(map[string]int64{"Bob": 15000})}
		}, nil},
	}
	for path, edit := range map[string]func(*ledgerScenario, string, any, int){"single": single, "bulk": bulk} {
		for _, tt := range splits {
			t.Run(path+"/"+tt.name, func(t *testing.T) {
				s := newFXScenario(t)
				body := tt.body(s)
				for k, v := range map[string]any{
					"title": "Hotel", "paid_by_member_id": s.ids["Alice"], "paid_currency": "USD", "paid_amount_minor": 10000,
					"settle_currency": "JPY", "settle_amount_minor": 15000, "fx_rate_micros": 150_000_000,
				} {
					body[k] = v
				}
				var created expenseResponse
				s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/expenses", body, &created, http.StatusCreated)

				if tt.wantShares == nil {
					var e scenarioError
					edit(s, created.ID, &e, http.StatusBadRequest)
					if e.Error.Code != "SPLIT_SUM_MISMATCH" {
						t.Errorf("error code = %q, want SPLIT_SUM_MISMATCH", e.Error.Code)
					}
					if got := s.getExpense(created.ID); got.SettleCurrency != "JPY" || got.SettleAmountMinor != 15000 {
						t.Errorf("rejected edit left %d %s, want 15000 JPY", got.SettleAmountMinor, got.SettleCurrency)
					}
					return
				}

				edit(s, created.ID, nil, http.StatusOK)

				got := s.getExpense(created.ID)
				if got.SettleCurrency != "USD" || got.SettleAmountMinor != 10000 || got.PaidAmountMinor != 10000 {
					t.Errorf("paid %d settles for %d %s, want 10000 USD", got.PaidAmountMinor, got.SettleAmountMinor, got.SettleCurrency)
				}
				if got.FXRateMicros != nil || got.FXSource != nil {
					t.Errorf("FX metadata kept: rate %v source %v", got.FXRateMicros, got.FXSource)
				}
				s.assertShares(got, tt.wantShares)
			})
		}
	}
}

// Bob's ¥15,000 stays in the yen ledger as a refund due; the $100 bill is $100 again, not $150.
func TestRemovingFXAfterReimbursementLeavesTheRefundInYen(t *testing.T) {
	s := newFXScenario(t)
	var hotel expenseResponse
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/expenses", map[string]any{
		"title": "Hotel", "paid_by_member_id": s.ids["Alice"], "paid_currency": "USD", "paid_amount_minor": 10000,
		"settle_currency": "JPY", "settle_amount_minor": 15000, "split_type": "equal", "splits": []map[string]any{{"member_id": s.ids["Bob"]}},
	}, &hotel, http.StatusCreated)
	s.payFor(hotel.ID, "Bob", 15000)

	s.call(http.MethodPatch, "/api/v1/expenses/"+hotel.ID, map[string]any{"settle_currency": "USD"}, nil, http.StatusOK)

	var bal groupBalancesResponse
	s.call(http.MethodGet, "/api/v1/groups/"+s.groupID+"/balances", nil, &bal, http.StatusOK)
	got := map[string]int64{}
	for _, cur := range bal.Currencies {
		for _, mb := range cur.MemberBalances {
			if mb.MemberID == s.ids["Bob"] {
				got[cur.Currency] = mb.NetMinor
			}
		}
	}
	if len(got) != 2 || got["USD"] != -10000 || got["JPY"] != 15000 {
		t.Fatalf("Bob nets = %v, want USD -10000 and JPY 15000", got)
	}
}

func TestItemizedCurrencyOrRateChangeReconvertsImmediately(t *testing.T) {
	s := newFXScenario(t)
	d := s.itemized("Dinner", "Alice", 10000, []string{"Bob"}, map[string]any{"settle_currency": "JPY", "fx_rate_micros": 150_000_000})
	id := d.Expense.ID
	if d.Expense.SettleAmountMinor != 15000 {
		t.Fatalf("created settle amount = %d, want 15000", d.Expense.SettleAmountMinor)
	}
	check := func(step string, want int64, currency string) {
		t.Helper()
		got := s.getExpense(id)
		if got.SettleAmountMinor != want || got.SettleCurrency != currency {
			t.Errorf("%s: settle = %d %s, want %d %s", step, got.SettleAmountMinor, got.SettleCurrency, want, currency)
		}
		s.assertShares(got, map[string]int64{"Bob": want})
	}
	patch := func(body map[string]any) {
		t.Helper()
		s.call(http.MethodPatch, "/api/v1/expenses/"+id, body, nil, http.StatusOK)
	}

	patch(map[string]any{"settle_currency": "EUR", "fx_rate_micros": 900_000})
	check("yen to euro", 9000, "EUR")
	s.call(http.MethodPatch, "/api/v1/expenses/"+id+"/items/"+d.Items[0].ID, map[string]any{"amount_minor": 10100}, nil, http.StatusOK)
	check("$1 more", 9090, "EUR")
	patch(map[string]any{"fx_rate_micros": 1_000_000})
	check("new rate", 10100, "EUR")
	patch(map[string]any{"title": "Late dinner"})
	check("unrelated edit", 10100, "EUR")

	// The old rate says nothing about a new pair, so one has to be sent, as on creation.
	var e scenarioError
	s.call(http.MethodPatch, "/api/v1/expenses/"+id, map[string]any{"settle_currency": "JPY"}, &e, http.StatusBadRequest)
	if e.Error.Code != "VALIDATION_ERROR" || e.Error.Details["field"] != "fx_rate_micros" {
		t.Errorf("error = %+v, want VALIDATION_ERROR on fx_rate_micros", e.Error)
	}
	s.call(http.MethodPatch, "/api/v1/groups/"+s.groupID+"/expenses/bulk", map[string]any{
		"expense_ids": []string{id}, "settle_currency": "JPY",
	}, &e, http.StatusBadRequest)
	if e.Error.Code != "VALIDATION_ERROR" {
		t.Errorf("bulk error code = %q, want VALIDATION_ERROR", e.Error.Code)
	}
	check("rejected edits", 10100, "EUR")

	patch(map[string]any{"settle_currency": "USD"})
	check("FX removed", 10100, "USD")
}

type scenarioHistory struct {
	Events []domain.ExpenseAuditEvent `json:"events"`
	Total  int                        `json:"total"`
}

func TestItemizedEditsEachWriteOneHistoryEvent(t *testing.T) {
	s := newFXScenario(t)
	d := s.itemized("Dinner", "Alice", 2000, []string{"Bob"}, nil)
	id, ramen := d.Expense.ID, d.Items[0].ID
	s.payFor(id, "Bob", 2000)

	expensePath := "/api/v1/expenses/" + id
	claims := func(item string, names ...string) func() {
		ids := []string{}
		for _, n := range names {
			ids = append(ids, s.ids[n])
		}
		return func() {
			s.call(http.MethodPut, expensePath+"/items/"+item+"/claims", map[string]any{"member_ids": ids}, nil, http.StatusOK)
		}
	}
	bulkPayer := func(name string) func() {
		return func() {
			s.call(http.MethodPatch, "/api/v1/groups/"+s.groupID+"/expenses/bulk", map[string]any{
				"expense_ids": []string{id}, "paid_by_member_id": s.ids[name],
			}, nil, http.StatusOK)
		}
	}
	call := func(method, path string, body any, status int) func() {
		return func() { s.call(method, path, body, nil, status) }
	}
	var added itemizedItemMutationResponse

	steps := []struct {
		name       string
		change     func()
		wantAction string // empty when nothing changed, so nothing may be recorded
		wantKeys   []string
	}{
		{"payer", call(http.MethodPatch, expensePath, map[string]any{"paid_by_member_id": s.ids["Carol"]}, 200), "updated", []string{"paid_by"}},
		{"same payer again", call(http.MethodPatch, expensePath, map[string]any{"paid_by_member_id": s.ids["Carol"]}, 200), "", nil},
		{"bulk payer", bulkPayer("Alice"), "bulk_updated", []string{"paid_by"}},
		{"same bulk payer again", bulkPayer("Alice"), "", nil},
		{"item price", call(http.MethodPatch, expensePath+"/items/"+ramen, map[string]any{"amount_minor": 3000}, 200), "updated", []string{"paid_amount", "settle_amount", "splits"}},
		{"same item price again", call(http.MethodPatch, expensePath+"/items/"+ramen, map[string]any{"amount_minor": 3000}, 200), "", nil},
		{"claim moved to Alice", claims(ramen, "Alice"), "updated", []string{"splits"}},
		{"same claim again", claims(ramen, "Alice"), "", nil},
		{"item added", func() {
			s.call(http.MethodPost, expensePath+"/items", map[string]any{"description": "Beer", "amount_minor": 500, "member_ids": []string{s.ids["Bob"]}}, &added, http.StatusCreated)
		}, "updated", []string{"paid_amount", "settle_amount", "splits"}},
		{"item deleted", func() {
			s.call(http.MethodDelete, expensePath+"/items/"+added.Item.ID, nil, nil, http.StatusOK)
		}, "updated", []string{"paid_amount", "settle_amount", "splits"}},
		{"itemized details", call(http.MethodPatch, expensePath+"/itemized", map[string]any{"tip_minor": 100}, 200), "updated", []string{"paid_amount", "settle_amount", "splits"}},
	}

	history := func() scenarioHistory {
		var h scenarioHistory
		s.call(http.MethodGet, "/api/v1/groups/"+s.groupID+"/expenses/"+id+"/history", nil, &h, http.StatusOK)
		return h
	}
	total := history().Total
	for _, st := range steps {
		st.change()
		h := history()
		wantTotal := total
		if st.wantAction != "" {
			wantTotal++
		}
		if h.Total != wantTotal {
			t.Errorf("%s: %d new events, want %d", st.name, h.Total-total, wantTotal-total)
		} else if st.wantAction != "" {
			ev := h.Events[0]
			if ev.Action != st.wantAction || ev.ActorMemberID == nil || *ev.ActorMemberID != s.ids["Alice"] || ev.AuthMethod != "bearer" {
				t.Errorf("%s: event %s by %v via %s, want %s by Alice via bearer", st.name, ev.Action, ev.ActorMemberID, ev.AuthMethod, st.wantAction)
			}
			var changes map[string]any
			if err := json.Unmarshal(ev.Changes, &changes); err != nil {
				t.Fatalf("%s: decode changes: %v", st.name, err)
			}
			for _, key := range st.wantKeys {
				if _, ok := changes[key]; !ok {
					t.Errorf("%s: changes %s lack %q", st.name, ev.Changes, key)
				}
			}
		}
		total = h.Total
	}
	if ok, err := s.env.st.VerifyExpenseAuditChain(t.Context(), s.groupID, id); err != nil || !ok {
		t.Errorf("audit chain verified = %v, err = %v", ok, err)
	}
}

func TestItemizedSummaryReportsTheSamePaidAmountAsTheExpense(t *testing.T) {
	s := newFXScenario(t)
	d := s.itemized("Dinner", "Alice", 2000, []string{"Bob"}, nil)
	s.payFor(d.Expense.ID, "Bob", 700)

	var got itemizedDetailResponse
	s.call(http.MethodGet, "/api/v1/expenses/"+d.Expense.ID+"/itemized", nil, &got, http.StatusOK)

	if len(got.Summary.Splits) != 1 || len(got.Expense.Splits) != 1 {
		t.Fatalf("splits: summary %+v, expense %+v, want one each", got.Summary.Splits, got.Expense.Splits)
	}
	if sum, exp := got.Summary.Splits[0].PaidMinor, got.Expense.Splits[0].PaidMinor; sum != 700 || exp != 700 {
		t.Errorf("paid_minor: summary %d, expense %d, want 700 in both", sum, exp)
	}
}

// A pair of different currencies needs an amount or a rate, as on creation: the old number means
// nothing in the new currency.
func TestChangingTheFXPairNeedsAnAmountOrRate(t *testing.T) {
	usd := map[string]any{"paid_currency": "USD", "settle_currency": "USD"}
	yen := map[string]any{"paid_currency": "USD", "settle_currency": "JPY", "settle_amount_minor": 15000, "fx_rate_micros": 150_000_000}
	tests := []struct {
		name         string
		start, patch map[string]any
		bulk         bool
		want         int64 // settle amount after the edit; 0 when it must be rejected
		wantCurrency string
	}{
		{"yen to euro without a rate", yen, map[string]any{"settle_currency": "EUR"}, false, 0, ""},
		{"adding FX without a rate", usd, map[string]any{"settle_currency": "JPY"}, false, 0, ""},
		{"new paid currency without a rate", yen, map[string]any{"paid_currency": "EUR"}, false, 0, ""},
		{"yen to euro with a rate", yen, map[string]any{"settle_currency": "EUR", "fx_rate_micros": 900_000}, false, 9000, "EUR"},
		{"adding FX with a rate", usd, map[string]any{"settle_currency": "JPY", "fx_rate_micros": 150_000_000}, false, 15000, "JPY"},
		{"only the rate", yen, map[string]any{"fx_rate_micros": 160_000_000}, false, 16000, "JPY"},
		{"only the paid amount", yen, map[string]any{"paid_amount_minor": 20000}, false, 30000, "JPY"},
		{"only the paid amount without a stored rate", map[string]any{"paid_currency": "USD", "settle_currency": "JPY", "settle_amount_minor": 15000}, map[string]any{"paid_amount_minor": 20000}, false, 0, ""},
		{"a sent amount wins over the rate", yen, map[string]any{"settle_currency": "EUR", "settle_amount_minor": 9050, "fx_rate_micros": 900_000}, false, 9050, "EUR"},
		{"bulk yen to euro", yen, map[string]any{"settle_currency": "EUR"}, true, 0, ""},
		{"bulk adding FX", usd, map[string]any{"settle_currency": "JPY"}, true, 0, ""},
		{"bulk new paid currency", yen, map[string]any{"paid_currency": "EUR"}, true, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newFXScenario(t)
			body := map[string]any{
				"title": "Hotel", "paid_by_member_id": s.ids["Alice"], "paid_amount_minor": 10000,
				"split_type": "equal", "splits": []map[string]any{{"member_id": s.ids["Bob"]}},
			}
			for k, v := range tt.start {
				body[k] = v
			}
			var before expenseResponse
			s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/expenses", body, &before, http.StatusCreated)

			path := "/api/v1/expenses/" + before.ID
			patch := map[string]any{}
			for k, v := range tt.patch {
				patch[k] = v
			}
			if tt.bulk {
				path = "/api/v1/groups/" + s.groupID + "/expenses/bulk"
				patch["expense_ids"] = []string{before.ID}
			}

			want, wantCurrency := tt.want, tt.wantCurrency
			if want == 0 {
				want, wantCurrency = before.SettleAmountMinor, before.SettleCurrency
				rec := doJSONReq(t, s.env.handler, http.MethodPatch, path, patch, authHeaders(s.token))
				var e scenarioError
				_ = json.Unmarshal(rec.Body.Bytes(), &e)
				if rec.Code != http.StatusBadRequest || e.Error.Code != "VALIDATION_ERROR" || e.Error.Details["field"] != "settle_amount_minor" {
					t.Errorf("status %d, error %+v, want 400 VALIDATION_ERROR on settle_amount_minor", rec.Code, e.Error)
				}
			} else {
				s.call(http.MethodPatch, path, patch, nil, http.StatusOK)
			}
			got := s.getExpense(before.ID)
			if got.SettleAmountMinor != want || got.SettleCurrency != wantCurrency {
				t.Errorf("settle = %d %s, want %d %s", got.SettleAmountMinor, got.SettleCurrency, want, wantCurrency)
			}
			s.assertShares(got, map[string]int64{"Bob": want})
		})
	}
}

// $100 = ¥15,000 says nothing about USD to EUR, so its rate must not outlive the pair.
func TestChangingTheFXPairWithOnlyAnAmountDropsTheOldRate(t *testing.T) {
	s := newFXScenario(t)
	var exp expenseResponse
	s.call(http.MethodPost, "/api/v1/groups/"+s.groupID+"/expenses", map[string]any{
		"title": "Hotel", "paid_by_member_id": s.ids["Alice"], "paid_currency": "USD", "paid_amount_minor": 10000,
		"settle_currency": "JPY", "fx_rate_micros": 150_000_000, "split_type": "equal", "splits": []map[string]any{{"member_id": s.ids["Bob"]}},
	}, &exp, http.StatusCreated)

	s.call(http.MethodPatch, "/api/v1/expenses/"+exp.ID, map[string]any{"settle_currency": "EUR", "settle_amount_minor": 9050}, nil, http.StatusOK)

	got := s.getExpense(exp.ID)
	if got.SettleAmountMinor != 9050 || got.SettleCurrency != "EUR" {
		t.Errorf("settle = %d %s, want 9050 EUR", got.SettleAmountMinor, got.SettleCurrency)
	}
	if got.FXRateMicros != nil {
		t.Errorf("fx_rate_micros = %d, want none", *got.FXRateMicros)
	}
}
