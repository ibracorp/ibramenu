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
	if err := migrate(ctx, db, migrations); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrate runs the numbered SQL files that this database has not had yet.
// SQLite's user_version records how many have run.
func migrate(ctx context.Context, db *sql.DB, migrations fs.FS) error {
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
	for i := done; i < len(names); i++ {
		if err := runMigration(ctx, db, migrations, names[i], i+1); err != nil {
			return fmt.Errorf("update the database with %s: %w", names[i], err)
		}
	}
	return nil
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
