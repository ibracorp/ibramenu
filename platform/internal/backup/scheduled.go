package backup

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// Scheduled backups: IBRAMENU makes a backup of itself on chosen days at one
// time, saves it in a folder, and keeps the newest few.
//
// A backup made while nobody is there needs the backup password, so that is
// saved, encrypted with the key file like every other secret. This does not
// weaken the backups: whoever can read the database and the key file of a
// running IBRAMENU has everything a backup holds anyway. A copy that left
// the machine is still useless without the password.
//
// The folder is a start-up setting and not something the web page can
// change, so nobody who is signed in can make IBRAMENU write somewhere else.

const (
	// MinKeep and MaxKeep are how many scheduled backups can be kept.
	MinKeep = 1
	MaxKeep = 60
	// DefaultKeep is kept until the person chooses.
	DefaultKeep = 7

	planSetting = "self_backup"
	lastSetting = "self_backup_last"
	// What the saved backup password is encrypted for.
	passphrasePurpose = "scheduled backup password"
	// Who a scheduled backup is in the audit log.
	scheduleUser = "schedule: backup"
	// maxTries is how often one planned backup is tried in all.
	maxTries = 3
	// overdueAfter is how long after its planned time a backup may still be
	// missing before the plan counts as overdue. It covers every retry.
	overdueAfter = 2 * time.Hour
)

// retryWaits is how long after a failed try of a planned backup the next one
// starts: the second try 15 minutes after the first, the third an hour after
// the second. A share that was away for a moment is back by then, and a
// weekly plan doesn't lose a week to it.
var retryWaits = []time.Duration{15 * time.Minute, time.Hour}

// copyName is the name of a backup in the folder. Nothing else in the
// folder is ever listed, sent or deleted.
// nameTime is how a backup is named after the time it was made.
const nameTime = "ibramenu-backup-2006-01-02-1504.ibramenu"

var copyName = regexp.MustCompile(`^ibramenu-backup-\d{4}-\d{2}-\d{2}-\d{4}\.ibramenu$`)

// Invalid is a plan that can't be saved. Its text is written for the person.
type Invalid struct{ Text string }

func (e Invalid) Error() string { return e.Text }

// ErrNoCopy means that the folder has no backup of that name.
var ErrNoCopy = errors.New("That backup is no longer in the folder.")

// ErrBusy means that a backup is being made right now.
var ErrBusy = errors.New("A backup is being made right now. Try again in a moment.")

// Plan is when IBRAMENU backs itself up, and how many backups it keeps.
type Plan struct {
	Enabled bool `json:"enabled"`
	// Days are the days of the week: 0 is Sunday, 6 Saturday.
	Days []int `json:"days"`
	// Time is the time of day as "HH:MM", in the time zone Zone.
	Time string `json:"time"`
	Zone string `json:"zone"`
	// Keep is how many backups stay in the folder. Older ones are deleted.
	Keep int `json:"keep"`
}

// saved is how a plan is kept in the database.
type saved struct {
	Plan
	// Passphrase is the backup password, encrypted with the key file.
	Passphrase string `json:"passphrase"`
	// Since is the Unix time the plan was saved: no run is due before it.
	Since int64 `json:"since"`
}

// Last is how the latest backup to the folder went.
type Last struct {
	// At is a Unix time.
	At int64 `json:"at"`
	OK bool  `json:"ok"`
	// Detail says why it failed, in words for the person.
	Detail string `json:"detail,omitempty"`
	// Name is the file it made.
	Name string `json:"name,omitempty"`
	// Checked is true when the file was read back with the saved backup
	// password and passed the checks of a restore. Backups made before
	// IBRAMENU did that don't have it.
	Checked bool `json:"checked,omitempty"`
	// Try says which try of a planned backup this was, from 1. 0 for a
	// backup that a person asked for.
	Try int `json:"try,omitempty"`
	// RetryAt is the Unix time at which a failed planned backup is tried
	// again. 0 when it isn't.
	RetryAt int64 `json:"retryAt,omitempty"`
}

// Failure is what is told about a backup that could not be made.
type Failure struct {
	// Reason says why, in words for the person.
	Reason string
	// Tries is how often the planned backup was tried. 0 for a backup that
	// a person asked for.
	Tries int
	// Wait is how long it is until the next try. 0: it isn't tried again.
	Wait time.Duration
}

