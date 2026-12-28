-- What a Linux server's agent says about its last update of itself, if that
-- went wrong and was undone.
ALTER TABLE linux_hosts ADD COLUMN agent_note TEXT NOT NULL DEFAULT '';
