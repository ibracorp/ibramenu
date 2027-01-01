package store

import (
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"
)

// underWay fills a database with one of everything that can be under way
// when IBRAMENU stops, at the time then.
func underWay(t *testing.T, then time.Time) *sql.DB {
	t.Helper()
	db, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	at := then.Unix()
	for _, statement := range []string{
		`INSERT INTO schedule_runs (id, schedule_id, schedule_name, kind, started_by, due_at, started_at, state, report) VALUES
			(1, 1, 'Safe update night', 'workflow', 'schedule', ?1, ?1, 'running', '{"systems":[]}'),
			(2, 2, 'Nightly check', 'check', 'schedule', ?1, ?1, 'ok', '')`,
		`INSERT INTO linux_patch_runs (id, user, state, started_at) VALUES (1, 'schedule: Safe update night', 'running', ?1), (2, 'ada', 'ok', ?1)`,
		`INSERT INTO linux_patch_steps (run_id, position, host_id, host_name, packages, state) VALUES
			(1, 1, 1, 'web', '[]', 'ok'), (1, 2, 2, 'media', '[]', 'installing'), (1, 3, 3, 'dns', '[]', 'waiting'), (2, 1, 1, 'web', '[]', 'ok')`,
		`INSERT INTO linux_app_sets (id, host_id, host_name, user, state, started_at) VALUES (1, 2, 'media', 'ada', 'running', ?1)`,
		`INSERT INTO linux_app_set_items (set_id, position, app, name, recipe, state) VALUES
			(1, 1, 'radarr', 'Radarr', '{}', 'installing'), (1, 2, 'sonarr', 'Sonarr', '{}', 'waiting')`,
		`INSERT INTO create_runs (id, connection_id, address, user, kind, node, guest_id, name, mark, spec, state, started_at) VALUES
			(1, 1, 'pve.example', 'ada', 'vm', 'pve', 120, 'docker-host', 'mark', '{}', 'running', ?1)`,
		`INSERT INTO create_steps (run_id, position, name, state) VALUES (1, 1, 'create', 'ok'), (1, 2, 'start', 'running'), (1, 3, 'setup', 'waiting')`,
		`INSERT INTO linux_jobs (id, host_id, host_name, user, action, request, token, state, started_at) VALUES
			(1, 2, 'media', 'ada', 'install-updates', '{}', 'a', 'running', ?1), (2, 1, 'web', 'ada', 'restart-service', '{}', 'b', 'queued', ?1),
			(3, 1, 'web', 'ada', 'refresh-lists', '{}', 'c', 'ok', ?1)`,
		`INSERT INTO jobs (id, connection_id, address, user, action, guest_id, guest_name, guest_kind, node, state, started_at) VALUES
			(1, 1, 'pve.example', 'ada', 'backup', 100, 'web', 'vm', 'pve', 'running', ?1)`,
		`INSERT INTO audit_log (at, user, action, target, result) VALUES (?1, 'ada', 'sign in', 'ada', 'ok')`,
	} {
		if _, err := db.Exec(statement, at); err != nil {
			t.Fatalf("%v\n%s", err, statement)
		}
	}
	return db
}

var states = `SELECT 'schedule run ' || id || ' ' || state FROM schedule_runs
	UNION ALL SELECT 'patch run ' || id || ' ' || state FROM linux_patch_runs
	UNION ALL SELECT 'patch step ' || host_name || ' ' || state FROM linux_patch_steps WHERE run_id = 1
	UNION ALL SELECT 'app set ' || id || ' ' || state FROM linux_app_sets
	UNION ALL SELECT 'app ' || name || ' ' || state FROM linux_app_set_items
	UNION ALL SELECT 'create run ' || id || ' ' || state FROM create_runs
	UNION ALL SELECT 'create step ' || name || ' ' || state FROM create_steps
	UNION ALL SELECT 'server job ' || id || ' ' || state FROM linux_jobs
	UNION ALL SELECT 'Proxmox job ' || id || ' ' || state FROM jobs`

