package alerts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/overview"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

const gb = int64(1) << 30

func pve() []proxmox.Connection {
	return []proxmox.Connection{{ID: 3, Address: "https://pve.example:8006"}}
}

func oneGuest(status string) proxmox.Inventory {
	return proxmox.Inventory{Nodes: []proxmox.Node{{Name: "pve1", Online: true}},
		Guests: []proxmox.Guest{{ID: 101, Name: "web", Kind: "vm", Node: "pve1", Status: status}, {ID: 900, Name: "template", Template: true, Status: "stopped"}}}
}

func TestAGuestThatStopsByItself(t *testing.T) {
	f, _, servers, _ := watching(t, Guest)
	servers.connections = pve()
	// A guest that was stopped all along is nobody's news.
	servers.inventory = oneGuest("stopped")
	f.Look(t.Context())
	f.later(10 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("got %q", got)
	}

	servers.inventory = oneGuest("running")
	f.Look(t.Context())
	servers.inventory = oneGuest("stopped")
	f.later(time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("an alert before the wait was over: %q", got)
	}
	f.later(2 * time.Minute)
	f.Look(t.Context())
	f.later(time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: web (101) stopped by itself" {
		t.Fatalf("got %q", got)
	}
	recent, _ := f.Recent(t.Context(), 1)
	if got := recent[0].Lines[0]; got != "It's a virtual machine on node pve1 of pve.example:8006." {
		t.Errorf("got %q", got)
	}

	// IBRAMENU restarts while it is stopped: no second alert, and no "running again".
	clear(f.running)
	clear(f.failing)
	f.later(time.Minute)
	f.Look(t.Context())
	servers.inventory = oneGuest("running")
	f.later(9 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: web (101) stopped by itself; recovered: web (101) is running again" {
		t.Fatalf("got %q", got)
	}
}

