-- Rebuild expenses to allow split_type='itemized', add itemized extra-charge columns,
-- and add a nullable durable share_token column for 1-click expense sharing.
CREATE TABLE expenses_new (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    paid_currency TEXT NOT NULL,
    paid_amount_minor INTEGER NOT NULL CHECK (paid_amount_minor > 0),
    settle_currency TEXT NOT NULL,
    settle_amount_minor INTEGER NOT NULL CHECK (settle_amount_minor > 0),
    fx_rate_micros INTEGER,
    fx_source TEXT CHECK (fx_source IS NULL OR fx_source IN ('manual','auto')),
    paid_by_member_id TEXT NOT NULL REFERENCES group_members(id),
    split_type TEXT NOT NULL CHECK (split_type IN ('equal','exact','percentage','itemized')),
    split_scope TEXT NOT NULL DEFAULT 'all_group' CHECK (split_scope IN ('all_group','selected_members')),
    subtotal_minor INTEGER NOT NULL DEFAULT 0 CHECK (subtotal_minor >= 0),
    tax_minor INTEGER NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
    tip_minor INTEGER NOT NULL DEFAULT 0 CHECK (tip_minor >= 0),
    fee_minor INTEGER NOT NULL DEFAULT 0 CHECK (fee_minor >= 0),
    discount_minor INTEGER NOT NULL DEFAULT 0 CHECK (discount_minor >= 0),
    share_token TEXT UNIQUE,
    expense_date TEXT NOT NULL,
    created_by TEXT NOT NULL REFERENCES users(id),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);

INSERT INTO expenses_new (
    id, group_id, title, paid_currency, paid_amount_minor,
    settle_currency, settle_amount_minor, fx_rate_micros, fx_source,
    paid_by_member_id, split_type, split_scope,
    subtotal_minor, tax_minor, tip_minor, fee_minor, discount_minor, share_token,
    expense_date, created_by, created_at, updated_at, deleted_at
)
SELECT
    id, group_id, title, paid_currency, paid_amount_minor,
    settle_currency, settle_amount_minor, fx_rate_micros, fx_source,
    paid_by_member_id, split_type, split_scope,
    0, 0, 0, 0, 0, NULL,
    expense_date, created_by, created_at, updated_at, deleted_at
FROM expenses;

DROP TABLE expenses;
ALTER TABLE expenses_new RENAME TO expenses;

CREATE INDEX IF NOT EXISTS idx_expenses_group_date ON expenses(group_id, expense_date DESC);

-- Isolate expense-only share-link participants from full group access.
ALTER TABLE group_members ADD COLUMN access_scope TEXT NOT NULL DEFAULT 'group' CHECK (access_scope IN ('group','expense_only'));

-- Itemized line items with discrete integer quantities (>= 1), unit-level claims,
-- receipt blobs, and expense-scoped access grants.
CREATE TABLE IF NOT EXISTS expense_items (
    id TEXT PRIMARY KEY,
    expense_id TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    position INTEGER NOT NULL DEFAULT 0,
    description TEXT NOT NULL,
    quantity INTEGER NOT NULL DEFAULT 1 CHECK (quantity >= 1),
    unit_price_minor INTEGER CHECK (unit_price_minor IS NULL OR unit_price_minor >= 0),
    amount_minor INTEGER NOT NULL CHECK (amount_minor >= 0),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS expense_item_claims (
    item_id TEXT NOT NULL REFERENCES expense_items(id) ON DELETE CASCADE,
    unit_index INTEGER NOT NULL CHECK (unit_index >= 1),
    member_id TEXT NOT NULL REFERENCES group_members(id),
    PRIMARY KEY (item_id, unit_index, member_id)
);

CREATE TABLE IF NOT EXISTS expense_receipts (
    id TEXT PRIMARY KEY,
    expense_id TEXT REFERENCES expenses(id) ON DELETE SET NULL,
    group_id TEXT REFERENCES groups(id) ON DELETE SET NULL,
    uploaded_by TEXT NOT NULL REFERENCES users(id),
    content_type TEXT NOT NULL,
    size_bytes INTEGER NOT NULL CHECK (size_bytes > 0),
    image_data BLOB NOT NULL,
    extraction_json TEXT,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS expense_share_grants (
    expense_id TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    member_id TEXT NOT NULL REFERENCES group_members(id) ON DELETE CASCADE,
    granted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (expense_id, member_id)
);

CREATE INDEX IF NOT EXISTS idx_expense_items_expense_pos ON expense_items(expense_id, position ASC, id ASC);
CREATE INDEX IF NOT EXISTS idx_expense_item_claims_member_id ON expense_item_claims(member_id);
CREATE INDEX IF NOT EXISTS idx_expense_receipts_expense_id ON expense_receipts(expense_id);
CREATE INDEX IF NOT EXISTS idx_expense_receipts_group_id ON expense_receipts(group_id);
CREATE INDEX IF NOT EXISTS idx_expense_share_grants_member_id ON expense_share_grants(member_id);
