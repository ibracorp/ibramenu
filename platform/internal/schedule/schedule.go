// Package schedule runs maintenance at planned times: checks that only look
// and write a report of what needs attention, patch windows that install
// waiting updates, and workflows that chain such steps on each server. What
// changes a server runs only once a person has turned it on.
package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/guestlink"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// Kinds of schedule.
const (
	// Check only looks, and writes a report.
	Check = "check"
	// Patch installs waiting updates on Linux servers, one after the other,
	// inside a maintenance window. It is off until a person turns it on.
	Patch = "patch"
	// Workflow chains steps on each of its Linux servers: see workflow.go.
	// It is off until a person turns it on.
	Workflow = "workflow"
)

// What a check can look at.
const (
	Health  = "health"  // connection, disk, failed services, a restart that is needed
	Updates = "updates" // package updates that are waiting
	Docker  = "docker"  // containers in trouble and newer images
	Proxmox = "proxmox" // nodes, storage and guests that no backup job covers
)

// AllChecks lists what a check can look at, in the order of a report.
var AllChecks = []string{Health, Updates, Docker, Proxmox}

const (
	// MaxSchedules is the most schedules that can be saved.
	MaxSchedules = 50
	maxName      = 60 // characters
	// keepRuns is how many runs stay in the history.
	keepRuns = 500
	// lateAfter is how much later than planned a run may start before its
	// result says so.
	lateAfter = 5 * time.Minute
	// checkTime is the longest that one check may take.
	checkTime = 15 * time.Minute
	// tickEvery is how often the schedules are looked at.
	tickEvery = 15 * time.Second
	// The shortest and longest maintenance window, in minutes.
	MinWindow = 15
	MaxWindow = 12 * 60
)

// These errors are written for the person.
var (
	ErrNotFound = errors.New("That schedule no longer exists.")
	ErrNoRun    = errors.New("That result no longer exists.")
	ErrRunning  = errors.New("This schedule is running right now. Wait for it to finish.")
	ErrTooMany  = fmt.Errorf("You can have up to %d schedules. Remove one first.", MaxSchedules)
	ErrWindow   = errors.New("Updates are only installed inside the schedule's window, so this can't be run now. To patch now, use a patch run on the Linux servers page.")
)

// Invalid says what is wrong with a schedule that a person entered.
type Invalid struct{ Text string }

func (e Invalid) Error() string { return e.Text }

// ForPerson reports whether the text of an error is meant for the person.
func ForPerson(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrNoRun) || errors.Is(err, ErrRunning) || errors.Is(err, ErrTooMany) ||
		errors.Is(err, ErrWindow) || errors.As(err, new(Invalid))
}

// Schedule is maintenance that runs on chosen days of the week at one time.
type Schedule struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Kind is "check" or "patch".
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
	// Days are the days of the week it runs on: 0 is Sunday, 6 Saturday.
	Days []int `json:"days"`
	// Time is the time of day as "HH:MM", in the time zone Zone, such as
	// "Australia/Sydney".
	Time string `json:"time"`
	Zone string `json:"zone"`
	// Checks is what a check looks at: "health", "updates", "docker", "proxmox".
	Checks []string `json:"checks"`
	// AllServers means every Linux server, also the ones added later.
	// Otherwise Servers lists the numbers of the chosen ones.
	// A patch takes the chosen servers in this order, and all servers by name.
	AllServers bool    `json:"allServers"`
	Servers    []int64 `json:"servers"`
	// WindowMinutes is, for a patch, how long after its start a further
	// server may still be begun. A server that is being patched then finishes.
	WindowMinutes int `json:"windowMinutes,omitempty"`
	// SecurityOnly means that a patch, or the updates of a workflow, installs
	// only security updates.
	SecurityOnly bool `json:"securityOnly,omitempty"`
	// Steps is what a workflow does on each server, in this order:
	// "snapshot", "patch", "apps", "check".
	Steps []string `json:"steps,omitempty"`
	// KeepSnapshots is how many of the snapshots that a workflow took are kept
	// on each guest. Older ones are deleted. 0 keeps them all.
	KeepSnapshots int `json:"keepSnapshots,omitempty"`
	// Protect is how the step "snapshot" protects a server before anything
	// is changed: "snapshot", "backup", or "either", which takes a snapshot
	// where Proxmox can and a backup where it cannot. BackupStorage is the
	// storage in Proxmox that backups go to.
	Protect       string `json:"protect,omitempty"`
	BackupStorage string `json:"backupStorage,omitempty"`
	// NextDue is the Unix time of the next run. 0 while it is off.
	NextDue int64 `json:"nextDue,omitempty"`
	// NoServers is true when it needs chosen servers and none of them are
	// left in IBRAMENU. It can't be turned on until servers are chosen.
	NoServers bool `json:"noServers,omitempty"`
	// CreatedAt is the Unix time at which it was added.
	CreatedAt int64 `json:"-"`
	// LastRun is how it went the last time.
	LastRun *Run `json:"lastRun,omitempty"`
}

