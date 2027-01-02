package alerts

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
)

type fakeLinux struct {
	list []hosts.Host
	// apps is how the apps of every server are doing, and appsErr why that can't be told.
	apps    []hosts.AppHealth
	appsErr error
}

func (f *fakeLinux) AppsLook(context.Context, int64) ([]hosts.AppHealth, error) {
	return f.apps, f.appsErr
}

func (f *fakeLinux) List(context.Context) ([]hosts.Host, error) { return f.list, nil }

type fakeProxmox struct {
	connections []proxmox.Connection
	inventory   proxmox.Inventory
	tasks       []proxmox.BackupTask
	tasksErr    error
	recent      []proxmox.Task
	recentErr   error
	macs        map[int][]string
	asked       int
}

func (f *fakeProxmox) List(context.Context) ([]proxmox.Connection, error) {
	f.asked++
	return f.connections, nil
}

func (f *fakeProxmox) Inventory(context.Context, int64) (proxmox.Inventory, error) {
	return f.inventory, nil
}

func (f *fakeProxmox) GuestMACs(context.Context, int64, []proxmox.Guest, bool) map[int][]string {
	return f.macs
}

func (f *fakeProxmox) Tasks(context.Context, int64) ([]proxmox.Task, error) {
	return f.recent, f.recentErr
}

func (f *fakeProxmox) BackupTasks(context.Context, int64) ([]proxmox.BackupTask, error) {
	return f.tasks, f.tasksErr
}

// watching returns a fixture with one Discord channel that wants events,
// and what it looks at.
func watching(t *testing.T, events ...string) (fixture, *fakeLinux, *fakeProxmox, *discord) {
	t.Helper()
	f := newFixture(t)
	d := f.fakeDiscord(t)
	f.add(t, discordChannel(events...))
	linux, servers := &fakeLinux{}, &fakeProxmox{}
	f.linux, f.proxmox = linux, servers
	return f, linux, servers, d
}

// titles returns the titles of all alerts, oldest first.
func (f fixture) titles(t *testing.T) string {
	t.Helper()
	recent, err := f.Recent(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for i := len(recent) - 1; i >= 0; i-- {
		titles = append(titles, recent[i].Level+": "+recent[i].Title)
	}
	return strings.Join(titles, "; ")
}

func TestALinuxServerThatStopsResponding(t *testing.T) {
	f, linux, _, _ := watching(t, Linux)
	seen := f.clock.Unix()
	linux.list = []hosts.Host{{ID: 1, Name: "web-01", Connected: true, LastSeen: seen}, {ID: 2, Name: "db-01", Connected: true, LastSeen: seen}}
	f.Look(t.Context())

	// A reboot: gone for two minutes, then back. Nobody is told.
	linux.list[0].Connected = false
	f.later(2 * time.Minute)
	f.Look(t.Context())
	linux.list[0].Connected, linux.list[0].LastSeen = true, f.clock.Unix()
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("a short silence gave %q", got)
	}

	// Gone for good: one alert, however often the watcher looks.
	linux.list[0].Connected = false
	f.later(4 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("after four minutes: %q", got)
	}
	f.later(2 * time.Minute)
	f.Look(t.Context())
	f.later(time.Hour)
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: web-01 isn't responding" {
		t.Fatalf("got %q", got)
	}
	recent, _ := f.Recent(t.Context(), 1)
	if got := recent[0].Lines[0]; got != "Its agent hasn't connected to IBRAMENU for about 6 minutes." {
		t.Errorf("got %q", got)
	}

	// IBRAMENU restarts: it still knows that it has told people, and
	// tells them when the server is back.
	f.failing = map[string]time.Time{}
	f.started = *f.clock
	f.Look(t.Context())
	f.later(30 * time.Minute)
	linux.list[0].Connected = true
	f.Look(t.Context())
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: web-01 isn't responding; recovered: web-01 is responding again" {
		t.Fatalf("got %q", got)
	}
	recent, _ = f.Recent(t.Context(), 1)
	if got := recent[0].Lines[0]; got != "It was unreachable for about 2 hours." {
		t.Errorf("got %q", got)
	}

	// A server that is removed while it is silent is forgotten.
	linux.list[1].Connected = false
	f.later(10 * time.Minute)
	f.Look(t.Context())
	linux.list = linux.list[:1]
	f.Look(t.Context())
	var states int
	f.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&states)
	if got := f.titles(t); states != 0 || !strings.HasSuffix(got, "problem: db-01 isn't responding") {
		t.Errorf("%d states are remembered, alerts: %q", states, got)
	}
}

