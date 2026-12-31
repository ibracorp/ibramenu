package schedule

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// fakePatcher stands in for the part of the Linux servers that changes them.
type fakePatcher struct {
	db  *sql.DB
	now func() time.Time
	mu  sync.Mutex
	// What it was asked to do, in order.
	did  []string
	runs map[int64]*hosts.PatchRun
	jobs map[int64]hosts.Job
	// other is true while a patch run of someone else is under way.
	other bool
	// busy lists the servers on which another change is under way.
	busy map[int64]bool
	// slowLists keeps the fetching of package lists going until it is closed.
	slowLists chan struct{}
	// keep leaves a new patch run under way. Otherwise it ends well at once.
	keep bool
	// reboot marks the servers that need a restart after their updates.
	reboot map[int64]bool
	// What the step "apps" of a workflow sees: see apps_test.go.
	apps     map[int64][]hosts.HostApp
	appStop  map[string]string // the app's update doesn't pass the server's check
	appFail  map[string]string // the app's update fails on the server
	slowApps bool              // an app's update stays under way
}

func (f *fakePatcher) done() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.did, "; ")
}

func (f *fakePatcher) FetchLists(_ context.Context, id int64, user string) (hosts.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy[id] {
		return hosts.Job{}, hosts.ErrBusy
	}
	f.did = append(f.did, fmt.Sprintf("fetch lists on %d as %s", id, user))
	job := hosts.Job{ID: int64(len(f.jobs) + 1), HostID: id, State: "running"}
	f.jobs[job.ID] = job
	return job, nil
}

func (f *fakePatcher) Job(_ context.Context, id int64) (hosts.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	job := f.jobs[id]
	if job.Action == hosts.AppUpdate {
		if f.slowApps {
			return job, nil
		}
		job.State = "ok"
		if why, failed := f.appFail[job.Subject]; failed {
			job.State, job.Detail = "failed", why
		}
		return job, nil
	}
	if f.slowLists != nil {
		select {
		case <-f.slowLists:
		default:
			return job, nil
		}
	}
	job.State = "ok"
	return job, nil
}

func (f *fakePatcher) StartPatchRunWith(ctx context.Context, user string, targets []hosts.PatchTarget, also func(*sql.Tx, int64) error) (hosts.PatchRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.other {
		return hosts.PatchRun{}, hosts.ErrPatchRunning
	}
	for _, run := range f.runs {
		if run.State == "running" {
			return hosts.PatchRun{}, hosts.ErrPatchRunning
		}
	}
	run := &hosts.PatchRun{ID: int64(len(f.runs) + 1), User: user, State: "running"}
	var what []string
	for _, target := range targets {
		var names []string
		for _, pkg := range target.Packages {
			names = append(names, pkg.Name+"="+pkg.Version)
		}
		what = append(what, fmt.Sprintf("%d: %s", target.HostID, strings.Join(names, " ")))
		run.Steps = append(run.Steps, hosts.PatchStep{HostID: target.HostID, HostName: fmt.Sprintf("server %d", target.HostID),
			Packages: len(target.Packages), State: "waiting"})
	}
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		return hosts.PatchRun{}, err
	}
	defer tx.Rollback()
	if err := also(tx, run.ID); err != nil {
		return hosts.PatchRun{}, err
	}
	if err := tx.Commit(); err != nil {
		return hosts.PatchRun{}, err
	}
	f.did = append(f.did, fmt.Sprintf("patch run %d as %s (%s)", run.ID, user, strings.Join(what, ", ")))
	f.runs[run.ID] = run
	if !f.keep {
		f.end(run, "ok", len(run.Steps))
	}
	return *run, nil
}

// end finishes a run: the first servers are done, and the rest untouched.
func (f *fakePatcher) end(run *hosts.PatchRun, state string, done int) {
	run.State = state
	for i := range run.Steps {
		step := &run.Steps[i]
		if i < done {
			step.State, step.Detail = "ok", "Updates installed. The agent is responding, and no service has failed since."
			step.RebootRequired = f.reboot[step.HostID]
		} else {
			step.State, step.Detail = "skipped", "Not touched, because the run was stopped."
		}
	}
}