// Run is one time that a schedule ran, or should have run and did not.
type Run struct {
	ID           int64  `json:"id"`
	ScheduleID   int64  `json:"scheduleId"`
	ScheduleName string `json:"scheduleName"`
	Kind         string `json:"kind"`
	// StartedBy is "schedule", or the name of the person who asked for it now.
	StartedBy string `json:"startedBy"`
	// Unix times. DueAt is when it was planned.
	DueAt      int64 `json:"dueAt"`
	StartedAt  int64 `json:"startedAt"`
	FinishedAt int64 `json:"finishedAt,omitempty"`
	// State is "running", "ok", "attention" (it found something a person
	// should look at), "failed", "missed" or "skipped". The last two never ran.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// Attention is how many things need attention.
	Attention int `json:"attention"`
	// Report is what was found. Lists of runs leave it out.
	Report *Report `json:"report,omitempty"`
	// Slow is true for a run that is still going long after it should have
	// ended: see SlowAt.
	Slow bool `json:"slow,omitempty"`
	// windowEnd is the Unix time at which a patch window closes. 0 otherwise.
	windowEnd int64
}

// How long a run may take before it counts as hanging. Nothing is ended
// then: a person is told, because ending a run half-way through a server's
// updates could do more harm than waiting.
const (
	// A check gives up by itself after checkTime, so this only catches one
	// that IBRAMENU itself is stuck on.
	slowCheck = time.Hour
	// A patch window begins no server after its end, and one server's
	// updates may take up to 70 minutes.
	slowPatch = 2 * time.Hour
	// A workflow waits for Proxmox however long a snapshot or backup takes,
	// and up to two hours for someone else's patch run.
	slowWorkflow = 6 * time.Hour
)

// SlowAt is the time from which a run that is still going counts as hanging.
func (r Run) SlowAt() time.Time {
	started := time.Unix(r.StartedAt, 0)
	switch r.Kind {
	case Patch:
		return time.Unix(max(r.windowEnd, r.StartedAt), 0).Add(slowPatch)
	case Workflow:
		return started.Add(slowWorkflow)
	}
	return started.Add(slowCheck)
}

// mark notes on a run whether it hangs.
func (s *Service) mark(run *Run) {
	run.Slow = run.State == "running" && !s.now().Before(run.SlowAt())
}

// Hosts is what a schedule needs from the Linux servers.
type Hosts interface {
	List(ctx context.Context) ([]hosts.Host, error)
	Services(ctx context.Context, id int64) ([]ops.Service, error)
	Updates(ctx context.Context, id int64) (ops.UpdateList, error)
	Docker(ctx context.Context, id int64) (hosts.DockerView, error)
	DockerImageCheck(ctx context.Context, id int64) (ops.ImageCheck, error)
}

