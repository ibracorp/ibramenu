package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"
)

// OffLimit is how long IBRAMENU may have been off before it no longer goes
// on with what it was doing. It is the same hour after which a workflow is
// not started late: a person chose a time for changes to their servers, and
// "whenever IBRAMENU next starts" is not that time.
const OffLimit = time.Hour

const (
	aliveName        = "alive_at"
	interruptionName = "last_interruption"
	// interruptionShown is how long Home mentions the last interruption.
	interruptionShown = 3 * 24 * time.Hour
)

// Alive returns when IBRAMENU last noted that it was running. ok is false
// if it never did: a new install, or a database from before 3.0.0-preview.3.
func Alive(ctx context.Context, db *sql.DB) (at time.Time, ok bool, err error) {
	var text string
	err = db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name = ?", aliveName).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	seconds, err := strconv.ParseInt(text, 10, 64)
	if err != nil || seconds <= 0 {
		return time.Time{}, false, nil
	}
	return time.Unix(seconds, 0), true, nil
}

// MarkAlive notes that IBRAMENU is running now.
func MarkAlive(ctx context.Context, db *sql.DB, now time.Time) error {
	_, err := db.ExecContext(ctx, "INSERT INTO settings (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value",
		aliveName, strconv.FormatInt(now.Unix(), 10))
	return err
}

// KeepAlive notes once a minute that IBRAMENU is running, until ctx ends,
// and once more when it stops. The next start reads from it how long
// IBRAMENU was off. A machine that is rolled back to a snapshot brings an
// old note with it, which is what tells that start apart from a restart.
func KeepAlive(ctx context.Context, db *sql.DB) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := MarkAlive(last, db, time.Now()); err != nil {
				slog.Warn("could not note when IBRAMENU stopped", "error", err)
			}
			return
		case <-ticker.C:
			if err := MarkAlive(ctx, db, time.Now()); err != nil && ctx.Err() == nil {
				slog.Warn("could not note that IBRAMENU is running", "error", err)
			}
		}
	}
}

// Interruption is what IBRAMENU ended at a start instead of going on with
// it: after it was off for longer than OffLimit, or after a backup of
// itself was restored.
type Interruption struct {
	// At is the Unix time of the start that ended things.
	At int64 `json:"at"`
	// From is the Unix time at which IBRAMENU was last running before, or
	// for a restore the time of the backup's last note. 0: not known.
	From int64 `json:"from,omitempty"`
	// Restored is true after a restore of a backup.
	Restored bool `json:"restored,omitempty"`
	// Ended names what was ended, such as "the workflow Safe update night".
	Ended []string `json:"ended"`
}

// off says how long IBRAMENU was off, in words.
func off(d time.Duration) string {
	plural := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return fmt.Sprintf("%d %ss", n, unit)
	}
	d = d.Round(time.Minute)
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0 && hours > 0:
		return plural(days, "day") + " and " + plural(hours, "hour")
	case days > 0:
		return plural(days, "day")
	case hours > 0 && minutes > 0:
		return plural(hours, "hour") + " and " + plural(minutes, "minute")
	case hours > 0:
		return plural(hours, "hour")
	}
	return plural(minutes, "minute")
}