func TestAGuestThatSomeoneStoppedIsNoAlert(t *testing.T) {
	for name, task := range map[string]proxmox.Task{
		"stopped in Proxmox": {Node: "pve1", Type: "qmstop", GuestID: 101},
		"shut down":          {Node: "pve1", Type: "qmshutdown", GuestID: 101},
		"still running":      {Node: "pve1", Type: "vzdump", GuestID: 101, EndedAt: -1},
		"whole node":         {Node: "pve1", Type: "stopall"},
	} {
		f, _, servers, _ := watching(t, Guest)
		servers.connections = pve()
		servers.inventory = oneGuest("running")
		f.Look(t.Context())
		if task.EndedAt == -1 {
			task.EndedAt = 0
		} else {
			task.EndedAt = f.clock.Unix() + 20
		}
		// Others in the list don't count: another guest, another node, long ago.
		servers.recent = []proxmox.Task{{Node: "pve1", Type: "qmstop", GuestID: 102, EndedAt: f.clock.Unix()}, {Node: "pve2", Type: "stopall", EndedAt: f.clock.Unix()},
			{Node: "pve1", Type: "qmstart", GuestID: 101, EndedAt: f.clock.Unix()}, task}
		servers.inventory = oneGuest("stopped")
		for range 6 {
			f.later(time.Minute)
			f.Look(t.Context())
		}
		if got := f.titles(t); got != "" {
			t.Errorf("%s: got %q", name, got)
		}
	}

	// A stop from an hour ago doesn't explain a stop now.
	f, _, servers, _ := watching(t, Guest)
	servers.connections = pve()
	servers.inventory = oneGuest("running")
	f.Look(t.Context())
	servers.recent = []proxmox.Task{{Node: "pve1", Type: "qmstop", GuestID: 101, EndedAt: f.clock.Add(-time.Hour).Unix()}}
	servers.inventory = oneGuest("stopped")
	for range 4 {
		f.later(time.Minute)
		f.Look(t.Context())
	}
	if got := f.titles(t); got != "problem: web (101) stopped by itself" {
		t.Errorf("got %q", got)
	}

	// A shutdown from the Linux server's tile goes through its agent, and
	// Proxmox has no task for it. Another server's shutdown explains nothing.
	for _, tt := range []struct {
		host int64
		want string
	}{{7, ""}, {8, "problem: web (101) stopped by itself"}} {
		f, linux, servers, _ := watching(t, Guest)
		linux.list = []hosts.Host{{ID: 7, Name: "web", Facts: &ops.SystemFacts{MACs: []string{"bc:24:11:00:00:01"}}}, {ID: 8, Name: "other", Facts: &ops.SystemFacts{MACs: []string{"bc:24:11:00:00:02"}}}, {ID: 9, Name: "new"}}
		servers.connections, servers.macs = pve(), map[int][]string{101: {"bc:24:11:00:00:01"}, 102: {"bc:24:11:00:00:02"}}
		servers.inventory = oneGuest("running")
		f.Look(t.Context())
		if _, err := f.db.Exec(`INSERT INTO linux_jobs (host_id, host_name, user, action, request, token, state, started_at) VALUES (?, 'x', 'ada', 'shutdown', '{}', 't', 'ok', ?)`,
			tt.host, f.clock.Unix()); err != nil {
			t.Fatal(err)
		}
		servers.inventory = oneGuest("stopped")
		for range 4 {
			f.later(time.Minute)
			f.Look(t.Context())
		}
		if got := f.titles(t); got != tt.want {
			t.Errorf("shutdown of server %d: got %q, want %q", tt.host, got, tt.want)
		}
	}

	// Without the list of tasks nobody can tell, so nothing is said.
	f, _, servers, _ = watching(t, Guest)
	servers.connections = pve()
	servers.inventory = oneGuest("running")
	f.Look(t.Context())
	servers.recentErr = errors.New("no privilege")
	servers.inventory = oneGuest("stopped")
	for range 4 {
		f.later(time.Minute)
		f.Look(t.Context())
	}
	if got := f.titles(t); got != "" {
		t.Errorf("got %q", got)
	}

	// A guest that is deleted, or an inventory that can't be read, says nothing.
	f, _, servers, _ = watching(t, Guest)
	servers.connections = pve()
	servers.inventory = oneGuest("running")
	f.Look(t.Context())
	servers.inventory = proxmox.Inventory{}
	f.later(5 * time.Minute)
	f.Look(t.Context())
	servers.inventory = proxmox.Inventory{Nodes: []proxmox.Node{{Name: "pve1", Online: true}}}
	f.later(5 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestAnAppThatStopsWorking(t *testing.T) {
	f, linux, _, _ := watching(t, App)
	linux.list = []hosts.Host{{ID: 7, Name: "web", Connected: true, Limits: &ops.Limits{Docker: "read-only"}}}
	well := []hosts.AppHealth{{ID: "uptime-kuma", Name: "Uptime Kuma", Well: true}}
	down := []hosts.AppHealth{{ID: "uptime-kuma", Name: "Uptime Kuma", Problem: "Its container isn't running."}}

	// An app that was never seen working says nothing: it may be stopped on purpose.
	linux.apps = down
	f.Look(t.Context())
	f.later(10 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("got %q", got)
	}

	// It works, then stops. One that is back within the wait says nothing.
	linux.apps = well
	f.Look(t.Context())
	linux.apps = down
	f.Look(t.Context())
	f.later(time.Minute)
	linux.apps = well
	f.Look(t.Context())
	f.later(10 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("got %q", got)
	}

	// Down for longer than the wait. A server that can't say meanwhile changes nothing.
	linux.apps = down
	f.Look(t.Context())
	f.later(2 * time.Minute)
	linux.appsErr = hosts.ErrNoLook
	f.Look(t.Context())
	linux.appsErr = nil
	f.later(2 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: Uptime Kuma on web stopped working" {
		t.Fatalf("got %q", got)
	}
	recent, _ := f.Recent(t.Context(), 1)
	if got := recent[0].Lines[0]; got != "Its container isn't running." {
		t.Errorf("got %q", got)
	}
	linux.appsErr = hosts.ErrNoLook
	f.later(time.Minute)
	f.Look(t.Context())
	linux.appsErr, linux.apps = nil, well
	f.later(9 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); !strings.HasSuffix(got, "recovered: Uptime Kuma on web works again") {
		t.Fatalf("got %q", got)
	}

	// Stopped from IBRAMENU: nothing is said, however long it stays down.
	if _, err := f.db.Exec(`INSERT INTO linux_jobs (host_id, host_name, user, action, request, token, state, started_at) VALUES (7, 'web', 'ada', 'docker-project-stop', '{}', 't', 'ok', ?)`,
		f.clock.Unix()); err != nil {
		t.Fatal(err)
	}
	before := f.titles(t)
	linux.apps = down
	f.Look(t.Context())
	f.later(time.Hour)
	f.Look(t.Context())
	if got := f.titles(t); got != before {
		t.Fatalf("got %q", got)
	}

	// A server where Docker is off is never asked.
	linux.list[0].Limits = &ops.Limits{Docker: "off"}
	linux.apps = well
	f.Look(t.Context())
	linux.apps = down
	f.Look(t.Context())
	f.later(time.Hour)
	f.Look(t.Context())
	if got := f.titles(t); got != before {
		t.Fatalf("got %q", got)
	}
}

func TestAnotherDiskOfAServerAndItsRoomForFiles(t *testing.T) {
	f, linux, _, _ := watching(t, Disk)
	host := func(used, files int64) []hosts.Host {
		return []hosts.Host{{ID: 7, Name: "media", Connected: true, Facts: &ops.SystemFacts{DiskTotal: 100 * gb, DiskUsed: 10 * gb, Disks: []ops.Disk{
			{Mount: "/", Total: 100 * gb, Used: 10 * gb, Files: 1000, FilesUsed: files},
			{Mount: "/srv/films", Total: 100 * gb, Used: used * gb}}}}}
	}
	linux.list = host(95, 990)
	f.Look(t.Context())
	f.later(6 * time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: The disk at / of media has room for only 10 more files; problem: The disk at /srv/films of media is 95% full" {
		t.Fatalf("got %q", got)
	}
	linux.list = host(40, 100)
	f.later(time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); !strings.HasSuffix(got, "recovered: The disk at / of media has room for files again; recovered: The disk at /srv/films of media has room again") {
		t.Fatalf("got %q", got)
	}
	if notes := hosts.DiskNotes(*host(95, 990)[0].Facts, 0.9); len(notes) != 2 || notes[1] != "Its disk at /srv/films is 95% full, with 5.0 GB free." {
		t.Errorf("got %q", notes)
	}
}

func TestADiskThatIsNearlyFull(t *testing.T) {
	f, linux, servers, _ := watching(t, Disk)
	host := func(used int64, connected bool) []hosts.Host {
		return []hosts.Host{{ID: 7, Name: "media", Connected: connected, Facts: &ops.SystemFacts{DiskTotal: 100 * gb, DiskUsed: used * gb}}}
	}
	storage := func(used int64) proxmox.Inventory {
		return proxmox.Inventory{Nodes: []proxmox.Node{{Name: "pve1", Online: true}}, Storage: []proxmox.Storage{
			{Name: "local-zfs", Node: "pve1", Active: true, Used: used * gb, Total: 1000 * gb},
			{Name: "backups", Active: true, Used: 10 * gb, Total: 1000 * gb},
			{Name: "offline", Node: "pve1", Used: 999 * gb, Total: 1000 * gb}}}
	}
	servers.connections = pve()
	linux.list, servers.inventory = host(89, true), storage(500)
	f.Look(t.Context())
	linux.list, servers.inventory = host(93, true), storage(950)
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("an alert before the wait was over: %q", got)
	}
	f.later(6 * time.Minute)
	f.Look(t.Context())
	f.later(time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); got != "problem: The disk of media is 93% full; problem: Storage local-zfs on pve1 is 95% full" {
		t.Fatalf("got %q", got)
	}
	recent, _ := f.Recent(t.Context(), 2)
	if got := recent[1].Lines[0]; got != "7.0 GB of 100.0 GB are free." {
		t.Errorf("got %q", got)
	}

	// Just under the mark is not "room again", and a server that is away says nothing.
	linux.list = host(87, true)
	f.later(time.Minute)
	f.Look(t.Context())
	linux.list = host(10, false)
	f.Look(t.Context())
	if got := f.titles(t); strings.Contains(got, "recovered") {
		t.Fatalf("got %q", got)
	}
	linux.list, servers.inventory = host(60, true), storage(300)
	f.later(time.Minute)
	f.Look(t.Context())
	if got := f.titles(t); !strings.HasSuffix(got, "recovered: The disk of media has room again; recovered: Storage local-zfs on pve1 has room again") {
		t.Fatalf("got %q", got)
	}
	// What is removed is forgotten.
	linux.list, servers.connections = nil, nil
	f.Look(t.Context())
	var states int
	f.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&states)
	if states != 0 {
		t.Errorf("%d states are remembered", states)
	}
}

