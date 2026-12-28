-- Linux servers that run the IBRAMENU agent.
CREATE TABLE linux_hosts (
    id            INTEGER PRIMARY KEY,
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
    facts_problem TEXT NOT NULL DEFAULT ''
) STRICT;

-- Single-use codes for adding a server. Only the hash of a code is kept.
CREATE TABLE linux_host_codes (
    hash       BLOB PRIMARY KEY,
    expires_at INTEGER NOT NULL,
    created_by TEXT NOT NULL
) STRICT;