// EndInterrupted ends what was still under way in the database when
// IBRAMENU starts, and that must not simply go on: since is when IBRAMENU
// was last running.
//
// After a long time off, it ends what would change servers by itself:
// scheduled runs, patch runs, app installs of several apps and runs that
// create a guest. A single change that only waits for a server's or
// Proxmox's answer is left: following it to its end changes nothing.
//
// After a restore (restored is true) it ends those too, whatever the time,
// and also every single change and every alert that was waiting to be
// sent: the database says they were under way when the backup was made,
// and that is long over.
//
// Nothing is asked of any server. Each thing that is ended gets a line in
// the audit log. It must run before anything that picks work up.
func EndInterrupted(ctx context.Context, db *sql.DB, now, since time.Time, restored bool) (Interruption, error) {
	result := Interruption{At: now.Unix(), Restored: restored, Ended: []string{}}
	if !since.IsZero() {
		result.From = since.Unix()
	}
	why := "a backup of IBRAMENU was restored, and this was still under way when the backup was made"
	action := "end after a restore"
	if !restored {
		why = "IBRAMENU was off for " + off(now.Sub(since))
		action = "end after being off"
	}
	ended := "Ended, because " + why + ". It wasn't picked up again, so nothing more was done."
	unknown := "It isn't known how this went, because " + why + ". Check on the server."
	at := now.Unix()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// names runs a query that returns what to call each thing.
	names := func(query string, args ...any) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			result.Ended = append(result.Ended, name)
		}
		return rows.Err()
	}
	exec := func(query string, args ...any) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	}
	steps := []func() error{
		// Scheduled runs keep the report they had so far.
		func() error {
			return names(`SELECT CASE kind WHEN 'check' THEN 'the scheduled check ' WHEN 'patch' THEN 'the patch window ' ELSE 'the workflow ' END || schedule_name
				FROM schedule_runs WHERE state = 'running' ORDER BY id`)
		},
		func() error {
			return exec("UPDATE schedule_runs SET state = 'failed', detail = ?, finished_at = ? WHERE state = 'running'", ended, at)
		},
		// Patch runs: the servers that were not begun are left alone.
		func() error {
			return names("SELECT 'a patch run (started by ' || user || ')' FROM linux_patch_runs WHERE state IN ('running', 'stopping') ORDER BY id")
		},
		func() error {
			return exec(`UPDATE linux_patch_steps SET state = 'skipped', detail = ?, finished_at = ?
				WHERE state = 'waiting' AND run_id IN (SELECT id FROM linux_patch_runs WHERE state IN ('running', 'stopping'))`,
				"Not touched, because "+why+".", at)
		},
		func() error {
			return exec(`UPDATE linux_patch_steps SET state = 'failed', detail = ?, finished_at = ?
				WHERE state IN ('installing', 'checking') AND run_id IN (SELECT id FROM linux_patch_runs WHERE state IN ('running', 'stopping'))`, unknown, at)
		},
		func() error {
			return exec("UPDATE linux_patch_runs SET state = 'stopped', detail = ?, finished_at = ? WHERE state IN ('running', 'stopping')", ended, at)
		},
		// Several apps in one go.
		func() error {
			return names("SELECT 'installing apps on ' || host_name FROM linux_app_sets WHERE state IN ('running', 'stopping') ORDER BY id")
		},
		func() error {
			return exec(`UPDATE linux_app_set_items SET state = 'skipped', detail = ?, finished_at = ?
				WHERE state = 'waiting' AND set_id IN (SELECT id FROM linux_app_sets WHERE state IN ('running', 'stopping'))`,
				"Not installed, because "+why+".", at)
		},
		func() error {
			return exec(`UPDATE linux_app_set_items SET state = 'failed', detail = ?, finished_at = ?
				WHERE state = 'installing' AND set_id IN (SELECT id FROM linux_app_sets WHERE state IN ('running', 'stopping'))`,
				"It isn't known whether this app was installed, because "+why+". Look at the Apps page.", at)
		},
		func() error {
			return exec("UPDATE linux_app_sets SET state = 'stopped', detail = ?, finished_at = ? WHERE state IN ('running', 'stopping')", ended, at)
		},
		// Runs that create or remove a guest stop and wait for a person,
		// as they do when a step fails.
		func() error {
			return names("SELECT 'creating ' || name FROM create_runs WHERE state IN ('running', 'removing') ORDER BY id")
		},
		func() error {
			return exec(`UPDATE create_steps SET state = 'unknown', detail = ?, finished_at = ?
				WHERE state IN ('starting', 'running') AND run_id IN (SELECT id FROM create_runs WHERE state IN ('running', 'removing'))`,
				"It isn't known how this step went, because "+why+". Retry the step: IBRAMENU checks what already exists first.", at)
		},
		func() error {
			return exec("UPDATE create_runs SET state = 'failed', finished_at = ? WHERE state IN ('running', 'removing')", at)
		},
	}
	if restored {
		steps = append(steps,
			func() error {
				return names(`SELECT 'a change on ' || host_name FROM linux_jobs WHERE state IN ('queued', 'running') ORDER BY id`)
			},
			func() error {
				return exec("UPDATE linux_jobs SET state = 'failed', detail = ?, finished_at = ? WHERE state = 'queued'",
					"Not done, because "+why+".", at)
			},
			func() error {
				return exec("UPDATE linux_jobs SET state = 'unknown', detail = ?, finished_at = ? WHERE state = 'running'", unknown, at)
			},
			func() error {
				return names(`SELECT 'an action on ' || guest_name || ' in Proxmox' FROM jobs WHERE state IN ('starting', 'running') ORDER BY id`)
			},
			func() error {
				return exec("UPDATE jobs SET state = 'unknown', detail = ?, finished_at = ? WHERE state IN ('starting', 'running')",
					"It isn't known how this went, because "+why+". Check in Proxmox.", at)
			},
			// An alert from the time of the backup would only confuse now.
			func() error {
				return exec("UPDATE alert_deliveries SET state = 'failed', detail = ? WHERE state = 'pending'",
					"Not sent, because a backup of IBRAMENU was restored and this alert was waiting when the backup was made.")
			},
		)
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return result, err
		}
	}
	for _, name := range result.Ended {
		if err := exec("INSERT INTO audit_log (at, user, action, target, result) VALUES (?, 'IBRAMENU', ?, ?, ?)", at, action, name, "ok: "+why); err != nil {
			return result, err
		}
	}
	if len(result.Ended) > 0 || restored {
		text, err := json.Marshal(result)
		if err != nil {
			return result, err
		}
		if err := exec("INSERT INTO settings (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value", interruptionName, string(text)); err != nil {
			return result, err
		}
	}
	return result, tx.Commit()
}

