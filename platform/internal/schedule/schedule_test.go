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
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// fakeHosts answers for the Linux servers. It has no way to change one.
type fakeHosts struct {
	mu    sync.Mutex
	list  []hosts.Host
	asked []string
	// hold keeps the first question about services waiting until it is closed.
	hold     chan struct{}
	services map[int64][]ops.Service
	updates  map[int64]ops.UpdateList
	docker   map[int64]hosts.DockerView
	images   map[int64]ops.ImageCheck
	fail     error
}

func (f *fakeHosts) note(what string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, what)
	return f.fail
}

func (f *fakeHosts) questions() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.asked, " ")
}

func (f *fakeHosts) List(context.Context) ([]hosts.Host, error) { return f.list, nil }

func (f *fakeHosts) Services(ctx context.Context, id int64) ([]ops.Service, error) {
	err := f.note("services")
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return f.services[id], err
}

func (f *fakeHosts) Updates(_ context.Context, id int64) (ops.UpdateList, error) {
	return f.updates[id], f.note("updates")
}

func (f *fakeHosts) Docker(_ context.Context, id int64) (hosts.DockerView, error) {
	return f.docker[id], f.note("docker")
}

func (f *fakeHosts) DockerImageCheck(_ context.Context, id int64) (ops.ImageCheck, error) {
	return f.images[id], f.note("images")
}

type fakeProxmox struct {
	inventory proxmox.Inventory
	err       error
	// updates and updatesErr are what the nodes say about their pending updates.
	updates    []proxmox.NodeUpdates
	updatesErr error

	// For the snapshots of a workflow: see workflow_test.go.
	mu sync.Mutex
	// now is the clock of the Proxmox server.
	now       func() time.Time
	guests    []proxmox.GuestAddresses
	snapshots map[int][]proxmox.Snapshot
	jobs      []*proxmox.Job
	did       []string
	taken     int
	// slow keeps the tasks in Proxmox running.
	slow bool
	// refuse is what Proxmox answers when asked for a snapshot of a guest,
	// and broken is how the task of such a snapshot fails.
	refuse map[int]error
	broken map[int]string
}

func (f *fakeProxmox) List(context.Context) ([]proxmox.Connection, error) {
	return []proxmox.Connection{{ID: 1, Address: "pve.example:8006"}}, nil
}

func (f *fakeProxmox) Inventory(context.Context, int64) (proxmox.Inventory, error) {
	return f.inventory, f.err
}

func (f *fakeProxmox) NodeUpdates(context.Context, int64) ([]proxmox.NodeUpdates, error) {
	return f.updates, f.updatesErr
}

// clock is a time that a test moves.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

type site struct {
	t       *testing.T
	s       *Service
	db      *sql.DB
	hosts   *fakeHosts
	patcher *fakePatcher
	pve     *fakeProxmox
	clock   *clock
}

// fakeLinux is both halves of the Linux servers.
type fakeLinux struct {
	*fakeHosts
	*fakePatcher
}

var sydney = location("Australia/Sydney")

// monday is a Monday morning in Sydney.
var monday = time.Date(2026, 12, 28, 9, 0, 0, 0, sydney)

func allLimits(level string) *ops.Limits {
	return &ops.Limits{System: level, Services: level, Docker: level}
}

