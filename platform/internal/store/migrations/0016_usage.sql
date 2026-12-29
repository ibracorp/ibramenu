-- A week of usage, for the graphs. One line per thing that is measured: a
-- Proxmox node, a guest, a storage, or a Linux server.
CREATE TABLE usage_series (
    id    INTEGER PRIMARY KEY,
    -- "node", "guest", "storage" or "linux".
    kind  TEXT NOT NULL,
    -- The Proxmox connection, or the Linux server for "linux".
    owner INTEGER NOT NULL,
    -- The node's name, the guest's number, or the storage as "name/node".
    -- Empty for a Linux server.
    ref   TEXT NOT NULL,
    -- What it was called when it was last measured.
    name  TEXT NOT NULL,
    UNIQUE (kind, owner, ref)
) STRICT;

-- One measurement every five minutes. Each value is in thousandths, and NULL
-- when it is unknown or doesn't apply. Rows older than a week are deleted.
CREATE TABLE usage_samples (
    series INTEGER NOT NULL REFERENCES usage_series (id) ON DELETE CASCADE,
    -- Unix time, a multiple of five minutes.
    at     INTEGER NOT NULL,
    -- The part of the processors in use. For a Linux server: the load
    -- average divided by its number of processors, which can be over 1000.
    cpu    INTEGER,
    memory INTEGER,
    -- The part of the storage or of the root file system that is full.
    disk   INTEGER,
    PRIMARY KEY (series, at)
) STRICT, WITHOUT ROWID;
