-- Where alerts are sent: a Discord channel or an email address.
CREATE TABLE alert_channels (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    -- "discord" or "email".
    kind       TEXT NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    -- What it is told about, separated by commas: "check", "patch", "linux",
    -- "proxmox", "backup".
    events     TEXT NOT NULL,
    -- What is not secret, as JSON. For email: the mail server, its port, how
    -- the connection is protected, the user name, the sender and the recipients.
    settings   TEXT NOT NULL DEFAULT '{}',
    -- Encrypted with the key file: the webhook address of a Discord channel,
    -- or the password of the mail server.
    secret     BLOB,
    created_by TEXT NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;

-- Every alert that was raised, newest last.
CREATE TABLE alerts (
    id    INTEGER PRIMARY KEY,
    -- Unix time.
    at    INTEGER NOT NULL,
    kind  TEXT NOT NULL,
    -- "problem", or "recovered" when the problem is over.
    level TEXT NOT NULL,
    title TEXT NOT NULL,
    -- The lines under the title, as a JSON list.
    lines TEXT NOT NULL DEFAULT '[]'
) STRICT;

-- One alert on its way to one channel.
CREATE TABLE alert_deliveries (
    id           INTEGER PRIMARY KEY,
    alert_id     INTEGER NOT NULL REFERENCES alerts (id) ON DELETE CASCADE,
    -- Not a reference: the history stays when a channel is removed.
    channel_id   INTEGER NOT NULL,
    channel_name TEXT NOT NULL,
    -- "pending", then "sent" or "failed".
    state        TEXT NOT NULL,
    attempts     INTEGER NOT NULL DEFAULT 0,
    -- Unix time of the next attempt while it is pending.
    next_try     INTEGER NOT NULL DEFAULT 0,
    -- Why the last attempt failed.
    detail       TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX alert_deliveries_by_state ON alert_deliveries (state);
CREATE INDEX alert_deliveries_by_alert ON alert_deliveries (alert_id);

-- What the watcher remembers between its looks: the problems it has sent an
-- alert about, so that each is sent once and its end is sent too, and how
-- far it has read each Proxmox server's finished tasks.
CREATE TABLE alert_states (
    key   TEXT PRIMARY KEY,
    -- Unix time: when the problem began, or the end of the newest task read.
    since INTEGER NOT NULL
) STRICT;