// Patcher is what a patch window needs from the Linux servers on top of
// that. Checks never use it.
type Patcher interface {
	FetchLists(ctx context.Context, id int64, user string) (hosts.Job, error)
	Job(ctx context.Context, id int64) (hosts.Job, error)
	StartPatchRunWith(ctx context.Context, user string, targets []hosts.PatchTarget, also func(tx *sql.Tx, run int64) error) (hosts.PatchRun, error)
	PatchRunByID(ctx context.Context, id int64) (hosts.PatchRun, error)
	StopPatchRun(ctx context.Context, id int64, user string) error
}

// Linux is everything the schedules need from the Linux servers.
type Linux interface {
	Hosts
	Patcher
	Apps
}

// Servers is what a schedule needs from the Proxmox connections. Checks only
// use the first three, which read. The rest is for the snapshots of a workflow.
type Servers interface {
	List(ctx context.Context) ([]proxmox.Connection, error)
	Inventory(ctx context.Context, id int64) (proxmox.Inventory, error)
	NodeUpdates(ctx context.Context, id int64) ([]proxmox.NodeUpdates, error)
	AllGuestAddresses(ctx context.Context, fresh bool) []proxmox.GuestAddresses
	Snapshots(ctx context.Context, id int64, guestID int) ([]proxmox.Snapshot, error)
	Act(ctx context.Context, id int64, guestID int, order proxmox.Order, user string) (proxmox.Job, error)
	JobByID(ctx context.Context, id int64) (proxmox.Job, error)
	Jobs(ctx context.Context, id int64) ([]proxmox.Job, error)
}

// Service keeps the schedules and runs them.
type Service struct {
	db *sql.DB
	// links remembers which Proxmox guest each Linux server is.
	links   *guestlink.Service
	hosts   Hosts
	patcher Patcher
	apps    Apps
	proxmox Servers
	now     func() time.Time
	// poll is how often a patch window looks at what it waits for.
	poll time.Duration

	mu sync.Mutex
	// active holds the runs that are being worked on.
	active map[int64]bool
	// working counts them, so that a test can wait for them.
	working sync.WaitGroup
	// stop ends when IBRAMENU stops. Nil until Watch runs.
	stop context.Context
	// ended is told how every run ended, with its report. Nil: nobody asks.
	ended func(context.Context, Run)
	// wait says that no run should start or go on yet. Nil: never.
	wait func(context.Context) bool
	// crashes counts, for each run, how often working on it crashed.
	crashes map[int64]int
	// slow is told once about each run that hangs, and told holds the runs
	// it has heard about. Nil: nobody asks.
	slow func(context.Context, Run)
	told map[int64]bool
}

// OnSlow names who is told about a run that is still going long after it
// should have ended. Each run is told once as long as IBRAMENU keeps
// running, and once more after a restart. Call it before Watch.
func (s *Service) OnSlow(tell func(context.Context, Run)) { s.slow = tell }

// WaitWhile names what the schedules wait for before they start or pick up
// a run: while it reports true, nothing runs by itself. IBRAMENU uses it
// right after a start, until the Linux servers have found it again. A run
// that a person starts does not wait. Call it before Watch.
func (s *Service) WaitWhile(busy func(context.Context) bool) { s.wait = busy }

// OnEnd names who is told how each run ended: one that finished, with its
// report, and one that was missed. Call it before Watch.
func (s *Service) OnEnd(tell func(context.Context, Run)) { s.ended = tell }

// New returns a Service.
func New(db *sql.DB, linux Linux, servers Servers) *Service {
	return &Service{db: db, links: guestlink.New(db), hosts: linux, patcher: linux, apps: linux, proxmox: servers, now: time.Now, poll: 2 * time.Second, active: map[int64]bool{}, crashes: map[int64]int{}, told: map[int64]bool{}}
}

func (s *Service) audit(ctx context.Context, user, action, target, result string) {
	slog.Info("audit", "user", user, "action", action, "target", target, "result", result)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.Record(ctx, s.db, user, action, target, result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
}

// cleanName makes a name that a person typed safe to save and show.
func cleanName(name string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, name)), " ")
}

