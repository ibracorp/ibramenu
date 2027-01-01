-- Several apps installed on one Linux server in one go. The apps are
-- installed one after the other, each with its default settings. An app that
-- fails does not stop the others. Every step is saved, so a restart of
-- IBRAMENU continues where the set was.
CREATE TABLE linux_app_sets (
    id          INTEGER PRIMARY KEY,
    -- Not a reference: a set stays in the history when its server is removed.
    host_id     INTEGER NOT NULL,
    host_name   TEXT NOT NULL,
    user        TEXT NOT NULL,
    -- "running", "stopping" (a person asked to stop after the current app),
    -- then "ok" (every app installed), "partly" (some), "failed" (none) or
    -- "stopped".
    state       TEXT NOT NULL,
    detail      TEXT NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX linux_app_sets_by_host ON linux_app_sets (host_id, id);

CREATE TABLE linux_app_set_items (
    id          INTEGER PRIMARY KEY,
    set_id      INTEGER NOT NULL REFERENCES linux_app_sets (id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    -- The app's ID in the catalogue, its name, and the exact recipe that was
    -- chosen, so that nothing else is installed if the catalogue changes.
    app         TEXT NOT NULL,
    name        TEXT NOT NULL,
    recipe      TEXT NOT NULL,
    -- "waiting", "installing", then "ok", "failed" or "skipped".
    state       TEXT NOT NULL DEFAULT 'waiting',
    detail      TEXT NOT NULL DEFAULT '',
    -- The row in linux_jobs that installs this app.
    job_id      INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER NOT NULL DEFAULT 0,
    UNIQUE (set_id, position)
) STRICT;

-- The hash of the single-use code that a server was added with, so that a
-- run that creates a server can tell which Linux server it became. The code
-- itself was never saved and can't be used again.
ALTER TABLE linux_hosts ADD COLUMN enrol_code BLOB;

-- A run that creates a server can install apps on it at the end: the Linux
-- server that the new guest became, and the set that installs the apps.
ALTER TABLE create_runs ADD COLUMN host_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE create_runs ADD COLUMN app_set INTEGER NOT NULL DEFAULT 0;
