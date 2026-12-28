-- An optional console password for a new virtual machine. It is kept
-- encrypted, and only until Proxmox has taken it or the run has ended.
ALTER TABLE create_runs ADD COLUMN console_password BLOB;
