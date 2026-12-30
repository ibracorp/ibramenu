package store

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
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
