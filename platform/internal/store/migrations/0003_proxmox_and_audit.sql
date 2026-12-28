CREATE TABLE proxmox_connections (
    id          INTEGER PRIMARY KEY,
    address     TEXT NOT NULL UNIQUE,
    token_id    TEXT NOT NULL,
    -- Encrypted with the key file, which is not part of the database.
    secret      BLOB NOT NULL,
    -- SHA-256 of the certificate the administrator confirmed. Empty if the
    -- certificate is one that the system trusts.
    fingerprint TEXT NOT NULL,
    created_at  INTEGER NOT NULL
) STRICT;

-- Who did what, to which system, and the result.
CREATE TABLE audit_log (
    id     INTEGER PRIMARY KEY,
    at     INTEGER NOT NULL,
    user   TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT NOT NULL,
    result TEXT NOT NULL
) STRICT;
