-- Email signups wait here until the emailed code is entered. Rows are keyed by the hash of a
-- random verification ID, never by email: a code must only ever open the signup it was sent for.
CREATE TABLE IF NOT EXISTS pending_signups (
    id_hash TEXT PRIMARY KEY,
    email TEXT NOT NULL,
    name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    payment_method TEXT NOT NULL DEFAULT '',
    payment_handle TEXT NOT NULL DEFAULT '',
    default_currency TEXT NOT NULL,
    code_hash TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    code_expires_at DATETIME NOT NULL,
    resend_at DATETIME NOT NULL,
    created_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_pending_signups_created_at ON pending_signups(created_at);

-- One row per code emailed, kept for an hour to limit how many codes an address can receive.
CREATE TABLE IF NOT EXISTS signup_email_sends (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL,
    sent_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_signup_email_sends_email ON signup_email_sends(email, sent_at);

-- NULL for password accounts created without an emailed code.
ALTER TABLE users ADD COLUMN email_verified_at DATETIME;
