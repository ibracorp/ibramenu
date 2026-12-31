package hosts

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

// offer puts a signed agent of this version where IBRAMENU hands it out.
func (st *site) offer(version string) {
	st.t.Helper()
	private, _, err := release.NewKey()
	if err != nil {
		st.t.Fatal(err)
	}
	key, err := release.PrivateKey(private)
	if err != nil {
		st.t.Fatal(err)
	}
	program := []byte("program " + version)
	signature, err := release.Sign(key, version, runtime.GOARCH, program)
	if err != nil {
		st.t.Fatal(err)
	}
	file := st.s.agentFile(runtime.GOARCH)
	os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.WriteFile(file, program, 0o755); err != nil {
		st.t.Fatal(err)
	}
	if err := os.WriteFile(file+".sig", signature, 0o644); err != nil {
		st.t.Fatal(err)
	}
}

// testAgent is a server whose agent answers an update the way the test says.
type testAgent struct {
	st   *site
	name string
	key  []byte
	ex   *Executor

	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	version string
	// onUpdate is what the agent does when it is asked to update itself.
	// It returns the answer, and the version that runs afterwards.
	onUpdate func() (ops.Result, string)
	asked    atomic.Int32
}

type Executor = struct {
	Do func(context.Context, ops.Request) ops.Result
}

func (a *testAgent) start(version string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.version = version
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.cancel, a.done = cancel, done
	l := link.Link{
		Server: a.st.url, ServerPin: a.st.s.pin, Key: a.key, Version: version,
		Ask: func(req ops.Request) ops.Result {
			if req.Op != ops.AgentUpdate {
				return a.ex.Do(ctx, req)
			}
			a.mu.Lock()
			a.asked.Add(1)
			result, next := a.onUpdate()
			a.mu.Unlock()
			if next != "" {
				// Like the real agent: the answer goes out first, then the
				// new version takes over.
				go func() {
					a.answered()
					a.stop()
					a.start(next)
				}()
			}
			return result
		},
		MinWait: 5 * time.Millisecond, MaxWait: 20 * time.Millisecond,
	}
	go func() { l.Run(ctx); close(done) }()
}

