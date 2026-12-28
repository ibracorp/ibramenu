-- A third token, which may create guests. It is separate from the action
-- token, because creating needs rights that can also delete a guest.
ALTER TABLE proxmox_connections ADD COLUMN create_token_id TEXT NOT NULL DEFAULT '';
ALTER TABLE proxmox_connections ADD COLUMN create_secret BLOB;

-- Every time IBRAMENU was asked to create a virtual machine or a container.
CREATE TABLE create_runs (
    id            INTEGER PRIMARY KEY,
    -- Not a reference: a run stays in the history when its connection is removed.
    connection_id INTEGER NOT NULL,
    address       TEXT NOT NULL,
    user          TEXT NOT NULL,
    -- "vm" or "container".
    kind          TEXT NOT NULL,
    node          TEXT NOT NULL,
    guest_id      INTEGER NOT NULL,
    name          TEXT NOT NULL,
    -- A random word that the run writes into the notes of the guest it
    -- creates. IBRAMENU only ever deletes a guest that carries it.
    mark          TEXT NOT NULL,
    -- What was asked for, as JSON. It holds no secret.
    spec          TEXT NOT NULL,
    -- "running", "failed", "ok", "removing" or "removed".
    state         TEXT NOT NULL,
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX create_runs_by_state ON create_runs (state);

-- The steps of a run, in order. Each is saved before Proxmox is asked, so a
-- restart in the middle loses nothing.
CREATE TABLE create_steps (
    run_id      INTEGER NOT NULL REFERENCES create_runs (id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    -- Such as "create", "start" or "delete".
    name        TEXT NOT NULL,
    -- "waiting", "starting", "running", "ok", "skipped", "failed" or "unknown".
    state       TEXT NOT NULL,
    -- The name Proxmox gave its task, if the step is one.
    upid        TEXT NOT NULL DEFAULT '',
    detail      TEXT NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (run_id, position)
) STRICT;
