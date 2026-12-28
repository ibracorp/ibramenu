-- Every change that IBRAMENU asked a Linux server's agent for. It is saved
-- before the agent is asked, and handed to the agent once, so a restart in
-- the middle loses nothing and nothing is done twice.
CREATE TABLE linux_jobs (
    id              INTEGER PRIMARY KEY,
    -- Not a reference: a job stays in the history when its server is removed.
    host_id         INTEGER NOT NULL,
    host_name       TEXT NOT NULL,
    user            TEXT NOT NULL,
    -- "install-updates", "refresh-lists" or "restart-service".
    action          TEXT NOT NULL,
    -- What it is about, in words: "12 packages" or the name of a service.
    subject         TEXT NOT NULL DEFAULT '',
    -- The request for the agent, as JSON.
    request         TEXT NOT NULL,
    -- The name the agent answers under. Random, so that it cannot be guessed.
    token           TEXT NOT NULL UNIQUE,
    -- "queued" until the agent fetches it, then "running", then "ok",
    -- "failed" or "unknown".
    state           TEXT NOT NULL,
    detail          TEXT NOT NULL DEFAULT '',
    -- What the programs on the server printed.
    output          TEXT NOT NULL DEFAULT '',
    reboot_required INTEGER NOT NULL DEFAULT 0,
    started_at      INTEGER NOT NULL,
    finished_at     INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX linux_jobs_by_host ON linux_jobs (host_id, id);
CREATE INDEX linux_jobs_by_state ON linux_jobs (state);
