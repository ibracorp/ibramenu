package store

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestDataIsKeptAndPrivate(t *testing.T) {
	// A space and a # in the folder name must not confuse SQLite.
	dir := filepath.Join(t.TempDir(), "my data #1")
	db, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO settings (name, value) VALUES ('a', 'b')"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ibramenu.db", "ibramenu.db-wal"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has permissions %o, want 600", name, info.Mode().Perm())
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow("SELECT value FROM settings WHERE name = 'a'").Scan(&value); err != nil || value != "b" {
		t.Errorf("after reopening: value %q, error %v", value, err)
	}
}

func TestFailedMigrationChangesNothing(t *testing.T) {
	dir := t.TempDir()
	first := &fstest.MapFile{Data: []byte("CREATE TABLE one (id INTEGER);")}
	broken := fstest.MapFS{
		"0001.sql": first,
		"0002.sql": {Data: []byte("CREATE TABLE two (id INTEGER); this is not SQL;")},
	}
	if _, err := open(t.Context(), dir, broken); err == nil || !strings.Contains(err.Error(), "0002.sql") {
		t.Fatalf("error = %v, want one that names 0002.sql", err)
	}

	// The corrected version continues where the last good step ended.
	fixed := fstest.MapFS{"0001.sql": first, "0002.sql": {Data: []byte("CREATE TABLE two (id INTEGER);")}}
	db, err := open(t.Context(), dir, fixed)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Errorf("error = %v, want one about a newer version", err)
	}
}

// Whoever had an account before roles existed set IBRAMENU up, and keeps
// full access.
func TestExistingAccountsBecomeAdministrators(t *testing.T) {
	all, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, name := range names {
		if name == "0019_roles.sql" {
			break
		}
		data, err := fs.ReadFile(all, name)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = &fstest.MapFile{Data: data}
	}
	if len(before) == len(names) {
		t.Fatal("the roles migration is missing")
	}
	dir := t.TempDir()
	db, err := open(t.Context(), dir, before)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users (name, password_hash, created_at) VALUES ('Ada', 'x', 1)"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var role string
	if err := db.QueryRow("SELECT role FROM users WHERE name = 'Ada'").Scan(&role); err != nil || role != "admin" {
		t.Errorf("role = %q, %v; want admin", role, err)
	}
	if _, err := db.Exec("UPDATE users SET role = 'root'"); err == nil {
		t.Error("the database took a role that doesn't exist")
	}
}

// Whoever had an account before the tour existed already knows their way, so
// it doesn't open for them. It opens for every account made after that.
func TestTheTourIsForNewAccounts(t *testing.T) {
	all, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(all, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, name := range names {
		if name == "0020_tour.sql" {
			break
		}
		data, err := fs.ReadFile(all, name)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = &fstest.MapFile{Data: data}
	}
	if len(before) == len(names) {
		t.Fatal("the tour migration is missing")
	}
	dir := t.TempDir()
	db, err := open(t.Context(), dir, before)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users (name, password_hash, created_at) VALUES ('Ada', 'x', 1)"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO users (name, password_hash, created_at) VALUES ('Grace', 'x', 2)"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Ada": "done", "Grace": "new"} {
		var tour string
		if err := db.QueryRow("SELECT tour FROM users WHERE name = ?", name).Scan(&tour); err != nil || tour != want {
			t.Errorf("tour of %s = %q, %v; want %s", name, tour, err, want)
		}
	}
	if _, err := db.Exec("UPDATE users SET tour = 'later'"); err == nil {
		t.Error("the database took a tour state that doesn't exist")
	}
}