// Lines says a failure in the lines of an alert.
func (f Failure) Lines() []string {
	switch {
	case f.Wait > 0:
		return []string{f.Reason, fmt.Sprintf("No new backup of IBRAMENU was saved. IBRAMENU will try again in %d minutes.", int(f.Wait.Round(time.Minute).Minutes()))}
	case f.Tries > 1:
		return []string{f.Reason, fmt.Sprintf("That was try %d of today's backup, so IBRAMENU waits for the next planned one now. Open Settings, then Backup, and press Back up now once it's fixed.", f.Tries)}
	}
	return []string{f.Reason, "No new backup of IBRAMENU was saved. Open Settings, then Backup, and press Back up now once it's fixed."}
}

// Copy is one backup in the folder.
type Copy struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	// At is the Unix time it was made.
	At int64 `json:"at"`
}

// Status is everything the Backup page shows about scheduled backups.
type Status struct {
	Plan
	// HasPassword is true once a backup password is saved.
	HasPassword bool `json:"hasPassword"`
	// Folder is where the backups go, and SameDisk is true when that is on
	// the same disk as IBRAMENU's data.
	Folder   string `json:"folder"`
	SameDisk bool   `json:"sameDisk"`
	// NextDue is the Unix time of the next backup. 0 while it is off.
	NextDue int64 `json:"nextDue,omitempty"`
	// Overdue is true when a planned backup is hours late and nothing says
	// why: neither a saved backup nor a failure.
	Overdue bool   `json:"overdue,omitempty"`
	Last    *Last  `json:"last,omitempty"`
	Copies  []Copy `json:"copies"`
}

// Scheduler makes the scheduled backups.
type Scheduler struct {
	db      *sql.DB
	box     *secrets.Box
	paths   Paths
	dir     string
	version string
	now     func() time.Time
	// failed is told when a backup could not be made, and recovered when a
	// later try of the same planned backup worked.
	failed    func(ctx context.Context, failure Failure)
	recovered func(ctx context.Context)
	// written is called with the path of a backup that was written and not
	// yet read back. Only tests set it.
	written func(path string)
	// running lets one backup to the folder be made at a time.
	running sync.Mutex
}

// NewScheduler prepares scheduled backups into dir. An empty dir means the
// folder "backups" in the data folder.
func NewScheduler(db *sql.DB, box *secrets.Box, paths Paths, dir, version string) *Scheduler {
	if dir == "" {
		dir = filepath.Join(paths.DataDir, "backups")
	}
	return &Scheduler{db: db, box: box, paths: paths, dir: dir, version: version, now: time.Now}
}

// OnFailure sets what is called when a backup could not be made. A planned
// backup that is tried again tells about its first failure and its last one,
// not about the one in between.
func (s *Scheduler) OnFailure(tell func(ctx context.Context, failure Failure)) { s.failed = tell }

// OnRecovered sets what is called when a planned backup that had failed
// worked at a later try.
func (s *Scheduler) OnRecovered(tell func(ctx context.Context)) { s.recovered = tell }

// check reads a plan that a person entered, and says what is wrong with it.
func (p *Plan) check() error {
	days := []int{}
	for day := range 7 {
		if slices.Contains(p.Days, day) {
			days = append(days, day)
		}
	}
	if len(days) == 0 || len(days) != len(p.Days) {
		return Invalid{"Choose at least one day."}
	}
	p.Days = days
	if _, ok := minuteOf(p.Time); !ok {
		return Invalid{"Enter the time as hours and minutes, such as 02:30."}
	}
	if _, err := time.LoadLocation(p.Zone); err != nil || p.Zone == "" || p.Zone == "Local" || len(p.Zone) > 64 {
		return Invalid{"That isn't a valid time zone. For example: Australia/Sydney."}
	}
	if p.Keep < MinKeep || p.Keep > MaxKeep {
		return Invalid{fmt.Sprintf("Keep between %d and %d backups.", MinKeep, MaxKeep)}
	}
	return nil
}

