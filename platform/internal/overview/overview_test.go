package overview

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
)

// fakeLinux answers for the Linux servers. It has no way to change one.
type fakeLinux struct {
	mu       sync.Mutex
	list     []hosts.Host
	asked    []string
	services map[int64][]ops.Service
	updates  map[int64]ops.UpdateList
	docker   map[int64]hosts.DockerView
	fail     map[int64]error
	// slow is a server that never answers.
	slow int64
}

func (f *fakeLinux) note(ctx context.Context, what string, id int64) error {
	f.mu.Lock()
	f.asked = append(f.asked, what)
	f.mu.Unlock()
	if id == f.slow {
		<-ctx.Done()
		return ctx.Err()
	}
	return f.fail[id]
}

func (f *fakeLinux) List(context.Context) ([]hosts.Host, error) { return f.list, nil }

func (f *fakeLinux) Services(ctx context.Context, id int64) ([]ops.Service, error) {
	return f.services[id], f.note(ctx, "services", id)
}

func (f *fakeLinux) Updates(ctx context.Context, id int64) (ops.UpdateList, error) {
	return f.updates[id], f.note(ctx, "updates", id)
}

func (f *fakeLinux) Docker(ctx context.Context, id int64) (hosts.DockerView, error) {
	return f.docker[id], f.note(ctx, "docker", id)
}

type fakeProxmox struct {
	connections []proxmox.Connection
	inventory   proxmox.Inventory
	tasks       []proxmox.BackupTask
	tasksErr    error
	updates     []proxmox.NodeUpdates
	updatesErr  error
	reads       int
}

func (f *fakeProxmox) NodeUpdates(context.Context, int64) ([]proxmox.NodeUpdates, error) {
	return f.updates, f.updatesErr
}

func (f *fakeProxmox) List(context.Context) ([]proxmox.Connection, error) { return f.connections, nil }

func (f *fakeProxmox) Inventory(context.Context, int64) (proxmox.Inventory, error) {
	f.reads++
	return f.inventory, nil
}

func (f *fakeProxmox) BackupTasks(context.Context, int64) ([]proxmox.BackupTask, error) {
	return f.tasks, f.tasksErr
}

type fakeChecks []schedule.Run

func (f fakeChecks) Runs(context.Context, int) ([]schedule.Run, error) { return f, nil }

func all() *ops.Limits {
	return &ops.Limits{System: "read-only", Services: "read-only", Docker: "read-only"}
}

func texts(issues []Issue) string {
	var lines []string
	for _, issue := range issues {
		lines = append(lines, issue.Level+" "+issue.Area+": "+issue.Text)
	}
	return strings.Join(lines, "\n")
}

