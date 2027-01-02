package schedule

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

func (f *fakePatcher) Apps(_ context.Context, id int64) (hosts.HostApps, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return hosts.HostApps{Apps: append([]hosts.HostApp{}, f.apps[id]...)}, nil
}

func (f *fakePatcher) AppPlan(_ context.Context, id int64, app, mode string, values map[string]string, skipData bool) (ops.AppPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if mode != ops.AppUpdate || values != nil || skipData {
		return ops.AppPlan{}, fmt.Errorf("a workflow asked for %s with %v, skipData %v", mode, values, skipData)
	}
	if why, stop := f.appStop[app]; stop {
		return ops.AppPlan{Checks: []ops.AppCheck{{State: ops.CheckOK, Text: "Docker is working."}, {State: ops.CheckStop, Text: why}}}, nil
	}
	return ops.AppPlan{OK: true, Images: []string{"example/" + app + ":1 -> example/" + app + ":2"}}, nil
}

func (f *fakePatcher) AppApply(_ context.Context, id int64, user, app, mode, recipe string, values map[string]string, skipData bool) (hosts.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	known, ok := hosts.CatalogueEntry(app)
	if !ok || recipe != known.Recipe || mode != ops.AppUpdate || values != nil || skipData {
		return hosts.Job{}, fmt.Errorf("a workflow asked for %s of %s from recipe %s", mode, app, recipe)
	}
	if f.busy[id] {
		return hosts.Job{}, hosts.ErrBusy
	}
	f.did = append(f.did, fmt.Sprintf("update %s on %d as %s", app, id, user))
	job := hosts.Job{ID: int64(len(f.jobs) + 1), HostID: id, User: user, Action: hosts.AppUpdate, Subject: known.Name, State: "running", StartedAt: f.now().Unix()}
	f.jobs[job.ID] = job
	if _, fails := f.appFail[known.Name]; !fails {
		for i := range f.apps[id] {
			if f.apps[id][i].ID == app {
				f.apps[id][i].UpdateReady = false
			}
		}
	}
	return job, nil
}

func (f *fakePatcher) Jobs(_ context.Context, id int64) ([]hosts.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var list []hosts.Job
	for _, job := range f.jobs {
		if job.HostID == id {
			list = append(list, job)
		}
	}
	return list, nil
}

func hostApp(id string, ready bool) hosts.HostApp {
	known, _ := hosts.CatalogueEntry(id)
	return hosts.HostApp{App: ops.App{ID: id, State: ops.AppInstalled}, Name: known.Name, UpdateReady: ready}
}

// appSite is flowSite with apps: Vaultwarden and Radarr on alpha have an
// update ready, Dozzle there is up to date, and Sonarr on beta waits for its
// agent. gamma lets IBRAMENU look and nothing else.
func appSite(t *testing.T) *site {
	st := flowSite(t)
	waiting := hostApp("sonarr", false)
	waiting.UpdateWaits = true
	st.patcher.apps = map[int64][]hosts.HostApp{
		1: {hostApp("vaultwarden", true), hostApp("dozzle", false), hostApp("radarr", true)},
		2: {waiting},
	}
	st.patcher.appStop, st.patcher.appFail = map[string]string{}, map[string]string{}
	return st
}

// appNight updates apps and nothing else, on Monday at 10:00 in Sydney.
func appNight() Schedule {
	return Schedule{Name: "App updates", Kind: Workflow, Days: []int{1}, Time: "10:00", Zone: "Australia/Sydney", Steps: []string{StepApps}, AllServers: true}
}

func TestAppUpdatesCanBeAWorkflowOfTheirOwn(t *testing.T) {
	st := appSite(t)
	saved := st.save(appNight())
	if saved.Enabled || len(saved.Checks) != 0 || saved.Protect != "" {
		t.Fatalf("saved: %+v", saved)
	}
	// Any other step alone belongs to another kind of schedule.
	for _, step := range []string{StepSnapshot, StepPatch, StepCheck} {
		alone := appNight()
		alone.Steps, alone.Checks = []string{step}, []string{Health}
		if _, err := st.s.Save(t.Context(), "admin", alone); err == nil || !strings.Contains(err.Error(), "or only app updates") {
			t.Errorf("%s alone: %v", step, err)
		}
	}
	// The steps are saved in the order they run.
	all := chain()
	all.Steps = []string{StepCheck, StepApps, StepPatch, StepSnapshot}
	if got := strings.Join(st.save(all).Steps, ","); got != "snapshot,patch,apps,check" {
		t.Errorf("steps: %s", got)
	}
}

