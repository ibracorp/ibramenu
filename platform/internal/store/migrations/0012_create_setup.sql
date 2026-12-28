-- Setting up a guest that a run created: what was asked for (JSON), the
-- private half of the temporary SSH key (encrypted, and gone when the run
-- ends), where the guest was found on the network, and the key it showed.
ALTER TABLE create_runs ADD COLUMN setup TEXT NOT NULL DEFAULT '';
ALTER TABLE create_runs ADD COLUMN setup_key BLOB;
ALTER TABLE create_runs ADD COLUMN host_address TEXT NOT NULL DEFAULT '';
ALTER TABLE create_runs ADD COLUMN host_key TEXT NOT NULL DEFAULT '';