func TestNoFloodWhenIbramenuItselfWasOff(t *testing.T) {
	f, linux, _, _ := watching(t, Linux)
	// IBRAMENU was off for a day, so every agent was last seen a day ago.
	long := f.clock.Add(-24 * time.Hour).Unix()
	linux.list = []hosts.Host{{ID: 1, Name: "web-01", LastSeen: long}, {ID: 2, Name: "db-01", LastSeen: long}}
	f.Look(t.Context())
	f.later(time.Minute)
	linux.list[0].Connected, linux.list[0].LastSeen = true, f.clock.Unix()
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("right after a start: %q", got)
	}
	// The one that does not come back is reported after the usual wait.
	f.later(5 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: db-01 isn't responding" {
		t.Errorf("got %q", got)
	}
}

func TestAProxmoxServerOrNodeThatStopsResponding(t *testing.T) {
	f, _, servers, _ := watching(t, Proxmox)
	servers.connections = []proxmox.Connection{{ID: 3, Address: "https://pve.example:8006"}}
	servers.inventory = proxmox.Inventory{Nodes: []proxmox.Node{{Name: "pve1", Online: true}, {Name: "pve2", Online: true}}}
	f.Look(t.Context())

	servers.inventory.Nodes[1].Online = false
	f.Look(t.Context())
	f.later(2 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("after two minutes: %q", got)
	}
	f.later(2 * time.Minute)
	f.Look(t.Context())
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: Proxmox node pve2 is offline" {
		t.Fatalf("got %q", got)
	}

	// The whole server stops answering. What is known about its nodes stays.
	servers.connections[0].Problem = "The Proxmox server isn't responding."
	f.Look(t.Context())
	f.later(3 * time.Minute)
	f.Look(t.Context())
	servers.connections[0].Problem = ""
	servers.inventory.Nodes[1].Online = true
	f.later(10 * time.Minute)
	f.Look(t.Context())
	want := "problem: Proxmox node pve2 is offline; problem: Proxmox server pve.example:8006 isn't responding; " +
		"recovered: Proxmox server pve.example:8006 is responding again; recovered: Proxmox node pve2 is back online"
	if got := f.titles(t); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}

	// A connection that is removed is forgotten.
	servers.connections[0].Problem = "The Proxmox server isn't responding."
	f.Look(t.Context())
	f.later(5 * time.Minute)
	f.Look(t.Context())
	servers.connections = nil
	f.Look(t.Context())
	var states int
	f.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&states)
	if states != 0 {
		t.Errorf("%d states are remembered", states)
	}
}