func TestLinuxServers(t *testing.T) {
	linux := &fakeLinux{
		list: []hosts.Host{
			{ID: 1, Name: "web", Connected: true, LastSeen: 100, Limits: all(),
				Facts: &ops.SystemFacts{OS: "Debian GNU/Linux 12 (bookworm)", DiskTotal: 100 << 30, DiskUsed: 40 << 30}},
			{ID: 2, Name: "media", Connected: true, LastSeen: 100, Limits: all(),
				Facts: &ops.SystemFacts{DiskTotal: 100 << 30, DiskUsed: 95 << 30, RebootRequired: true}},
			{ID: 3, Name: "dns", LastSeen: 50, Limits: all()},
			{ID: 4, Name: "new"},
			{ID: 5, Name: "locked", Connected: true, LastSeen: 100, Limits: &ops.Limits{System: "read-only", Services: "off", Docker: "off"},
				Facts: &ops.SystemFacts{DiskTotal: 10, DiskUsed: 1}},
			{ID: 6, Name: "broken", Connected: true, LastSeen: 100, Limits: all()},
		},
		updates: map[int64]ops.UpdateList{
			1: {Updates: []ops.Update{}},
			2: {Updates: []ops.Update{{Name: "openssl", Security: true}, {Name: "vim"}, {Name: "curl"}}},
			5: {Updates: []ops.Update{{Name: "vim"}}},
		},
		services: map[int64][]ops.Service{
			1: {{Unit: "ssh.service", Active: "active"}},
			2: {{Unit: "smbd.service", Active: "failed"}, {Unit: "ssh.service", Active: "active"}},
		},
		docker: map[int64]hosts.DockerView{
			1: {Facts: ops.DockerFacts{Installed: true, Running: true}, Containers: []ops.Container{{Name: "traefik", State: "running"}}},
			2: {Facts: ops.DockerFacts{Installed: true, Running: true}, Containers: []ops.Container{
				{Name: "plex", State: "running", Health: "unhealthy"}, {Name: "sonarr", State: "restarting"}, {Name: "radarr", State: "running"}}},
		},
		fail: map[int64]error{6: hosts.Refused{Text: "The server refused: no."}},
	}
	overview, err := New(linux, &fakeProxmox{}, nil).Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(overview.Linux) != 6 || overview.LastCheck != nil {
		t.Fatalf("got %+v", overview)
	}
	web, media, dns, fresh, locked, broken := overview.Linux[0], overview.Linux[1], overview.Linux[2], overview.Linux[3], overview.Linux[4], overview.Linux[5]

	if web.Level != Fine || len(web.Issues) != 0 || *web.Disk != 0.4 || *web.Updates != 0 || *web.FailedServices != 0 || *web.Containers != 1 || *web.Troubled != 0 ||
		web.OS != "Debian GNU/Linux 12 (bookworm)" {
		t.Errorf("web: %+v", web)
	}
	want := `attention health: Its disk is 95% full, with 5.0 GB free.
attention updates: 3 updates are pending, 1 of them a security update.
attention health: It needs a reboot to finish earlier updates.
attention health: 1 service has failed: smbd.service.
attention docker: 2 containers are unhealthy or restarting: plex (unhealthy), sonarr (restarting).`
	if got := texts(media.Issues); got != want || media.Level != Attention || *media.Updates != 3 || *media.Security != 1 || *media.Containers != 3 || *media.Troubled != 2 || !media.RebootRequired {
		t.Errorf("media: %+v\n%s", media, got)
	}
	if got := texts(dns.Issues); got != "attention health: Its agent is offline, so it can't be checked or managed." || dns.Level != Attention || dns.Updates != nil {
		t.Errorf("dns: %s", got)
	}
	if got := texts(fresh.Issues); got != "attention health: Its agent has never connected." {
		t.Errorf("new: %s", got)
	}
	// What a server doesn't allow isn't asked, and isn't a problem.
	if got := texts(locked.Issues); got != "info updates: 1 update is pending. None are security updates." || locked.Level != Info ||
		locked.FailedServices != nil || locked.Containers != nil {
		t.Errorf("locked: %+v %s", locked, got)
	}
	want = `attention updates: Couldn't check its updates. The server refused: no.
attention health: Couldn't check its services. The server refused: no.
attention docker: Couldn't check Docker. The server refused: no.`
	if got := texts(broken.Issues); got != want {
		t.Errorf("broken: %s", got)
	}
	// Nothing was asked of servers that are offline: 4 servers with 3, 3, 1 and 3 questions.
	if len(linux.asked) != 10 {
		t.Errorf("asked %v", linux.asked)
	}
	// Lists are never null, so the page can count them.
	if raw, _ := json.Marshal(overview); strings.Contains(string(raw), "null") {
		t.Errorf("the answer has a null: %s", raw)
	}
}

