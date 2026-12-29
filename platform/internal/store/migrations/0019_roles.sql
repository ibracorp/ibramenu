-- What each person may do. "admin" may do everything, "operator" runs the
-- servers that are already connected, and "viewer" only looks. Everyone who
-- was here before roles existed set IBRAMENU up, so they stay administrators.
ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'admin' CHECK (role IN ('admin', 'operator', 'viewer'));