func TestAWorkflowUpdatesTheAppsThatHaveAnUpdateReady(t *testing.T) {
	st := appSite(t)
	st.on(appNight())
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Detail != "2 apps updated. 1 thing needs attention." {
		t.Fatalf("runs: %+v", runs)
	}
	// By name, one after the other, as the schedule, and never on a server that only lets IBRAMENU look.
	if got, want := st.patcher.done(), "update radarr on 1 as schedule: App updates; update vaultwarden on 1 as schedule: App updates"; got != want {
		t.Errorf("the servers were asked for:\n%s\nwant:\n%s", got, want)
	}
	want := `alpha: info: Radarr was updated (example/radarr:1 -> example/radarr:2). A restore point was saved first, so you can undo it on the Apps page.
alpha: info: Vaultwarden was updated (example/vaultwarden:1 -> example/vaultwarden:2). A restore point was saved first, so you can undo it on the Apps page.
beta: attention: The update for Sonarr can't be installed until the agent on this server is updated.
gamma: info: Its apps weren't updated: Docker access on this server is read-only.`
	if got := st.report(runs[0].ID); got != want {
		t.Errorf("report:\n%s\nwant:\n%s", got, want)
	}

	// The next time there is nothing left to do.
	st.clock.set(monday.Add(7*24*time.Hour + time.Hour + time.Minute))
	st.patcher.apps[2] = nil
	st.tick()
	runs = st.runs()
	if len(runs) != 2 || runs[0].State != "ok" || runs[0].Detail != "No apps were updated." || strings.Count(st.patcher.done(), "update ") != 2 {
		t.Fatalf("the second run: %+v, asked for %s", runs[0], st.patcher.done())
	}
	if got := st.report(runs[0].ID); !strings.Contains(got, "alpha: ok: No app updates to install.") {
		t.Errorf("report:\n%s", got)
	}
}

func TestAFailedAppUpdateStopsTheUpdatesOfThatServer(t *testing.T) {
	st := appSite(t)
	st.patcher.apps[2] = []hosts.HostApp{hostApp("jellyfin", true)}
	st.patcher.appFail["Radarr"] = "Radarr didn't answer after the update, so the earlier version was put back."
	st.on(appNight())
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Detail != "1 app updated. 1 thing needs attention." {
		t.Fatalf("runs: %+v", runs)
	}
	want := `alpha: attention: The update of Radarr failed. Radarr didn't answer after the update, so the earlier version was put back. Look at it on the Apps page. 1 other app update on this server was skipped.
beta: info: Jellyfin was updated (example/jellyfin:1 -> example/jellyfin:2). A restore point was saved first, so you can undo it on the Apps page.
gamma: info: Its apps weren't updated: Docker access on this server is read-only.`
	if got := st.report(runs[0].ID); got != want {
		t.Errorf("report:\n%s\nwant:\n%s", got, want)
	}
	if got := st.patcher.done(); strings.Contains(got, "vaultwarden") {
		t.Errorf("the servers were asked for: %s", got)
	}
}

func TestWhatAWorkflowLeavesToAPerson(t *testing.T) {
	st := appSite(t)
	// Authentik's recipe says to update it by hand. Vaultwarden's doesn't pass the server's check.
	st.patcher.apps[1] = []hosts.HostApp{hostApp("authentik", true), hostApp("vaultwarden", true), hostApp("radarr", true)}
	st.patcher.appStop["vaultwarden"] = "There isn't enough free space to copy the app's data before the update."
	st.hosts.list[2].Limits = allLimits("manage")
	only := appNight()
	only.AllServers, only.Servers = false, []int64{1}
	st.on(only)
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Detail != "1 app updated. 2 things need attention." {
		t.Fatalf("runs: %+v", runs)
	}
	want := `alpha: attention: Authentik wasn't updated: its updates are installed by hand, because there are notes to read first. Update it on the Apps page.
alpha: info: Radarr was updated (example/radarr:1 -> example/radarr:2). A restore point was saved first, so you can undo it on the Apps page.
alpha: attention: Vaultwarden wasn't updated. There isn't enough free space to copy the app's data before the update.`
	if got := st.report(runs[0].ID); got != want {
		t.Errorf("report:\n%s\nwant:\n%s", got, want)
	}

	// Data in a Docker volume is only covered by a snapshot or backup of the server.
	volume := hosts.CatalogueApp{Storage: []hosts.CatalogueStorage{{Where: "Docker volume data", Backup: true}}}
	if why := st.s.leftToAPerson(volume, &flowServer{}); !strings.Contains(why, "Docker volume") {
		t.Errorf("without a snapshot: %q", why)
	}
	if why := st.s.leftToAPerson(volume, &flowServer{Taken: true}); why != "" {
		t.Errorf("with a snapshot: %q", why)
	}
}