func (f *fakePatcher) PatchRunByID(_ context.Context, id int64) (hosts.PatchRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run, ok := f.runs[id]
	if !ok {
		return hosts.PatchRun{}, hosts.ErrNotFound
	}
	copied := *run
	copied.Steps = append([]hosts.PatchStep(nil), run.Steps...)
	return copied, nil
}

func (f *fakePatcher) StopPatchRun(_ context.Context, id int64, user string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did = append(f.did, fmt.Sprintf("stop patch run %d as %s", id, user))
	// The server that is being patched finishes, the others are left alone.
	f.end(f.runs[id], "stopped", 1)
	f.runs[id].Detail = "Stopped by " + user + "."
	return nil
}

// weekly is a patch window on Monday at 10:00 in Sydney, one hour long,
// for security updates on every server.
func weekly() Schedule {
	return Schedule{Name: "Weekly patch", Kind: Patch, Days: []int{1}, Time: "10:00", Zone: "Australia/Sydney",
		AllServers: true, WindowMinutes: 60, SecurityOnly: true}
}

// patchSite has three servers: alpha and beta allow changes and have updates
// waiting, and gamma only lets IBRAMENU look.
func patchSite(t *testing.T) *site {
	st := newSite(t)
	facts := &ops.SystemFacts{DiskTotal: 100 << 30, DiskUsed: 40 << 30}
	st.hosts.list = []hosts.Host{
		{ID: 1, Name: "alpha", Connected: true, Limits: allLimits("manage"), Facts: facts},
		{ID: 2, Name: "beta", Connected: true, Limits: allLimits("manage"), Facts: facts},
		{ID: 3, Name: "gamma", Connected: true, Limits: allLimits("read-only"), Facts: facts},
	}
	st.hosts.updates = map[int64]ops.UpdateList{
		1: {Updates: []ops.Update{{Name: "openssl", New: "3.0.2", Security: true}, {Name: "vim", New: "9.1"}}},
		2: {Updates: []ops.Update{{Name: "curl", New: "8.5", Security: true}}},
	}
	return st
}

// on saves a patch window and turns it on, as a person does in two steps.
func (st *site) on(sch Schedule) Schedule {
	st.t.Helper()
	saved := st.save(sch)
	on, err := st.s.SetEnabled(st.t.Context(), saved.ID, "admin", true)
	if err != nil {
		st.t.Fatal(err)
	}
	return on
}

func (st *site) report(id int64) string {
	st.t.Helper()
	run, err := st.s.Run(st.t.Context(), id)
	if err != nil {
		st.t.Fatal(err)
	}
	if run.Report == nil {
		return ""
	}
	var lines []string
	for _, system := range run.Report.Systems {
		for _, finding := range system.Findings {
			lines = append(lines, system.Name+": "+finding.Level+": "+finding.Text)
		}
	}
	return strings.Join(lines, "\n")
}

