package schedule

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// The part of fakeProxmox that a workflow's snapshots use.

func (f *fakeProxmox) AllGuestAddresses(context.Context, bool) []proxmox.GuestAddresses {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.guests
}

func (f *fakeProxmox) Snapshots(_ context.Context, _ int64, guest int) ([]proxmox.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.snapshots[guest]), nil
}

func (f *fakeProxmox) Act(_ context.Context, id int64, guest int, order proxmox.Order, user string) (proxmox.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.refuse[guest]; err != nil && order.Action == "snapshot" {
		return proxmox.Job{}, err
	}
	if order.Action == "backup" {
		if order.Storage == "gone" {
			return proxmox.Job{}, proxmox.ErrNoStorage
		}
		job := &proxmox.Job{ID: int64(len(f.jobs) + 1), ConnectionID: id, User: user, Action: "backup", Subject: order.Storage, GuestID: guest, State: "running", StartedAt: 1 << 40}
		f.jobs = append(f.jobs, job)
		f.did = append(f.did, fmt.Sprintf("backup of %d to %s (%s) as %s", guest, order.Storage, order.Mode, user))
		return *job, nil
	}
	exists := slices.ContainsFunc(f.snapshots[guest], func(s proxmox.Snapshot) bool { return s.Name == order.Snapshot })
	switch {
	case order.Action == "snapshot" && exists:
		return proxmox.Job{}, proxmox.ErrSnapshotExists
	case order.Action == "delete-snapshot" && !exists:
		return proxmox.Job{}, proxmox.ErrNoSnapshot
	case order.Action == "delete-snapshot" && !order.Confirmed:
		return proxmox.Job{}, proxmox.ErrConfirm
	}
	job := &proxmox.Job{ID: int64(len(f.jobs) + 1), ConnectionID: id, User: user, Action: order.Action, Subject: order.Snapshot, GuestID: guest, State: "running"}
	f.jobs = append(f.jobs, job)
	f.did = append(f.did, fmt.Sprintf("%s %s of %d as %s", order.Action, order.Snapshot, guest, user))
	return *job, nil
}

func (f *fakeProxmox) JobByID(_ context.Context, id int64) (proxmox.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id < 1 || int(id) > len(f.jobs) {
		return proxmox.Job{}, proxmox.ErrNoJob
	}
	job := f.jobs[id-1]
	if job.State == "running" && !f.slow {
		// The task in Proxmox ends.
		job.State = "ok"
		if f.broken[job.GuestID] != "" && job.Action == "snapshot" {
			job.State, job.Detail = "failed", f.broken[job.GuestID]
		}
		if job.Action == "backup" && job.Subject == "full" {
			job.State, job.Detail = "failed", "no space left on device"
		}
		switch {
		case job.State != "ok", job.Action == "backup":
		case job.Action == "snapshot":
			f.taken++
			taken := int64(1000 + f.taken)
			if f.now != nil {
				taken = f.now().Unix()
			}
			f.snapshots[job.GuestID] = append(f.snapshots[job.GuestID], proxmox.Snapshot{Name: job.Subject, Time: taken})
		default:
			f.snapshots[job.GuestID] = slices.DeleteFunc(f.snapshots[job.GuestID], func(s proxmox.Snapshot) bool { return s.Name == job.Subject })
		}
	}
	return *job, nil
}

func (f *fakeProxmox) Jobs(_ context.Context, id int64) ([]proxmox.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var jobs []proxmox.Job
	for _, job := range f.jobs {
		jobs = append([]proxmox.Job{*job}, jobs...)
	}
	return jobs, nil
}

func (f *fakeProxmox) done() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.did, "; ")
}

func (f *fakeProxmox) names(guest int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var names []string
	for _, snapshot := range f.snapshots[guest] {
		names = append(names, snapshot.Name)
	}
	return strings.Join(names, " ")
}

