package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

// scheduler makes scheduled backups of a new installation, at a time the test sets.
func scheduler(t *testing.T) (*Scheduler, *time.Time) {
	t.Helper()
	paths, db := install(t, "ada")
	box, err := secrets.Load(paths.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(db, box, paths, "", "3.0.0-test")
	// A Thursday.
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, &now
}

var everyDay = Plan{Enabled: true, Days: []int{0, 1, 2, 3, 4, 5, 6}, Time: "02:30", Zone: "Australia/Sydney", Keep: 2}

func TestPlanIsChecked(t *testing.T) {
	s, _ := scheduler(t)
	ctx := t.Context()
	for _, c := range []struct {
		change func(*Plan)
		want   string
	}{
		{func(p *Plan) { p.Days = nil }, "Choose at least one day."},
		{func(p *Plan) { p.Days = []int{7} }, "Choose at least one day."},
		{func(p *Plan) { p.Time = "2:30" }, "Enter the time as hours and minutes, such as 02:30."},
		{func(p *Plan) { p.Zone = "Mars/Olympus" }, "That isn't a valid time zone. For example: Australia/Sydney."},
		{func(p *Plan) { p.Keep = 0 }, "Keep between 1 and 60 backups."},
		{func(p *Plan) { p.Keep = 61 }, "Keep between 1 and 60 backups."},
	} {
		plan := everyDay
		c.change(&plan)
		if err := s.Save(ctx, "ada", plan, passphrase); err == nil || err.Error() != c.want || !ForPerson(err) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
	if err := s.Save(ctx, "ada", everyDay, ""); err == nil || err.Error() != "Choose a backup password first." {
		t.Errorf("without a password: %v", err)
	}
	if err := s.Save(ctx, "ada", everyDay, "short"); !errors.Is(err, ErrPassphrase) {
		t.Errorf("a short password: %v", err)
	}
	if _, err := s.Run(ctx, "ada"); err == nil || err.Error() != "Choose a backup password first." {
		t.Errorf("a backup without a password: %v", err)
	}
}

func TestScheduledBackup(t *testing.T) {
	s, now := scheduler(t)
	ctx := t.Context()
	var failures []string
	s.OnFailure(func(_ context.Context, reason string) { failures = append(failures, reason) })

	status, err := s.Status(ctx)
	if err != nil || status.Enabled || status.HasPassword || status.Keep != DefaultKeep || len(status.Copies) != 0 || !status.SameDisk ||
		status.Folder != filepath.Join(s.paths.DataDir, "backups") {
		t.Fatalf("before anything is saved: %+v %v", status, err)
	}
	if err := s.Save(ctx, "ada", everyDay, passphrase); err != nil {
		t.Fatal(err)
	}
	// The password is not readable in the database.
	var text string
	if err := s.db.QueryRow("SELECT value FROM settings WHERE name = 'self_backup'").Scan(&text); err != nil || strings.Contains(text, passphrase) {
		t.Fatalf("the saved plan: %q %v", text, err)
	}
	// 10:00 UTC is 21:00 in Sydney, so the next backup is at 02:30 the day after: 15:30 UTC.
	status, _ = s.Status(ctx)
	if want := time.Date(2026, 12, 31, 15, 30, 0, 0, time.UTC).Unix(); status.NextDue != want || !status.HasPassword {
		t.Fatalf("next due %d, want %d", status.NextDue, want)
	}

	// Nothing happens before its time.
	*now = now.Add(5 * time.Hour)
	s.look(ctx)
	if status, _ = s.Status(ctx); status.Last != nil || len(status.Copies) != 0 {
		t.Fatalf("a backup was made early: %+v", status)
	}
	// Then one backup is made, and not a second one.
	*now = now.Add(time.Hour)
	s.look(ctx)
	s.look(ctx)
	status, _ = s.Status(ctx)
	if status.Last == nil || !status.Last.OK || len(status.Copies) != 1 || status.Copies[0].Name != "ibramenu-backup-2026-12-31-1600.ibramenu" {
		t.Fatalf("after the first backup: %+v", status)
	}
	// It can be restored with the saved password.
	file, err := s.Open(status.Copies[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	other, _ := install(t, "grace")
	if _, err := Stage(file, passphrase, other); err != nil {
		t.Fatalf("the scheduled backup can't be restored: %v", err)
	}

	// IBRAMENU was off for three days: one backup is made, late, and only two are kept.
	*now = now.Add(72 * time.Hour)
	s.look(ctx)
	s.look(ctx)
	status, _ = s.Status(ctx)
	if len(status.Copies) != 2 || status.Copies[0].Name != "ibramenu-backup-2027-01-03-1600.ibramenu" {
		t.Fatalf("after the late backup: %+v", status.Copies)
	}
	// Other files in the folder are left alone, whatever their age.
	notes := filepath.Join(s.dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	if last, err := s.Run(ctx, "ada"); err != nil || !last.OK {
		t.Fatalf("back up now: %+v %v", last, err)
	}
	status, _ = s.Status(ctx)
	if len(status.Copies) != 2 || status.Copies[0].Name != "ibramenu-backup-2027-01-03-1601.ibramenu" || status.Copies[1].Name != "ibramenu-backup-2027-01-03-1600.ibramenu" {
		t.Fatalf("after the third backup: %+v", status.Copies)
	}
	if _, err := os.Stat(notes); err != nil {
		t.Fatal("a file that isn't a backup was deleted")
	}
	if len(failures) != 0 {
		t.Fatalf("failures: %v", failures)
	}
	var lines int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE action = 'back up to the folder' AND result = 'ok' AND user = 'schedule: backup'").Scan(&lines); err != nil || lines != 2 {
		t.Fatalf("audit lines of scheduled backups: %d %v", lines, err)
	}

	// Only backups can be opened.
	for _, name := range []string{"notes.txt", "../secret.key", "", "ibramenu-backup-2020-01-01-0000.ibramenu"} {
		if _, err := s.Open(name); !errors.Is(err, ErrNoCopy) {
			t.Errorf("open %q: %v", name, err)
		}
	}

	// Turned off, nothing is made.
	off := everyDay
	off.Enabled = false
	if err := s.Save(ctx, "ada", off, ""); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(48 * time.Hour)
	s.look(ctx)
	if status, _ = s.Status(ctx); status.NextDue != 0 || status.Copies[0].Name != "ibramenu-backup-2027-01-03-1601.ibramenu" {
		t.Fatalf("turned off: %+v", status)
	}
}

func TestFailedBackupIsTold(t *testing.T) {
	s, now := scheduler(t)
	ctx := t.Context()
	var failures []string
	s.OnFailure(func(_ context.Context, reason string) { failures = append(failures, reason) })
	if err := s.Save(ctx, "ada", everyDay, passphrase); err != nil {
		t.Fatal(err)
	}
	// The folder can't be made where a file is in the way.
	if err := os.WriteFile(s.dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	s.look(ctx)
	s.look(ctx) // waits for the next day
	status, err := s.Status(ctx)
	if err != nil || status.Last == nil || status.Last.OK || status.Last.Detail != "The backup folder doesn't exist and couldn't be created." {
		t.Fatalf("after a failure: %+v %v", status.Last, err)
	}
	if len(failures) != 1 || failures[0] != status.Last.Detail {
		t.Fatalf("told: %v", failures)
	}
	// Once the folder works again, the next day's backup is made.
	if err := os.Remove(s.dir); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	s.look(ctx)
	if status, _ = s.Status(ctx); !status.Last.OK || len(status.Copies) != 1 || len(failures) != 1 {
		t.Fatalf("after it works again: %+v", status)
	}
}

func TestSameDisk(t *testing.T) {
	dir := t.TempDir()
	if !sameDisk(filepath.Join(dir, "not", "there", "yet"), dir) {
		t.Error("a folder inside the data folder counts as another disk")
	}
	if _, err := os.Stat("/proc/self"); err == nil && sameDisk("/proc/self", dir) {
		t.Error("/proc counts as the same disk as a temporary folder")
	}
}
