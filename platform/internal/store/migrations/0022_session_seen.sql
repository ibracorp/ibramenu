-- When the person of a session last did something, as a Unix time, so that
-- a session can end after a quiet period (IBRAMENU_SIGN_OUT_AFTER_MINUTES).
-- The pages ask the server by themselves every few seconds, and that does
-- not count. A session from before this update counts as used just now.
ALTER TABLE sessions ADD COLUMN seen_at INTEGER NOT NULL DEFAULT 0;
UPDATE sessions SET seen_at = CAST(strftime('%s', 'now') AS INTEGER);
