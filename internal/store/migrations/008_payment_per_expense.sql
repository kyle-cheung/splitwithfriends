-- One ledger: a settlement is a payment from one member to another that may name the expense it
-- was for. Balances never read expense_id, and "paid toward this expense" is summed on read, so
-- there is no stored paid state left to drift.
ALTER TABLE settlements ADD COLUMN expense_id TEXT REFERENCES expenses(id) ON DELETE SET NULL;

-- Only payments made for a single expense keep the link. Oldest-first allocations of general
-- settle-ups were never something the payer said, so they are dropped.
UPDATE settlements
SET expense_id = (
    SELECT ss.expense_id FROM settlement_splits ss WHERE ss.settlement_id = settlements.id LIMIT 1
)
WHERE mode = 'expense_split';

DROP TABLE settlement_splits;
ALTER TABLE expense_splits DROP COLUMN settled_at;
ALTER TABLE expense_splits DROP COLUMN settled_minor;
ALTER TABLE settlements DROP COLUMN mode;
ALTER TABLE groups DROP COLUMN simplify_debts;

CREATE INDEX idx_settlements_expense_id ON settlements(expense_id);