func TestDatabaseIsCopiedBeforeAnUpdateChangesIt(t *testing.T) {
	dir := t.TempDir()
	first := &fstest.MapFile{Data: []byte("CREATE TABLE one (id INTEGER); INSERT INTO one VALUES (7);")}
	db, err := open(t.Context(), dir, fstest.MapFS{"0001.sql": first})
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	// A new database has nothing worth a copy.
	copyPath := filepath.Join(dir, BeforeUpdate, "ibramenu.db")
	if _, err := os.Stat(copyPath); !os.IsNotExist(err) {
		t.Fatalf("a copy was made of a database that was new: %v", err)
	}

	newer := fstest.MapFS{"0001.sql": first, "0002.sql": {Data: []byte("DROP TABLE one;")}}
	if db, err = open(t.Context(), dir, newer); err != nil {
		t.Fatal(err)
	}
	db.Close()
	info, err := os.Stat(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the copy has permissions %o, want 600", info.Mode().Perm())
	}
	// The copy is the database of the older version: it opens with it, and still has what the update removed.
	older := filepath.Join(t.TempDir(), "older")
	if err := os.MkdirAll(older, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(older, "ibramenu.db"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if db, err = open(t.Context(), older, fstest.MapFS{"0001.sql": first}); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var id int
	if err := db.QueryRow("SELECT id FROM one").Scan(&id); err != nil || id != 7 {
		t.Errorf("the copy: id %d, error %v", id, err)
	}

	// Nothing to update: the copy stays as it is.
	again, err := open(t.Context(), dir, newer)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
	if after, err := os.Stat(copyPath); err != nil || !after.ModTime().Equal(info.ModTime()) {
		t.Errorf("the copy was made again without an update: %v", err)
	}
}

func TestDatabaseOfADifferentBuildIsRefused(t *testing.T) {
	dir := t.TempDir()
	one := &fstest.MapFile{Data: []byte("CREATE TABLE one (id INTEGER);")}
	two := &fstest.MapFile{Data: []byte("CREATE TABLE two (id INTEGER);")}
	db, err := open(t.Context(), dir, fstest.MapFS{"0001_one.sql": one, "0002_two.sql": two})
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	// The same count of updates, but not the same ones.
	_, err = open(t.Context(), dir, fstest.MapFS{"0001_one.sql": one, "0002_other.sql": two, "0003_two.sql": two})
	if err == nil || !strings.Contains(err.Error(), "0002_two.sql") || !strings.Contains(err.Error(), "0002_other.sql") {
		t.Fatalf("error = %v, want one that names both files", err)
	}
	// Nothing was changed, so the right version still opens it.
	if db, err = open(t.Context(), dir, fstest.MapFS{"0001_one.sql": one, "0002_two.sql": two}); err != nil {
		t.Fatal(err)
	}
	db.Close()
}

func TestDatabaseFromBeforeNamesWereRecordedIsTakenAtItsWord(t *testing.T) {
	dir := t.TempDir()
	files := fstest.MapFS{"0001_one.sql": {Data: []byte("CREATE TABLE one (id INTEGER);")}}
	db, err := open(t.Context(), dir, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE schema_updates"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if db, err = open(t.Context(), dir, files); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err := db.QueryRow("SELECT name FROM schema_updates WHERE number = 1").Scan(&name); err != nil || name != "0001_one.sql" {
		t.Errorf("recorded %q, error %v", name, err)
	}
}

func TestOldHistoryIsCleared(t *testing.T) {
	db, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Unix(1_800_000_000, 0)
	old, recent := now.Add(-100*24*time.Hour).Unix(), now.Add(-10*24*time.Hour).Unix()
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	job := "INSERT INTO jobs (id, connection_id, address, user, action, guest_id, guest_name, guest_kind, node, state, started_at, finished_at) VALUES (?, 1, 'a', 'u', 'start', 100, 'g', 'qemu', 'n', ?, ?, ?)"
	exec(job, 1, "ok", old, old)
	exec(job, 2, "ok", recent, recent)
	exec(job, 3, "running", old, 0) // never finished: someone may still look for it
	linuxJob := "INSERT INTO linux_jobs (id, host_id, host_name, user, action, request, token, state, started_at, finished_at) VALUES (?, 1, 'h', 'u', 'install-updates', '{}', ?, 'ok', ?, ?)"
	exec(linuxJob, 1, "t1", old, old)
	exec(linuxJob, 2, "t2", old, old) // a step of a patch run that stays
	exec(linuxJob, 3, "t3", recent, recent)
	run := "INSERT INTO linux_patch_runs (id, user, state, started_at, finished_at) VALUES (?, 'u', 'ok', ?, ?)"
	exec(run, 1, old, old)
	exec(run, 2, old, old) // a scheduled run that is still listed shows it
	exec(run, 3, recent, recent)
	step := "INSERT INTO linux_patch_steps (run_id, position, host_id, host_name, packages, job_id) VALUES (?, 1, 1, 'h', '[]', ?)"
	exec(step, 1, 1)
	exec(step, 2, 2)
	exec("INSERT INTO schedule_runs (schedule_id, schedule_name, kind, started_by, due_at, started_at, state, patch_run_id) VALUES (1, 's', 'patch', 'u', ?, ?, 'ok', 2)", old, old)
	create := "INSERT INTO create_runs (id, connection_id, address, user, kind, node, guest_id, name, mark, spec, state, started_at, finished_at) VALUES (?, 1, 'a', 'u', 'lxc', 'n', 100, 'g', 'm', '{}', ?, ?, ?)"
	exec(create, 1, "ok", old, old)
	exec(create, 2, "failed", old, old) // waits for a decision
	exec(create, 3, "kept", recent, recent)
	exec("INSERT INTO create_steps (run_id, position, name, state) VALUES (1, 1, 'clone', 'ok')")
	exec("INSERT INTO audit_log (at, user, action, target, result) VALUES (?, 'u', 'a', 't', 'ok'), (?, 'u', 'a', 't', 'ok'), (?, 'u', 'a', 't', 'ok')",
		now.Add(-400*24*time.Hour).Unix(), old, recent)

	removed, err := Trim(t.Context(), db, Keep{History: 90 * 24 * time.Hour, Audit: 365 * 24 * time.Hour}, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 5 {
		t.Errorf("removed %d entries, want 5", removed)
	}
	for query, want := range map[string]string{
		"SELECT group_concat(id) FROM (SELECT id FROM jobs ORDER BY id)":             "2,3",
		"SELECT group_concat(id) FROM (SELECT id FROM linux_jobs ORDER BY id)":       "2,3",
		"SELECT group_concat(id) FROM (SELECT id FROM linux_patch_runs ORDER BY id)": "2,3",
		"SELECT group_concat(run_id) FROM linux_patch_steps":                         "2",
		"SELECT group_concat(id) FROM (SELECT id FROM create_runs ORDER BY id)":      "2,3",
		"SELECT count(*) FROM create_steps":                                          "0",
		"SELECT count(*) FROM audit_log":                                             "2",
	} {
		var got sql.NullString
		if err := db.QueryRow(query).Scan(&got); err != nil || got.String != want {
			t.Errorf("%s = %q, want %q (error %v)", query, got.String, want, err)
		}
	}

	// Zero keeps everything.
	if removed, err := Trim(t.Context(), db, Keep{}, now.Add(1000*24*time.Hour)); err != nil || removed != 0 {
		t.Errorf("with nothing to clear: removed %d, error %v", removed, err)
	}
}

// texts returns the rows of a query, each row as one line of text.
func texts(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	columns, _ := rows.Columns()
	var lines []string
	for rows.Next() {
		values := make([]any, len(columns))
		targets := make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			t.Fatal(err)
		}
		parts := make([]string, len(values))
		for i, value := range values {
			if raw, ok := value.([]byte); ok {
				value = fmt.Sprintf("%x", raw)
			}
			parts[i] = fmt.Sprint(value)
		}
		lines = append(lines, strings.Join(parts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// The three kinds of thing that are named by their number elsewhere: in
// schedules, in snapshot names and in the history.
var numberedOnce = map[string]string{
	"linux_hosts":         "INSERT INTO linux_hosts (name, key_pin, enrolled_at, enrolled_by) VALUES ('s', ?, 1, 'u')",
	"schedules":           "INSERT INTO schedules (name, kind, days, minute, zone, created_by, created_at) VALUES (?, 'check', 1, 0, 'UTC', 'u', 1)",
	"proxmox_connections": "INSERT INTO proxmox_connections (address, token_id, secret, fingerprint, created_at) VALUES (?, 't', x'00', '', 1)",
}

func TestTheNumberOfSomethingRemovedIsNeverGivenOutAgain(t *testing.T) {
	db, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for table, insert := range numberedOnce {
		add := func(name string) int64 {
			t.Helper()
			result, err := db.Exec(insert, name)
			if err != nil {
				t.Fatalf("%s: %v", table, err)
			}
			id, _ := result.LastInsertId()
			return id
		}
		first, second := add("one"), add("two")
		if first != 1 || second != 2 {
			t.Fatalf("%s: the first two got %d and %d", table, first, second)
		}
		// The newest one is removed, and then all of them.
		if _, err := db.Exec("DELETE FROM " + table + " WHERE id = 2"); err != nil {
			t.Fatal(err)
		}
		if third := add("three"); third != 3 {
			t.Errorf("%s: after the newest was removed, the next one got number %d, want 3", table, third)
		}
		if _, err := db.Exec("DELETE FROM " + table); err != nil {
			t.Fatal(err)
		}
		if fourth := add("four"); fourth != 4 {
			t.Errorf("%s: after all were removed, the next one got number %d, want 4", table, fourth)
		}
	}
}

// preview2 returns a folder with a copy of the database that preview 2
// made: see testdata/README.md.
func preview2(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "preview-2.db"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ibramenu.db"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestADatabaseOfPreview2IsUpdated(t *testing.T) {
	dir := preview2(t)
	// What must come through unchanged, read before the update.
	before, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "ibramenu.db"))
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := before.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 23 {
		t.Fatalf("the database is at update %d (error %v), want 23 as preview 2 left it", version, err)
	}
	kept := []string{
		"SELECT id, name, key_pin, enrolled_at, enrolled_by, last_seen, agent_version, limits, facts, facts_at, facts_problem, agent_note, enrol_code FROM linux_hosts ORDER BY id",
		"SELECT * FROM proxmox_connections ORDER BY id",
		"SELECT * FROM pbs_connections ORDER BY id",
		// Everything about a schedule but its servers, whether it is on and its next time.
		"SELECT id, name, kind, days, minute, zone, checks, all_servers, window_minutes, security_only, created_by, created_at, steps, keep_snapshots, protect, backup_storage FROM schedules ORDER BY id",
		"SELECT * FROM schedule_runs ORDER BY id",
		"SELECT * FROM linux_jobs ORDER BY id",
		"SELECT * FROM linux_patch_runs ORDER BY id",
		"SELECT id, run_id, position, host_id, host_name, packages, state, detail, job_id, failed_before, check_from, reboot_required, finished_at FROM linux_patch_steps ORDER BY id",
		"SELECT * FROM jobs ORDER BY id",
		"SELECT * FROM users ORDER BY id",
		"SELECT * FROM settings ORDER BY 1",
		"SELECT * FROM usage_series ORDER BY id",
		"SELECT * FROM usage_samples ORDER BY series, at",
		"SELECT * FROM audit_log WHERE id <= 32 ORDER BY id",
	}
	was := map[string][]string{}
	for _, query := range kept {
		was[query] = texts(t, before, query)
	}
	if len(was[kept[4]]) != 3 || len(was[kept[5]]) != 4 || len(was[kept[12]]) == 0 {
		t.Fatalf("the database of preview 2 has less history than this test expects")
	}
	before.Close()

	db, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range kept {
		if now := texts(t, db, query); !slices.Equal(now, was[query]) {
			t.Errorf("%s changed:\n was %q\n now %q", query, was[query], now)
		}
	}
	// The database as preview 2 left it is kept beside the new one.
	if _, err := os.Stat(filepath.Join(dir, BeforeUpdate, "ibramenu.db")); err != nil {
		t.Errorf("no copy of the database from before the update: %v", err)
	}

	// Server 3 was removed in preview 2. It leaves the schedules that named
	// it, in the order that was chosen, and a schedule with no server left
	// is off.
	schedules := texts(t, db, "SELECT id, name, enabled, all_servers, servers, next_due > 0 FROM schedules ORDER BY id")
	want := []string{
		"1|Nightly check|1|1|[]|1",
		"2|Sunday security updates|1|0|[1,2]|1",
		"3|Safe update night|0|1|[]|0",
		"4|Tuesday DNS patch|0|0|[]|0",
		"5|DNS and media check|1|0|[2]|1",
	}
	if !slices.Equal(schedules, want) {
		t.Errorf("schedules:\n got %q\nwant %q", schedules, want)
	}
	audit := texts(t, db, "SELECT user, action, target, result FROM audit_log WHERE id > 32 ORDER BY id")
	wantAudit := []string{
		"IBRAMENU|change schedule|Sunday security updates|ok: this update took out the servers that were removed from IBRAMENU earlier",
		"IBRAMENU|change schedule|Tuesday DNS patch|ok: this update took out the servers that were removed from IBRAMENU earlier",
		"IBRAMENU|change schedule|DNS and media check|ok: this update took out the servers that were removed from IBRAMENU earlier",
		"IBRAMENU|turn off schedule|Tuesday DNS patch|ok: none of the servers chosen for it are left in IBRAMENU",
	}
	if !slices.Equal(audit, wantAudit) {
		t.Errorf("audit log:\n got %q\nwant %q", audit, wantAudit)
	}

	// Numbers 3 (the removed server) and 6 (the removed workflow) are still
	// in the history, so neither is given out again.
	result, err := db.Exec(numberedOnce["linux_hosts"], "new-pin")
	if err != nil {
		t.Fatal(err)
	}
	if id, _ := result.LastInsertId(); id != 4 {
		t.Errorf("the next server got number %d, want 4: number 3 belonged to a removed server", id)
	}
	if result, err = db.Exec(numberedOnce["schedules"], "new"); err != nil {
		t.Fatal(err)
	}
	if id, _ := result.LastInsertId(); id != 7 {
		t.Errorf("the next schedule got number %d, want 7: number 6 belonged to a removed workflow", id)
	}
	if result, err = db.Exec(numberedOnce["proxmox_connections"], "https://new.example:8006"); err != nil {
		t.Fatal(err)
	}
	if id, _ := result.LastInsertId(); id != 2 {
		t.Errorf("the next Proxmox connection got number %d, want 2", id)
	}
	// The rules of the tables are still there.
	if _, err := db.Exec(numberedOnce["linux_hosts"], "new-pin"); err == nil {
		t.Error("two servers with the same key were accepted")
	}
	if _, err := db.Exec(numberedOnce["proxmox_connections"], "https://new.example:8006"); err == nil {
		t.Error("two connections with the same address were accepted")
	}
	// Update 25: nothing is linked or refused yet, the patch runs of
	// before never looked at containers, and nobody has a known network.
	for query, want := range map[string]string{
		"SELECT count(*) FROM linux_guest_links":                                    "0",
		"SELECT count(*) FROM sign_in_places":                                       "0",
		"SELECT count(*) FROM linux_patch_steps WHERE containers_before <> ''":      "0",
		"SELECT count(*) FROM pragma_index_list('linux_guest_links') WHERE partial": "2",
	} {
		if got := texts(t, db, query); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: got %q, want %s", query, got, want)
		}
	}
	if problems := texts(t, db, "PRAGMA foreign_key_check"); len(problems) > 0 {
		t.Errorf("foreign keys: %q", problems)
	}
	if check := texts(t, db, "PRAGMA integrity_check"); !slices.Equal(check, []string{"ok"}) {
		t.Errorf("integrity: %q", check)
	}

	// It opens again without another update.
	db.Close()
	again, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if now := texts(t, again, "SELECT id, name, enabled, all_servers, servers, next_due > 0 FROM schedules WHERE id <= 5 ORDER BY id"); !slices.Equal(now, want) {
		t.Errorf("after opening again: %q", now)
	}
}

// A database that was updated looks like one that was made new, so that no
// install depends on where it started.
func TestAnUpdatedDatabaseHasTheTablesOfANewOne(t *testing.T) {
	updated, err := Open(t.Context(), preview2(t))
	if err != nil {
		t.Fatal(err)
	}
	defer updated.Close()
	fresh, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	for _, table := range []string{"linux_hosts", "schedules", "proxmox_connections"} {
		query := "SELECT name, type, \"notnull\", coalesce(dflt_value, ''), pk FROM pragma_table_info('" + table + "') ORDER BY name"
		if a, b := texts(t, updated, query), texts(t, fresh, query); !slices.Equal(a, b) || len(a) == 0 {
			t.Errorf("%s:\nupdated %q\n    new %q", table, a, b)
		}
		var definition string
		if err := updated.QueryRow("SELECT sql FROM sqlite_master WHERE name = ?", table).Scan(&definition); err != nil || !strings.Contains(definition, "AUTOINCREMENT") || !strings.Contains(definition, "STRICT") {
			t.Errorf("%s is defined as %q (error %v)", table, definition, err)
		}
	}
	if left := texts(t, updated, "SELECT name FROM sqlite_master WHERE name LIKE '%\\_new' ESCAPE '\\'"); len(left) > 0 {
		t.Errorf("left behind: %q", left)
	}
}

// A place for alerts that was told about everything also hears of password
// guessing after update 25, and one with a narrower choice keeps it.
func TestUpdate25AddsPasswordGuessingToPlacesThatHearEverything(t *testing.T) {
	dir := preview2(t)
	before, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "ibramenu.db"))
	if err != nil {
		t.Fatal(err)
	}
	for name, events := range map[string]string{
		"all":  "backup,linux,proxmox,guest,disk,check,patch,certificate,version,summary",
		"some": "backup,linux",
		"one":  "summary",
	} {
		if _, err := before.Exec("INSERT INTO alert_channels (name, kind, events, created_by, created_at) VALUES (?, 'discord', ?, 'u', 1)", name, events); err != nil {
			t.Fatal(err)
		}
	}
	before.Close()
	db, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got := texts(t, db, "SELECT name, events FROM alert_channels ORDER BY name")
	// Update 26 adds the alert for an app that stops working in the same way.
	want := []string{"all|backup,linux,proxmox,guest,disk,check,patch,certificate,version,summary,signin,app", "one|summary", "some|backup,linux"}
	if !slices.Equal(got, want) {
		t.Errorf("alert places:\n got %q\nwant %q", got, want)
	}
}
