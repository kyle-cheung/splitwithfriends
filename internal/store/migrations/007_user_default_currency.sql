-- Each user's home currency, used to prefill the default currency of groups they create.
ALTER TABLE users ADD COLUMN default_currency TEXT NOT NULL DEFAULT 'USD';