// flowSite is patchSite where alpha and beta are guests 100 and 101 of a
// Proxmox server, and gamma is a machine that Proxmox doesn't know.
func flowSite(t *testing.T) *site {
	st := patchSite(t)
	for i := range st.hosts.list {
		facts := *st.hosts.list[i].Facts
		facts.MACs = []string{fmt.Sprintf("bc:24:11:00:00:%02x", i+1)}
		st.hosts.list[i].Facts = &facts
	}
	st.hosts.services = map[int64][]ops.Service{}
	st.pve.guests = []proxmox.GuestAddresses{
		{Connection: 1, Guest: proxmox.Guest{ID: 100, Name: "alpha-vm", Kind: "vm"}, MACs: []string{"bc:24:11:00:00:01"}},
		{Connection: 1, Guest: proxmox.Guest{ID: 101, Name: "beta-ct", Kind: "container"}, MACs: []string{"aa:aa:aa:aa:aa:aa", "bc:24:11:00:00:02"}},
	}
	st.pve.snapshots = map[int][]proxmox.Snapshot{}
	st.pve.refuse = map[int]error{}
	st.pve.broken = map[int]string{}
	return st
}

// chain is a workflow of all three steps on Monday at 10:00 in Sydney.
func chain() Schedule {
	return Schedule{Name: "Safe updates", Kind: Workflow, Days: []int{1}, Time: "10:00", Zone: "Australia/Sydney",
		Steps: []string{StepCheck, StepSnapshot, StepPatch}, Checks: []string{Health}, AllServers: true, SecurityOnly: true, KeepSnapshots: 2}
}