// until waits for something that happens in the background.
func until(t *testing.T, what string, ready func() bool) {
	t.Helper()
	for range 1000 {
		if ready() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("it never happened: %s", what)
}

func TestNothingIsInstalledUntilAPersonTurnsThePatchOn(t *testing.T) {
	st := patchSite(t)
	sch := weekly()
	sch.Enabled = true // asking for it while saving is not enough
	saved := st.save(sch)
	if saved.Enabled || saved.NextDue != 0 {
		t.Fatalf("a new patch window is on: %+v", saved)
	}
	st.clock.set(monday.Add(time.Hour))
	st.tick()
	if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); !errors.Is(err, ErrWindow) {
		t.Errorf("run now: %v", err)
	}
	if runs := st.runs(); len(runs) != 0 || st.patcher.done() != "" {
		t.Fatalf("it ran: %+v, %s", runs, st.patcher.done())
	}

	// Turned on, it is planned. Changed, it is off again.
	on, err := st.s.SetEnabled(t.Context(), saved.ID, "admin", true)
	if err != nil || !on.Enabled || on.NextDue != monday.Add(7*24*time.Hour+time.Hour).Unix() {
		t.Fatalf("turned on: %+v, %v", on, err)
	}
	on.AllServers, on.Servers, on.SecurityOnly = false, []int64{2, 1}, false
	changed := st.save(on)
	if changed.Enabled || changed.NextDue != 0 {
		t.Errorf("a changed patch window is still on: %+v", changed)
	}
	if log := st.audit(); !strings.Contains(log, "admin | change schedule | Weekly patch | ok: patch (all updates, window of 60 minutes), Mon at 10:00 Australia/Sydney, off") {
		t.Errorf("audit log:\n%s", log)
	}
}

func TestAPatchWindowInstallsWhatIsWaiting(t *testing.T) {
	st := patchSite(t)
	st.patcher.reboot = map[int64]bool{2: true}
	st.hosts.list = append(st.hosts.list, hosts.Host{ID: 4, Name: "delta", Limits: allLimits("manage")})
	st.on(weekly())
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	// Lists are fetched only where changes are allowed, and only security updates are approved.
	want := "fetch lists on 1 as schedule: Weekly patch; fetch lists on 2 as schedule: Weekly patch; " +
		"patch run 1 as schedule: Weekly patch (1: openssl=3.0.2, 2: curl=8.5)"
	if got := st.patcher.done(); got != want {
		t.Errorf("done:\n%s\nwant:\n%s", got, want)
	}
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Detail != "Updates installed on 2 servers. 1 server needs a reboot." {
		t.Fatalf("runs: %+v", runs)
	}
	wantReport := `alpha: info: 1 security update to install. 1 other update skipped, because this schedule only installs security updates.
beta: info: 1 update to install.
gamma: info: Skipped: system access on this server is read-only.
delta: attention: Skipped: its agent is offline.
server 1: ok: Updates installed. The agent is responding, and no service has failed since.
server 2: ok: Updates installed. The agent is responding, and no service has failed since.
server 2: attention: It needs a reboot to finish these updates. IBRAMENU never reboots a server on its own.`
	if got := st.report(runs[0].ID); got != wantReport {
		t.Errorf("report:\n%s\nwant:\n%s", got, wantReport)
	}
	if log := st.audit(); !strings.Contains(log, "schedule: Weekly patch | scheduled patch | Weekly patch | attention: Updates installed on 2 servers.") {
		t.Errorf("audit log:\n%s", log)
	}
}

func TestChosenServersArePatchedInTheirOrder(t *testing.T) {
	st := patchSite(t)
	sch := weekly()
	sch.AllServers, sch.Servers, sch.SecurityOnly = false, []int64{3, 2, 1}, false
	st.on(sch)
	st.clock.set(monday.Add(time.Hour))
	st.tick()
	if got := st.patcher.done(); !strings.HasSuffix(got, "(2: curl=8.5, 1: openssl=3.0.2 vim=9.1)") {
		t.Errorf("done: %s", got)
	}
	// A server that was chosen by name and does not allow changes needs a look.
	runs := st.runs()
	if runs[0].State != "attention" || !strings.Contains(st.report(runs[0].ID), "gamma: attention: Skipped: system access on this server is read-only.") {
		t.Errorf("run: %+v\n%s", runs[0], st.report(runs[0].ID))
	}
}

