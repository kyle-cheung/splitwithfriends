CREATE TABLE IF NOT EXISTS expense_audit_events (
    seq                 INTEGER PRIMARY KEY AUTOINCREMENT,
    id                  TEXT NOT NULL UNIQUE,
    group_id            TEXT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    expense_id          TEXT NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    actor_user_id       TEXT REFERENCES users(id) ON DELETE SET NULL,
    actor_member_id     TEXT REFERENCES group_members(id) ON DELETE SET NULL,
    actor_name_snapshot TEXT NOT NULL DEFAULT '',
    auth_method         TEXT NOT NULL DEFAULT 'session',
    action              TEXT NOT NULL CHECK (action IN (
        'created',
        'updated',
        'bulk_updated',
        'deleted',
        'restored',
        'backfilled',
        'split_settled',
        'settlement_voided'
    )),
    changes_json        TEXT NOT NULL DEFAULT '{}',
    prev_hash           TEXT NOT NULL DEFAULT '',
    event_hash          TEXT NOT NULL DEFAULT '',
    created_at          TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_expense_audit_events_expense_seq
    ON expense_audit_events(expense_id, seq DESC);

CREATE INDEX IF NOT EXISTS idx_expense_audit_events_group_id
    ON expense_audit_events(group_id);

-- Enforce append-only immutability while still permitting SQLite FK ON DELETE SET NULL
-- to clear actor_user_id / actor_member_id when a member or user is removed.
CREATE TRIGGER IF NOT EXISTS trg_expense_audit_events_no_update
BEFORE UPDATE ON expense_audit_events
WHEN NOT (
    NEW.seq = OLD.seq AND
    NEW.id = OLD.id AND
    NEW.group_id = OLD.group_id AND
    NEW.expense_id = OLD.expense_id AND
    NEW.actor_name_snapshot = OLD.actor_name_snapshot AND
    NEW.auth_method = OLD.auth_method AND
    NEW.action = OLD.action AND
    NEW.changes_json = OLD.changes_json AND
    NEW.prev_hash = OLD.prev_hash AND
    NEW.event_hash = OLD.event_hash AND
    NEW.created_at = OLD.created_at AND
    (NEW.actor_user_id IS OLD.actor_user_id OR NEW.actor_user_id IS NULL) AND
    (NEW.actor_member_id IS OLD.actor_member_id OR NEW.actor_member_id IS NULL)
)
BEGIN
    SELECT RAISE(ABORT, 'expense_audit_events rows are immutable');
END;