func TestABackupThatFails(t *testing.T) {
	f, _, servers, _ := watching(t, Backup)
	servers.connections = []proxmox.Connection{{ID: 3, Address: "https://pve.example:8006"}}
	servers.inventory = proxmox.Inventory{Guests: []proxmox.Guest{{ID: 100, Name: "docker"}}}
	old := f.clock.Add(-time.Hour).Unix()
	servers.tasks = []proxmox.BackupTask{{UPID: "a", Node: "pve1", GuestID: 100, EndedAt: old, Status: "job errors", Failed: true}}
	// The first look: a backup that failed before alerts were wanted is not news.
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("got %q", got)
	}

	f.later(time.Minute)
	servers.tasks = append(servers.tasks,
		proxmox.BackupTask{UPID: "b", Node: "pve1", GuestID: 100, EndedAt: f.clock.Unix() - 30, Status: "OK"},
		proxmox.BackupTask{UPID: "c", Node: "pve1", GuestID: 100, EndedAt: f.clock.Unix() - 20, Status: "command 'vzdump' failed: exit code 2", Failed: true},
		proxmox.BackupTask{UPID: "d", Node: "pve2", EndedAt: f.clock.Unix() - 10, Status: "job errors", Failed: true})
	f.Look(t.Context())
	f.later(time.Minute)
	f.Look(t.Context()) // the same list again
	if got := f.titles(t); got != "problem: Backup of docker (100) failed; problem: A backup job failed on Proxmox node pve2" {
		t.Fatalf("got %q", got)
	}
	recent, _ := f.Recent(t.Context(), 2)
	if got := strings.Join(recent[1].Lines, " "); got != "On node pve1 of pve.example:8006. Proxmox reported: command 'vzdump' failed: exit code 2 The task log in Proxmox has the details." {
		t.Errorf("got %q", got)
	}

	// A list that cannot be read is read again later, and nothing is lost.
	servers.tasksErr = errors.New("no answer")
	f.later(time.Minute)
	servers.tasks = append(servers.tasks, proxmox.BackupTask{UPID: "e", Node: "pve1", GuestID: 300, EndedAt: f.clock.Unix(), Status: "job errors", Failed: true})
	f.Look(t.Context())
	servers.tasksErr = nil
	f.Look(t.Context())
	if got := f.titles(t); !strings.HasSuffix(got, "problem: Backup of 300 failed") {
		t.Fatalf("got %q", got)
	}

	// Many at once: five alerts and one that counts the rest.
	f.later(time.Minute)
	for i := range 8 {
		servers.tasks = append(servers.tasks, proxmox.BackupTask{UPID: fmt.Sprint(i), Node: "pve1", GuestID: 400 + i, EndedAt: f.clock.Unix(), Status: "job errors", Failed: true})
	}
	f.Look(t.Context())
	if got := f.titles(t); !strings.HasSuffix(got, "problem: Backup of 404 failed; problem: 3 more backups failed on pve.example:8006") {
		t.Fatalf("got %q", got)
	}
}

func TestNothingIsAskedThatNobodyWants(t *testing.T) {
	f, linux, servers, _ := watching(t, Check)
	linux.list = []hosts.Host{{ID: 1, Name: "web-01", LastSeen: 1}}
	servers.connections = []proxmox.Connection{{ID: 3, Address: "https://pve.example:8006", Problem: "down"}}
	f.Look(t.Context())
	f.later(time.Hour)
	f.Look(t.Context())
	if got := f.titles(t); got != "" || servers.asked != 0 {
		t.Errorf("alerts %q, Proxmox was asked %d times", got, servers.asked)
	}
}