func TestNothingWaitingMeansNothingIsStarted(t *testing.T) {
	st := patchSite(t)
	st.hosts.updates = map[int64]ops.UpdateList{1: {Updates: []ops.Update{{Name: "vim", New: "9.1"}}}, 2: {Busy: true}}
	st.patcher.busy = map[int64]bool{}
	st.on(weekly())
	st.clock.set(monday.Add(time.Hour))
	st.tick()
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Detail != "Nothing was installed. 1 server was skipped." ||
		strings.Contains(st.patcher.done(), "patch run") {
		t.Fatalf("runs: %+v, %s", runs, st.patcher.done())
	}
	want := `alpha: ok: No pending security updates. 1 other update not installed, because this schedule only installs security updates.
beta: attention: Skipped: another process is using the package manager on this server.
gamma: info: Skipped: system access on this server is read-only.`
	if got := st.report(runs[0].ID); got != want {
		t.Errorf("report:\n%s", got)
	}
}

func TestTheWindowEndsAndNoFurtherServerIsBegun(t *testing.T) {
	st := patchSite(t)
	st.patcher.keep = true
	st.on(weekly())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context())
	until(t, "the patch run starts", func() bool { return strings.Contains(st.patcher.done(), "patch run 1") })
	time.Sleep(30 * time.Millisecond)
	if strings.Contains(st.patcher.done(), "stop") {
		t.Fatalf("stopped inside the window: %s", st.patcher.done())
	}
	st.clock.set(monday.Add(2 * time.Hour))
	st.s.working.Wait()
	if got := st.patcher.done(); !strings.HasSuffix(got, "stop patch run 1 as schedule: Weekly patch") {
		t.Errorf("done: %s", got)
	}
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Detail != "Updates installed on 1 server. Then the window ended, so 1 server was skipped." {
		t.Fatalf("runs: %+v", runs)
	}
}

func TestAWindowThatPassedWhileIbramenuWasOffIsMissed(t *testing.T) {
	st := patchSite(t)
	st.on(weekly())
	// The window was 10:00 to 11:00. IBRAMENU is back at 11:00.
	st.clock.set(monday.Add(2 * time.Hour))
	st.tick()
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "missed" || runs[0].Detail != "IBRAMENU wasn't running during this window, so nothing was installed." ||
		st.patcher.done() != "" {
		t.Fatalf("runs: %+v, %s", runs, st.patcher.done())
	}
	// Back inside the window, it runs with the time that is left.
	list, _ := st.s.List(t.Context())
	if want := monday.Add(7*24*time.Hour + time.Hour).Unix(); list[0].NextDue != want {
		t.Fatalf("next window: %s", time.Unix(list[0].NextDue, 0).In(sydney))
	}
	st.clock.set(monday.Add(7*24*time.Hour + time.Hour + 40*time.Minute))
	st.tick()
	if runs = st.runs(); len(runs) != 2 || runs[0].State != "ok" || !strings.HasSuffix(runs[0].Detail, "It ran later than planned, because IBRAMENU wasn't running at that time.") {
		t.Fatalf("runs: %+v", runs)
	}
}

func TestAnotherPatchRunDuringTheWholeWindow(t *testing.T) {
	st := patchSite(t)
	st.patcher.other = true
	st.on(weekly())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context())
	until(t, "the lists are fetched", func() bool { return strings.Contains(st.patcher.done(), "fetch lists on 2") })
	time.Sleep(30 * time.Millisecond)
	if runs := st.runs(); runs[0].State != "running" {
		t.Fatalf("it gave up inside the window: %+v", runs)
	}
	st.clock.set(monday.Add(2 * time.Hour))
	st.s.working.Wait()
	runs := st.runs()
	if runs[0].State != "missed" || runs[0].Detail != "Nothing was installed: the window ended before the updates could start." ||
		strings.Contains(st.patcher.done(), "patch run") {
		t.Fatalf("runs: %+v, %s", runs, st.patcher.done())
	}
}

