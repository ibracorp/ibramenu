-- Two machines with one agent key, such as a guest and its clone or a
-- backup restored beside the original, are one server to IBRAMENU, and a
-- change would go to whichever calls first. Every running agent now sends a
-- mark that it makes up when it starts, so no two share one.

-- The marks that called with this server's key lately, newest last. JSON.
ALTER TABLE linux_hosts ADD COLUMN machine_marks TEXT NOT NULL DEFAULT '';
-- When a mark last came back after another one had called in between, which
-- one running agent can never do. 0 if that never happened. Unix time.
ALTER TABLE linux_hosts ADD COLUMN clash_at INTEGER NOT NULL DEFAULT 0;

-- Why the server's policy file can't be used, in the agent's own words.
-- Until now such a server showed every area as "off" with no reason.
ALTER TABLE linux_hosts ADD COLUMN policy_problem TEXT NOT NULL DEFAULT '';

-- A place that was told about everything is also told when an app stops
-- working, which is new. A place with a narrower choice keeps it.
UPDATE alert_channels SET events = events || ',app'
    WHERE length(events) - length(replace(events, ',', '')) = 10;