// minuteOf reads "HH:MM".
func minuteOf(text string) (int, bool) {
	t, err := time.Parse("15:04", text)
	if err != nil || len(text) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func timeOf(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

func bitsOf(days []int) int {
	bits := 0
	for _, day := range days {
		bits |= 1 << day
	}
	return bits
}

func daysOf(bits int) []int {
	days := []int{}
	for day := range 7 {
		if bits&(1<<day) != 0 {
			days = append(days, day)
		}
	}
	return days
}

// location is a schedule's time zone. A zone that this computer does not
// know any more counts as UTC, so that the schedule still runs.
func location(zone string) *time.Location {
	if loc, err := time.LoadLocation(zone); err == nil {
		return loc
	}
	return time.UTC
}

// nextAfter is the first time after a given one that a schedule is due.
//
// Where the clocks go forward and the time of day does not exist, it runs
// that much later. Where they go back and it exists twice, it runs once.
func nextAfter(days []int, minute int, loc *time.Location, after time.Time) time.Time {
	local := after.In(loc)
	for add := range 9 {
		due := time.Date(local.Year(), local.Month(), local.Day()+add, minute/60, minute%60, 0, 0, loc)
		// The day is asked for as planned: a time that moved past midnight
		// still belongs to its day.
		day := time.Date(local.Year(), local.Month(), local.Day()+add, 12, 0, 0, 0, loc).Weekday()
		if due.After(after) && slices.Contains(days, int(day)) {
			return due
		}
	}
	return time.Time{} // no day was chosen
}

// check reads a schedule that a person entered, and says what is wrong with it.
func (s *Schedule) check() error {
	s.Name = cleanName(s.Name)
	if s.Name == "" || len([]rune(s.Name)) > maxName {
		return Invalid{fmt.Sprintf("Give the schedule a name of up to %d characters.", maxName)}
	}
	if s.Kind != Check && s.Kind != Patch && s.Kind != Workflow {
		return Invalid{"Unknown schedule type."}
	}
	if err := s.checkSteps(); err != nil {
		return err
	}
	slices.Sort(s.Days)
	s.Days = slices.Compact(s.Days)
	if len(s.Days) == 0 || s.Days[0] < 0 || s.Days[len(s.Days)-1] > 6 {
		return Invalid{"Choose at least one day of the week."}
	}
	if _, ok := minuteOf(s.Time); !ok {
		return Invalid{"Enter the time as hours and minutes, such as 03:30."}
	}
	// "Local" would mean this computer's zone, which is often not the person's.
	if _, err := time.LoadLocation(s.Zone); err != nil || s.Zone == "" || s.Zone == "Local" || len(s.Zone) > 64 {
		return Invalid{"That isn't a valid time zone. For example: Australia/Sydney."}
	}
	if s.Kind == Check || s.has(StepCheck) {
		chosen := []string{}
		for _, name := range AllChecks {
			if slices.Contains(s.Checks, name) {
				chosen = append(chosen, name)
			}
		}
		if len(chosen) == 0 || len(chosen) != len(slices.Compact(slices.Sorted(slices.Values(s.Checks)))) {
			return Invalid{"Choose at least one thing to check."}
		}
		// A workflow follows its servers, and Proxmox is not one of them.
		if s.Kind == Workflow && slices.Contains(chosen, Proxmox) {
			return Invalid{"A workflow checks its Linux servers. To check Proxmox, add a scheduled check."}
		}
		s.Checks = chosen
	} else {
		s.Checks = []string{}
	}
	switch s.Kind {
	case Check:
		s.WindowMinutes, s.SecurityOnly = 0, false
	case Workflow:
		s.WindowMinutes = 0
		if !s.has(StepPatch) {
			s.SecurityOnly = false
		}
	default:
		if s.WindowMinutes < MinWindow || s.WindowMinutes > MaxWindow {
			return Invalid{fmt.Sprintf("The window must be between %d minutes and %d hours.", MinWindow, MaxWindow/60)}
		}
	}
	if s.Servers == nil || s.AllServers {
		s.Servers = []int64{}
	}
	seen := map[int64]bool{}
	for _, id := range s.Servers {
		if seen[id] || id <= 0 {
			return Invalid{"Choose each server only once."}
		}
		seen[id] = true
	}
	if len(s.Servers) > hosts.MaxPatchServers {
		return Invalid{fmt.Sprintf("Choose at most %d servers.", hosts.MaxPatchServers)}
	}
	// A check of Proxmox alone needs no Linux server.
	if !s.AllServers && len(s.Servers) == 0 && !slices.Equal(s.Checks, []string{Proxmox}) {
		return Invalid{"Choose at least one server, or all of them."}
	}
	return nil
}

const scheduleColumns = "id, name, kind, enabled, days, minute, zone, checks, all_servers, servers, next_due, window_minutes, security_only, steps, keep_snapshots, protect, backup_storage, created_at"

func scanSchedule(row interface{ Scan(...any) error }) (Schedule, error) {
	var sch Schedule
	var days, minute int
	var checks, servers, steps string
	if err := row.Scan(&sch.ID, &sch.Name, &sch.Kind, &sch.Enabled, &days, &minute, &sch.Zone, &checks, &sch.AllServers, &servers, &sch.NextDue,
		&sch.WindowMinutes, &sch.SecurityOnly, &steps, &sch.KeepSnapshots, &sch.Protect, &sch.BackupStorage, &sch.CreatedAt); err != nil {
		return Schedule{}, err
	}
	if steps != "" {
		sch.Steps = strings.Split(steps, ",")
	}
	sch.Days, sch.Time = daysOf(days), timeOf(minute)
	sch.Checks = []string{}
	if checks != "" {
		sch.Checks = strings.Split(checks, ",")
	}
	sch.Servers = []int64{}
	json.Unmarshal([]byte(servers), &sch.Servers)
	sch.NoServers = sch.noServers()
	return sch, nil
}

// needsServers reports whether the schedule does anything on Linux servers.
// A check of Proxmox alone does not.
func (s Schedule) needsServers() bool {
	return s.Kind != Check || !slices.Equal(s.Checks, []string{Proxmox})
}

// noServers reports whether the schedule names its servers and has none
// left, so that a run of it could do nothing.
func (s Schedule) noServers() bool {
	return !s.AllServers && len(s.Servers) == 0 && s.needsServers()
}

// ErrNoServers is the answer to turning on a schedule that has no servers.
var ErrNoServers = Invalid{"None of the servers chosen for this schedule are left in IBRAMENU. Edit it and choose its servers first."}

// removedServers is the entry in a report for the chosen servers that are
// no longer in IBRAMENU. A run must never end as "ok" when it did nothing
// on a server that a person chose for it. ok is false if every chosen
// server is still there.
func removedServers(sch Schedule, list []hosts.Host, check string) (sys System, ok bool) {
	if sch.AllServers || !sch.needsServers() {
		return System{}, false
	}
	gone := 0
	for _, id := range sch.Servers {
		if !slices.ContainsFunc(list, func(host hosts.Host) bool { return host.ID == id }) {
			gone++
		}
	}
	sys = System{Kind: "linux", Name: "Removed servers", Findings: []Finding{}}
	switch {
	case len(sch.Servers) == 0:
		sys.add(Attention, check, "None of the servers chosen for this schedule are left in IBRAMENU, so it did nothing. Edit the schedule and choose its servers.")
	case gone == len(sch.Servers):
		sys.add(Attention, check, "All of the servers chosen for this schedule were removed from IBRAMENU, so it did nothing. Edit the schedule and choose its servers.")
	case gone > 0:
		sys.add(Attention, check, "%s chosen for this schedule %s removed from IBRAMENU. Edit the schedule to choose its servers again.",
			count(gone, "server", "servers"), map[bool]string{true: "was", false: "were"}[gone == 1])
	default:
		return System{}, false
	}
	return sys, true
}

// ServerRemoved takes a Linux server that was removed from IBRAMENU out of
// every schedule that names it. A schedule that is left with no server is
// turned off, because it could only run and do nothing, and the audit log
// says so. name is what the server was called.
func (s *Service) ServerRemoved(ctx context.Context, id int64, name, user string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT "+scheduleColumns+" FROM schedules WHERE all_servers = 0 ORDER BY id")
	if err != nil {
		return err
	}
	var changed []Schedule
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return err
		}
		if slices.Contains(sch.Servers, id) {
			changed = append(changed, sch)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var off []string
	for i := range changed {
		sch := &changed[i]
		sch.Servers = slices.DeleteFunc(sch.Servers, func(server int64) bool { return server == id })
		servers, err := json.Marshal(sch.Servers)
		if err != nil {
			return err
		}
		if sch.noServers() && sch.Enabled {
			sch.Enabled, sch.NextDue = false, 0
			off = append(off, sch.Name)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE schedules SET servers = ?, enabled = ?, next_due = ? WHERE id = ?", string(servers), sch.Enabled, sch.NextDue, sch.ID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, sch := range changed {
		s.audit(ctx, user, "change schedule", sch.Name, "ok: "+name+" was removed from IBRAMENU, so it was taken out of this schedule")
	}
	for _, schedule := range off {
		s.audit(ctx, user, "turn off schedule", schedule, "ok: none of the servers chosen for it are left in IBRAMENU")
	}
	return nil
}

func (s *Service) schedule(ctx context.Context, id int64) (Schedule, error) {
	sch, err := scanSchedule(s.db.QueryRowContext(ctx, "SELECT "+scheduleColumns+" FROM schedules WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, ErrNotFound
	}
	return sch, err
}

// List returns every schedule by name, each with its last run.
func (s *Service) List(ctx context.Context) ([]Schedule, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+scheduleColumns+" FROM schedules ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	list := []Schedule{}
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, sch)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range list {
		run, err := scanRun(s.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM schedule_runs WHERE schedule_id = ? ORDER BY id DESC LIMIT 1", list[i].ID))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		s.mark(&run)
		list[i].LastRun = &run
	}
	return list, nil
}

// due is when a schedule runs next, as a Unix time, or 0 if it is off.
func (s *Service) due(sch Schedule) int64 {
	if !sch.Enabled {
		return 0
	}
	minute, _ := minuteOf(sch.Time)
	return nextAfter(sch.Days, minute, location(sch.Zone), s.now()).Unix()
}

// Get returns one schedule.
func (s *Service) Get(ctx context.Context, id int64) (Schedule, error) { return s.schedule(ctx, id) }

// Save adds a schedule, or changes the one with the same number.
//
// A patch and a workflow are always saved turned off: a new one, and one that
// was changed, because then it is no longer what the person turned on. Only
// SetEnabled turns it on.
func (s *Service) Save(ctx context.Context, user string, in Schedule) (Schedule, error) {
	if err := in.check(); err != nil {
		return Schedule{}, err
	}
	if in.Kind != Check {
		in.Enabled = false
	}
	minute, _ := minuteOf(in.Time)
	servers, err := json.Marshal(in.Servers)
	if err != nil {
		return Schedule{}, err
	}
	in.NextDue = s.due(in)
	values := []any{in.Name, in.Kind, in.Enabled, bitsOf(in.Days), minute, in.Zone, strings.Join(in.Checks, ","), in.AllServers, string(servers), in.NextDue,
		in.WindowMinutes, in.SecurityOnly, strings.Join(in.Steps, ","), in.KeepSnapshots, in.Protect, in.BackupStorage}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Schedule{}, err
	}
	defer tx.Rollback()
	action := "change schedule"
	if in.ID == 0 {
		action = "add schedule"
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM schedules").Scan(&count); err != nil {
			return Schedule{}, err
		}
		if count >= MaxSchedules {
			return Schedule{}, ErrTooMany
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO schedules (name, kind, enabled, days, minute, zone, checks, all_servers, servers, next_due,
			window_minutes, security_only, steps, keep_snapshots, protect, backup_storage, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(values, user, s.now().Unix())...)
		if err != nil {
			return Schedule{}, err
		}
		if in.ID, err = result.LastInsertId(); err != nil {
			return Schedule{}, err
		}
		in.CreatedAt = s.now().Unix()
	} else {
		// The kind stays: what a schedule may do never changes under its name.
		result, err := tx.ExecContext(ctx, `UPDATE schedules SET name = ?, enabled = ?, days = ?, minute = ?, zone = ?, checks = ?, all_servers = ?,
			servers = ?, next_due = ?, window_minutes = ?, security_only = ?, steps = ?, keep_snapshots = ?, protect = ?, backup_storage = ? WHERE id = ? AND kind = ?`, append(append(values[:1:1], values[2:]...), in.ID, in.Kind)...)
		if err != nil {
			return Schedule{}, err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return Schedule{}, ErrNotFound
		}
	}
	if err := tx.Commit(); err != nil {
		return Schedule{}, err
	}
	s.audit(ctx, user, action, in.Name, "ok: "+describe(in))
	return in, nil
}

var dayNames = [...]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

// describe says in a few words when a schedule runs, for the audit log.
func describe(sch Schedule) string {
	days := "every day"
	if len(sch.Days) < 7 {
		names := []string{}
		for _, day := range sch.Days {
			names = append(names, dayNames[day])
		}
		days = strings.Join(names, " ")
	}
	state := "on"
	if !sch.Enabled {
		state = "off"
	}
	kind := sch.Kind
	if sch.Kind == Workflow {
		kind = "workflow (" + strings.Join(sch.Steps, ", then ")
		if sch.has(StepPatch) && sch.SecurityOnly {
			kind += "; security updates"
		} else if sch.has(StepPatch) {
			kind += "; all updates"
		}
		if sch.snapshots() && sch.KeepSnapshots > 0 {
			kind += fmt.Sprintf("; keeps %d of its snapshots", sch.KeepSnapshots)
		}
		if sch.backups() {
			kind += "; " + map[string]string{ProtectBackup: "backs up", ProtectEither: "backs up what can't be snapshotted"}[sch.Protect] + " to " + sch.BackupStorage
		}
		kind += ")"
	}
	if sch.Kind == Patch {
		kind = fmt.Sprintf("patch (all updates, window of %d minutes)", sch.WindowMinutes)
		if sch.SecurityOnly {
			kind = fmt.Sprintf("patch (security updates, window of %d minutes)", sch.WindowMinutes)
		}
	}
	return fmt.Sprintf("%s, %s at %s %s, %s", kind, days, sch.Time, sch.Zone, state)
}

// SetEnabled turns a schedule on or off. Off, it never runs by itself.
func (s *Service) SetEnabled(ctx context.Context, id int64, user string, on bool) (Schedule, error) {
	sch, err := s.schedule(ctx, id)
	if err != nil {
		return Schedule{}, err
	}
	if on && sch.noServers() {
		return Schedule{}, ErrNoServers
	}
	sch.Enabled = on
	sch.NextDue = s.due(sch)
	if _, err := s.db.ExecContext(ctx, "UPDATE schedules SET enabled = ?, next_due = ? WHERE id = ?", on, sch.NextDue, id); err != nil {
		return Schedule{}, err
	}
	action := "turn off schedule"
	if on {
		action = "turn on schedule"
	}
	s.audit(ctx, user, action, sch.Name, "ok")
	return sch, nil
}

// Remove forgets a schedule. Its results stay in the history. It returns
// the schedule's name.
func (s *Service) Remove(ctx context.Context, id int64, user string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, "DELETE FROM schedules WHERE id = ? RETURNING name", id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	s.audit(ctx, user, "remove schedule", name, "ok")
	return name, nil
}