func newSite(t *testing.T) *site {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// The stand-ins below are not in the database, and a saved link
	// between a server and its guest refers to both.
	for id := 1; id <= 6; id++ {
		if _, err := db.Exec("INSERT INTO linux_hosts (id, name, key_pin, enrolled_at, enrolled_by) VALUES (?, 's', ?, 1, 'u')", id, fmt.Sprint("pin ", id)); err != nil {
			t.Fatal(err)
		}
	}
	for id := 1; id <= 2; id++ {
		if _, err := db.Exec("INSERT INTO proxmox_connections (id, address, token_id, secret, fingerprint, created_at) VALUES (?, ?, 't', x'00', '', 1)", id, fmt.Sprint("https://pve", id, ".example:8006")); err != nil {
			t.Fatal(err)
		}
	}
	linux := &fakeHosts{
		list: []hosts.Host{
			{ID: 1, Name: "alpha", Connected: true, Limits: allLimits("read-only"),
				Facts: &ops.SystemFacts{DiskTotal: 100 << 30, DiskUsed: 40 << 30}},
			{ID: 2, Name: "beta", Connected: true, Limits: allLimits("read-only"),
				Facts: &ops.SystemFacts{DiskTotal: 100 << 30, DiskUsed: 95 << 30, RebootRequired: true}},
		},
		services: map[int64][]ops.Service{
			1: {{Unit: "cron.service", Active: "active"}},
			2: {{Unit: "nginx.service", Active: "failed"}, {Unit: "cron.service", Active: "active"}},
		},
		updates: map[int64]ops.UpdateList{
			2: {Updates: []ops.Update{{Name: "openssl", New: "3.0.2", Security: true}, {Name: "vim", New: "9.1"}}},
		},
		docker: map[int64]hosts.DockerView{
			1: {Facts: ops.DockerFacts{Installed: true, Running: true}, Containers: []ops.Container{
				{Name: "web", State: "running", Health: "unhealthy"}, {Name: "db", State: "running"}}},
		},
		images: map[int64]ops.ImageCheck{
			1: {Images: []ops.ImageState{{Image: "nginx:1.27", State: "update"}, {Image: "postgres:17", State: "current"}}},
		},
	}
	pve := &fakeProxmox{inventory: proxmox.Inventory{
		Nodes:   []proxmox.Node{{Name: "pve1", Online: true}},
		Storage: []proxmox.Storage{{Name: "local", Node: "pve1", Active: true, Used: 95, Total: 100}},
		Guests:  []proxmox.Guest{{ID: 100, Name: "web", NoBackup: true}, {ID: 101, Name: "db", NoBackup: true, BackupOff: true}, {ID: 102, Name: "cache", NoBackup: true, BackupOff: true}, {ID: 900, Template: true, NoBackup: true}},
	}, updates: []proxmox.NodeUpdates{
		{Node: "pve1", State: proxmox.UpdatesRead, Count: 4},
		{Node: "pve2", State: proxmox.UpdatesRead},
		{Node: "pve3", State: proxmox.UpdatesHidden, Problem: "Proxmox VE older than 9.2.31 doesn't show them to a read-only account. Update Proxmox on that node, and they'll show here."},
	}}
	c := &clock{t: monday}
	patcher := &fakePatcher{db: db, now: c.now, runs: map[int64]*hosts.PatchRun{}, jobs: map[int64]hosts.Job{}}
	s := New(db, fakeLinux{linux, patcher}, pve)
	s.now, s.poll = c.now, 5*time.Millisecond
	pve.now = c.now
	return &site{t, s, db, linux, patcher, pve, c}
}

// daily is a check of everything, every day at 10:00 in Sydney.
func daily() Schedule {
	return Schedule{Name: "Daily check", Kind: Check, Enabled: true, Days: []int{0, 1, 2, 3, 4, 5, 6}, Time: "10:00", Zone: "Australia/Sydney",
		Checks: []string{Health, Updates, Docker, Proxmox}, AllServers: true}
}

func (st *site) save(sch Schedule) Schedule {
	st.t.Helper()
	saved, err := st.s.Save(st.t.Context(), "admin", sch)
	if err != nil {
		st.t.Fatal(err)
	}
	return saved
}

// tick looks at the schedules and waits for the runs it started.
func (st *site) tick() {
	st.s.Tick(st.t.Context())
	st.s.working.Wait()
}

func (st *site) runs() []Run {
	st.t.Helper()
	runs, err := st.s.Runs(st.t.Context(), 100)
	if err != nil {
		st.t.Fatal(err)
	}
	return runs
}

