package store

import (
	"context"
	"testing"

	"github.com/kyle-cheung/splitwithfriends/internal/domain"
)

// While the payer flips between Alice and Carol, no read may pair one payer with the other's
// payments: Bob's money went to Alice, so it only ever counts while she is the payer.
func TestExpenseReadsNeverMixPayerAndPaymentsOfDifferentMoments(t *testing.T) {
	ctx := context.Background()
	f := setupAuditFixture(t)
	_, carol, _, err := f.st.JoinGroupAsNewMember(ctx, f.inviteToken, f.carolUserID, "Carol", false)
	if err != nil {
		t.Fatalf("join carol: %v", err)
	}
	exp, err := f.st.CreateExpense(ctx, &domain.Expense{
		GroupID: f.groupID, Title: "Dinner", PaidCurrency: "USD", PaidAmountMinor: 1001,
		SettleCurrency: "USD", SettleAmountMinor: 1001, PaidByMemberID: f.aliceMemID,
		SplitType: domain.SplitTypeExact, SplitScope: domain.SplitScopeSelectedMembers,
		ExpenseDate: "2026-12-29", CreatedBy: f.aliceUserID,
		Splits: []domain.ExpenseSplit{{MemberID: f.bobMemID, ShareMinor: 1001}},
	})
	if err != nil {
		t.Fatalf("create expense: %v", err)
	}
	if _, err := f.st.CreateSettlement(ctx, CreateSettlementInput{
		GroupID: f.groupID, ExpenseID: exp.ID, FromMemberID: f.bobMemID, PaymentMethod: "cash", CreatedBy: f.bobUserID,
	}); err != nil {
		t.Fatalf("pay for expense: %v", err)
	}

	reads := map[string]func() (domain.Expense, error){
		"GetExpense": func() (domain.Expense, error) {
			got, err := f.st.GetExpense(ctx, exp.ID, false)
			if err != nil {
				return domain.Expense{}, err
			}
			return *got, nil
		},
		"ListExpenses": func() (domain.Expense, error) {
			got, err := f.st.ListExpenses(ctx, f.groupID, ExpenseFilter{})
			if err != nil {
				return domain.Expense{}, err
			}
			return got[0], nil
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			stop, done := make(chan struct{}), make(chan error, 1)
			go func() {
				payers := []string{carol.ID, f.aliceMemID}
				for i := 0; ; i++ {
					select {
					case <-stop:
						done <- nil
						return
					default:
					}
					if _, err := f.st.BulkUpdateExpenses(ctx, f.groupID, BulkUpdateExpensePatch{
						ExpenseIDs: []string{exp.ID}, PaidByMemberID: &payers[i%2],
					}); err != nil {
						done <- err
						return
					}
				}
			}()
			for i := 0; i < 300; i++ {
				got, err := read()
				if err != nil {
					t.Errorf("read %d: %v", i, err)
					break
				}
				want := int64(0)
				if got.PaidByMemberID == f.aliceMemID {
					want = 1001
				}
				if paid := got.Splits[0].PaidMinor; paid != want {
					t.Errorf("read %d: paid_minor = %d with payer %s, want %d", i, paid, got.PaidByMemberID, want)
					break
				}
			}
			close(stop)
			if err := <-done; err != nil {
				t.Fatalf("swap payer: %v", err)
			}
		})
	}
}