func TestACertificateThatRunsOut(t *testing.T) {
	f, _, _, _ := watching(t, Certificate)
	end, own := f.clock.Add(30*24*time.Hour), true
	f.WatchCertificate(func() (time.Time, bool) { return end, own })
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Fatalf("got %q", got)
	}
	f.later(17 * 24 * time.Hour)
	f.Look(t.Context())
	f.later(time.Hour)
	f.Look(t.Context())
	f.later(11 * 24 * time.Hour)
	f.Look(t.Context())
	f.later(3 * 24 * time.Hour)
	f.Look(t.Context())
	f.Look(t.Context())
	want := "problem: IBRAMENU's HTTPS certificate runs out in 13 days; problem: IBRAMENU's HTTPS certificate runs out in 2 days; problem: IBRAMENU's HTTPS certificate has run out"
	if got := f.titles(t); got != want {
		t.Fatalf("got %q", got)
	}
	// A new certificate ends the matter.
	end = f.clock.Add(90 * 24 * time.Hour)
	f.Look(t.Context())
	f.Look(t.Context())
	if got := f.titles(t); got != want+"; recovered: IBRAMENU's HTTPS certificate was replaced" {
		t.Fatalf("got %q", got)
	}
	recent, _ := f.Recent(t.Context(), 1)
	if got := recent[0].Lines[0]; got != "The new one is valid until 29 April 2027." {
		t.Errorf("got %q", got)
	}

	// The certificate that IBRAMENU makes renews itself, so it never alerts.
	f, _, _, _ = watching(t, Certificate)
	f.WatchCertificate(func() (time.Time, bool) { return f.clock.Add(time.Hour), false })
	f.Look(t.Context())
	if got := f.titles(t); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestANewVersionIsToldOnce(t *testing.T) {
	f, _, _, _ := watching(t, Version)
	release, found := Release{Version: "3.0.0-preview.2", URL: "https://github.com/ibracorp/ibramenu/releases/tag/v3.0.0-preview.2"}, false
	f.WatchVersion(func() (Release, bool) { return release, found })
	f.Look(t.Context())
	found = true
	f.Look(t.Context())
	f.later(24 * time.Hour)
	f.Look(t.Context())
	release.Version = "3.0.0"
	f.Look(t.Context())
	f.Look(t.Context())
	if got := f.titles(t); got != "info: IBRAMENU 3.0.0-preview.2 is available; info: IBRAMENU 3.0.0 is available" {
		t.Fatalf("got %q", got)
	}
	var states int
	f.db.QueryRow("SELECT count(*) FROM alert_states").Scan(&states)
	if states != 1 {
		t.Errorf("%d states are remembered", states)
	}
}