func (st *site) audit() string {
	st.t.Helper()
	entries, err := store.AuditLog(st.t.Context(), st.db, 0, 100)
	if err != nil {
		st.t.Fatal(err)
	}
	var lines []string
	for _, e := range entries {
		lines = append(lines, e.User+" | "+e.Action+" | "+e.Target+" | "+e.Result)
	}
	return strings.Join(lines, "\n")
}

func TestNextTime(t *testing.T) {
	everyDay := []int{0, 1, 2, 3, 4, 5, 6}
	at := func(text string) time.Time {
		parsed, err := time.ParseInLocation("2006-01-02 15:04", text, sydney)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	for _, test := range []struct {
		name   string
		days   []int
		minute int
		after  string
		want   string
	}{
		{"later today", everyDay, 10 * 60, "2026-12-28 09:00", "2026-12-28 10:00"},
		{"at the time itself, the next day", everyDay, 10 * 60, "2026-12-28 10:00", "2026-12-29 10:00"},
		{"only on Sundays", []int{0}, 3 * 60, "2026-12-28 09:00", "2027-01-03 03:00"},
		{"today is the only day and the time has passed", []int{1}, 8 * 60, "2026-12-28 09:00", "2027-01-04 08:00"},
		// Sydney's clocks go from 02:00 to 03:00 on 4 October 2026: 02:30 does not exist.
		{"a time that the clocks skip", everyDay, 2*60 + 30, "2026-10-03 12:00", "2026-10-04 03:30"},
		{"the day after the skipped time", everyDay, 2*60 + 30, "2026-10-04 03:30", "2026-10-05 02:30"},
	} {
		got := nextAfter(test.days, test.minute, sydney, at(test.after))
		if !got.Equal(at(test.want)) {
			t.Errorf("%s: got %s, want %s", test.name, got.In(sydney).Format("2006-01-02 15:04"), test.want)
		}
	}

	// Sydney's clocks go back from 03:00 to 02:00 on 5 April 2026, so 02:30
	// comes twice that night. The schedule runs at one of them, and not at both.
	first := nextAfter(everyDay, 2*60+30, sydney, at("2026-04-04 12:00"))
	if local := first.In(sydney); local.Day() != 5 || local.Format("15:04") != "02:30" {
		t.Errorf("the night the clocks go back: got %s", local)
	}
	if next := nextAfter(everyDay, 2*60+30, sydney, first).In(sydney); next.Day() != 6 || next.Format("15:04") != "02:30" {
		t.Errorf("after the night the clocks go back: got %s", next)
	}
	// The same moment is planned whatever zone the computer's clock shows.
	if got := nextAfter(everyDay, 10*60, sydney, at("2026-12-28 09:00").UTC()); !got.Equal(at("2026-12-28 10:00")) {
		t.Errorf("from a UTC clock: got %s", got)
	}
}

func TestWhatASchedulesNeeds(t *testing.T) {
	st := newSite(t)
	for name, change := range map[string]func(*Schedule){
		"no name":                    func(s *Schedule) { s.Name = "  " },
		"a long name":                func(s *Schedule) { s.Name = strings.Repeat("x", 61) },
		"an unknown kind":            func(s *Schedule) { s.Kind = "reboot" },
		"a patch without a window":   func(s *Schedule) { s.Kind = Patch },
		"a patch with a long window": func(s *Schedule) { s.Kind, s.WindowMinutes = Patch, 13*60 },
		"no day":                     func(s *Schedule) { s.Days = nil },
		"an eighth day":              func(s *Schedule) { s.Days = []int{7} },
		"a wrong time":               func(s *Schedule) { s.Time = "25:00" },
		"a short time":               func(s *Schedule) { s.Time = "3:00" },
		"no zone":                    func(s *Schedule) { s.Zone = "" },
		"this computer":              func(s *Schedule) { s.Zone = "Local" },
		"an unknown zone":            func(s *Schedule) { s.Zone = "Mars/Olympus" },
		"a path as zone":             func(s *Schedule) { s.Zone = "../../etc/passwd" },
		"nothing to check":           func(s *Schedule) { s.Checks = nil },
		"an unknown check":           func(s *Schedule) { s.Checks = []string{Health, "reboot"} },
		"no server":                  func(s *Schedule) { s.AllServers = false },
		"a server twice":             func(s *Schedule) { s.AllServers, s.Servers = false, []int64{1, 1} },
	} {
		sch := daily()
		change(&sch)
		if _, err := st.s.Save(t.Context(), "admin", sch); !errors.As(err, new(Invalid)) {
			t.Errorf("%s: got %v, want a refusal", name, err)
		}
	}
	// Proxmox alone needs no Linux server.
	sch := daily()
	sch.AllServers, sch.Checks = false, []string{Proxmox}
	saved := st.save(sch)
	if want := monday.Add(time.Hour).Unix(); saved.NextDue != want {
		t.Errorf("next run: got %d, want %d", saved.NextDue, want)
	}
	// Changing it keeps its number, and turning it off takes away its next run.
	saved.Name, saved.Enabled = "  Weekly\tbackup check ", false
	changed := st.save(saved)
	if changed.ID != saved.ID || changed.Name != "Weekly backup check" || changed.NextDue != 0 {
		t.Errorf("after the change: %+v", changed)
	}
	if _, err := st.s.Save(t.Context(), "admin", Schedule{ID: 99, Name: "x", Kind: Check, Days: []int{1}, Time: "01:00", Zone: "UTC",
		Checks: []string{Proxmox}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a schedule that is gone: %v", err)
	}
	if log := st.audit(); !strings.Contains(log, "admin | add schedule | Daily check | ok: check, every day at 10:00 Australia/Sydney, on") ||
		!strings.Contains(log, "admin | change schedule | Weekly backup check | ok: check, every day at 10:00 Australia/Sydney, off") {
		t.Errorf("audit log:\n%s", log)
	}
}

func TestACheckRunsWhenItIsDueAndReportsWhatNeedsAttention(t *testing.T) {
	st := newSite(t)
	st.save(daily())

	st.tick()
	if runs := st.runs(); len(runs) != 0 {
		t.Fatalf("it ran an hour early: %+v", runs)
	}
	st.clock.set(monday.Add(time.Hour + time.Second))
	st.tick()
	st.tick() // a second look starts nothing new
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Attention != 8 || runs[0].Detail != "8 things need attention." ||
		runs[0].StartedBy != "schedule" || runs[0].DueAt != monday.Add(time.Hour).Unix() {
		t.Fatalf("runs: %+v", runs)
	}
	run, err := st.s.Run(t.Context(), runs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, system := range run.Report.Systems {
		for _, finding := range system.Findings {
			lines = append(lines, system.Name+": "+finding.Level+": "+finding.Text)
		}
	}
	want := `alpha: ok: Its disk is 40% full.
alpha: ok: No failed services.
alpha: ok: No pending updates.
alpha: attention: 1 container is unhealthy or restarting: web (unhealthy).
alpha: info: 1 image has an update available: nginx:1.27.
beta: attention: Its disk is 95% full, with 5.0 GB free.
beta: attention: It needs a reboot to finish earlier updates.
beta: attention: 1 service has failed: nginx.service.
beta: attention: 2 updates are pending, 1 of them a security update.
pve.example:8006: ok: 1 node is online.
pve.example:8006: attention: Storage local on pve1 is 95% full.
pve.example:8006: attention: No backup job covers 1 guest: web (100).
pve.example:8006: attention: The only backup jobs for 2 guests are turned off: db (101), cache (102). Turn them on in Proxmox, under Datacenter, Backup.
pve.example:8006: info: 4 updates are pending on node pve1. Install them from that node's Updates page in Proxmox.
pve.example:8006: ok: No pending updates on node pve2.
pve.example:8006: info: Can't see pending updates on node pve3. Proxmox VE older than 9.2.31 doesn't show them to a read-only account. Update Proxmox on that node, and they'll show here.`
	if got := strings.Join(lines, "\n"); got != want {
		t.Errorf("report:\n%s\nwant:\n%s", got, want)
	}
	// The next run is planned for tomorrow, and the list shows the last one.
	list, err := st.s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].NextDue != monday.Add(25*time.Hour).Unix() || list[0].LastRun == nil || list[0].LastRun.ID != run.ID {
		t.Errorf("list: %+v", list)
	}
	if log := st.audit(); !strings.Contains(log, "schedule: Daily check | scheduled check | Daily check | attention: 8 things need attention.") {
		t.Errorf("audit log:\n%s", log)
	}
}

func TestACheckRespectsWhatAServerLetsItSee(t *testing.T) {
	st := newSite(t)
	st.hosts.list = []hosts.Host{
		{ID: 1, Name: "closed", Connected: true, Limits: allLimits("off")},
		{ID: 2, Name: "gone", LastSeen: monday.Add(-48 * time.Hour).Unix(), Limits: allLimits("manage")},
		{ID: 3, Name: "not chosen", Connected: true, Limits: allLimits("manage")},
	}
	sch := daily()
	sch.AllServers, sch.Servers, sch.Checks = false, []int64{1, 2}, []string{Health, Updates, Docker}
	sch = st.save(sch)
	run, err := st.s.RunNow(t.Context(), sch.ID, "admin")
	if err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if asked := st.hosts.questions(); asked != "" {
		t.Errorf("servers were asked what they do not allow: %s", asked)
	}
	run, err = st.s.Run(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != "attention" || run.Attention != 1 || run.StartedBy != "admin" || len(run.Report.Systems) != 2 {
		t.Fatalf("run: %+v", run)
	}
	closed, gone := run.Report.Systems[0], run.Report.Systems[1]
	if len(closed.Findings) != 3 || closed.Findings[0].Level != Info || !strings.Contains(closed.Findings[2].Text, "system access is off") {
		t.Errorf("a server that shows nothing: %+v", closed)
	}
	if want := "Its agent is offline, so nothing could be checked. It last connected on 26 December at 09:00."; len(gone.Findings) != 1 || gone.Findings[0].Text != want {
		t.Errorf("a server that is gone: %+v", gone)
	}
}

func TestProblemsWhileCheckingAreReported(t *testing.T) {
	st := newSite(t)
	st.hosts.list = st.hosts.list[:1]
	st.hosts.fail = hosts.ErrNoAnswer
	st.pve.err = errors.New("dial tcp 10.1.2.3:8006: connection refused")
	sch := st.save(daily())
	run, err := st.s.RunNow(t.Context(), sch.ID, "admin")
	if err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if run, err = st.s.Run(t.Context(), run.ID); err != nil || run.State != "attention" || run.Attention != 4 {
		t.Fatalf("run: %+v, %v", run, err)
	}
	var text []string
	for _, system := range run.Report.Systems {
		for _, finding := range system.Findings {
			text = append(text, finding.Text)
		}
	}
	all := strings.Join(text, "\n")
	if !strings.Contains(all, "Couldn't check its services. The server's agent didn't respond in time. Try again.") {
		t.Errorf("report:\n%s", all)
	}
	// What is not written for people stays in the log.
	if strings.Contains(all, "10.1.2.3") || !strings.Contains(all, "Couldn't reach it, so nothing could be checked. Something went wrong in IBRAMENU.") {
		t.Errorf("report:\n%s", all)
	}
}

func TestTimesMissedWhileIbramenuWasOffRunOnce(t *testing.T) {
	st := newSite(t)
	st.save(daily())
	// Three planned times pass while IBRAMENU is not running.
	st.clock.set(monday.Add(3*24*time.Hour + 2*time.Hour))
	st.tick()
	st.tick()
	runs := st.runs()
	if len(runs) != 1 || !strings.HasSuffix(runs[0].Detail, "It ran later than planned, because IBRAMENU wasn't running at that time.") {
		t.Fatalf("runs: %+v", runs)
	}
	list, _ := st.s.List(t.Context())
	if want := monday.Add(4*24*time.Hour + time.Hour).Unix(); list[0].NextDue != want {
		t.Errorf("next run: got %s", time.Unix(list[0].NextDue, 0).In(sydney))
	}
}

func TestAScheduleThatIsOffNeverRunsByItself(t *testing.T) {
	st := newSite(t)
	sch := daily()
	sch.Enabled = false
	sch = st.save(sch)
	st.clock.set(monday.Add(48 * time.Hour))
	st.tick()
	if runs := st.runs(); len(runs) != 0 {
		t.Fatalf("it ran: %+v", runs)
	}
	// Turned on, it waits for its next time and does not make up for the past.
	on, err := st.s.SetEnabled(t.Context(), sch.ID, "admin", true)
	if err != nil || on.NextDue != monday.Add(49*time.Hour).Unix() {
		t.Fatalf("turned on: %+v, %v", on, err)
	}
	st.tick()
	if runs := st.runs(); len(runs) != 0 {
		t.Fatalf("it ran: %+v", runs)
	}
	if _, err := st.s.SetEnabled(t.Context(), sch.ID, "admin", false); err != nil {
		t.Fatal(err)
	}
	st.clock.set(monday.Add(72 * time.Hour))
	st.tick()
	if runs := st.runs(); len(runs) != 0 {
		t.Fatalf("it ran after it was turned off: %+v", runs)
	}
	if _, err := st.s.SetEnabled(t.Context(), 99, "admin", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a schedule that is gone: %v", err)
	}
}

func TestARunThatIsStillUnderWayIsNotStartedAgain(t *testing.T) {
	st := newSite(t)
	st.hosts.hold = make(chan struct{})
	sch := st.save(daily())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context()) // the check starts and waits for a server
	for st.hosts.questions() == "" {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := st.s.RunNow(t.Context(), sch.ID, "admin"); !errors.Is(err, ErrRunning) {
		t.Errorf("run now: %v", err)
	}
	// Its next time comes while it is still running.
	st.clock.set(monday.Add(25 * time.Hour))
	st.s.Tick(t.Context())
	runs := st.runs()
	if len(runs) != 2 || runs[0].State != "skipped" || runs[1].State != "running" {
		t.Fatalf("runs: %+v", runs)
	}
	close(st.hosts.hold)
	st.s.working.Wait()
	if runs = st.runs(); runs[1].State != "attention" || runs[0].State != "skipped" {
		t.Fatalf("runs: %+v", runs)
	}
	if got := strings.Count(st.hosts.questions(), "updates"); got != 2 {
		t.Errorf("the servers were asked for their updates %d times, want once each", got)
	}
}

func TestARestartInTheMiddleStartsTheCheckAgain(t *testing.T) {
	st := newSite(t)
	st.hosts.hold = make(chan struct{})
	st.save(daily())
	st.clock.set(monday.Add(time.Hour))

	// IBRAMENU stops while the check waits for a server.
	ctx, stop := context.WithCancel(t.Context())
	st.s.Tick(ctx)
	for st.hosts.questions() == "" {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	st.s.working.Wait()
	if runs := st.runs(); len(runs) != 1 || runs[0].State != "running" {
		t.Fatalf("after the stop: %+v", runs)
	}

	// It starts again, with the same database.
	again := New(st.db, fakeLinux{st.hosts, st.patcher}, st.pve)
	again.now = st.clock.now
	close(st.hosts.hold)
	again.Tick(t.Context())
	again.working.Wait()
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].Attention != 8 {
		t.Fatalf("after the restart: %+v", runs)
	}
}

func TestRemovingAScheduleKeepsItsResults(t *testing.T) {
	st := newSite(t)
	st.hosts.hold = make(chan struct{})
	sch := st.save(daily())
	other := daily()
	other.Name = "Second"
	st.save(other)
	if _, err := st.s.RunNow(t.Context(), sch.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	for st.hosts.questions() == "" {
		time.Sleep(5 * time.Millisecond)
	}
	if name, err := st.s.Remove(t.Context(), sch.ID, "admin"); err != nil || name != "Daily check" {
		t.Fatalf("remove: %q, %v", name, err)
	}
	close(st.hosts.hold)
	st.s.working.Wait()
	// The check that was under way had read everything, so its result stays.
	runs := st.runs()
	if len(runs) != 1 || runs[0].State != "attention" || runs[0].ScheduleName != "Daily check" {
		t.Fatalf("runs: %+v", runs)
	}
	if _, err := st.s.Remove(t.Context(), sch.ID, "admin"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removed twice: %v", err)
	}
	if _, err := st.s.RunNow(t.Context(), sch.ID, "admin"); !errors.Is(err, ErrNotFound) {
		t.Errorf("run a removed schedule: %v", err)
	}
	if _, err := st.s.Run(t.Context(), 99); !errors.Is(err, ErrNoRun) {
		t.Errorf("a result that does not exist: %v", err)
	}
	if list, _ := st.s.List(t.Context()); len(list) != 1 || list[0].Name != "Second" {
		t.Errorf("list: %+v", list)
	}
}

func TestOldResultsLeaveTheHistory(t *testing.T) {
	st := newSite(t)
	sch := daily()
	sch.Checks, sch.AllServers = []string{Proxmox}, false
	sch = st.save(sch)
	for range keepRuns + 5 {
		if _, err := st.s.RunNow(t.Context(), sch.ID, "admin"); err != nil {
			t.Fatal(err)
		}
		st.s.working.Wait()
	}
	var kept int
	if err := st.db.QueryRow("SELECT count(*) FROM schedule_runs").Scan(&kept); err != nil || kept != keepRuns {
		t.Errorf("%d results are kept, want %d (%v)", kept, keepRuns, err)
	}
}

func TestThereIsALimitToTheNumberOfSchedules(t *testing.T) {
	st := newSite(t)
	for range MaxSchedules {
		st.save(daily())
	}
	if _, err := st.s.Save(t.Context(), "admin", daily()); !errors.Is(err, ErrTooMany) {
		t.Errorf("one too many: %v", err)
	}
}

func TestWhoeverAsksIsToldHowEachRunEnded(t *testing.T) {
	st := newSite(t)
	var mu sync.Mutex
	var told []Run
	st.s.OnEnd(func(_ context.Context, run Run) {
		mu.Lock()
		defer mu.Unlock()
		told = append(told, run)
	})
	sch, err := st.s.Save(t.Context(), "ada", Schedule{Name: "Daily", Kind: Check, Days: []int{0, 1, 2, 3, 4, 5, 6}, Time: "06:00",
		Zone: "Australia/Sydney", Checks: []string{Health}, AllServers: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.s.RunNow(t.Context(), sch.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(told) != 1 {
		t.Fatalf("told %d times", len(told))
	}
	// beta's disk is nearly full, it needs a reboot and a service failed.
	if run := told[0]; run.State != "attention" || run.Attention != 3 || run.Detail != "3 things need attention." || run.Report == nil ||
		len(run.Report.Systems) != 2 || run.ScheduleName != "Daily" || run.FinishedAt == 0 {
		t.Errorf("got %+v", run)
	}
}
