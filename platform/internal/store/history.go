package store

import (
	"context"
	"database/sql"
	"log/slog"
	"time"
)

// Keep says how long IBRAMENU keeps what it has done. Zero keeps it forever.
type Keep struct {
	// History is for the finished jobs on Proxmox and Linux servers with
	// what they printed, patch runs and create runs.
	History time.Duration
	// Audit is for the audit log: who did what.
	Audit time.Duration
}

// Trim deletes the history that is older than keep allows, and returns how
// many entries went. It leaves alone whatever still runs, a create run that
// waits for the person's decision, and what a newer entry still points to.
func Trim(ctx context.Context, db *sql.DB, keep Keep, now time.Time) (int64, error) {
	var statements []string
	var before []int64
	if keep.History > 0 {
		cutoff := now.Add(-keep.History).Unix()
		for _, statement := range []string{
			"DELETE FROM jobs WHERE finished_at > 0 AND finished_at < ?",
			// The steps of a run go with it. A scheduled run that is still
			// listed shows its patch run, so that one stays.
			`DELETE FROM linux_patch_runs WHERE finished_at > 0 AND finished_at < ?
				AND id NOT IN (SELECT patch_run_id FROM schedule_runs)`,
			// After the patch runs: a step of a run that stays shows its job.
			`DELETE FROM linux_jobs WHERE finished_at > 0 AND finished_at < ?
				AND id NOT IN (SELECT job_id FROM linux_patch_steps)`,
			// A run that failed or paused holds a guest that someone still
			// has to keep or remove.
			"DELETE FROM create_runs WHERE state IN ('ok', 'kept', 'removed') AND finished_at > 0 AND finished_at < ?",
		} {
			statements, before = append(statements, statement), append(before, cutoff)
		}
	}
	if keep.Audit > 0 {
		statements, before = append(statements, "DELETE FROM audit_log WHERE at < ?"), append(before, now.Add(-keep.Audit).Unix())
	}
	var removed int64
	for i, statement := range statements {
		result, err := db.ExecContext(ctx, statement, before[i])
		if err != nil {
			return removed, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}

// KeepTrimmed deletes old history now and once a day, until ctx ends.
func KeepTrimmed(ctx context.Context, db *sql.DB, keep Keep) {
	if keep.History <= 0 && keep.Audit <= 0 {
		return
	}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		if removed, err := Trim(ctx, db, keep, time.Now()); err != nil && ctx.Err() == nil {
			slog.Warn("could not clear old history", "error", err)
		} else if removed > 0 {
			slog.Info("cleared old history", "entries", removed)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