var before = []string{
	"schedule run 1 running", "schedule run 2 ok", "patch run 1 running", "patch run 2 ok",
	"patch step web ok", "patch step media installing", "patch step dns waiting",
	"app set 1 running", "app Radarr installing", "app Sonarr waiting",
	"create run 1 running", "create step create ok", "create step start running", "create step setup waiting",
	"server job 1 running", "server job 2 queued", "server job 3 ok", "Proxmox job 1 running",
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.HasPrefix(what, "states") {
		// The order of a UNION ALL is SQLite's own.
		got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

func TestAShortStopEndsNothing(t *testing.T) {
	then := time.Unix(1_800_000_000, 0)
	db := underWay(t, then)
	if err := MarkAlive(t.Context(), db, then); err != nil {
		t.Fatal(err)
	}
	now := then.Add(59 * time.Minute)
	got, err := AtStart(t.Context(), db, now, false, "")
	if err != nil || len(got.Ended) != 0 {
		t.Fatalf("AtStart = %+v, %v", got, err)
	}
	same(t, "states", texts(t, db, states), before)
	if last, err := LastInterruption(t.Context(), db, now); err != nil || last != nil {
		t.Errorf("LastInterruption = %+v, %v, want none", last, err)
	}
	if at, ok, _ := Alive(t.Context(), db); !ok || !at.Equal(now) {
		t.Errorf("Alive = %v, %v, want %v", at, ok, now)
	}
}

// A database from before this was added says nothing about when IBRAMENU
// last ran. The update to this version is a short stop.
func TestAnUpdateFromAnOlderVersionEndsNothing(t *testing.T) {
	then := time.Unix(1_800_000_000, 0)
	db := underWay(t, then)
	if got, err := AtStart(t.Context(), db, then.Add(72*time.Hour), false, ""); err != nil || len(got.Ended) != 0 {
		t.Fatalf("AtStart = %+v, %v", got, err)
	}
	same(t, "states", texts(t, db, states), before)
}

func TestWhatWasUnderWayEndsAfterALongTimeOff(t *testing.T) {
	then := time.Unix(1_800_000_000, 0)
	db := underWay(t, then)
	if err := MarkAlive(t.Context(), db, then); err != nil {
		t.Fatal(err)
	}
	now := then.Add(3*24*time.Hour + 11*time.Hour + 20*time.Second)
	got, err := AtStart(t.Context(), db, now, false, "")
	if err != nil {
		t.Fatal(err)
	}
	ended := []string{"the workflow Safe update night", "a patch run (started by schedule: Safe update night)", "installing apps on media", "creating docker-host"}
	same(t, "ended", got.Ended, ended)
	same(t, "states", texts(t, db, states), []string{
		"schedule run 1 failed", "schedule run 2 ok", "patch run 1 stopped", "patch run 2 ok",
		"patch step web ok", "patch step media failed", "patch step dns skipped",
		"app set 1 stopped", "app Radarr failed", "app Sonarr skipped",
		"create run 1 failed", "create step create ok", "create step start unknown", "create step setup waiting",
		// A single change is only followed to its answer, which changes nothing.
		"server job 1 running", "server job 2 queued", "server job 3 ok", "Proxmox job 1 running",
	})
	same(t, "what the run says", texts(t, db, "SELECT detail || ' ' || finished_at || ' ' || report FROM schedule_runs WHERE id = 1"), []string{
		"Ended, because IBRAMENU was off for 3 days and 11 hours. It wasn't picked up again, so nothing more was done. " +
			"1800298820 " + `{"systems":[]}`})
	same(t, "audit log", texts(t, db, "SELECT user || '|' || action || '|' || target || '|' || result FROM audit_log WHERE id > 1 ORDER BY id"), []string{
		"IBRAMENU|end after being off|the workflow Safe update night|ok: IBRAMENU was off for 3 days and 11 hours",
		"IBRAMENU|end after being off|a patch run (started by schedule: Safe update night)|ok: IBRAMENU was off for 3 days and 11 hours",
		"IBRAMENU|end after being off|installing apps on media|ok: IBRAMENU was off for 3 days and 11 hours",
		"IBRAMENU|end after being off|creating docker-host|ok: IBRAMENU was off for 3 days and 11 hours",
	})

	// Home says so for three days, and the next start changes nothing more.
	last, err := LastInterruption(t.Context(), db, now.Add(time.Hour))
	if err != nil || last == nil || last.Restored || last.From != then.Unix() || last.At != now.Unix() || !slices.Equal(last.Ended, ended) {
		t.Errorf("LastInterruption = %+v, %v", last, err)
	}
	if again, err := AtStart(t.Context(), db, now.Add(2*time.Hour), false, ""); err != nil || len(again.Ended) != 0 {
		t.Errorf("the next start = %+v, %v", again, err)
	}
	if last, _ := LastInterruption(t.Context(), db, now.Add(2*time.Hour)); last == nil {
		t.Error("a later start that ended nothing took the line off Home")
	}
	if last, _ := LastInterruption(t.Context(), db, now.Add(73*time.Hour)); last != nil {
		t.Errorf("after three days Home still says %+v", last)
	}
}

func TestEverythingUnderWayEndsAfterARestore(t *testing.T) {
	then := time.Unix(1_800_000_000, 0)
	db := underWay(t, then)
	if err := MarkAlive(t.Context(), db, then); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO alerts (id, at, kind, level, title) VALUES (1, 1, 'patch', 'attention', 'A patch run failed')`,
		`INSERT INTO alert_deliveries (alert_id, channel_id, channel_name, state) VALUES (1, 1, 'phone', 'pending'), (1, 1, 'phone', 'sent')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%v\n%s", err, statement)
		}
	}
	// The backup is restored five minutes after it was made: the time
	// doesn't matter, only that the data is from a backup.
	now := then.Add(5 * time.Minute)
	got, err := AtStart(t.Context(), db, now, true, "ada")
	if err != nil {
		t.Fatal(err)
	}
	same(t, "ended", got.Ended, []string{"the workflow Safe update night", "a patch run (started by schedule: Safe update night)", "installing apps on media", "creating docker-host",
		"a change on media", "a change on web", "an action on web in Proxmox"})
	same(t, "states", texts(t, db, states), []string{
		"schedule run 1 failed", "schedule run 2 ok", "patch run 1 stopped", "patch run 2 ok",
		"patch step web ok", "patch step media failed", "patch step dns skipped",
		"app set 1 stopped", "app Radarr failed", "app Sonarr skipped",
		"create run 1 failed", "create step create ok", "create step start unknown", "create step setup waiting",
		"server job 1 unknown", "server job 2 failed", "server job 3 ok", "Proxmox job 1 unknown",
	})
	same(t, "alerts", texts(t, db, "SELECT state FROM alert_deliveries ORDER BY id"), []string{"failed", "sent"})
	lines := texts(t, db, "SELECT user || '|' || action || '|' || target || '|' || result FROM audit_log WHERE id > 1 ORDER BY id")
	if len(lines) != 8 || !strings.HasPrefix(lines[0], "IBRAMENU|end after a restore|the workflow Safe update night|ok: a backup of IBRAMENU was restored") {
		t.Errorf("audit log = %q", lines)
	}
	if want := "ada|restore a backup|IBRAMENU|ok: everything here is from the backup, which was made around 15 January 2027, 08:00 UTC. What changed after it isn't in it"; lines[len(lines)-1] != want {
		t.Errorf("the line about the restore:\n got  %s\n want %s", lines[len(lines)-1], want)
	}
	if last, err := LastInterruption(t.Context(), db, now); err != nil || last == nil || !last.Restored {
		t.Errorf("LastInterruption = %+v, %v", last, err)
	}
}

func TestHowLongIBRAMENUWasOffInWords(t *testing.T) {
	for d, want := range map[time.Duration]string{
		61 * time.Minute:              "1 hour and 1 minute",
		2 * time.Hour:                 "2 hours",
		24 * time.Hour:                "1 day",
		49*time.Hour + 30*time.Minute: "2 days and 1 hour",
		90 * time.Minute:              "1 hour and 30 minutes",
	} {
		if got := off(d); got != want {
			t.Errorf("off(%v) = %q, want %q", d, got, want)
		}
	}
}