// answered waits until IBRAMENU has the agent's answer to its update.
func (a *testAgent) answered() {
	for range 2000 {
		var open int
		err := a.st.s.db.QueryRow("SELECT count(*) FROM linux_jobs WHERE host_name = ? AND state IN ('queued', 'running')", a.name).Scan(&open)
		if err != nil || open == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (a *testAgent) stop() {
	a.mu.Lock()
	cancel, done := a.cancel, a.done
	a.mu.Unlock()
	cancel()
	<-done
}

// agent adds a server with this name, agent version and level for its system.
func (st *site) agent(name, version, system string) *testAgent {
	st.t.Helper()
	key := newKey(st.t)
	if err := link.Enrol(st.t.Context(), st.url, st.s.pin, st.code(), name, key); err != nil {
		st.t.Fatal(err)
	}
	host := fakeHost(st.t, &policy.Policy{System: system, Services: "off", Docker: "off"})
	a := &testAgent{st: st, name: name, key: key, ex: &Executor{Do: host.Do}}
	a.onUpdate = func() (ops.Result, string) {
		return ops.Result{OK: true, Data: []byte(`{"output":"trying"}`)}, "3.0.0-preview.2"
	}
	a.start(version)
	st.t.Cleanup(a.stop)
	st.host(name, func(h Host) bool {
		return h.Connected && h.Limits != nil && h.Limits.System == system && h.AgentVersion == version
	})
	return a
}

// host waits until the server of this name is the way ready says.
func (st *site) host(name string, ready func(Host) bool) Host {
	st.t.Helper()
	var last Host
	for range 600 {
		list, err := st.s.List(st.t.Context())
		if err != nil {
			st.t.Fatal(err)
		}
		for _, h := range list {
			if h.Name == name {
				if ready(h) {
					return h
				}
				last = h
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	st.t.Fatalf("%s never got ready: %+v", name, last)
	return Host{}
}

// ended moves the run along until it has ended.
func (st *site) ended() AgentRun {
	st.t.Helper()
	for range 6000 {
		st.s.advanceAgentRun(st.t.Context())
		if run := st.s.AgentRun(); run != nil && !agentRunActive(run) {
			return *run
		}
		time.Sleep(5 * time.Millisecond)
	}
	st.t.Fatalf("the run never ended: %+v", st.s.AgentRun())
	return AgentRun{}
}

func TestWhichAgentsGetARelease(t *testing.T) {
	arch := runtime.GOARCH
	manage, readOnly := &ops.Limits{System: "manage"}, &ops.Limits{System: "read-only"}
	facts := &ops.SystemFacts{Arch: arch}
	for _, test := range []struct {
		name, agent, release string
		limits               *ops.Limits
		want                 string
	}{
		{"an older preview", "3.0.0-preview.1", "3.0.0-preview.2", manage, AgentByButton},
		{"an older preview on a read-only server", "3.0.0-preview.1", "3.0.0-preview.2", readOnly, AgentNeedsManage},
		{"the same version", "3.0.0-preview.2", "3.0.0-preview.2", manage, ""},
		{"a newer agent", "3.0.0", "3.0.0-preview.2", manage, ""},
		{"a code build and a preview of its number", "3.0.0-dev", "3.0.0-preview.2", manage, AgentByHand},
		{"a code build and the release of its number", "3.0.0-dev", "3.0.0", manage, AgentByHand},
		{"a code build, read-only", "3.0.0-dev", "3.0.0-preview.2", readOnly, AgentByHand},
		{"a code build and a later release", "3.0.0-dev", "3.0.1", manage, AgentByButton},
		{"a code build that is ahead", "3.1.0-dev", "3.0.2", manage, ""},
		{"no release", "3.0.0-preview.1", "", manage, ""},
		{"a version that is none", "banana", "3.0.0", manage, ""},
	} {
		releases := map[string]string{}
		if test.release != "" {
			releases[arch] = test.release
		}
		got := agentUpdate(Host{AgentVersion: test.agent, Limits: test.limits, Facts: facts}, releases)
		switch {
		case test.want == "" && got != nil:
			t.Errorf("%s: %+v, want none", test.name, got)
		case test.want != "" && (got == nil || got.Way != test.want || got.Version != test.release):
			t.Errorf("%s: %+v, want %s", test.name, got, test.want)
		}
	}
	// A server that keeps its system to itself says no processor.
	both := map[string]string{"amd64": "3.0.1", "arm64": "3.0.1"}
	if got := agentUpdate(Host{AgentVersion: "3.0.0", Limits: &ops.Limits{System: "off"}}, both); got == nil || got.Way != AgentNeedsManage {
		t.Errorf("without facts: %+v", got)
	}
	both["arm64"] = "3.0.2"
	if got := agentUpdate(Host{AgentVersion: "3.0.0"}, both); got != nil {
		t.Errorf("without facts and with two releases: %+v", got)
	}
}

func TestUpdateAllAgentsOneAtATime(t *testing.T) {
	st := newSite(t)
	st.offer("3.0.0-preview.2")
	alpha := st.agent("alpha", "3.0.0-preview.1", "manage")
	beta := st.agent("beta", "3.0.0-preview.1", "manage")
	st.agent("current", "3.0.0-preview.2", "manage")
	st.agent("locked", "3.0.0-preview.1", "read-only")
	st.agent("source", "3.0.0-dev", "manage")
	gone := st.agent("gone", "3.0.0-preview.1", "manage")
	gone.stop()
	if _, err := st.s.db.Exec("UPDATE linux_hosts SET last_seen = 1 WHERE name = 'gone'"); err != nil {
		t.Fatal(err)
	}

	run, err := st.s.StartAgentRun(t.Context(), "ada")
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Steps) != 2 || run.Steps[0].HostName != "alpha" || run.Steps[1].HostName != "beta" || run.Steps[0].To != "3.0.0-preview.2" {
		t.Fatalf("steps: %+v", run.Steps)
	}
	reasons := map[string]string{}
	for _, skip := range run.Skipped {
		reasons[skip.HostName] = skip.Reason
	}
	if len(reasons) != 3 || reasons["locked"] != AgentNeedsManage || reasons["source"] != AgentByHand || reasons["gone"] != AgentOffline {
		t.Errorf("skipped: %+v", run.Skipped)
	}
	if _, err := st.s.StartAgentRun(t.Context(), "ada"); err != ErrAgentRunning {
		t.Errorf("a second run: %v", err)
	}
	if _, err := st.s.StartPatchRun(t.Context(), "ada", []PatchTarget{{HostID: 1, Packages: []ops.Package{{Name: "bash", Version: "1"}}}}); err != ErrPatchAgents {
		t.Errorf("a patch run meanwhile: %v", err)
	}

	// Beta is not asked before alpha runs the new version.
	st.s.advanceAgentRun(t.Context())
	st.s.advanceAgentRun(t.Context())
	if beta.asked.Load() != 0 {
		t.Error("beta was asked before alpha was done")
	}
	run = st.ended()
	if run.State != "ok" || run.Steps[0].State != "ok" || run.Steps[1].State != "ok" || run.FinishedAt == 0 {
		t.Errorf("the run: %+v", run)
	}
	if alpha.asked.Load() != 1 || beta.asked.Load() != 1 {
		t.Errorf("asked: %d and %d", alpha.asked.Load(), beta.asked.Load())
	}
	for _, name := range []string{"alpha", "beta"} {
		if h := st.host(name, func(h Host) bool { return h.Connected }); h.AgentVersion != "3.0.0-preview.2" || h.AgentUpdate != nil {
			t.Errorf("%s afterwards: %+v", name, h)
		}
	}
	lines := strings.Join(st.auditLines(), "\n")
	for _, want := range []string{"ada | update all agents | alpha, beta | asked", "ada | update all agents |  | ok", "ada | update agent | alpha | ok"} {
		if !strings.Contains(lines, want) {
			t.Errorf("the audit log lacks %q:\n%s", want, lines)
		}
	}
	if _, err := st.s.StartAgentRun(t.Context(), "ada"); err != ErrAgentNone {
		t.Errorf("a run with nothing to do: %v", err)
	}
}

func TestAgentUpdatesStopAtTheFirstFailure(t *testing.T) {
	st := newSite(t)
	st.offer("3.0.0-preview.2")
	alpha := st.agent("alpha", "3.0.0-preview.1", "manage")
	beta := st.agent("beta", "3.0.0-preview.1", "manage")
	gamma := st.agent("gamma", "3.0.0-preview.1", "manage")
	beta.onUpdate = func() (ops.Result, string) {
		return ops.Result{Code: ops.CodeRefused, Error: "this agent was built without a release key, so it does not update itself"}, ""
	}
	if _, err := st.s.StartAgentRun(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	run := st.ended()
	if run.State != "failed" || run.Detail != "Stopped at beta. Not started: gamma." {
		t.Errorf("the run: %+v", run)
	}
	if run.Steps[0].State != "ok" || run.Steps[1].State != "failed" || run.Steps[2].State != "skipped" ||
		!strings.Contains(run.Steps[1].Detail, "from a code build") {
		t.Errorf("steps: %+v", run.Steps)
	}
	if alpha.asked.Load() != 1 || gamma.asked.Load() != 0 {
		t.Errorf("asked: alpha %d, gamma %d", alpha.asked.Load(), gamma.asked.Load())
	}
}

func TestAnAgentThatDoesNotComeBack(t *testing.T) {
	st := newSite(t)
	st.offer("3.0.0-preview.2")
	alpha := st.agent("alpha", "3.0.0-preview.1", "manage")
	st.agent("beta", "3.0.0-preview.1", "manage")
	// The answer is "trying it", and the old version stays.
	alpha.onUpdate = func() (ops.Result, string) { return ops.Result{OK: true}, "" }
	st.s.agentTrial = time.Hour
	if _, err := st.s.StartAgentRun(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	// While the trial lasts, the run waits.
	for range 20 {
		st.s.advanceAgentRun(t.Context())
		time.Sleep(10 * time.Millisecond)
	}
	if run := st.s.AgentRun(); run.State != "running" || run.Steps[0].State != "updating" {
		t.Fatalf("during the trial: %+v", run)
	}
	// The trial is over. Whole seconds are saved, so the job's end may be this very second.
	st.s.agentTrial = -time.Second
	run := st.ended()
	if run.State != "failed" || run.Steps[0].State != "failed" || !strings.Contains(run.Steps[0].Detail, "didn't come back with agent 3.0.0-preview.2") ||
		run.Steps[1].State != "skipped" {
		t.Errorf("the run: %+v", run)
	}
}

func TestStopUpdatingAgents(t *testing.T) {
	st := newSite(t)
	st.offer("3.0.0-preview.2")
	st.agent("alpha", "3.0.0-preview.1", "manage")
	beta := st.agent("beta", "3.0.0-preview.1", "manage")
	if err := st.s.StopAgentRun(t.Context(), "ada"); err != ErrAgentEnded {
		t.Errorf("stopping nothing: %v", err)
	}
	if _, err := st.s.StartAgentRun(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	st.s.advanceAgentRun(t.Context()) // alpha is asked
	if err := st.s.StopAgentRun(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	run := st.ended()
	if run.State != "stopped" || run.Steps[0].State != "ok" || run.Steps[1].State != "skipped" || beta.asked.Load() != 0 {
		t.Errorf("the run: %+v, beta asked %d times", run, beta.asked.Load())
	}
}
