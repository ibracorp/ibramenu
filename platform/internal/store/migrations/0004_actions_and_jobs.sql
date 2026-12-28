-- A second token that may change things. The first one stays read-only, so
-- nothing that only reads can ever change a server.
ALTER TABLE proxmox_connections ADD COLUMN action_token_id TEXT NOT NULL DEFAULT '';
ALTER TABLE proxmox_connections ADD COLUMN action_secret BLOB;

-- Every action that IBRAMENU asked a server for. It is saved before Proxmox
-- is asked, so a restart in the middle loses nothing.
CREATE TABLE jobs (
    id            INTEGER PRIMARY KEY,
    -- Not a reference: a job stays in the history when its connection is removed.
    connection_id INTEGER NOT NULL,
    address       TEXT NOT NULL,
    user          TEXT NOT NULL,
    action        TEXT NOT NULL,
    guest_id      INTEGER NOT NULL,
    guest_name    TEXT NOT NULL,
    guest_kind    TEXT NOT NULL,
    node          TEXT NOT NULL,
    -- The name Proxmox gave its task. Empty until Proxmox has answered.
    upid          TEXT NOT NULL DEFAULT '',
    -- "starting", "running", "ok", "failed" or "unknown".
    state         TEXT NOT NULL,
    detail        TEXT NOT NULL DEFAULT '',
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX jobs_by_state ON jobs (state);
CREATE INDEX jobs_by_connection ON jobs (connection_id, id);