func minuteOf(text string) (int, bool) {
	t, err := time.Parse("15:04", text)
	if err != nil || len(text) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// nextAfter is the first time after a given one that a plan is due. Where
// the clocks go forward and the time of day does not exist, it runs that
// much later. Where they go back and it exists twice, it runs once.
func (p Plan) nextAfter(after time.Time) time.Time {
	loc, err := time.LoadLocation(p.Zone)
	if err != nil {
		// A zone that this computer no longer knows: the backup still runs.
		loc = time.UTC
	}
	minute, _ := minuteOf(p.Time)
	local := after.In(loc)
	for add := range 9 {
		due := time.Date(local.Year(), local.Month(), local.Day()+add, minute/60, minute%60, 0, 0, loc)
		day := time.Date(local.Year(), local.Month(), local.Day()+add, 12, 0, 0, 0, loc).Weekday()
		if due.After(after) && slices.Contains(p.Days, int(day)) {
			return due
		}
	}
	return time.Time{}
}

func (s *Scheduler) setting(ctx context.Context, name string, into any) (bool, error) {
	var text string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name = ?", name).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(text), into)
}

func (s *Scheduler) setSetting(ctx context.Context, name string, value any) error {
	text, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO settings (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value", name, string(text))
	return err
}

func (s *Scheduler) plan(ctx context.Context) (saved, error) {
	plan := saved{Plan: Plan{Days: []int{0, 1, 2, 3, 4, 5, 6}, Time: "02:30", Keep: DefaultKeep}}
	_, err := s.setting(ctx, planSetting, &plan)
	return plan, err
}

// passphrase reads the saved backup password.
func (s *Scheduler) passphrase(plan saved) (string, error) {
	if plan.Passphrase == "" {
		return "", errors.New("no backup password is saved")
	}
	sealed, err := base64.StdEncoding.DecodeString(plan.Passphrase)
	if err != nil {
		return "", err
	}
	return s.box.Open(sealed, passphrasePurpose)
}

// Status says what is planned, how the last backup went and what is in the folder.
func (s *Scheduler) Status(ctx context.Context) (Status, error) {
	plan, err := s.plan(ctx)
	if err != nil {
		return Status{}, err
	}
	status := Status{Plan: plan.Plan, HasPassword: plan.Passphrase != "", Folder: s.dir, SameDisk: sameDisk(s.dir, s.paths.DataDir)}
	if plan.Enabled {
		status.NextDue = plan.nextAfter(s.now()).Unix()
	}
	var last Last
	from := plan.Since
	if found, err := s.setting(ctx, lastSetting, &last); err != nil {
		return Status{}, err
	} else if found {
		status.Last = &last
		from = max(from, last.At)
	}
	if due := plan.nextAfter(time.Unix(from, 0)); plan.Enabled && !due.IsZero() {
		status.Overdue = s.now().Sub(due) > overdueAfter
	}
	if status.Copies, err = s.copies(); err != nil {
		// The page still shows the plan, and the next backup says what is wrong.
		slog.Warn("the folder for scheduled backups could not be read", "folder", s.dir, "error", err)
		status.Copies = []Copy{}
	}
	return status, nil
}

// Save changes the plan. An empty passphrase keeps the saved backup password.
func (s *Scheduler) Save(ctx context.Context, user string, plan Plan, passphrase string) error {
	if err := plan.check(); err != nil {
		return err
	}
	old, err := s.plan(ctx)
	if err != nil {
		return err
	}
	next := saved{Plan: plan, Passphrase: old.Passphrase, Since: s.now().Unix()}
	if passphrase != "" {
		if err := CheckPassphrase(passphrase); err != nil {
			return err
		}
		next.Passphrase = base64.StdEncoding.EncodeToString(s.box.Seal(passphrase, passphrasePurpose))
	}
	if next.Passphrase == "" {
		return Invalid{"Choose a backup password first."}
	}
	if err := s.setSetting(ctx, planSetting, next); err != nil {
		return err
	}
	result := "off"
	if plan.Enabled {
		result = fmt.Sprintf("on, %s (%s), keeps %d", plan.Time, plan.Zone, plan.Keep)
	}
	if passphrase != "" {
		result += ", new backup password"
	}
	return store.Record(ctx, s.db, user, "change scheduled backups", "IBRAMENU", result)
}

// copies lists the backups in the folder, newest first.
func (s *Scheduler) copies() ([]Copy, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Copy{}, nil
	} else if err != nil {
		return nil, err
	}
	list := []Copy{}
	for _, entry := range entries {
		if !copyName.MatchString(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue // deleted meanwhile
		}
		// The name says when it was made. The file's own date changes when
		// someone copies the folder elsewhere and back.
		made, err := time.ParseInLocation(nameTime, entry.Name(), s.now().Location())
		if err != nil {
			continue
		}
		list = append(list, Copy{Name: entry.Name(), Size: info.Size(), At: made.Unix()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name > list[j].Name })
	return list, nil
}

// Open opens a backup in the folder, to send it to an administrator.
func (s *Scheduler) Open(name string) (*os.File, error) {
	if !copyName.MatchString(name) {
		return nil, ErrNoCopy
	}
	// Never follows a link that someone put in the folder under this name.
	file, err := os.OpenFile(filepath.Join(s.dir, name), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, ErrNoCopy
	}
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, ErrNoCopy
	}
	return file, nil
}

// Run makes a backup into the folder now, with the saved backup password,
// reads it back, and clears away the backups that are older than the plan
// keeps.
func (s *Scheduler) Run(ctx context.Context, user string) (Last, error) {
	return s.run(ctx, user, 0)
}

// run makes a backup. try is 0 for one that a person asked for, and
// otherwise says which try of a planned backup this is.
func (s *Scheduler) run(ctx context.Context, user string, try int) (Last, error) {
	if !s.running.TryLock() {
		return Last{}, ErrBusy
	}
	defer s.running.Unlock()
	plan, err := s.plan(ctx)
	if err != nil {
		return Last{}, err
	}
	if plan.Passphrase == "" {
		return Last{}, Invalid{"Choose a backup password first."}
	}
	var before Last
	if _, err := s.setting(ctx, lastSetting, &before); err != nil {
		return Last{}, err
	}
	last := Last{At: s.now().Unix(), Try: try}
	name, err := s.write(ctx, plan)
	if err == nil {
		last.OK, last.Name, last.Checked = true, name, true
		if err := s.trim(plan.Keep); err != nil {
			// The new backup is safe. Too many old ones is a small problem.
			slog.Warn("older scheduled backups could not be deleted", "folder", s.dir, "error", err)
		}
	} else {
		slog.Error("a backup of IBRAMENU could not be made", "folder", s.dir, "error", err)
		last.Detail = reason(err)
		switch {
		case try > 0 && try <= len(retryWaits):
			last.RetryAt = s.now().Add(retryWaits[try-1]).Unix()
		case try == 0 && !before.OK && before.RetryAt > 0:
			// A person tried in between. The planned backup is still owed.
			last.Try, last.RetryAt = before.Try, before.RetryAt
		}
	}
	// What happened is recorded even when the request that asked is over.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.setSetting(ctx, lastSetting, last); err != nil {
		slog.Error("the result of a backup could not be saved", "error", err)
	}
	result := "ok, read back and checked"
	if !last.OK {
		result = "failed: " + last.Detail
	}
	if err := store.Record(ctx, s.db, user, "back up to the folder", "IBRAMENU", result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
	switch {
	case !last.OK && s.failed != nil && (try <= 1 || last.RetryAt == 0):
		failure := Failure{Reason: last.Detail, Tries: try}
		if last.RetryAt > 0 {
			failure.Wait = time.Unix(last.RetryAt, 0).Sub(s.now())
		}
		s.failed(ctx, failure)
	case last.OK && try > 1 && s.recovered != nil:
		s.recovered(ctx)
	}
	return last, nil
}

// reason says in words for the person why a backup could not be saved.
func reason(err error) string {
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return "The disk is full."
	case errors.Is(err, errReadBack):
		return "The backup was written, but it couldn't be read back, so it wasn't kept. The disk or share of the backup folder may be faulty."
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return "IBRAMENU isn't allowed to write to the backup folder."
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return "The backup folder doesn't exist and couldn't be created."
	case errors.Is(err, errPassphrase):
		return "The saved backup password couldn't be read. Enter it again."
	}
	return "Couldn't save the backup. The server log of IBRAMENU has the details."
}