// LastInterruption returns what the last start ended, for Home, while it
// is recent and something was ended. Otherwise nil.
func LastInterruption(ctx context.Context, db *sql.DB, now time.Time) (*Interruption, error) {
	var text string
	err := db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name = ?", interruptionName).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var last Interruption
	if json.Unmarshal([]byte(text), &last) != nil || len(last.Ended) == 0 || now.Sub(time.Unix(last.At, 0)) > interruptionShown {
		return nil, nil
	}
	return &last, nil
}

// AtStart is called once at every start of the server, before anything
// picks work up. It ends what must not go on (see EndInterrupted) if a
// backup was restored or IBRAMENU was off for longer than OffLimit, and
// then notes that IBRAMENU is running. by is who restored the backup, if
// that is known.
//
// A database without a note of when IBRAMENU last ran, as every database
// from before this was added, is taken as a short stop.
func AtStart(ctx context.Context, db *sql.DB, now time.Time, restored bool, by string) (Interruption, error) {
	since, known, err := Alive(ctx, db)
	if err != nil {
		return Interruption{}, err
	}
	var result Interruption
	switch {
	case restored:
		if result, err = EndInterrupted(ctx, db, now, since, true); err != nil {
			return result, err
		}
		if by == "" {
			by = "IBRAMENU"
		}
		made := "."
		if known {
			made = ", which was made around " + since.UTC().Format("2 January 2006, 15:04 UTC") + "."
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO audit_log (at, user, action, target, result) VALUES (?, ?, 'restore a backup', 'IBRAMENU', ?)",
			now.Unix(), by, "ok: everything here is from the backup"+made+" What changed after it isn't in it"); err != nil {
			return result, err
		}
	case known && now.Sub(since) > OffLimit:
		if result, err = EndInterrupted(ctx, db, now, since, false); err != nil {
			return result, err
		}
	}
	return result, MarkAlive(ctx, db, now)
}
