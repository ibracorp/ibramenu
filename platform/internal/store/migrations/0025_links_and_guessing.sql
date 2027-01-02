-- Which Proxmox guest a Linux server is. A server and a guest look like the
-- same machine when they share a network hardware address, but the server's
-- agent reports its own addresses, so a match is only the server's word.
-- The first match is saved here, and from then on only the saved link is
-- acted on: a snapshot, a backup or a shutdown through Proxmox. A match
-- with another guest waits for an administrator, whose no is kept too.
CREATE TABLE linux_guest_links (
    host_id       INTEGER NOT NULL REFERENCES linux_hosts (id) ON DELETE CASCADE,
    connection_id INTEGER NOT NULL REFERENCES proxmox_connections (id) ON DELETE CASCADE,
    guest_id      INTEGER NOT NULL,
    -- The guest's name when this was saved, for when Proxmox no longer has it.
    guest_name    TEXT NOT NULL DEFAULT '',
    -- "linked", or "refused": an administrator said that they are not the
    -- same machine, and is not asked about the two again.
    state         TEXT NOT NULL,
    at            INTEGER NOT NULL,
    -- Who said so. "IBRAMENU" for a first match that it saved by itself.
    user          TEXT NOT NULL,
    PRIMARY KEY (host_id, connection_id, guest_id)
) STRICT;

-- A server is one guest, and a guest is one server.
CREATE UNIQUE INDEX linux_guest_links_by_host ON linux_guest_links (host_id) WHERE state = 'linked';
CREATE UNIQUE INDEX linux_guest_links_by_guest ON linux_guest_links (connection_id, guest_id) WHERE state = 'linked';

-- The containers that ran on a server before a patch run installed its
-- updates, as JSON, so that the check afterwards can ask for them again.
-- Empty if the server has no Docker or does not let IBRAMENU see it.
ALTER TABLE linux_patch_steps ADD COLUMN containers_before TEXT NOT NULL DEFAULT '';

-- The networks that each account has signed in from, newest kept. While
-- someone is guessing an account's password from many addresses, tries from
-- a network that is not listed here are held back, and the account's owner
-- at home is not.
CREATE TABLE sign_in_places (
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- An IPv4 address, or the /64 of an IPv6 address.
    network TEXT NOT NULL,
    at      INTEGER NOT NULL,
    PRIMARY KEY (user_id, network)
) STRICT;

-- A place that was told about everything is also told about password
-- guessing, which is new. A place with a narrower choice keeps it.
UPDATE alert_channels SET events = events || ',signin'
    WHERE length(events) - length(replace(events, ',', '')) = 9;