var (
	errPassphrase = errors.New("the saved backup password could not be read")
	errReadBack   = errors.New("the backup could not be read back")
)

// write makes a backup, reads it back, and puts it in the folder under its
// final name only once it is complete and has passed.
func (s *Scheduler) write(ctx context.Context, plan saved) (string, error) {
	passphrase, err := s.passphrase(plan)
	if err != nil {
		return "", fmt.Errorf("%w: %v", errPassphrase, err)
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return "", err
	}
	name := s.now().Format(nameTime)
	partial, err := s.copyOut(ctx, passphrase)
	if err != nil {
		return "", err
	}
	if s.written != nil {
		s.written(partial)
	}
	if err = s.readBack(partial, passphrase); err != nil {
		err = fmt.Errorf("%w: %w", errReadBack, err)
	} else {
		err = os.Rename(partial, filepath.Join(s.dir, name))
	}
	if err != nil {
		os.Remove(partial)
		return "", err
	}
	return name, nil
}

// copyOut makes a backup and writes it into the folder under a name that
// says it isn't finished. It returns that file's path.
func (s *Scheduler) copyOut(ctx context.Context, passphrase string) (string, error) {
	file, err := Create(ctx, s.db, s.paths, s.version, passphrase)
	if err != nil {
		return "", err
	}
	// Closed before the backup is read back, which needs the room.
	defer file.Close()
	partial, err := os.CreateTemp(s.dir, ".partial-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(partial, file)
	if err == nil {
		err = partial.Sync()
	}
	if closeErr := partial.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(partial.Name())
		return "", err
	}
	return partial.Name(), nil
}

