-- A patch run installs approved updates on several Linux servers, one after
-- the other, and stops at the first server that fails a check. Every step is
-- saved, so a restart of IBRAMENU continues where the run was.
CREATE TABLE linux_patch_runs (
    id          INTEGER PRIMARY KEY,
    user        TEXT NOT NULL,
    -- "running", "stopping" (a person asked to stop after the current
    -- server), then "ok", "failed" or "stopped".
    state       TEXT NOT NULL,
    detail      TEXT NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE linux_patch_steps (
    id              INTEGER PRIMARY KEY,
    run_id          INTEGER NOT NULL REFERENCES linux_patch_runs (id) ON DELETE CASCADE,
    position        INTEGER NOT NULL,
    -- Not a reference: a step stays in the history when its server is removed.
    host_id         INTEGER NOT NULL,
    host_name       TEXT NOT NULL,
    -- The approved packages and versions, as JSON.
    packages        TEXT NOT NULL,
    -- "waiting", "installing", "checking", then "ok", "failed" or "skipped".
    state           TEXT NOT NULL DEFAULT 'waiting',
    detail          TEXT NOT NULL DEFAULT '',
    -- The row in linux_jobs that installs this step's updates.
    job_id          INTEGER NOT NULL DEFAULT 0,
    -- The services that had already failed before the updates, as JSON.
    -- Empty if the server does not let IBRAMENU see its services.
    failed_before   TEXT NOT NULL DEFAULT '',
    -- Unix time from which the server's health is checked.
    check_from      INTEGER NOT NULL DEFAULT 0,
    reboot_required INTEGER NOT NULL DEFAULT 0,
    finished_at     INTEGER NOT NULL DEFAULT 0,
    UNIQUE (run_id, position)
) STRICT;
