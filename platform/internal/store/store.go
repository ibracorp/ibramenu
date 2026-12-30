// Package store keeps IBRAMENU's data in one SQLite file.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // SQLite in plain Go, so no C compiler is needed
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Open opens the database in dir, creates it if needed, and brings it up to date.
func Open(ctx context.Context, dir string) (*sql.DB, error) {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, err
	}
	return open(ctx, dir, migrations)
}

// Migrations returns how many updates a database of this version has had.
// A database with more was made by a newer IBRAMENU.
func Migrations() int {
	names, _ := fs.Glob(migrationFiles, "migrations/*.sql")
	return len(names)
}

func open(ctx context.Context, dir string, migrations fs.FS) (*sql.DB, error) {
	// The database will hold passwords and tokens, so only its owner may read it.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(dir, "ibramenu.db"))
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}

	options := url.Values{"_pragma": {
		"busy_timeout(5000)",
		"journal_mode(WAL)",
		"foreign_keys(ON)",
	}, "_txlock": {"immediate"}}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: options.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db, dir, migrations); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrate runs the numbered SQL files that this database has not had yet.
// SQLite's user_version records how many have run, and the table
// schema_updates records which.
func migrate(ctx context.Context, db *sql.DB, dir string, migrations fs.FS) error {
	names, err := fs.Glob(migrations, "*.sql") // sorted by name
	if err != nil {
		return err
	}
	var done int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&done); err != nil {
		return err
	}
	if done > len(names) {
		return fmt.Errorf("the database was made by a newer version of IBRAMENU (database %d, this version %d)", done, len(names))
	}
	if err := checkNames(ctx, db, names[:done]); err != nil {
		return err
	}
	if done > 0 && done < len(names) {
		// What an update changes can't be changed back, and an older
		// IBRAMENU refuses a newer database. So going back to the version
		// before needs the database as it was.
		if err := copyBeforeUpdate(ctx, db, dir); err != nil {
			return fmt.Errorf("keep a copy of the database before updating it: %w", err)
		}
	}
	for i := done; i < len(names); i++ {
		if err := runMigration(ctx, db, migrations, names[i], i+1); err != nil {
			return fmt.Errorf("update the database with %s: %w", names[i], err)
		}
	}
	return nil
}

// checkNames makes sure that the updates this database has had are the
// first ones of this version, by name. The count alone can't tell: a build
// that numbered its files differently would skip one update and repeat
// another without a word. A database from before the names were recorded
// is taken at its word, once.
//
// So a file in migrations is never renamed, and never gets a number below
// one that a released version has.
func checkNames(ctx context.Context, db *sql.DB, had []string) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_updates (
		number INTEGER PRIMARY KEY, name TEXT NOT NULL, at INTEGER NOT NULL) STRICT`); err != nil {
		return err
	}
	recorded := map[int]string{}
	rows, err := db.QueryContext(ctx, "SELECT number, name FROM schema_updates")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var number int
		var name string
		if err := rows.Scan(&number, &name); err != nil {
			return err
		}
		recorded[number] = name
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i, name := range had {
		switch was, ok := recorded[i+1]; {
		case !ok:
			if _, err := db.ExecContext(ctx, "INSERT INTO schema_updates (number, name, at) VALUES (?, ?, 0)", i+1, name); err != nil {
				return err
			}
		case was != name:
			return fmt.Errorf("the database had %s as its update %d, and this version of IBRAMENU has %s there: it was made by a different build, so it is left as it is", was, i+1, name)
		}
	}
	return nil
}

// BeforeUpdate is the folder in the data folder that holds the database
// as it was before the last update of IBRAMENU changed it.
const BeforeUpdate = "before-update"

// copyBeforeUpdate keeps the database as it is now, in place of the copy
// from the update before.
func copyBeforeUpdate(ctx context.Context, db *sql.DB, dir string) error {
	folder := filepath.Join(dir, BeforeUpdate)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	// Written under another name first, so that a copy that stopped
	// halfway never stands where a whole one is expected.
	partial := filepath.Join(folder, "ibramenu.db.partial")
	if err := os.Remove(partial); err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", partial); err != nil {
		os.Remove(partial)
		return err
	}
	if err := os.Chmod(partial, 0o600); err != nil {
		return err
	}
	return os.Rename(partial, filepath.Join(folder, "ibramenu.db"))
}

// runMigration runs one file completely or not at all.
func runMigration(ctx context.Context, db *sql.DB, migrations fs.FS, name string, number int) error {
	statements, err := fs.ReadFile(migrations, name)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, string(statements)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", number)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO schema_updates (number, name, at) VALUES (?, ?, ?)", number, name, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// Record adds a line to the audit log: who did what, to which system, and the result.
func Record(ctx context.Context, db *sql.DB, user, action, target, result string) error {
	_, err := db.ExecContext(ctx, "INSERT INTO audit_log (at, user, action, target, result) VALUES (?, ?, ?, ?, ?)",
		time.Now().Unix(), user, action, target, result)
	return err
}

// Entry is one line of the audit log.
type Entry struct {
	ID int64 `json:"id"`
	// At is a Unix time.
	At     int64  `json:"at"`
	User   string `json:"user"`
	Action string `json:"action"`
	Target string `json:"target"`
	Result string `json:"result"`
}

// AuditLog returns lines of the audit log, newest first. before is the ID of
// the oldest line the person has already seen, or 0 to start with the newest.
func AuditLog(ctx context.Context, db *sql.DB, before int64, limit int) ([]Entry, error) {
	if before <= 0 {
		before = math.MaxInt64
	}
	rows, err := db.QueryContext(ctx, "SELECT id, at, user, action, target, result FROM audit_log WHERE id < ? ORDER BY id DESC LIMIT ?", before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.At, &e.User, &e.Action, &e.Target, &e.Result); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}
