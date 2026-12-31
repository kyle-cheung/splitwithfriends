-- Personal per-member group archive choice: NULL = no choice (auto-archive after 45 quiet days), 0 = active, 1 = archived.
ALTER TABLE group_members ADD COLUMN archived INTEGER CHECK (archived IS NULL OR archived IN (0, 1));
