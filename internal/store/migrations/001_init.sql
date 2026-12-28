CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    email TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    payment_method TEXT NOT NULL DEFAULT '' CHECK (payment_method IN ('','etransfer','venmo','zelle','cashapp','cash')),
    payment_handle TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf_token TEXT NOT NULL,
    expires_at DATETIME NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS api_tokens (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    token_prefix TEXT NOT NULL,
    token_hash TEXT UNIQUE NOT NULL,
    scopes TEXT NOT NULL,
    last_used_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    revoked_at DATETIME
);

CREATE TABLE IF NOT EXISTS idempotency_keys (
    key TEXT NOT NULL,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    response_code INTEGER NOT NULL,
    response_body TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (key, user_id)
);

CREATE TABLE IF NOT EXISTS groups (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    default_currency TEXT NOT NULL DEFAULT 'USD',
    available_currencies TEXT NOT NULL DEFAULT '["USD"]',
    default_split_type TEXT NOT NULL DEFAULT 'equal' CHECK (default_split_type IN ('equal','exact','percentage')),
    simplify_debts INTEGER NOT NULL DEFAULT 1 CHECK (simplify_debts IN (0,1)),
    invite_token TEXT UNIQUE NOT NULL,
    created_by TEXT NOT NULL REFERENCES users(id),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS group_members (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    display_name TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'member' CHECK (role IN ('owner','member')),
    joined_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    claimed_at DATETIME,
    UNIQUE (group_id, user_id)
);

CREATE TABLE IF NOT EXISTS expenses (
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
    split_type TEXT NOT NULL CHECK (split_type IN ('equal','exact','percentage')),
    split_scope TEXT NOT NULL DEFAULT 'all_group' CHECK (split_scope IN ('all_group','selected_members')),
    expense_date TEXT NOT NULL,
    created_by TEXT NOT NULL REFERENCES users(id),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);

CREATE TABLE IF NOT EXISTS expense_splits (
    expense_id TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    member_id TEXT NOT NULL REFERENCES group_members(id),
    share_minor INTEGER NOT NULL CHECK (share_minor >= 0),
    input_value_minor INTEGER,
    settled_minor INTEGER NOT NULL DEFAULT 0 CHECK (settled_minor >= 0 AND settled_minor <= share_minor),
    settled_at DATETIME,
    PRIMARY KEY (expense_id, member_id)
);

CREATE TABLE IF NOT EXISTS settlements (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    from_member_id TEXT NOT NULL REFERENCES group_members(id),
    to_member_id TEXT NOT NULL REFERENCES group_members(id),
    currency TEXT NOT NULL,
    amount_minor INTEGER NOT NULL CHECK (amount_minor > 0),
    mode TEXT NOT NULL CHECK (mode IN ('expense_split','balance_total','partial')),
    payment_method TEXT NOT NULL DEFAULT 'cash' CHECK (payment_method IN ('etransfer','venmo','zelle','cashapp','cash')),
    note TEXT,
    created_by TEXT NOT NULL REFERENCES users(id),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    voided_at DATETIME
);

CREATE TABLE IF NOT EXISTS settlement_splits (
    settlement_id TEXT NOT NULL REFERENCES settlements(id) ON DELETE CASCADE,
    expense_id TEXT NOT NULL,
    member_id TEXT NOT NULL,
    amount_minor INTEGER NOT NULL CHECK (amount_minor > 0),
    PRIMARY KEY (settlement_id, expense_id, member_id),
    FOREIGN KEY (expense_id, member_id) REFERENCES expense_splits(expense_id, member_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_group_members_group_id ON group_members(group_id);
CREATE INDEX IF NOT EXISTS idx_group_members_user_id ON group_members(user_id);
CREATE INDEX IF NOT EXISTS idx_expenses_group_date ON expenses(group_id, expense_date DESC);
CREATE INDEX IF NOT EXISTS idx_expense_splits_member_id ON expense_splits(member_id);
CREATE INDEX IF NOT EXISTS idx_settlements_group_created ON settlements(group_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);