func TestARestartDuringAPatchWindowStartsNothingTwice(t *testing.T) {
	st := patchSite(t)
	st.patcher.keep = true
	st.patcher.slowLists = make(chan struct{})
	st.on(weekly())
	st.clock.set(monday.Add(time.Hour))

	// IBRAMENU stops while the first server fetches its lists.
	ctx, stop := context.WithCancel(t.Context())
	st.s.Tick(ctx)
	until(t, "the lists are fetched", func() bool { return strings.Contains(st.patcher.done(), "fetch lists on 1") })
	stop()
	st.s.working.Wait()
	if runs := st.runs(); len(runs) != 1 || runs[0].State != "running" || strings.Contains(st.patcher.done(), "patch run") {
		t.Fatalf("after the first stop: %+v, %s", runs, st.patcher.done())
	}

	// It starts again and plans again. Then it stops while the updates are under way.
	close(st.patcher.slowLists)
	second := New(st.db, fakeLinux{st.hosts, st.patcher}, st.pve)
	second.now, second.poll = st.clock.now, 5*time.Millisecond
	ctx, stop = context.WithCancel(t.Context())
	second.Tick(ctx)
	until(t, "the patch run starts", func() bool { return strings.Contains(st.patcher.done(), "patch run 1") })
	stop()
	second.working.Wait()

	// The third start follows the same patch run to its end.
	third := New(st.db, fakeLinux{st.hosts, st.patcher}, st.pve)
	third.now, third.poll = st.clock.now, 5*time.Millisecond
	third.Tick(t.Context())
	st.patcher.mu.Lock()
	st.patcher.end(st.patcher.runs[1], "ok", 2)
	st.patcher.mu.Unlock()
	third.working.Wait()
	if got := strings.Count(st.patcher.done(), "patch run"); got != 1 {
		t.Errorf("%d patch runs were started, want 1: %s", got, st.patcher.done())
	}
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "ok" || runs[0].Detail != "Updates installed on 2 servers." {
		t.Fatalf("runs: %+v", runs)
	}
	if got := st.report(runs[0].ID); !strings.Contains(got, "beta: info: 1 update to install.") || !strings.Contains(got, "server 2: ok: Updates installed.") {
		t.Errorf("report:\n%s", got)
	}
}

func TestTurningAPatchOffStopsIt(t *testing.T) {
	st := patchSite(t)
	st.patcher.keep = true
	sch := st.on(weekly())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context())
	until(t, "the patch run starts", func() bool { return strings.Contains(st.patcher.done(), "patch run 1") })
	if _, err := st.s.SetEnabled(t.Context(), sch.ID, "admin", false); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	runs := st.runs()
	if runs[0].State != "attention" ||
		runs[0].Detail != "Updates installed on 1 server. Then the schedule was turned off or removed, so 1 server was skipped." {
		t.Fatalf("runs: %+v", runs)
	}
}

func TestAFailedPatchRunIsReported(t *testing.T) {
	st := patchSite(t)
	st.patcher.keep = true
	st.on(weekly())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context())
	until(t, "the patch run starts", func() bool { return strings.Contains(st.patcher.done(), "patch run 1") })
	st.patcher.mu.Lock()
	run := st.patcher.runs[1]
	run.State, run.Detail = "failed", "Stopped at server 1. Post-update health check: these services have failed since: nginx.service."
	run.Steps[0].State, run.Steps[0].Detail = "failed", "Post-update health check: these services have failed since: nginx.service."
	run.Steps[1].State, run.Steps[1].Detail = "skipped", "Not touched, because the run stopped at server 1."
	st.patcher.mu.Unlock()
	st.s.working.Wait()
	runs := st.runs()
	if runs[0].State != "failed" || !strings.HasPrefix(runs[0].Detail, "Stopped at server 1. Post-update health check") {
		t.Fatalf("runs: %+v", runs)
	}
	if got := st.report(runs[0].ID); !strings.Contains(got, "server 1: attention: Failed. Post-update health check") ||
		!strings.Contains(got, "server 2: attention: Not touched, because the run stopped at server 1.") {
		t.Errorf("report:\n%s", got)
	}
}
