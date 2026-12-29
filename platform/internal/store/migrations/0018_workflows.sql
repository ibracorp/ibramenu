-- A workflow is a third kind of schedule: it chains steps on each of its
-- Linux servers, such as snapshot, then updates, then a check, and writes
-- one report. Like a patch, it is off until a person turns it on.

-- The steps of a workflow in the order they run, separated by commas:
-- "snapshot", "patch", "check".
ALTER TABLE schedules ADD COLUMN steps TEXT NOT NULL DEFAULT '';
-- How many of the snapshots that a workflow took are kept on each guest.
-- 0 keeps them all.
ALTER TABLE schedules ADD COLUMN keep_snapshots INTEGER NOT NULL DEFAULT 0;

-- How far a workflow's run has come, as JSON, so that a restart of IBRAMENU
-- goes on where it was and does nothing twice.
ALTER TABLE schedule_runs ADD COLUMN progress TEXT NOT NULL DEFAULT '';
