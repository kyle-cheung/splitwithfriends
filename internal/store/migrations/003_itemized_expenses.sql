-- Rebuild expenses to allow split_type='itemized' and add itemized allocation/extra-charge columns.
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
    allocation_status TEXT NOT NULL DEFAULT 'finalized' CHECK (allocation_status IN ('pending','finalized')),
    subtotal_minor INTEGER NOT NULL DEFAULT 0 CHECK (subtotal_minor >= 0),
    tax_minor INTEGER NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
    tip_minor INTEGER NOT NULL DEFAULT 0 CHECK (tip_minor >= 0),
    fee_minor INTEGER NOT NULL DEFAULT 0 CHECK (fee_minor >= 0),
    discount_minor INTEGER NOT NULL DEFAULT 0 CHECK (discount_minor >= 0),
    extra_charge_mode TEXT NOT NULL DEFAULT 'proportional' CHECK (extra_charge_mode IN ('proportional','equal')),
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
    allocation_status, subtotal_minor, tax_minor, tip_minor, fee_minor, discount_minor, extra_charge_mode,
    expense_date, created_by, created_at, updated_at, deleted_at
)
SELECT
    id, group_id, title, paid_currency, paid_amount_minor,
    settle_currency, settle_amount_minor, fx_rate_micros, fx_source,
    paid_by_member_id, split_type, split_scope,
    'finalized', 0, 0, 0, 0, 0, 'proportional',
    expense_date, created_by, created_at, updated_at, deleted_at
FROM expenses;

DROP TABLE expenses;
ALTER TABLE expenses_new RENAME TO expenses;

CREATE INDEX IF NOT EXISTS idx_expenses_group_date ON expenses(group_id, expense_date DESC);

-- Isolate expense-only share-link participants from full group access.
ALTER TABLE group_members ADD COLUMN access_scope TEXT NOT NULL DEFAULT 'group' CHECK (access_scope IN ('group','expense_only'));

-- Itemized line items, quantity-based allocations, receipt blobs, and scoped share links.
CREATE TABLE IF NOT EXISTS expense_items (
    id TEXT PRIMARY KEY,
    expense_id TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    position INTEGER NOT NULL DEFAULT 0,
    description TEXT NOT NULL,
    quantity_milli INTEGER NOT NULL DEFAULT 1000 CHECK (quantity_milli > 0),
    unit_price_minor INTEGER CHECK (unit_price_minor IS NULL OR unit_price_minor >= 0),
    amount_minor INTEGER NOT NULL CHECK (amount_minor >= 0),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS expense_item_allocations (
    id TEXT PRIMARY KEY,
    expense_id TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    item_id TEXT NOT NULL REFERENCES expense_items(id) ON DELETE CASCADE,
    quantity_milli INTEGER NOT NULL CHECK (quantity_milli > 0),
    created_by TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS expense_item_allocation_members (
    allocation_id TEXT NOT NULL REFERENCES expense_item_allocations(id) ON DELETE CASCADE,
    member_id TEXT NOT NULL REFERENCES group_members(id),
    PRIMARY KEY (allocation_id, member_id)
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

CREATE TABLE IF NOT EXISTS expense_share_links (
    id TEXT PRIMARY KEY,
    expense_id TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    token TEXT UNIQUE NOT NULL,
    created_by TEXT NOT NULL REFERENCES users(id),
    expires_at DATETIME,
    revoked_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS expense_share_grants (
    expense_id TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    member_id TEXT NOT NULL REFERENCES group_members(id) ON DELETE CASCADE,
    share_link_id TEXT NOT NULL REFERENCES expense_share_links(id) ON DELETE CASCADE,
    granted_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (expense_id, member_id)
);

CREATE INDEX IF NOT EXISTS idx_expense_items_expense_pos ON expense_items(expense_id, position ASC, id ASC);
CREATE INDEX IF NOT EXISTS idx_expense_item_allocations_expense_id ON expense_item_allocations(expense_id);
CREATE INDEX IF NOT EXISTS idx_expense_item_allocations_item_id ON expense_item_allocations(item_id);
CREATE INDEX IF NOT EXISTS idx_expense_item_allocation_members_member_id ON expense_item_allocation_members(member_id);
CREATE INDEX IF NOT EXISTS idx_expense_receipts_expense_id ON expense_receipts(expense_id);
CREATE INDEX IF NOT EXISTS idx_expense_receipts_group_id ON expense_receipts(group_id);
CREATE INDEX IF NOT EXISTS idx_expense_share_links_expense_id ON expense_share_links(expense_id);
CREATE INDEX IF NOT EXISTS idx_expense_share_grants_member_id ON expense_share_grants(member_id);
