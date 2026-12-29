package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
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
