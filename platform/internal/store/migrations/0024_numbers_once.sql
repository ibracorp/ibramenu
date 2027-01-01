-- The number of a Linux server, a schedule or a Proxmox connection is given
-- out once. Until now SQLite gave the number of the newest one, once it was
-- removed, to the next one that was added. Schedules name their servers by
-- number, a workflow names its snapshots by its own number, and the history
-- keeps both. So a new server could be patched by a schedule that nobody
-- chose it for, and a new workflow could delete the snapshots of a removed one.
--
-- AUTOINCREMENT can't be added to a table that exists, so each of the three
-- is made again with every row, column and number as it was. No other table
-- refers to them with a REFERENCES clause.

CREATE TABLE linux_hosts_new (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    -- The name the server gave itself. Two servers can have the same name.
    name          TEXT NOT NULL,
    -- Fingerprint of the key that the agent made on its server. The agent is
    -- recognised by this key alone.
    key_pin       TEXT NOT NULL UNIQUE,
    enrolled_at   INTEGER NOT NULL,
    -- Who made the code that the server was added with.
    enrolled_by   TEXT NOT NULL,
    last_seen     INTEGER NOT NULL DEFAULT 0,
    agent_version TEXT NOT NULL DEFAULT '',
    -- What the server allows, as its agent last said. JSON.
    limits        TEXT NOT NULL DEFAULT '',
    -- The latest facts about its system, when they were read, or why not. JSON.
    facts         TEXT NOT NULL DEFAULT '',
    facts_at      INTEGER NOT NULL DEFAULT 0,
    facts_problem TEXT NOT NULL DEFAULT '',
    -- Why the agent can't be updated from here, in its own words.
    agent_note    TEXT NOT NULL DEFAULT '',
    -- The hash of the single-use code that the server was added with.
    enrol_code    BLOB
) STRICT;
INSERT INTO linux_hosts_new (id, name, key_pin, enrolled_at, enrolled_by, last_seen, agent_version, limits, facts, facts_at, facts_problem, agent_note, enrol_code)
    SELECT id, name, key_pin, enrolled_at, enrolled_by, last_seen, agent_version, limits, facts, facts_at, facts_problem, agent_note, enrol_code
    FROM linux_hosts ORDER BY id;
DROP TABLE linux_hosts;
ALTER TABLE linux_hosts_new RENAME TO linux_hosts;