func TestAppsAreUpdatedAfterTheSnapshotAndTheSystemUpdates(t *testing.T) {
	st := appSite(t)
	st.pve.refuse[101] = fmt.Errorf("no")
	st.patcher.apps[2] = []hosts.HostApp{hostApp("jellyfin", true)}
	all := chain()
	all.Steps = []string{StepSnapshot, StepPatch, StepApps, StepCheck}
	st.on(all)
	st.clock.set(monday.Add(time.Hour + time.Minute))
	st.tick()

	runs := st.runs()
	if len(runs) != 1 || runs[0].Detail != "1 snapshot taken. Updates installed on 1 server. 2 apps updated. 1 thing needs attention." {
		t.Fatalf("runs: %+v", runs)
	}
	// beta got no snapshot, so nothing is changed there: not its apps either.
	if got := st.patcher.done(); !strings.HasSuffix(got, "update radarr on 1 as schedule: Safe updates; update vaultwarden on 1 as schedule: Safe updates") || strings.Contains(got, "on 2") {
		t.Errorf("the servers were asked for: %s", got)
	}
	report := st.report(runs[0].ID)
	snapshot, updates, apps, check := strings.Index(report, "alpha: ok: Snapshot"), strings.Index(report, "alpha: ok: Updates installed"),
		strings.Index(report, "alpha: info: Radarr was updated"), strings.Index(report, "alpha: ok: Its disk")
	if snapshot < 0 || updates < snapshot || apps < updates || check < apps {
		t.Errorf("report:\n%s", report)
	}
}

func TestAnAppUpdateIsNotAskedForTwiceAfterARestart(t *testing.T) {
	st := appSite(t)
	st.patcher.apps[1] = []hosts.HostApp{hostApp("vaultwarden", true)}
	st.patcher.slowApps = true
	st.on(appNight())
	st.clock.set(monday.Add(time.Hour))

	// IBRAMENU stops while the server updates Vaultwarden.
	ctx, stop := context.WithCancel(t.Context())
	st.s.Tick(ctx)
	until(t, "the update is asked for", func() bool { return strings.Contains(st.patcher.done(), "update vaultwarden") })
	stop()
	st.s.working.Wait()
	if runs := st.runs(); len(runs) != 1 || runs[0].State != "running" || runs[0].Detail != "Step 1 of 1: updating apps" {
		t.Fatalf("after the stop: %+v", runs)
	}
	// What was saved may not name the change yet: the run finds it again.
	if _, err := st.db.Exec(`UPDATE schedule_runs SET progress = replace(progress, '"appJob":1,', '')`); err != nil {
		t.Fatal(err)
	}

	st.patcher.mu.Lock()
	st.patcher.slowApps = false
	st.patcher.mu.Unlock()
	second := New(st.db, fakeLinux{st.hosts, st.patcher}, st.pve)
	second.now, second.poll = st.clock.now, 5*time.Millisecond
	second.Tick(t.Context())
	second.working.Wait()

	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Detail != "1 app updated. 1 thing needs attention." {
		t.Fatalf("runs: %+v", runs)
	}
	if got := st.patcher.done(); strings.Count(got, "update vaultwarden") != 1 {
		t.Errorf("the servers were asked for: %s", got)
	}
	if got := st.report(runs[0].ID); strings.Count(got, "Vaultwarden was updated (example/vaultwarden:1 -> example/vaultwarden:2)") != 1 {
		t.Errorf("report:\n%s", got)
	}
}

func TestAppUpdatesWaitForAnotherChangeOnTheServer(t *testing.T) {
	st := appSite(t)
	st.patcher.apps[1] = []hosts.HostApp{hostApp("vaultwarden", true)}
	st.patcher.busy = map[int64]bool{1: true}
	st.on(appNight())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context())
	time.Sleep(50 * time.Millisecond)
	if got := st.patcher.done(); got != "" {
		t.Fatalf("asked for while the server was busy: %s", got)
	}
	// It gives up after a while.
	st.clock.set(monday.Add(time.Hour + appBusyWait + time.Minute))
	st.s.working.Wait()
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" {
		t.Fatalf("runs: %+v", runs)
	}
	if got := st.report(runs[0].ID); !strings.Contains(got, "alpha: attention: Vaultwarden wasn't updated. Another change is in progress on this server.") {
		t.Errorf("report:\n%s", got)
	}
}