func TestASlowServerDoesNotHoldThePage(t *testing.T) {
	linux := &fakeLinux{slow: 1, list: []hosts.Host{{ID: 1, Name: "slow", Connected: true, Limits: &ops.Limits{System: "read-only"}}}}
	s := New(linux, &fakeProxmox{}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	server := s.readHost(ctx, linux.list[0])
	if got := texts(server.Issues); got != "attention updates: Couldn't check its updates. It took too long to respond." {
		t.Errorf("got %s", got)
	}
}

func TestProxmoxAndBackups(t *testing.T) {
	servers := &fakeProxmox{
		connections: []proxmox.Connection{
			{ID: 1, Address: "https://pve.example:8006", Version: "8.4.1"},
			{ID: 2, Address: "https://old.example:8006", Problem: "old.example:8006 isn't responding."},
		},
		inventory: proxmox.Inventory{
			Nodes: []proxmox.Node{{Name: "pve1", Online: true}, {Name: "pve2"}},
			Guests: []proxmox.Guest{
				{ID: 100, Name: "web", Status: "running"},
				{ID: 101, Name: "db", Status: "stopped", NoBackup: true},
				{ID: 102, Status: "running", NoBackup: true, BackupOff: true},
				{ID: 9000, Name: "template", Template: true, NoBackup: true},
			},
			Storage: []proxmox.Storage{
				{Name: "local", Node: "pve1", Active: true, Used: 95, Total: 100},
				{Name: "nas", Active: false},
				{Name: "fast", Node: "pve1", Active: true, Used: 10, Total: 100},
			},
			BackupJobs: []proxmox.BackupJob{{ID: "a", Enabled: true, NextRun: 900}, {ID: "b", Enabled: true, NextRun: 500}, {ID: "c", NextRun: 100}},
		},
		tasks: []proxmox.BackupTask{
			{UPID: "1", Node: "pve1", GuestID: 100, EndedAt: 10, Status: "job errors", Failed: true},
			{UPID: "2", Node: "pve1", GuestID: 102, EndedAt: 20, Status: "OK"},
			{UPID: "3", Node: "pve1", GuestID: 100, EndedAt: 30, Status: "OK"},
			{UPID: "4", Node: "pve1", GuestID: 102, EndedAt: 40, Status: "no space left", Failed: true},
			{UPID: "5", Node: "pve2", EndedAt: 50, Status: "job errors", Failed: true},
		},
	}
	checks := fakeChecks{
		{ID: 9, Kind: schedule.Patch, State: "ok", ScheduleName: "Patch night"},
		{ID: 8, Kind: schedule.Check, State: "running", ScheduleName: "Morning check"},
		{ID: 7, Kind: schedule.Check, State: "attention", ScheduleName: "Morning check", FinishedAt: 77, Attention: 3},
	}
	s := New(&fakeLinux{}, servers, checks)
	s.now = func() time.Time { return time.Unix(60, 0) }
	overview, err := s.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pve, old := overview.Proxmox[0], overview.Proxmox[1]
	want := `attention health: Node pve2 is offline.
attention health: Storage local on pve1 is 95% full.
attention health: Storage nas is unavailable.
attention backups: No backup job covers 1 guest: db (101).
attention backups: The only backup job for 102 is turned off. Turn it on in Proxmox, under Datacenter, Backup.
attention backups: The latest backup of 102 failed. Proxmox reported: no space left
attention backups: The latest backup job on node pve2 failed. Proxmox reported: job errors`
	if got := texts(pve.Issues); got != want {
		t.Errorf("got\n%s", got)
	}
	if pve.Name != "pve.example:8006" || !pve.Reachable || pve.Nodes != 2 || pve.NodesOnline != 1 || pve.Guests != 3 || pve.GuestsRunning != 2 ||
		!pve.BackupsKnown || pve.BackupJobs != 2 || pve.NextBackup != 500 || pve.Unprotected != 2 || pve.LastBackup != 30 || pve.FailedBackups != 2 {
		t.Errorf("pve: %+v", pve)
	}
	if got := texts(old.Issues); got != "attention health: old.example:8006 isn't responding." || old.Reachable || old.Level != Attention {
		t.Errorf("old: %+v", old)
	}
	if c := overview.LastCheck; c == nil || c.RunID != 7 || c.Attention != 3 || c.FinishedAt != 77 || c.Name != "Morning check" {
		t.Errorf("last check: %+v", c)
	}

	// A second look within a few seconds asks the servers nothing.
	if _, err := s.Read(t.Context()); err != nil || servers.reads != 1 {
		t.Errorf("read %d times, %v", servers.reads, err)
	}
	s.now = func() time.Time { return time.Now().Add(time.Minute) }
	if _, err := s.Read(t.Context()); err != nil || servers.reads != 2 {
		t.Errorf("read %d times, %v", servers.reads, err)
	}
}

func TestBackupsThatCannotBeRead(t *testing.T) {
	servers := &fakeProxmox{
		connections: []proxmox.Connection{{ID: 1, Address: "https://pve.example:8006"}},
		inventory: proxmox.Inventory{Nodes: []proxmox.Node{{Name: "pve1", Online: true}}, Guests: []proxmox.Guest{{ID: 100, NoBackup: true}},
			BackupProblem: "Couldn't read the backup jobs."},
		tasksErr: errors.New("private"),
	}
	overview, err := New(&fakeLinux{}, servers, nil).Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pve := overview.Proxmox[0]
	want := `attention backups: Couldn't read the backup jobs.
info backups: Couldn't read its recent backups. Something went wrong in IBRAMENU. The server's log has the details.`
	if got := texts(pve.Issues); got != want || pve.BackupsKnown || pve.Unprotected != 0 {
		t.Errorf("got %+v\n%s", pve, got)
	}
}

func TestAgentsThatAreOutOfDate(t *testing.T) {
	newer := func(way string) *hosts.AgentUpdate { return &hosts.AgentUpdate{Version: "3.0.0-preview.2", Way: way} }
	linux := &fakeLinux{list: []hosts.Host{
		{ID: 1, Name: "current", Connected: true},
		{ID: 2, Name: "ready", Connected: true, AgentUpdate: newer(hosts.AgentByButton)},
		{ID: 3, Name: "offline", AgentUpdate: newer(hosts.AgentByButton)},
		{ID: 4, Name: "read-only", Connected: true, AgentUpdate: newer(hosts.AgentNeedsManage)},
		{ID: 5, Name: "code build", Connected: true, AgentUpdate: newer(hosts.AgentByHand)},
	}}
	got, err := New(linux, &fakeProxmox{}, nil).Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Agents == nil || *got.Agents != (Agents{Outdated: 4, Ready: 1, Version: "3.0.0-preview.2"}) {
		t.Errorf("agents: %+v", got.Agents)
	}
	linux.list = linux.list[:1]
	if got, err := New(linux, &fakeProxmox{}, nil).Read(t.Context()); err != nil || got.Agents != nil {
		t.Errorf("with every agent up to date: %+v, %v", got.Agents, err)
	}
}

func TestProxmoxNodeUpdates(t *testing.T) {
	hidden := "Proxmox VE older than 9.2.31 doesn't show them to a read-only account. Update Proxmox on that node, and they'll show here."
	servers := &fakeProxmox{
		connections: []proxmox.Connection{{ID: 1, Address: "https://pve.example:8006"}},
		inventory:   proxmox.Inventory{Nodes: []proxmox.Node{{Name: "pve1", Online: true}}},
		updates: []proxmox.NodeUpdates{
			{Node: "pve1", State: proxmox.UpdatesRead, Count: 12},
			{Node: "pve2", State: proxmox.UpdatesRead},
			{Node: "pve3", State: proxmox.UpdatesRead, Count: 1},
			{Node: "pve4", State: proxmox.UpdatesHidden, Problem: hidden},
			{Node: "pve5", State: proxmox.UpdatesFailed, Problem: "The node didn't answer the question."},
			{Node: "pve6", State: proxmox.UpdatesHidden, Problem: hidden},
		},
	}
	read := func() ProxmoxServer {
		t.Helper()
		overview, err := New(&fakeLinux{}, servers, nil).Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return overview.Proxmox[0]
	}
	pve := read()
	want := `info updates: 12 updates are pending on node pve1. Install them from that node's Updates page in Proxmox.
info updates: 1 update is pending on node pve3. Install them from that node's Updates page in Proxmox.
attention updates: Couldn't check pending updates on node pve5. The node didn't answer the question.
info updates: Can't see pending updates on nodes pve4, pve6. ` + strings.Replace(hidden, "that node", "those nodes", 1)
	if got := texts(pve.Issues); got != want {
		t.Errorf("got\n%s", got)
	}
	if pve.Updates == nil || *pve.Updates != 13 || len(pve.UpdateNotes) != 1 || !strings.HasPrefix(pve.UpdateNotes[0], "Can't see pending updates on nodes pve4, pve6.") {
		t.Errorf("pve: %+v", pve)
	}

	// Updates that can't be seen are never counted as none.
	servers.updates = servers.updates[3:4:4]
	if pve = read(); pve.Updates != nil || len(pve.UpdateNotes) != 1 || pve.Level != Info {
		t.Errorf("hidden only: %+v", pve)
	}
	servers.updates, servers.updatesErr = nil, errors.New("private")
	pve = read()
	if got := texts(pve.Issues); pve.Updates != nil || !pve.Reachable ||
		got != "attention updates: Couldn't check the pending updates of its nodes. Something went wrong in IBRAMENU. The server's log has the details." {
		t.Errorf("failed: %+v\n%s", pve, got)
	}
	// Nothing pending anywhere is worth no line.
	servers.updates, servers.updatesErr = []proxmox.NodeUpdates{{Node: "pve1", State: proxmox.UpdatesRead}}, nil
	if pve = read(); pve.Updates == nil || *pve.Updates != 0 || len(pve.Issues) != 0 || pve.Level != Fine {
		t.Errorf("none pending: %+v", pve)
	}
}