// readBack opens a backup in the folder with the saved backup password,
// unpacks it beside IBRAMENU's data and checks it as a restore would: the
// whole file decrypts, every part is there, the key and the certificate are
// sound, and the database opens, passes SQLite's own check and has an
// account. What it unpacks is removed again. Nothing that IBRAMENU uses is
// touched.
//
// This proves the file as the folder hands it back right now. A disk that
// loses it later, or a share that answers from its memory, is not caught.
func (s *Scheduler) readBack(path, passphrase string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	plain, err := open(file, passphrase)
	if err != nil {
		return err
	}
	// ApplyPending clears a folder of this name that a stop left behind.
	dir, err := os.MkdirTemp(s.paths.DataDir, "backup-check-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	manifest, err := unpack(plain, dir)
	if err != nil {
		return err
	}
	return check(manifest, dir)
}

// trim deletes the oldest backups in the folder until keep are left, and
// what an interrupted backup left behind.
func (s *Scheduler) trim(keep int) error {
	leftovers, _ := filepath.Glob(filepath.Join(s.dir, ".partial-*"))
	for _, leftover := range leftovers {
		os.Remove(leftover)
	}
	list, err := s.copies()
	if err != nil {
		return err
	}
	for i := keep; i < len(list); i++ {
		if err := os.Remove(filepath.Join(s.dir, list[i].Name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Watch makes the backups when their time comes. A backup that was due while
// IBRAMENU was stopped is made once, late. One that fails is tried again
// twice the same day.
func (s *Scheduler) Watch(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		s.look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// look makes a backup if one is due.
func (s *Scheduler) look(ctx context.Context) {
	plan, err := s.plan(ctx)
	if err != nil {
		slog.Error("the plan for scheduled backups could not be read", "error", err)
		return
	}
	if !plan.Enabled {
		return
	}
	// Due counts from the last backup, or from when the plan was saved.
	from := plan.Since
	var last Last
	found, err := s.setting(ctx, lastSetting, &last)
	if err != nil {
		slog.Error("the last scheduled backup could not be read", "error", err)
		return
	}
	if found && last.At > from {
		from = last.At
	}
	try := 1
	if found && !last.OK && last.RetryAt > 0 && last.At >= plan.Since {
		// A planned backup failed and is owed another try. A plan that was
		// saved since then starts afresh.
		if time.Unix(last.RetryAt, 0).After(s.now()) {
			return
		}
		try = last.Try + 1
	} else if due := plan.nextAfter(time.Unix(from, 0)); due.IsZero() || due.After(s.now()) {
		return
	}
	if _, err := s.run(ctx, scheduleUser, try); err != nil && !errors.Is(err, ErrBusy) {
		slog.Error("the scheduled backup could not start", "error", err)
	}
}

// sameDisk says whether a folder is on the same disk as the data folder. A
// folder that does not exist yet counts by the folder it will be made in.
func sameDisk(dir, dataDir string) bool {
	device := func(path string) (uint64, bool) {
		for range 32 {
			var info syscall.Stat_t
			if err := syscall.Stat(path, &info); err == nil {
				return uint64(info.Dev), true //nolint:unconvert // the type differs between systems
			}
			parent := filepath.Dir(path)
			if parent == path {
				break
			}
			path = parent
		}
		return 0, false
	}
	a, okA := device(dir)
	b, okB := device(dataDir)
	// Unknown counts as the same disk: the warning is the safe side.
	return !okA || !okB || a == b
}