type fakeOverview struct {
	state overview.Overview
	asked int
}

func (o *fakeOverview) Read(context.Context) (overview.Overview, error) {
	o.asked++
	return o.state, nil
}

func TestTheWeeklySummary(t *testing.T) {
	f, _, _, _ := watching(t, Summary, Linux)
	seven, two := 7, 2
	state := &fakeOverview{state: overview.Overview{
		Linux: []overview.LinuxServer{
			{Name: "web", Connected: true},
			{Name: "media", Connected: true, Updates: &seven, Security: &two, Issues: []overview.Issue{
				{Level: overview.Attention, Text: "7 updates are pending, 2 of them security updates."}, {Level: overview.Info, Text: "1 image has an update."}}},
			{Name: "dns", Issues: []overview.Issue{{Level: overview.Attention, Text: "Its agent is offline, so it can't be checked or managed."}}},
		},
		Proxmox: []overview.ProxmoxServer{{Name: "pve.example:8006", Reachable: true, Nodes: 2, NodesOnline: 2, Guests: 14, GuestsRunning: 12,
			LastBackup: time.Date(2027, 1, 3, 16, 12, 0, 0, time.UTC).Unix()}},
	}}
	f.Summarise(state)
	// The clock starts on Tuesday 29 December 2026, 06:00 UTC, which is 17:00 in Sydney.
	if _, err := f.SaveSettings(t.Context(), "ada", Settings{SummaryDay: 1, SummaryTime: "08:00", Zone: "Australia/Sydney"}); err != nil {
		t.Fatal(err)
	}
	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "dns isn't responding"})
	f.Look(t.Context())
	// Monday's time passed more than a day ago: nothing is sent late.
	if state.asked != 0 {
		t.Fatal("a summary was sent for a time long past")
	}
	// Sunday 20:59 UTC is Monday 07:59 in Sydney, a minute early.
	*f.clock = time.Date(2027, 1, 3, 20, 59, 0, 0, time.UTC)
	f.Look(t.Context())
	if state.asked != 0 {
		t.Fatal("the summary came early")
	}
	f.later(2 * time.Minute)
	f.Look(t.Context())
	f.later(time.Minute)
	f.Look(t.Context())
	f.later(3 * 24 * time.Hour)
	f.Look(t.Context())
	if state.asked != 1 {
		t.Fatalf("the summary was read %d times", state.asked)
	}
	recent, _ := f.Recent(t.Context(), 1)
	if recent[0].Title != "Weekly summary: 2 things need attention" || recent[0].Level != Notice {
		t.Errorf("got %+v", recent[0])
	}
	want := []string{
		"media: 7 updates are pending, 2 of them security updates.",
		"dns: Its agent is offline, so it can't be checked or managed.",
		"Linux servers: 2 of 3 connected.",
		"Pending updates: 7 on 1 server, 2 of them security updates.",
		"Proxmox pve.example:8006: 12 of 14 guests running, 2 of 2 nodes online.",
		"Latest backup that worked: Monday 4 January at 03:12.",
		"Alerts in the last 7 days: 1 problem, 0 resolved.",
	}
	if got := strings.Join(recent[0].Lines, "|"); got != strings.Join(want, "|") {
		t.Errorf("got  %s\nwant %s", got, strings.Join(want, "|"))
	}

	// The next one comes a week later, also after a restart in between.
	*f.clock = time.Date(2027, 1, 10, 21, 0, 0, 0, time.UTC)
	f.Look(t.Context())
	if state.asked != 2 {
		t.Errorf("the summary was read %d times", state.asked)
	}

	// On request, it is sent right away.
	state.state = overview.Overview{}
	if err := f.SummaryNow(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	if recent, _ := f.Recent(t.Context(), 1); recent[0].Title != "Weekly summary: nothing is connected yet" {
		t.Errorf("got %q", recent[0].Title)
	}
	g, _, _, _ := watching(t, Linux)
	g.Summarise(state)
	if err := g.SummaryNow(t.Context(), "ada"); !errors.Is(err, ErrNoSummary) {
		t.Errorf("got %v", err)
	}
}