func TestWhatAScheduledRunTellsPeople(t *testing.T) {
	report := &schedule.Report{Systems: []schedule.System{
		{Kind: "linux", Name: "web-01", Findings: []schedule.Finding{
			{Level: schedule.Attention, Check: "health", Text: "Its disk is 93% full, with 4.1 GB free."},
			{Level: schedule.Fine, Check: "health", Text: "No failed services."},
		}},
		{Kind: "proxmox", Name: "https://pve.example:8006", Findings: []schedule.Finding{{Level: schedule.Attention, Check: "proxmox", Text: "Node pve2 is offline."}}},
	}}
	for name, tt := range map[string]struct {
		run   schedule.Run
		kind  string
		title string
		lines string
	}{
		"check, fine":    {run: schedule.Run{Kind: "check", State: "ok", ScheduleName: "Daily", Report: report}},
		"check, skipped": {run: schedule.Run{Kind: "check", State: "skipped", ScheduleName: "Daily"}},
		"check, found": {schedule.Run{Kind: "check", State: "attention", ScheduleName: "Daily", Attention: 2, Detail: "2 things need attention.", Report: report},
			Check, "Daily: 2 things need attention",
			"web-01: Its disk is 93% full, with 4.1 GB free.|pve.example:8006: Node pve2 is offline.|The full report is on the Maintenance page."},
		"check, failed": {schedule.Run{Kind: "check", State: "failed", ScheduleName: "Daily", Detail: "Timed out after 15 minutes, before everything was checked."},
			Check, "Daily failed", "Timed out after 15 minutes, before everything was checked."},
		"patch, fine": {run: schedule.Run{Kind: "patch", State: "ok", ScheduleName: "Sunday patching"}},
		"patch, missed": {schedule.Run{Kind: "patch", State: "missed", ScheduleName: "Sunday patching", Detail: "IBRAMENU wasn't running during this window, so nothing was installed."},
			Patch, "Sunday patching was missed", "IBRAMENU wasn't running during this window, so nothing was installed."},
		"patch, reboot": {schedule.Run{Kind: "patch", State: "attention", ScheduleName: "Sunday patching", Attention: 1, Detail: "Updates installed on 1 server. 1 server needs a reboot.",
			Report: &schedule.Report{Systems: report.Systems[:1]}},
			Patch, "Sunday patching needs attention",
			"Updates installed on 1 server. 1 server needs a reboot.|web-01: Its disk is 93% full, with 4.1 GB free.|The full report is on the Maintenance page."},
	} {
		event, worth := FromRun(tt.run)
		if worth != (tt.title != "") || event.Kind != tt.kind || event.Title != tt.title || strings.Join(event.Lines, "|") != tt.lines {
			t.Errorf("%s: got %v %+v", name, worth, event)
		}
		if worth && event.Level != Problem {
			t.Errorf("%s: level %q", name, event.Level)
		}
	}
	// A long report is cut short.
	long := &schedule.Report{Systems: []schedule.System{{Name: "web-01"}}}
	for i := range 20 {
		long.Systems[0].Findings = append(long.Systems[0].Findings, schedule.Finding{Level: schedule.Attention, Text: fmt.Sprint("finding ", i)})
	}
	event, _ := FromRun(schedule.Run{Kind: "check", State: "attention", ScheduleName: "Daily", Attention: 20, Report: long})
	if len(event.Lines) != maxFindings+2 || event.Lines[maxFindings] != "And 8 more." {
		t.Errorf("got %d lines: %v", len(event.Lines), event.Lines)
	}
}

func TestARunThatHangsIsAlertedAboutOnce(t *testing.T) {
	f := newFixture(t)
	f.fakeDiscord(t)
	f.add(t, discordChannel(Patch))
	started := f.clock.Add(-6*time.Hour - 10*time.Minute)
	run := schedule.Run{ID: 7, Kind: schedule.Workflow, State: "running", ScheduleName: "Safe update night", StartedAt: started.Unix(),
		Detail: "Step 1 of 3 on web: taking a snapshot"}
	event := FromSlowRun(run, *f.clock)
	if event.Kind != Patch || event.Level != Problem || event.Title != "Safe update night is still running after 6 hours" ||
		len(event.Lines) != 3 || event.Lines[0] != "Where it is: Step 1 of 3 on web: taking a snapshot" {
		t.Fatalf("event: %+v", event)
	}
	if check := FromSlowRun(schedule.Run{Kind: schedule.Check, ScheduleName: "Daily", StartedAt: f.clock.Add(-time.Hour).Unix()}, *f.clock); check.Kind != Check ||
		check.Title != "Daily is still running after 60 minutes" || len(check.Lines) != 2 {
		t.Fatalf("a check: %+v", check)
	}
	// After a restart the schedules tell again. The alert is sent once.
	for range 3 {
		f.RaiseOnce(t.Context(), SlowRunKey(run), event)
	}
	if recent, err := f.Recent(t.Context(), 10); err != nil || len(recent) != 1 || recent[0].Title != event.Title {
		t.Fatalf("alerts: %+v %v", recent, err)
	}
	// Once the run has ended, nothing is left behind, and a run with the
	// same number after a restore of an older backup is a new one.
	f.Forget(t.Context(), SlowRunKey(run))
	var left int
	if err := f.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&left); err != nil || left != 0 {
		t.Fatalf("left behind: %d %v", left, err)
	}
	if SlowRunKey(run) == SlowRunKey(schedule.Run{ID: 7, StartedAt: run.StartedAt + 60}) {
		t.Fatal("two runs share a key")
	}
}
