-- A workflow can protect a server with a backup in Proxmox instead of a
-- snapshot, for guests whose storage cannot take snapshots.

-- How a workflow protects a server before it changes anything: "snapshot",
-- "backup", or "either" (a snapshot where Proxmox can take one, otherwise a
-- backup). Empty for a workflow without that step and for other schedules.
ALTER TABLE schedules ADD COLUMN protect TEXT NOT NULL DEFAULT '';
UPDATE schedules SET protect = 'snapshot' WHERE kind = 'workflow' AND (',' || steps || ',') LIKE '%,snapshot,%';
-- The storage in Proxmox that its backups go to.
ALTER TABLE schedules ADD COLUMN backup_storage TEXT NOT NULL DEFAULT '';
