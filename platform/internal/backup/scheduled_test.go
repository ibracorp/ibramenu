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
	var failures []Failure
	s.OnFailure(func(_ context.Context, failure Failure) { failures = append(failures, failure) })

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
	if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE action = 'back up to the folder' AND result = 'ok, read back and checked' AND user = 'schedule: backup'").Scan(&lines); err != nil || lines != 2 {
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

func TestFailedBackupIsTriedAgainTheSameDay(t *testing.T) {
	s, now := scheduler(t)
	ctx := t.Context()
	var failures []Failure
	recovered := 0
	s.OnFailure(func(_ context.Context, failure Failure) { failures = append(failures, failure) })
	s.OnRecovered(func(context.Context) { recovered++ })
	if err := s.Save(ctx, "ada", everyDay, passphrase); err != nil {
		t.Fatal(err)
	}
	// The folder can't be made where a file is in the way.
	if err := os.WriteFile(s.dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	s.look(ctx)
	s.look(ctx) // waits for the second try
	status, err := s.Status(ctx)
	if err != nil || status.Last == nil || status.Last.OK || status.Last.Detail != "The backup folder doesn't exist and couldn't be created." ||
		status.Last.Try != 1 || status.Last.RetryAt != now.Add(15*time.Minute).Unix() {
		t.Fatalf("after a failure: %+v %v", status.Last, err)
	}
	if len(failures) != 1 || failures[0].Reason != status.Last.Detail || failures[0].Wait != 15*time.Minute ||
		!strings.Contains(failures[0].Lines()[1], "try again in 15 minutes") {
		t.Fatalf("told: %+v", failures)
	}
	// Not a minute early.
	*now = now.Add(14 * time.Minute)
	s.look(ctx)
	if status, _ = s.Status(ctx); status.Last.Try != 1 {
		t.Fatalf("tried again early: %+v", status.Last)
	}
	// The second try fails too. Nobody is told twice about the same backup.
	*now = now.Add(time.Minute)
	s.look(ctx)
	s.look(ctx)
	if status, _ = s.Status(ctx); status.Last.Try != 2 || status.Last.RetryAt != now.Add(time.Hour).Unix() || len(failures) != 1 {
		t.Fatalf("after the second try: %+v, told %d times", status.Last, len(failures))
	}
	// The third is the last one, and says so.
	*now = now.Add(time.Hour)
	s.look(ctx)
	s.look(ctx)
	if status, _ = s.Status(ctx); status.Last.Try != 3 || status.Last.RetryAt != 0 || status.Last.OK {
		t.Fatalf("after the third try: %+v", status.Last)
	}
	if len(failures) != 2 || failures[1].Tries != 3 || failures[1].Wait != 0 || !strings.Contains(failures[1].Lines()[1], "try 3 of today's backup") {
		t.Fatalf("told at the end: %+v", failures)
	}
	*now = now.Add(2 * time.Hour)
	s.look(ctx)
	if status, _ = s.Status(ctx); status.Last.Try != 3 || status.Overdue {
		t.Fatalf("a fourth try, or overdue although the failure says why: %+v", status)
	}
	// Once the folder works again, the next day's backup is made. That is
	// a new backup, not the old one getting better.
	if err := os.Remove(s.dir); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	s.look(ctx)
	if status, _ = s.Status(ctx); !status.Last.OK || !status.Last.Checked || status.Last.Try != 1 || len(status.Copies) != 1 || len(failures) != 2 || recovered != 0 {
		t.Fatalf("after it works again: %+v", status)
	}
}

func TestBackupThatWorksAtTheSecondTry(t *testing.T) {
	s, now := scheduler(t)
	ctx := t.Context()
	var failures []Failure
	recovered := 0
	s.OnFailure(func(_ context.Context, failure Failure) { failures = append(failures, failure) })
	s.OnRecovered(func(context.Context) { recovered++ })
	if err := s.Save(ctx, "ada", everyDay, passphrase); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	s.look(ctx)
	// A person tries in between, and it fails as well: the planned backup
	// is still owed its second try.
	*now = now.Add(5 * time.Minute)
	if last, err := s.Run(ctx, "ada"); err != nil || last.OK || last.Try != 1 || last.RetryAt != now.Add(10*time.Minute).Unix() {
		t.Fatalf("a try by hand in between: %+v %v", last, err)
	}
	if len(failures) != 2 || failures[1].Tries != 0 {
		t.Fatalf("told: %+v", failures)
	}
	// The share is back.
	if err := os.Remove(s.dir); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(10 * time.Minute)
	s.look(ctx)
	s.look(ctx)
	status, _ := s.Status(ctx)
	if !status.Last.OK || status.Last.Try != 2 || status.Last.RetryAt != 0 || len(status.Copies) != 1 || recovered != 1 || len(failures) != 2 {
		t.Fatalf("after the second try: %+v, recovered %d, failures %d", status.Last, recovered, len(failures))
	}
	// The next one is tomorrow's.
	*now = now.Add(2 * time.Hour)
	s.look(ctx)
	if status, _ = s.Status(ctx); len(status.Copies) != 1 {
		t.Fatalf("a second backup the same day: %+v", status.Copies)
	}
}

func TestSavingThePlanDropsTheRetry(t *testing.T) {
	s, now := scheduler(t)
	ctx := t.Context()
	if err := s.Save(ctx, "ada", everyDay, passphrase); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(24 * time.Hour)
	s.look(ctx)
	*now = now.Add(time.Minute)
	if err := s.Save(ctx, "ada", everyDay, ""); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(20 * time.Minute)
	s.look(ctx)
	if status, _ := s.Status(ctx); status.Last.Try != 1 {
		t.Fatalf("tried again although the plan was saved since: %+v", status.Last)
	}
}

func TestBackupIsReadBack(t *testing.T) {
	s, now := scheduler(t)
	ctx := t.Context()
	if err := s.Save(ctx, "ada", everyDay, passphrase); err != nil {
		t.Fatal(err)
	}
	leftovers := func() []string {
		t.Helper()
		var found []string
		for _, pattern := range []string{filepath.Join(s.dir, ".partial-*"), filepath.Join(s.paths.DataDir, "backup-*")} {
			names, _ := filepath.Glob(pattern)
			found = append(found, names...)
		}
		return found
	}
	// What the folder hands back is not what was written.
	for name, spoil := range map[string]func(path string){
		"cut off": func(path string) {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(path, info.Size()-100); err != nil {
				t.Fatal(err)
			}
		},
		"a changed byte": func(path string) {
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			content[len(content)/2] ^= 0x40
			if err := os.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"empty": func(path string) {
			if err := os.Truncate(path, 0); err != nil {
				t.Fatal(err)
			}
		},
	} {
		s.written = spoil
		*now = now.Add(time.Minute)
		last, err := s.Run(ctx, "ada")
		if err != nil || last.OK || last.Checked || !strings.HasPrefix(last.Detail, "The backup was written, but it couldn't be read back") {
			t.Fatalf("%s: %+v %v", name, last, err)
		}
		if status, _ := s.Status(ctx); len(status.Copies) != 0 {
			t.Fatalf("%s: a backup that can't be read was kept: %+v", name, status.Copies)
		}
		if found := leftovers(); len(found) != 0 {
			t.Fatalf("%s: left behind: %v", name, found)
		}
	}
	// A sound one is kept and says that it was checked.
	s.written = nil
	*now = now.Add(time.Minute)
	last, err := s.Run(ctx, "ada")
	if err != nil || !last.OK || !last.Checked {
		t.Fatalf("a sound backup: %+v %v", last, err)
	}
	if status, _ := s.Status(ctx); len(status.Copies) != 1 {
		t.Fatalf("copies: %+v", status.Copies)
	}
	if found := leftovers(); len(found) != 0 {
		t.Fatalf("left behind: %v", found)
	}
	var lines int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE action = 'back up to the folder' AND result LIKE 'failed: The backup was written, but%'").Scan(&lines); err != nil || lines != 3 {
		t.Fatalf("audit lines: %d %v", lines, err)
	}
}

func TestOverdueBackup(t *testing.T) {
	s, now := scheduler(t)
	ctx := t.Context()
	if err := s.Save(ctx, "ada", everyDay, passphrase); err != nil {
		t.Fatal(err)
	}
	// Due at 15:30 UTC. Nothing looks, as if the part that makes backups had stopped.
	*now = time.Date(2026, 12, 31, 17, 29, 0, 0, time.UTC)
	if status, _ := s.Status(ctx); status.Overdue {
		t.Fatal("overdue within two hours")
	}
	*now = now.Add(2 * time.Minute)
	if status, _ := s.Status(ctx); !status.Overdue {
		t.Fatal("not overdue after two hours")
	}
	s.look(ctx)
	if status, _ := s.Status(ctx); status.Overdue || !status.Last.OK {
		t.Fatalf("after the backup: %+v", status)
	}
	off := everyDay
	off.Enabled = false
	if err := s.Save(ctx, "ada", off, ""); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(72 * time.Hour)
	if status, _ := s.Status(ctx); status.Overdue {
		t.Fatal("overdue while turned off")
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
