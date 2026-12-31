package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
)

// Before 008, single-expense payments and oldest-first allocations of general settle-ups shared
// settlement_splits. Only the former may survive as a payment for a specific expense.
func TestMigration008_KeepsOnlyDeliberateExpensePayments(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pre008.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := raw.Exec(query); err != nil {
			t.Fatalf("exec %.60q: %v", query, err)
		}
	}
	exec(`CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`)
	for _, name := range []string{
		"001_init.sql", "002_fx_rates.sql", "003_itemized_expenses.sql",
		"004_expense_audit_events.sql", "005_group_emoji.sql", "006_oauth_identities.sql",
	} {
		content, err := fs.ReadFile(migrationsFS, "migrations/"+name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		exec(string(content))
		exec(`INSERT INTO schema_migrations (version) VALUES ('` + name + `')`)
	}
	exec(`INSERT INTO users (id, name, email, password_hash) VALUES ('u', 'Alice', 'a@example.com', 'x')`)
	exec(`INSERT INTO groups (id, name, simplify_debts, invite_token, created_by) VALUES ('g', 'Trip', 0, 'inv', 'u')`)
	exec(`INSERT INTO group_members (id, group_id, user_id, display_name, role) VALUES
		('alice', 'g', 'u', 'Alice', 'owner'), ('bob', 'g', NULL, 'Bob', 'member')`)
	exec(`INSERT INTO expenses (id, group_id, title, paid_currency, paid_amount_minor, settle_currency, settle_amount_minor, paid_by_member_id, split_type, expense_date, created_by) VALUES
		('dinner', 'g', 'Dinner', 'USD', 3000, 'USD', 3000, 'alice', 'exact', '2026-01-01', 'u'),
		('taxi', 'g', 'Taxi', 'USD', 2000, 'USD', 2000, 'alice', 'exact', '2026-01-02', 'u')`)
	exec(`INSERT INTO expense_splits (expense_id, member_id, share_minor, settled_minor) VALUES ('dinner', 'bob', 3000, 3000), ('taxi', 'bob', 2000, 500)`)
	exec(`INSERT INTO settlements (id, group_id, from_member_id, to_member_id, currency, amount_minor, mode, created_by) VALUES
		('for-dinner', 'g', 'bob', 'alice', 'USD', 3000, 'expense_split', 'u'),
		('general', 'g', 'bob', 'alice', 'USD', 500, 'partial', 'u')`)
	exec(`INSERT INTO settlement_splits (settlement_id, expense_id, member_id, amount_minor) VALUES ('for-dinner', 'dinner', 'bob', 3000), ('general', 'taxi', 'bob', 500)`)
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw db: %v", err)
	}

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open upgraded db: %v", err)
	}
	defer st.Close()

	settlements, err := st.ListSettlements(context.Background(), "g", true)
	if err != nil {
		t.Fatalf("list settlements: %v", err)
	}
	gotExpense := make(map[string]string)
	var total int64
	for _, s := range settlements {
		total += s.AmountMinor
		if s.ExpenseID != nil {
			gotExpense[s.ID] = *s.ExpenseID
		}
	}
	if len(gotExpense) != 1 || gotExpense["for-dinner"] != "dinner" {
		t.Errorf("expense links = %v, want only for-dinner -> dinner", gotExpense)
	}
	if total != 3500 {
		t.Errorf("settlement total = %d, want 3500 (no payment may be lost)", total)
	}

	expenses, err := st.ListExpenses(context.Background(), "g", ExpenseFilter{})
	if err != nil {
		t.Fatalf("list expenses: %v", err)
	}
	wantPaid := map[string]int64{"dinner": 3000, "taxi": 0}
	for _, e := range expenses {
		if got := e.Splits[0].PaidMinor; got != wantPaid[e.ID] {
			t.Errorf("%s paid = %d, want %d", e.ID, got, wantPaid[e.ID])
		}
	}
}
