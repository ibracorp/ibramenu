-- A schedule runs on chosen days of the week at one time of day. A "check"
-- only looks and writes a report. A "patch" installs waiting updates inside
-- a maintenance window, and is off until a person turns it on.
CREATE TABLE schedules (
    id             INTEGER PRIMARY KEY,
    name           TEXT NOT NULL,
    -- "check" or "patch".
    kind           TEXT NOT NULL,
    enabled        INTEGER NOT NULL DEFAULT 0,
    -- The days of the week as bits: 1 is Sunday, 2 Monday, up to 64 Saturday.
    days           INTEGER NOT NULL,
    -- Minutes after midnight, in the time zone below.
    minute         INTEGER NOT NULL,
    -- The name of a time zone, such as "Australia/Sydney".
    zone           TEXT NOT NULL,
    -- What a check looks at, separated by commas: "health", "updates",
    -- "docker", "proxmox".
    checks         TEXT NOT NULL DEFAULT '',
    -- 1: every Linux server. 0: only the ones in servers, a JSON list of
    -- their numbers, in the order they are patched.
    all_servers    INTEGER NOT NULL DEFAULT 1,
    servers        TEXT NOT NULL DEFAULT '[]',
    -- For a patch: how long after its start a new server may still be begun.
    window_minutes INTEGER NOT NULL DEFAULT 0,
    -- For a patch: 1 installs only security updates.
    security_only  INTEGER NOT NULL DEFAULT 1,
    -- Unix time of the next run. 0 while the schedule is off.
    next_due       INTEGER NOT NULL DEFAULT 0,
    created_by     TEXT NOT NULL,
    created_at     INTEGER NOT NULL
) STRICT;

-- Every time a schedule ran, or should have run and did not.
CREATE TABLE schedule_runs (
    id            INTEGER PRIMARY KEY,
    -- Not a reference: a run stays in the history when its schedule is removed.
    schedule_id   INTEGER NOT NULL,
    schedule_name TEXT NOT NULL,
    kind          TEXT NOT NULL,
    -- Who started it: "schedule", or the name of the person who asked for it now.
    started_by    TEXT NOT NULL,
    -- Unix times. due_at is when it was planned.
    due_at        INTEGER NOT NULL,
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    -- "running", then "ok", "attention" (it found something a person should
    -- look at) or "failed". "missed" and "skipped" never ran.
    state         TEXT NOT NULL,
    detail        TEXT NOT NULL DEFAULT '',
    -- How many things need attention.
    attention     INTEGER NOT NULL DEFAULT 0,
    -- What was found, as JSON.
    report        TEXT NOT NULL DEFAULT '',
    -- For a patch: Unix time after which no further server is begun, and the
    -- row in linux_patch_runs once the updates have started.
    window_end    INTEGER NOT NULL DEFAULT 0,
    patch_run_id  INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX schedule_runs_by_state ON schedule_runs (state);
CREATE INDEX schedule_runs_by_schedule ON schedule_runs (schedule_id, id);