CREATE TABLE schedules_new (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    name           TEXT NOT NULL,
    -- "check", "patch" or "workflow".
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
    created_at     INTEGER NOT NULL,
    -- The steps of a workflow in the order they run, separated by commas:
    -- "snapshot", "patch", "apps", "check".
    steps          TEXT NOT NULL DEFAULT '',
    -- How many of the snapshots that a workflow took are kept on each guest.
    -- 0 keeps them all.
    keep_snapshots INTEGER NOT NULL DEFAULT 0,
    -- How a workflow protects a server before it changes anything:
    -- "snapshot", "backup" or "either". Empty without that step.
    protect        TEXT NOT NULL DEFAULT '',
    -- The storage in Proxmox that its backups go to.
    backup_storage TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO schedules_new (id, name, kind, enabled, days, minute, zone, checks, all_servers, servers, window_minutes, security_only, next_due, created_by, created_at, steps, keep_snapshots, protect, backup_storage)
    SELECT id, name, kind, enabled, days, minute, zone, checks, all_servers, servers, window_minutes, security_only, next_due, created_by, created_at, steps, keep_snapshots, protect, backup_storage
    FROM schedules ORDER BY id;
DROP TABLE schedules;
ALTER TABLE schedules_new RENAME TO schedules;

CREATE TABLE proxmox_connections_new (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    address         TEXT NOT NULL UNIQUE,
    token_id        TEXT NOT NULL,
    -- Encrypted with the key file, which is not part of the database.
    secret          BLOB NOT NULL,
    -- SHA-256 of the certificate the administrator confirmed. Empty if the
    -- certificate is one that the system trusts.
    fingerprint     TEXT NOT NULL,
    created_at      INTEGER NOT NULL,
    -- A second token that may change things. The first one stays read-only.
    action_token_id TEXT NOT NULL DEFAULT '',
    action_secret   BLOB,
    -- A third token, which may create guests.
    create_token_id TEXT NOT NULL DEFAULT '',
    create_secret   BLOB
) STRICT;
INSERT INTO proxmox_connections_new (id, address, token_id, secret, fingerprint, created_at, action_token_id, action_secret, create_token_id, create_secret)
    SELECT id, address, token_id, secret, fingerprint, created_at, action_token_id, action_secret, create_token_id, create_secret
    FROM proxmox_connections ORDER BY id;
DROP TABLE proxmox_connections;
ALTER TABLE proxmox_connections_new RENAME TO proxmox_connections;

-- SQLite now remembers the highest number that each table holds. A number
-- that was removed before this update and that the history still names must
-- stay unused too, so the counters start after the highest number found
-- anywhere.
DELETE FROM sqlite_sequence WHERE name IN ('linux_hosts', 'schedules', 'proxmox_connections');
INSERT INTO sqlite_sequence (name, seq) SELECT 'linux_hosts', max(n) FROM (
    SELECT max(id) AS n FROM linux_hosts
    UNION ALL SELECT max(host_id) FROM linux_jobs
    UNION ALL SELECT max(host_id) FROM linux_patch_steps
    UNION ALL SELECT max(host_id) FROM linux_app_sets
    UNION ALL SELECT max(host_id) FROM create_runs
    UNION ALL SELECT max(owner) FROM usage_series WHERE kind = 'linux'
    UNION ALL SELECT max(chosen.value) FROM schedules, json_each(schedules.servers) AS chosen WHERE json_valid(schedules.servers) AND chosen.type = 'integer'
    UNION ALL SELECT 0);
INSERT INTO sqlite_sequence (name, seq) SELECT 'schedules', max(n) FROM (
    SELECT max(id) AS n FROM schedules
    UNION ALL SELECT max(schedule_id) FROM schedule_runs
    UNION ALL SELECT 0);
INSERT INTO sqlite_sequence (name, seq) SELECT 'proxmox_connections', max(n) FROM (
    SELECT max(id) AS n FROM proxmox_connections
    UNION ALL SELECT max(connection_id) FROM jobs
    UNION ALL SELECT max(connection_id) FROM create_runs
    UNION ALL SELECT max(owner) FROM usage_series WHERE kind <> 'linux'
    UNION ALL SELECT 0);

-- A schedule may still name a server that was removed before this update.
-- From now on removing a server takes it out of its schedules. Here the
-- same is done for the ones removed earlier, and the audit log says so.
INSERT INTO audit_log (at, user, action, target, result)
    SELECT CAST(strftime('%s', 'now') AS INTEGER), 'IBRAMENU', 'change schedule', name,
           'ok: this update took out the servers that were removed from IBRAMENU earlier'
    FROM schedules
    WHERE all_servers = 0 AND json_valid(servers) AND EXISTS (
        SELECT 1 FROM json_each(schedules.servers) AS chosen WHERE chosen.value NOT IN (SELECT id FROM linux_hosts))
    ORDER BY id;
-- A schedule that is left with no server at all is turned off, because it
-- would run and do nothing. A check of Proxmox alone never needed one.
INSERT INTO audit_log (at, user, action, target, result)
    SELECT CAST(strftime('%s', 'now') AS INTEGER), 'IBRAMENU', 'turn off schedule', name,
           'ok: none of the servers chosen for it are left in IBRAMENU'
    FROM schedules
    WHERE all_servers = 0 AND enabled = 1 AND json_valid(servers) AND NOT (kind = 'check' AND checks = 'proxmox')
      AND json_array_length(servers) > 0
      AND NOT EXISTS (SELECT 1 FROM json_each(schedules.servers) AS chosen WHERE chosen.value IN (SELECT id FROM linux_hosts))
    ORDER BY id;
UPDATE schedules SET enabled = 0, next_due = 0
    WHERE all_servers = 0 AND enabled = 1 AND json_valid(servers) AND NOT (kind = 'check' AND checks = 'proxmox')
      AND json_array_length(servers) > 0
      AND NOT EXISTS (SELECT 1 FROM json_each(schedules.servers) AS chosen WHERE chosen.value IN (SELECT id FROM linux_hosts));
UPDATE schedules SET servers = (
        SELECT json_group_array(value) FROM (
            SELECT chosen.value AS value FROM json_each(schedules.servers) AS chosen
            WHERE chosen.value IN (SELECT id FROM linux_hosts) ORDER BY chosen.key))
    WHERE all_servers = 0 AND json_valid(servers) AND EXISTS (
        SELECT 1 FROM json_each(schedules.servers) AS chosen WHERE chosen.value NOT IN (SELECT id FROM linux_hosts));
