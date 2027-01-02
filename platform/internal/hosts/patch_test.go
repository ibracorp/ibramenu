package hosts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec/dockertest"
	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

// fakeServer is a Linux server for a patch run, with switches for what goes wrong.
type fakeServer struct {
	id   int64
	name string
	// What it was asked to do, without the questions.
	ran commands
	// installFails makes the package manager fail.
	installFails bool
	// brokenAfter is a service that fails once the updates are installed.
	brokenAfter string
	// docker is the server's Docker service, if it has one, and
	// dockerDies ends it once the updates are installed.
	docker     *dockertest.Fake
	dockerDies func()
	// hold keeps the install going until it is closed.
	hold chan struct{}
	// stop ends the server's agent, and connect starts it again.
	stop      func()
	connect   func()
	installed atomic.Bool
}

// order notes in which order the servers of a test were changed.
type order struct {
	mu    sync.Mutex
	names []string
}

func (o *order) add(name string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.names = append(o.names, name)
}

func (o *order) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.Join(o.names, " ")
}

// addServer adds a connected server. set changes it before its agent starts.
func addServer(t *testing.T, st *site, name string, pol *policy.Policy, installs *order, set func(*fakeServer)) *fakeServer {
	t.Helper()
	server := &fakeServer{name: name}
	if set != nil {
		set(server)
	}
	key := newKey(t)
	if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), name, key); err != nil {
		t.Fatal(err)
	}
	ex := fakeHost(t, pol)
	if server.docker != nil {
		ex.DockerSocket = server.docker.Socket
	}
	ex.Run = func(_ context.Context, program string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{program}, args...), " ")
		switch {
		case strings.HasPrefix(line, "systemctl list-units"):
			out := "  cron.service loaded active running Cron\n  old.service loaded failed failed Failed long ago\n"
			if server.brokenAfter != "" && server.installed.Load() {
				out += "  " + server.brokenAfter + " loaded failed failed Broken by the update\n"
			}
			return []byte(out), nil
		case strings.HasPrefix(line, "apt-get --simulate"):
			return []byte(aptSimulation), nil
		case strings.HasPrefix(line, "apt-get install"):
			server.ran.add(line)
			installs.add(name)
			if server.hold != nil {
				<-server.hold
			}
			if server.installFails {
				return []byte("E: Could not get lock /var/lib/dpkg/lock-frontend\n"), os.ErrInvalid
			}
			server.installed.Store(true)
			if server.dockerDies != nil {
				server.dockerDies()
			}
			return []byte("Setting up nginx\n"), nil
		}
		return []byte("kvm\n"), nil
	}
	// connect runs the agent until stop is called. A test can call it
	// again, as when the server finds IBRAMENU again.
	server.connect = func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		l := link.Link{
			Server: st.url, ServerPin: st.s.pin, Key: key, Version: ex.Version,
			Ask:     func(req ops.Request) ops.Result { return ex.Do(ctx, req) },
			MinWait: 5 * time.Millisecond, MaxWait: 20 * time.Millisecond,
		}
		go func() { l.Run(ctx); close(done) }()
		server.stop = func() { cancel(); <-done }
		t.Cleanup(func() { cancel(); <-done })
	}
	server.connect()
	want := "read-only"
	if pol != nil {
		want = pol.System
	}
	for range 400 {
		list, err := st.s.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range list {
			if host.Name == name && host.Connected && host.Limits != nil && host.Limits.System == want {
				server.id = host.ID
				return server
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s never connected", name)
	return nil
}

// patchSite is a site whose patch runs do not wait for servers to settle.
func patchSite(t *testing.T) *site {
	st := newSite(t)
	st.s.settle = 0
	// Times are saved in whole seconds, so these cannot be much shorter.
	st.s.health = 1500 * time.Millisecond
	st.s.grace = 2 * time.Second
	st.s.answer = 2 * time.Second
	return st
}

var nginx = []ops.Package{{Name: "nginx", Version: "1.22.1-10"}}

func targets(servers ...*fakeServer) []PatchTarget {
	var list []PatchTarget
	for _, server := range servers {
		list = append(list, PatchTarget{HostID: server.id, Packages: nginx})
	}
	return list
}

// runToEnd moves a patch run along until it has ended, the way Watch does.
func (st *site) runToEnd(id int64) PatchRun {
	st.t.Helper()
	for range 2000 {
		st.s.Advance(st.t.Context())
		runs, err := st.s.PatchRuns(st.t.Context())
		if err != nil {
			st.t.Fatal(err)
		}
		if runs[0].ID != id {
			st.t.Fatalf("the newest run is %d, not %d", runs[0].ID, id)
		}
		if runs[0].State != "running" && runs[0].State != "stopping" {
			return runs[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	st.t.Fatal("the patch run never ended")
	return PatchRun{}
}

func states(run PatchRun) string {
	var out []string
	for _, step := range run.Steps {
		out = append(out, step.HostName+"="+step.State)
	}
	return strings.Join(out, " ")
}

func TestAPatchRunStopsAtTheFirstFailedHealthCheck(t *testing.T) {
	st := patchSite(t)
	ctx := t.Context()
	var installs order
	a := addServer(t, st, "alpha", managed, &installs, nil)
	b := addServer(t, st, "beta", managed, &installs, func(s *fakeServer) { s.brokenAfter = "nginx.service" })
	c := addServer(t, st, "gamma", managed, &installs, nil)

	run, err := st.s.StartPatchRun(ctx, "ada", targets(a, b, c))
	if err != nil {
		t.Fatal(err)
	}
	if run.State != "running" || states(run) != "alpha=waiting beta=waiting gamma=waiting" || run.Steps[0].Packages != 1 {
		t.Fatalf("new run: %+v", run)
	}
	if _, err := st.s.StartPatchRun(ctx, "ada", targets(c)); err != ErrPatchRunning {
		t.Errorf("a second run: %v", err)
	}
	done := st.runToEnd(run.ID)
	if done.State != "failed" || states(done) != "alpha=ok beta=failed gamma=skipped" {
		t.Fatalf("run: %+v", done)
	}
	// Only the service that failed since counts, not the one that had failed before.
	if got := done.Steps[1].Detail; got != "Post-update health check: these services have failed since: nginx.service." {
		t.Errorf("beta: %q", got)
	}
	if !strings.HasPrefix(done.Detail, "Stopped at beta. Post-update health check") || done.FinishedAt == 0 {
		t.Errorf("run: %+v", done)
	}
	if !strings.Contains(done.Steps[0].Detail, "no service has failed since") || !done.Steps[0].RebootRequired {
		t.Errorf("alpha: %+v", done.Steps[0])
	}
	if !strings.Contains(done.Steps[2].Detail, "the run stopped at beta") {
		t.Errorf("gamma: %+v", done.Steps[2])
	}
	// The server after the failure was never touched.
	if installs.String() != "alpha beta" || len(c.ran.list) != 0 {
		t.Errorf("installs: %s, gamma ran %q", installs.String(), c.ran.list)
	}
	got := strings.Join(st.auditLines(), "\n")
	for _, want := range []string{
		"ada | start patch run | alpha, beta, gamma | asked",
		"ada | install updates | alpha: 1 package, patch run 1 | ok",
		"ada | patch run | alpha | ok",
		"ada | patch run | beta | failed: Post-update health check",
		"ada | patch run | patch run 1 | failed: Stopped at beta.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the audit log lacks %q:\n%s", want, got)
		}
	}
	// Afterwards a new run can start.
	again, err := st.s.StartPatchRun(ctx, "ada", targets(c))
	if err != nil {
		t.Fatal(err)
	}
	if done := st.runToEnd(again.ID); done.State != "ok" || states(done) != "gamma=ok" {
		t.Errorf("the next run: %+v", done)
	}
}

func TestAPatchRunGoesOneServerAtATime(t *testing.T) {
	st := patchSite(t)
	var installs order
	hold := make(chan struct{})
	a := addServer(t, st, "alpha", managed, &installs, func(s *fakeServer) { s.hold = hold })
	// This server keeps its services to itself, so they cannot be checked.
	b := addServer(t, st, "beta", &policy.Policy{System: "manage", Services: "off", Docker: "off"}, &installs, nil)
	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	// While the first server installs, the second is left alone.
	for range 100 {
		st.s.Advance(t.Context())
		time.Sleep(5 * time.Millisecond)
	}
	if runs, _ := st.s.PatchRuns(t.Context()); states(runs[0]) != "alpha=installing beta=waiting" || installs.String() != "alpha" {
		t.Fatalf("in the middle: %s, installs %s", states(runs[0]), installs.String())
	}
	close(hold)
	done := st.runToEnd(run.ID)
	if done.State != "ok" || done.Detail != "" || states(done) != "alpha=ok beta=ok" || installs.String() != "alpha beta" {
		t.Fatalf("run: %+v", done)
	}
	if !strings.Contains(done.Steps[1].Detail, "Its services weren't checked") {
		t.Errorf("beta: %+v", done.Steps[1])
	}
}

func TestAPatchRunStopsWhenUpdatesFail(t *testing.T) {
	st := patchSite(t)
	var installs order
	a := addServer(t, st, "alpha", managed, &installs, func(s *fakeServer) { s.installFails = true })
	b := addServer(t, st, "beta", managed, &installs, nil)
	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	done := st.runToEnd(run.ID)
	if done.State != "failed" || states(done) != "alpha=failed beta=skipped" || installs.String() != "alpha" {
		t.Fatalf("run: %+v", done)
	}
	if !strings.HasPrefix(done.Steps[0].Detail, "The updates weren't installed. not all updates were installed") {
		t.Errorf("alpha: %q", done.Steps[0].Detail)
	}
}

func TestAPatchRunStopsAtAServerThatDoesNotAllowIt(t *testing.T) {
	st := patchSite(t)
	var installs order
	a := addServer(t, st, "alpha", nil, &installs, nil) // read-only
	b := addServer(t, st, "beta", managed, &installs, nil)
	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	done := st.runToEnd(run.ID)
	if done.State != "failed" || states(done) != "alpha=failed beta=skipped" || installs.String() != "" ||
		!strings.Contains(done.Steps[0].Detail, "Changes to system are turned off") {
		t.Fatalf("run: %+v", done)
	}
}

func TestAPatchRunStopsWhenAServerDoesNotComeBack(t *testing.T) {
	st := patchSite(t)
	var installs order
	hold := make(chan struct{})
	a := addServer(t, st, "alpha", managed, &installs, func(s *fakeServer) { s.hold = hold })
	b := addServer(t, st, "beta", managed, &installs, nil)
	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	for installs.String() == "" {
		st.s.Advance(t.Context())
		time.Sleep(5 * time.Millisecond)
	}
	// The update goes through, and then the server is gone.
	close(hold)
	for {
		jobs, _ := st.s.Jobs(t.Context(), a.id)
		if len(jobs) == 1 && jobs[0].State == "ok" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.stop()
	done := st.runToEnd(run.ID)
	if done.State != "failed" || states(done) != "alpha=failed beta=skipped" || installs.String() != "alpha" {
		t.Fatalf("run: %+v", done)
	}
	// Which of the two it says depends on the moment: the agent's last call
	// may still count as recent when the check asks, and then no answer comes.
	if got := done.Steps[0].Detail; !strings.HasPrefix(got, "Post-update health check: ") ||
		!strings.Contains(got, ErrNotConnected.Error()) && !strings.Contains(got, ErrNoAnswer.Error()) {
		t.Errorf("alpha: %q", got)
	}
}

func TestStoppingAPatchRun(t *testing.T) {
	st := patchSite(t)
	ctx := t.Context()
	var installs order
	hold := make(chan struct{})
	a := addServer(t, st, "alpha", managed, &installs, func(s *fakeServer) { s.hold = hold })
	b := addServer(t, st, "beta", managed, &installs, nil)
	run, err := st.s.StartPatchRun(ctx, "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	for installs.String() == "" {
		st.s.Advance(ctx)
		time.Sleep(5 * time.Millisecond)
	}
	if err := st.s.StopPatchRun(ctx, run.ID, "grace"); err != nil {
		t.Fatal(err)
	}
	if err := st.s.StopPatchRun(ctx, run.ID, "grace"); err != nil {
		t.Errorf("stopping twice: %v", err)
	}
	if err := st.s.StopPatchRun(ctx, run.ID+1, "grace"); err != ErrNotFound {
		t.Errorf("a run that is not there: %v", err)
	}
	close(hold)
	// The server that was being patched finishes, with its health check.
	done := st.runToEnd(run.ID)
	if done.State != "stopped" || states(done) != "alpha=ok beta=skipped" || installs.String() != "alpha" ||
		done.Detail != "Stopped by grace. beta and the servers after it weren't touched." {
		t.Fatalf("run: %+v", done)
	}
	if err := st.s.StopPatchRun(ctx, run.ID, "grace"); err != ErrPatchEnded {
		t.Errorf("stopping a run that has ended: %v", err)
	}
}

func TestWhatAPatchRunRefuses(t *testing.T) {
	st := patchSite(t)
	ctx := t.Context()
	var installs order
	a := addServer(t, st, "alpha", managed, &installs, nil)
	many := make([]PatchTarget, MaxPatchServers+1)
	for i := range many {
		many[i] = PatchTarget{HostID: int64(i + 1), Packages: nginx}
	}
	for name, list := range map[string][]PatchTarget{
		"no servers":             nil,
		"a server twice":         targets(a, a),
		"a server without":       {{HostID: a.id}},
		"an option as a package": {{HostID: a.id, Packages: []ops.Package{{Name: "--reinstall", Version: "1"}}}},
		"too many servers":       many,
	} {
		if _, err := st.s.StartPatchRun(ctx, "ada", list); err != ErrPatchServers {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := st.s.StartPatchRun(ctx, "ada", []PatchTarget{{HostID: a.id + 5, Packages: nginx}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a server that is not there: %v", err)
	}
	if runs, err := st.s.PatchRuns(ctx); err != nil || len(runs) != 0 {
		t.Errorf("runs: %+v %v", runs, err)
	}
	if installs.String() != "" {
		t.Errorf("installs: %s", installs.String())
	}
}

// The breakage this guards against: an update of Docker or of what it runs
// on restarts every container, some don't come back, and no service has
// failed, so the run called the server healthy and went on to the next.
func TestAPatchRunLooksAtTheContainersBeforeAndAfter(t *testing.T) {
	st := patchSite(t)
	var installs order
	withDocker := &policy.Policy{System: "manage", Services: "manage", Docker: "read-only"}
	docker := func(dies bool) func(*fakeServer) {
		return func(s *fakeServer) {
			fake, stop, err := dockertest.Start()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stop)
			s.docker = fake
			if dies {
				s.dockerDies = stop
			}
		}
	}
	a := addServer(t, st, "alpha", withDocker, &installs, docker(false))
	b := addServer(t, st, "beta", withDocker, &installs, docker(true))
	c := addServer(t, st, "gamma", managed, &installs, nil)

	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b, c))
	if err != nil {
		t.Fatal(err)
	}
	done := st.runToEnd(run.ID)
	if done.State != "failed" || states(done) != "alpha=ok beta=failed gamma=skipped" {
		t.Fatalf("run: %+v", done)
	}
	// On alpha one container ran well before: the unhealthy one and the
	// one that had exited are not asked for again.
	if got, want := done.Steps[0].Detail, "Updates installed. The agent is responding, and no service has failed since. The container that ran before is running again."; got != want {
		t.Errorf("alpha: %q, want %q", got, want)
	}
	if got, want := done.Steps[1].Detail, "Post-update health check: Docker ran before the updates and isn't responding now."; got != want {
		t.Errorf("beta: %q, want %q", got, want)
	}
	if installs.String() != "alpha beta" {
		t.Errorf("installs: %s", installs.String())
	}
}

func TestWhichContainersAreBack(t *testing.T) {
	before := runningWell([]ops.Container{
		{Name: "web", State: "running", Health: "healthy", Restarts: 2}, {Name: "db", State: "running"}, {Name: "cache", State: "running", Health: "starting"},
		{Name: "sick", State: "running", Health: "unhealthy"}, {Name: "off", State: "exited"}, {Name: "loop", State: "restarting"},
	})
	if got := fmt.Sprint(before); got != "[{web 2} {db 0} {cache 0}]" {
		t.Fatalf("ran well before: %s", got)
	}
	if old := watchedFrom(`["web","db"]`); len(old) != 2 || old[1].Name != "db" {
		t.Errorf("a list saved as names alone: %v", old)
	}
	for _, tt := range []struct {
		name     string
		now      []ops.Container
		down     string
		starting bool
	}{
		{"all back", []ops.Container{{Name: "web", State: "running"}, {Name: "db", State: "running"}, {Name: "cache", State: "running", Health: "healthy"}, {Name: "new", State: "exited"}}, "", false},
		{"one still starting", []ops.Container{{Name: "web", State: "running", Health: "starting"}, {Name: "db", State: "running"}, {Name: "cache", State: "running"}}, "", true},
		{"one keeps failing between two looks", []ops.Container{{Name: "web", State: "running", Restarts: 2}, {Name: "db", State: "running", Restarts: 3}, {Name: "cache", State: "running"}}, "db (keeps restarting)", false},
		{"gone, restarting and unhealthy", []ops.Container{{Name: "db", State: "restarting"}, {Name: "cache", State: "running", Health: "unhealthy"}}, "web db cache", false},
	} {
		down, starting := notBack(before, tt.now)
		if strings.Join(down, " ") != tt.down || starting != tt.starting {
			t.Errorf("%s: down %q, starting %v", tt.name, down, starting)
		}
	}
}