func TestAWorkflowIsCheckedWhenItIsSaved(t *testing.T) {
	st := flowSite(t)
	for name, change := range map[string]func(*Schedule){
		"one step":           func(s *Schedule) { s.Steps = []string{StepPatch} },
		"an unknown step":    func(s *Schedule) { s.Steps = []string{StepPatch, StepCheck, "reboot"} },
		"a check of Proxmox": func(s *Schedule) { s.Checks = []string{Health, Proxmox} },
		"nothing to check":   func(s *Schedule) { s.Checks = nil },
		"too many snapshots": func(s *Schedule) { s.KeepSnapshots = 11 },
		"no server":          func(s *Schedule) { s.AllServers = false },
	} {
		sch := chain()
		change(&sch)
		if _, err := st.s.Save(t.Context(), "admin", sch); !errors.As(err, new(Invalid)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	sch := chain()
	sch.Enabled = true // asking for it while saving is not enough
	saved := st.save(sch)
	if saved.Enabled || saved.NextDue != 0 || strings.Join(saved.Steps, " ") != "snapshot patch check" {
		t.Fatalf("saved: %+v", saved)
	}
	if !strings.Contains(st.audit(), "workflow (snapshot, then patch, then check; security updates; keeps 2 of its snapshots)") {
		t.Errorf("audit log: %s", st.audit())
	}
	// Steps that a workflow doesn't have leave nothing behind.
	sch = chain()
	sch.Steps = []string{StepSnapshot, StepCheck}
	if saved := st.save(sch); saved.SecurityOnly || saved.KeepSnapshots != 2 {
		t.Errorf("without updates: %+v", saved)
	}
	sch.Steps = []string{StepPatch, StepCheck}
	if saved := st.save(sch); !saved.SecurityOnly || saved.KeepSnapshots != 0 {
		t.Errorf("without snapshots: %+v", saved)
	}
	// Other schedules have no steps.
	check := daily()
	check.Steps = []string{StepSnapshot, StepPatch}
	if saved := st.save(check); len(saved.Steps) != 0 || !saved.Enabled {
		t.Errorf("a check with steps: %+v", saved)
	}
}

func TestAWorkflowTakesSnapshotsThenUpdatesThenChecks(t *testing.T) {
	st := flowSite(t)
	st.on(chain())
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "ok" || runs[0].Kind != Workflow ||
		runs[0].Detail != "2 snapshots taken. Updates installed on 2 servers." {
		t.Fatalf("runs: %+v", runs)
	}
	if got, want := st.pve.done(), "snapshot ibramenu-wf1-run1 of 100 as schedule: Safe updates; snapshot ibramenu-wf1-run1 of 101 as schedule: Safe updates"; got != want {
		t.Errorf("Proxmox was asked for:\n%s\nwant:\n%s", got, want)
	}
	// Only security updates, and never on gamma, which only lets IBRAMENU look.
	if got := st.patcher.done(); !strings.HasSuffix(got, "patch run 1 as schedule: Safe updates (1: openssl=3.0.2, 2: curl=8.5)") ||
		strings.Contains(got, "on 3") {
		t.Errorf("the servers were asked for: %s", got)
	}
	want := `alpha: ok: Snapshot ibramenu-wf1-run1 of alpha-vm (100) was taken before anything was changed.
alpha: info: 1 security update to install. 1 other update skipped, because this schedule only installs security updates.
alpha: ok: Updates installed. The agent is responding, and no service has failed since.
alpha: ok: Its disk is 40% full.
alpha: ok: No failed services.
beta: ok: Snapshot ibramenu-wf1-run1 of beta-ct (101) was taken before anything was changed.
beta: info: 1 update to install.
beta: ok: Updates installed. The agent is responding, and no service has failed since.
beta: ok: Its disk is 40% full.
beta: ok: No failed services.
gamma: info: Skipped: system access on this server is read-only.
gamma: ok: Its disk is 40% full.
gamma: ok: No failed services.`
	if got := st.report(runs[0].ID); got != want {
		t.Errorf("report:\n%s\nwant:\n%s", got, want)
	}
	if runs[0].State == "ok" && runs[0].Attention != 0 {
		t.Errorf("attention: %d", runs[0].Attention)
	}
}

func TestAServerWithoutASnapshotGetsNoUpdates(t *testing.T) {
	st := flowSite(t)
	sch := chain()
	sch.AllServers, sch.Servers = false, []int64{3, 1, 2}
	st.hosts.list[2].Limits = allLimits("manage")
	st.hosts.updates[3] = ops.UpdateList{Updates: []ops.Update{{Name: "bash", New: "5.3", Security: true}}}
	st.pve.broken[100] = proxmox.CantSnapshot{Kind: "vm"}.Error()
	st.on(sch)
	st.clock.set(monday.Add(time.Hour))
	st.tick()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || !strings.HasPrefix(runs[0].Detail, "1 snapshot taken. Updates installed on 1 server.") {
		t.Fatalf("runs: %+v", runs)
	}
	// Only beta is patched: alpha's snapshot failed, and gamma is no guest.
	if got := st.patcher.done(); !strings.HasSuffix(got, "patch run 1 as schedule: Safe updates (2: curl=8.5)") || strings.Contains(got, "lists on 1") || strings.Contains(got, "lists on 3") {
		t.Errorf("the servers were asked for: %s", got)
	}
	report := st.report(runs[0].ID)
	for _, line := range []string{
		"gamma: attention: Skipped: IBRAMENU couldn't match this server to a guest on a connected Proxmox server, so there was no snapshot to take first.",
		"alpha: attention: Skipped: nothing was changed on this server, because alpha-vm (100) can't be snapshotted first. " +
			"Proxmox can't take snapshots of this virtual machine. That usually means one of its disks is in raw format",
		"(in Proxmox: Hardware, Disk Action, Move Storage). Or change this workflow to take a backup where Proxmox can't take a snapshot.",
		"beta: ok: Updates installed.",
		"alpha: ok: No failed services.", // it is still checked
	} {
		if !strings.Contains(report, line) {
			t.Errorf("the report lacks %q:\n%s", line, report)
		}
	}

	// A guest that Proxmox refuses to snapshot is skipped in the same way.
	st.pve.broken[100] = ""
	st.pve.refuse[100] = proxmox.MissingRight{Right: "VM.Snapshot"}
	if _, err := st.s.RunNow(t.Context(), 1, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if report := st.report(st.runs()[0].ID); !strings.Contains(report, "alpha: attention: Skipped: couldn't take a snapshot of alpha-vm (100), so nothing was changed on this server.") ||
		!strings.Contains(report, "VM.Snapshot") {
		t.Errorf("report:\n%s", report)
	}

	// Proxmox says beforehand that it can't, and no task is started.
	st.pve.refuse[100] = proxmox.CantSnapshot{Kind: "container"}
	if _, err := st.s.RunNow(t.Context(), 1, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if report := st.report(st.runs()[0].ID); !strings.Contains(report, "alpha: attention: Skipped: nothing was changed on this server, because alpha-vm (100) can't be snapshotted first. "+
		"Proxmox can't take snapshots of this container.") || !strings.Contains(report, "or remove the bind mount. Or change this workflow to take a backup where Proxmox can't take a snapshot.") {
		t.Errorf("report:\n%s", report)
	}
}

func TestAWorkflowDeletesOnlyItsOwnOlderSnapshots(t *testing.T) {
	st := flowSite(t)
	sch := chain()
	sch.Steps = []string{StepSnapshot, StepCheck}
	saved := st.save(sch)
	// Three earlier runs of this workflow took a snapshot of alpha each.
	at := func(minutes int) int64 { return st.clock.now().Add(time.Duration(minutes) * time.Minute).Unix() }
	st.pve.snapshots[100] = []proxmox.Snapshot{
		{Name: "ibramenu-wf1-run3", Time: at(30)}, {Name: "before-upgrade", Time: at(40)}, {Name: "ibramenu-wf1-run7", Time: at(70)},
		{Name: "ibramenu-wf2-run8", Time: at(80)}, {Name: "ibramenu-wf1-run9", Time: at(90)},
	}
	for run, minutes := range map[int]int{3: 30, 7: 70, 9: 90} {
		st.earlierRun(saved, int64(run), at(minutes))
	}
	st.clock.set(st.clock.now().Add(2 * time.Hour))
	// A person runs it, with the schedule off.
	if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if got, want := st.pve.names(100), "before-upgrade ibramenu-wf2-run8 ibramenu-wf1-run9 ibramenu-wf1-run10"; got != want {
		t.Errorf("snapshots of 100: %s, want %s", got, want)
	}
	if got := st.pve.names(101); got != "ibramenu-wf1-run10" {
		t.Errorf("snapshots of 101: %s", got)
	}
	runs := st.runs()
	if report := st.report(runs[0].ID); !strings.Contains(report, "alpha: ok: Deleted 2 older snapshots that this workflow took earlier. It keeps the latest 2.") {
		t.Errorf("report:\n%s", report)
	}
	if runs[0].StartedBy != "admin" || st.patcher.done() != "" {
		t.Errorf("run: %+v, %s", runs[0], st.patcher.done())
	}

	// Told to keep them all, it deletes nothing.
	saved.KeepSnapshots = 0
	st.save(saved)
	if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if got := st.pve.names(101); got != "ibramenu-wf1-run10 ibramenu-wf1-run11" {
		t.Errorf("snapshots of 101: %s", got)
	}
}

func TestAWorkflowGoesOnAfterARestartAndDoesNothingTwice(t *testing.T) {
	st := flowSite(t)
	st.pve.slow = true
	st.patcher.keep = true
	st.on(chain())
	st.clock.set(monday.Add(time.Hour))

	// IBRAMENU stops while Proxmox takes the first snapshot.
	ctx, stop := context.WithCancel(t.Context())
	st.s.Tick(ctx)
	until(t, "the first snapshot is asked for", func() bool { return strings.Contains(st.pve.done(), "of 100") })
	stop()
	st.s.working.Wait()
	if runs := st.runs(); len(runs) != 1 || runs[0].State != "running" || runs[0].Detail != "Step 1 of 3: taking snapshots" {
		t.Fatalf("after the first stop: %+v", runs)
	}

	// It starts again, waits for that snapshot and takes the second. Then
	// it stops while the updates are under way.
	st.pve.mu.Lock()
	st.pve.slow = false
	st.pve.mu.Unlock()
	second := New(st.db, fakeLinux{st.hosts, st.patcher}, st.pve)
	second.now, second.poll = st.clock.now, 5*time.Millisecond
	ctx, stop = context.WithCancel(t.Context())
	second.Tick(ctx)
	until(t, "the patch run starts", func() bool { return strings.Contains(st.patcher.done(), "patch run 1") })
	stop()
	second.working.Wait()
	if runs := st.runs(); runs[0].State != "running" || runs[0].Detail != "Step 2 of 3: installing updates" {
		t.Fatalf("after the second stop: %+v", runs)
	}

	// It starts once more and follows the same patch run to its end.
	third := New(st.db, fakeLinux{st.hosts, st.patcher}, st.pve)
	third.now, third.poll = st.clock.now, 5*time.Millisecond
	third.Tick(t.Context())
	st.patcher.mu.Lock()
	st.patcher.end(st.patcher.runs[1], "ok", 2)
	st.patcher.mu.Unlock()
	third.working.Wait()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "ok" || runs[0].Detail != "2 snapshots taken. Updates installed on 2 servers." {
		t.Fatalf("runs: %+v", runs)
	}
	if got := st.pve.done(); strings.Count(got, "snapshot ") != 2 {
		t.Errorf("Proxmox was asked for: %s", got)
	}
	if got := st.patcher.done(); strings.Count(got, "patch run") != 1 {
		t.Errorf("the servers were asked for: %s", got)
	}
	if report := st.report(runs[0].ID); strings.Count(report, "alpha: ok: Snapshot") != 1 || strings.Count(report, "alpha: info: 1 security update to install") != 1 {
		t.Errorf("report:\n%s", report)
	}
}

func TestAWorkflowThatWouldStartMuchLaterIsMissed(t *testing.T) {
	st := flowSite(t)
	st.on(chain())
	// IBRAMENU comes back three hours after the planned time.
	st.clock.set(monday.Add(4 * time.Hour))
	st.tick()
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "missed" || runs[0].Detail != "IBRAMENU wasn't running at the planned time, so nothing was done." {
		t.Fatalf("runs: %+v", runs)
	}
	if st.pve.done() != "" || st.patcher.done() != "" {
		t.Errorf("something was done: %s, %s", st.pve.done(), st.patcher.done())
	}
	// A person may still run it.
	if _, err := st.s.RunNow(t.Context(), 1, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if runs := st.runs(); runs[0].State != "ok" {
		t.Errorf("run now: %+v", runs[0])
	}
}

func TestTurningAWorkflowOffStopsItsUpdates(t *testing.T) {
	st := flowSite(t)
	st.patcher.keep = true
	sch := st.on(chain())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context())
	until(t, "the patch run starts", func() bool { return strings.Contains(st.patcher.done(), "patch run 1") })
	if _, err := st.s.SetEnabled(t.Context(), sch.ID, "admin", false); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	runs := st.runs()
	if runs[0].State != "attention" || !strings.Contains(runs[0].Detail, "Updates installed on 1 server.") ||
		!strings.HasSuffix(runs[0].Detail, "It stopped early, because the workflow was turned off.") {
		t.Fatalf("runs: %+v", runs)
	}
	if got := st.patcher.done(); !strings.HasSuffix(got, "stop patch run 1 as schedule: Safe updates") {
		t.Errorf("the servers were asked for: %s", got)
	}
	// What was not patched is not checked either: the run has stopped.
	if report := st.report(runs[0].ID); strings.Contains(report, "failed services") {
		t.Errorf("report:\n%s", report)
	}
}

func TestAWorkflowWaitsForAnotherPatchRun(t *testing.T) {
	st := flowSite(t)
	st.patcher.other = true
	sch := chain()
	sch.Steps = []string{StepPatch, StepCheck}
	st.on(sch)
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context())
	until(t, "the lists are fetched", func() bool { return strings.Contains(st.patcher.done(), "fetch lists on 2") })
	// Hours later the other run is still going.
	st.clock.set(monday.Add(4 * time.Hour))
	st.s.working.Wait()
	runs := st.runs()
	if runs[0].State != "attention" || runs[0].Detail != "No updates were installed. 2 things need attention." {
		t.Fatalf("runs: %+v", runs)
	}
	if report := st.report(runs[0].ID); !strings.Contains(report, "beta: attention: Its updates weren't installed. Another patch run was still in progress after 2 hours.") {
		t.Errorf("report:\n%s", report)
	}
}

func TestAWorkflowBacksUpWhatCannotBeSnapshotted(t *testing.T) {
	st := flowSite(t)
	sch := chain()
	sch.AllServers, sch.Servers = false, []int64{1, 2}
	sch.Protect, sch.BackupStorage = ProtectEither, "pbs"
	// Proxmox says beforehand that beta cannot have a snapshot.
	st.pve.refuse[101] = proxmox.CantSnapshot{Kind: "container"}
	st.on(sch)
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "ok" || runs[0].Detail != "1 snapshot taken. 1 backup made. Updates installed on 2 servers." {
		t.Fatalf("runs: %+v", runs)
	}
	if got, want := st.pve.done(), "snapshot ibramenu-wf1-run1 of 100 as schedule: Safe updates; backup of 101 to pbs (snapshot) as schedule: Safe updates"; got != want {
		t.Errorf("Proxmox was asked for:\n%s\nwant:\n%s", got, want)
	}
	report := st.report(runs[0].ID)
	for _, line := range []string{
		"alpha: ok: Snapshot ibramenu-wf1-run1 of alpha-vm (100) was taken before anything was changed.",
		"beta: ok: Proxmox can't take snapshots of beta-ct (101), so it was backed up to pbs before anything was changed.",
		"beta: ok: Updates installed.",
	} {
		if !strings.Contains(report, line) {
			t.Errorf("the report lacks %q:\n%s", line, report)
		}
	}
	if !strings.Contains(st.audit(), "keeps 2 of its snapshots; backs up what can't be snapshotted to pbs)") {
		t.Errorf("audit log: %s", st.audit())
	}

	// The same when only the task in Proxmox finds out.
	st.pve.refuse[101] = nil
	st.pve.broken[101] = proxmox.CantSnapshot{Kind: "container"}.Error()
	if _, err := st.s.RunNow(t.Context(), 1, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if run := st.runs()[0]; !strings.HasPrefix(run.Detail, "1 snapshot taken. 1 backup made.") {
		t.Errorf("run: %+v", run)
	}
}

func TestAWorkflowThatOnlyBacksUp(t *testing.T) {
	st := flowSite(t)
	sch := chain()
	sch.AllServers, sch.Servers = false, []int64{1, 2}
	sch.Protect, sch.BackupStorage = ProtectBackup, "full"
	st.hosts.updates[1] = ops.UpdateList{Updates: []ops.Update{{Name: "bash", New: "5.3", Security: true}}}
	saved := st.on(sch)
	if saved.KeepSnapshots != 0 {
		t.Errorf("a workflow without snapshots keeps %d", saved.KeepSnapshots)
	}
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	// A backup that fails leaves the server alone, as a failed snapshot does.
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || !strings.HasPrefix(runs[0].Detail, "No backup was made. No updates were installed.") {
		t.Fatalf("runs: %+v", runs)
	}
	if got := st.patcher.done(); strings.Contains(got, "patch run") {
		t.Errorf("the servers were asked for: %s", got)
	}
	if report := st.report(runs[0].ID); !strings.Contains(report, "alpha: attention: Skipped: the backup of alpha-vm (100) to full failed, so nothing was changed on this server. no space left on device") {
		t.Errorf("report:\n%s", report)
	}

	// A storage that the guest's node doesn't have is explained.
	sch.ID, sch.BackupStorage = saved.ID, "gone"
	st.save(sch)
	if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if report := st.report(st.runs()[0].ID); !strings.Contains(report, "Skipped: couldn't back up alpha-vm (100) to gone, so nothing was changed on this server. This storage can't hold a backup of this guest.") {
		t.Errorf("report:\n%s", report)
	}

	// And one that works.
	sch.BackupStorage = "backups"
	st.save(sch)
	if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	run := st.runs()[0]
	if run.State != "ok" || run.Detail != "2 backups made. Updates installed on 2 servers." {
		t.Errorf("run: %+v", run)
	}
	if report := st.report(run.ID); !strings.Contains(report, "alpha: ok: alpha-vm (100) was backed up to backups before anything was changed.") {
		t.Errorf("report:\n%s", report)
	}

	for name, change := range map[string]func(*Schedule){
		"no storage":         func(s *Schedule) { s.BackupStorage = "" },
		"an odd storage":     func(s *Schedule) { s.BackupStorage = "a b;c" },
		"an unknown protect": func(s *Schedule) { s.Protect = "pray" },
	} {
		other := sch
		change(&other)
		if _, err := st.s.Save(t.Context(), "admin", other); !errors.As(err, new(Invalid)) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// earlierRun saves a finished run of a workflow with a number of its own.
func (st *site) earlierRun(sch Schedule, id, started int64) {
	st.t.Helper()
	_, err := st.db.Exec(`INSERT INTO schedule_runs (id, schedule_id, schedule_name, kind, started_by, due_at, started_at, finished_at, state)
		VALUES (?, ?, ?, 'workflow', 'schedule', ?, ?, ?, 'ok')`, id, sch.ID, sch.Name, started, started, started+60)
	if err != nil {
		st.t.Fatal(err)
	}
}

// Before numbers were given out only once, a new workflow could get the
// number of a removed one, and with it the removed one's snapshots. They
// are still on people's guests, under the name that the new workflow uses.
func TestAWorkflowLeavesTheSnapshotsOfARemovedWorkflowWithItsNumber(t *testing.T) {
	st := flowSite(t)
	at := func(minutes int) int64 { return st.clock.now().Add(time.Duration(minutes) * time.Minute).Unix() }
	// A workflow that kept all its snapshots ran twice and was removed.
	old := chain()
	old.Name, old.KeepSnapshots = "Keep everything", 0
	st.earlierRun(Schedule{ID: 1, Name: old.Name}, 1, at(-3000))
	st.earlierRun(Schedule{ID: 1, Name: old.Name}, 2, at(-2000))
	st.pve.snapshots[100] = []proxmox.Snapshot{{Name: "ibramenu-wf1-run1", Time: at(-3000)}, {Name: "ibramenu-wf1-run2", Time: at(-2000)}}
	// A snapshot with a number that no run has, and one that is older than its run.
	st.pve.snapshots[101] = []proxmox.Snapshot{{Name: "ibramenu-wf1-run77", Time: at(-500)}, {Name: "ibramenu-wf1-run3", Time: at(-400)}}

	// The new workflow has the same number and keeps one snapshot.
	sch := chain()
	sch.Steps, sch.KeepSnapshots = []string{StepSnapshot, StepCheck}, 1
	saved := st.save(sch)
	if saved.ID != 1 {
		t.Fatalf("the workflow got number %d, and this test needs 1", saved.ID)
	}
	for i := 0; i < 2; i++ {
		st.clock.set(st.clock.now().Add(time.Hour))
		if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); err != nil {
			t.Fatal(err)
		}
		st.s.working.Wait()
	}
	if got, want := st.pve.names(100), "ibramenu-wf1-run1 ibramenu-wf1-run2 ibramenu-wf1-run4"; got != want {
		t.Errorf("snapshots of 100: %s, want %s", got, want)
	}
	if got, want := st.pve.names(101), "ibramenu-wf1-run77 ibramenu-wf1-run3 ibramenu-wf1-run4"; got != want {
		t.Errorf("snapshots of 101: %s, want %s", got, want)
	}
	report := st.report(st.runs()[0].ID)
	for _, want := range []string{
		"alpha: ok: Deleted 1 older snapshot that this workflow took earlier. It keeps the latest 1.",
		"alpha: info: Left 2 snapshots alone (ibramenu-wf1-run1, ibramenu-wf1-run2): they're named like this workflow's, but IBRAMENU has no record of taking them. Delete them on the Proxmox page if you don't need them.",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
}

// The danger this guards against: a server that was taken over reports a
// neighbour's hardware address, and the workflow snapshots, backs up and
// prunes the neighbour's guest in its name.
func TestAWorkflowOnlyActsOnTheGuestAServerWasLinkedTo(t *testing.T) {
	st := flowSite(t)
	sch := chain()
	sch.Steps = []string{StepSnapshot, StepCheck}
	st.on(sch)
	st.clock.set(monday.Add(time.Hour))
	st.tick()
	if got, want := st.pve.done(), "snapshot ibramenu-wf1-run1 of 100 as schedule: Safe updates; snapshot ibramenu-wf1-run1 of 101 as schedule: Safe updates"; got != want {
		t.Fatalf("the first run asked Proxmox for:\n%s", got)
	}

	// beta now reports alpha's address and not its own.
	facts := *st.hosts.list[1].Facts
	facts.MACs = []string{"bc:24:11:00:00:01"}
	st.hosts.list[1].Facts = &facts
	if _, err := st.s.RunNow(t.Context(), 1, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	// Guest 100 got one more snapshot, for alpha. Nothing was done to any
	// guest for beta.
	if got := strings.TrimPrefix(st.pve.done(), "snapshot ibramenu-wf1-run1 of 100 as schedule: Safe updates; snapshot ibramenu-wf1-run1 of 101 as schedule: Safe updates; "); got != "snapshot ibramenu-wf1-run2 of 100 as schedule: Safe updates" {
		t.Errorf("the second run asked Proxmox for: %s", got)
	}
	report := st.report(st.runs()[0].ID)
	if want := "beta: attention: Skipped: this server has a network hardware address of a Proxmox guest that it isn't linked to, so there was no snapshot to take first. " +
		"An administrator can confirm the guest on the Linux servers page."; !strings.Contains(report, want) {
		t.Errorf("the report lacks %q:\n%s", want, report)
	}
}