func TestSettingsAndTheLinkBack(t *testing.T) {
	f := newFixture(t)
	if got, err := f.Settings(t.Context()); err != nil || got != (Settings{SummaryDay: 1, SummaryTime: "08:00"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	for name, tt := range map[string]struct {
		in   Settings
		want string
	}{
		"a page":     {Settings{Address: "https://ibramenu.example.com/alerts", SummaryTime: "08:00"}, "without a page after it"},
		"a password": {Settings{Address: "https://ada:pw@ibramenu.example.com", SummaryTime: "08:00"}, "Enter the address you open IBRAMENU at"},
		"a script":   {Settings{Address: "javascript:alert(1)", SummaryTime: "08:00"}, "Enter the address you open IBRAMENU at"},
		"no day":     {Settings{SummaryDay: 7, SummaryTime: "08:00"}, "Choose a day of the week"},
		"no time":    {Settings{SummaryTime: "8 am"}, "Enter the time of the summary"},
		"no zone":    {Settings{SummaryTime: "08:00", Zone: "Mars/Olympus"}, "That time zone isn't known"},
	} {
		if _, err := f.SaveSettings(t.Context(), "ada", tt.in); !errors.As(err, new(Invalid)) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
	}

	// The first browser that adds a channel says where IBRAMENU is. Nonsense is left out.
	f.Remember(t.Context(), "null", "Not/AZone")
	f.Remember(t.Context(), "https://IBRAMENU.example.com:8090", "Australia/Sydney")
	f.Remember(t.Context(), "https://other.example.com", "Europe/London")
	want := Settings{Address: "https://ibramenu.example.com:8090", SummaryDay: 1, SummaryTime: "08:00", Zone: "Australia/Sydney"}
	if got, _ := f.Settings(t.Context()); got != want {
		t.Fatalf("got %+v", got)
	}

	hook := newPlace(t)
	ntfy := newPlace(t)
	f.add(t, Request{Name: "Hook", Kind: Webhook, Enabled: true, Events: []string{Linux, Check}, Webhook: hook.url})
	c := f.add(t, Request{Name: "Phone", Kind: Ntfy, Enabled: true, Events: []string{Check}, Ntfy: &NtfySettings{Server: ntfy.url}, Topic: "t"})
	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "media isn't responding"})
	f.SendPending(t.Context())
	if body, _, _ := hook.last(t); body["link"] != "https://ibramenu.example.com:8090/linux" {
		t.Errorf("the webhook got %v", body["link"])
	}
	f.Raise(t.Context(), Event{Kind: Check, Level: Problem, Title: "Nightly check: 1 thing needs attention"})
	f.SendPending(t.Context())
	if body, _, _ := ntfy.last(t); body["click"] != "https://ibramenu.example.com:8090/maintenance" {
		t.Errorf("ntfy got %v", body["click"])
	}
	if err := f.Test(t.Context(), c.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	if body, _, _ := ntfy.last(t); body["click"] != "https://ibramenu.example.com:8090/alerts" {
		t.Errorf("the test got %v", body["click"])
	}

	// A backup of IBRAMENU itself is on the Backup page, and is still a backup to whoever listens.
	f.add(t, Request{Name: "Backups", Kind: Webhook, Enabled: true, Events: []string{Backup}, Webhook: hook.url + "/backups"})
	f.Raise(t.Context(), Event{Kind: Backup, About: OwnBackup, Level: Problem, Title: "IBRAMENU couldn't back itself up"})
	f.SendPending(t.Context())
	if body, path, _ := hook.last(t); path != "POST /backups" || body["link"] != "https://ibramenu.example.com:8090/backup" || body["kind"] != "backup" {
		t.Errorf("the webhook got %v at %s", body, path)
	}
	if recent, _ := f.Recent(t.Context(), 1); recent[0].Kind != Backup {
		t.Errorf("the list shows the kind %q", recent[0].Kind)
	}
	f.Raise(t.Context(), Event{Kind: Backup, Level: Problem, Title: "Backup of web (101) failed"})
	f.SendPending(t.Context())
	if body, _, _ := hook.last(t); body["link"] != "https://ibramenu.example.com:8090/proxmox" {
		t.Errorf("the webhook got %v", body["link"])
	}

	// Without an address there is no link.
	if _, err := f.SaveSettings(t.Context(), "ada", Settings{SummaryDay: 5, SummaryTime: "18:30", Zone: "Australia/Sydney"}); err != nil {
		t.Fatal(err)
	}
	f.Raise(t.Context(), Event{Kind: Linux, Level: Recovered, Title: "media is responding again"})
	f.SendPending(t.Context())
	if body, _, _ := hook.last(t); body["link"] != nil {
		t.Errorf("the webhook got %v", body["link"])
	}
	var audit string
	f.db.QueryRow("SELECT result FROM audit_log WHERE action = 'change alert settings'").Scan(&audit)
	if audit != "ok: no link, summary on Friday at 18:30 Australia/Sydney" {
		t.Errorf("the audit log says %q", audit)
	}
}

func TestEveryKindOfAlertHasAPage(t *testing.T) {
	for _, kind := range AllEvents {
		if pages[kind] == "" {
			t.Errorf("%s links nowhere", kind)
		}
	}
}

func TestTheLinkInDiscordAndEmail(t *testing.T) {
	f := newFixture(t)
	d := f.fakeDiscord(t)
	f.add(t, discordChannel(Linux, Version))
	f.Remember(t.Context(), "https://ibramenu.example.com", "")
	f.Raise(t.Context(), Event{Kind: Version, Level: Notice, Title: "IBRAMENU 3.0.0 is available"})
	f.SendPending(t.Context())
	if got := d.got(); len(got) != 1 || !strings.Contains(got[0], `"url":"https://ibramenu.example.com/"`) || !strings.Contains(got[0], `"color":2450411`) {
		t.Errorf("Discord got %v", got)
	}
	mail := string(compose(EmailSettings{From: "a@example.com", To: []string{"b@example.com"}},
		message{Title: "media isn't responding", Link: "https://ibramenu.example.com/linux"}, *f.clock))
	if !strings.Contains(mail, "Open IBRAMENU: https://ibramenu.example.com/linux") {
		t.Errorf("the email is %s", mail)
	}
}
