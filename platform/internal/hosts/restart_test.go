package hosts

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// restart is what a restart of IBRAMENU looks like to the Service: the
// agents are not connected, what the database says about them is as old as
// the time IBRAMENU was off, and Watch has just begun.
func (st *site) restart(off time.Duration, servers ...*fakeServer) *atomic.Int64 {
	st.t.Helper()
	for _, server := range servers {
		server.stop()
	}
	// A request that an agent had sent before it stopped may still be on
	// its way in. It must not be counted as a sign of life after the start.
	// Quiet for a while, not for a moment: the last request may not have
	// reached its handler yet.
	quiet := 0
	for range 400 {
		if quiet++; answering.Load() != 0 {
			quiet = 0
		}
		if quiet == 10 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if quiet < 10 {
		st.t.Fatal("the stopped agents are still being answered")
	}
	later := new(atomic.Int64)
	later.Store(int64(off))
	st.s.now = func() time.Time { return time.Now().Add(time.Duration(later.Load())) }
	st.s.started = st.s.now()
	return later
}

// The bug: the first look after a start judged every server by what the
// database said before IBRAMENU stopped, so a patch run failed at a healthy
// server that simply had not found IBRAMENU again yet.
func TestAfterAStartAPatchRunWaitsForItsServersToReconnect(t *testing.T) {
	st := patchSite(t)
	var installs order
	a := addServer(t, st, "alpha", managed, &installs, nil)
	b := addServer(t, st, "beta", managed, &installs, nil)
	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	// IBRAMENU is off for ten minutes before the first server's turn.
	st.restart(10*time.Minute, a, b)
	for range 5 {
		st.s.Advance(t.Context())
	}
	runs, err := st.s.PatchRuns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if runs[0].State != "running" || states(runs[0]) != "alpha=waiting beta=waiting" {
		t.Fatalf("right after the start: %s, %s, %s", runs[0].State, states(runs[0]), runs[0].Steps[0].Detail)
	}
	// The agents find IBRAMENU again, and the run goes on as if nothing happened.
	a.connect()
	b.connect()
	done := st.runToEnd(run.ID)
	if done.State != "ok" || states(done) != "alpha=ok beta=ok" || installs.String() != "alpha beta" {
		t.Fatalf("run: %+v, installs %s", done, installs.String())
	}
}

func TestAfterAStartAServerThatStaysAwayIsStillReported(t *testing.T) {
	st := patchSite(t)
	var installs order
	a := addServer(t, st, "alpha", managed, &installs, nil)
	b := addServer(t, st, "beta", managed, &installs, nil)
	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	later := st.restart(10*time.Minute, a, b)
	st.s.Advance(t.Context())
	// The time for finding IBRAMENU again passes, and alpha is still away.
	later.Add(int64(st.s.away() + agentPause + time.Second))
	done := st.runToEnd(run.ID)
	if done.State != "failed" || states(done) != "alpha=failed beta=skipped" || installs.String() != "" ||
		!strings.Contains(done.Steps[0].Detail, ErrNotConnected.Error()) {
		t.Fatalf("run: %+v", done)
	}
}

// An agent keeps the answer to a change while IBRAMENU is off. Giving the
// change up at the first look after a start threw that answer away.
func TestAfterAStartAnOldJobWaitsForItsAnswer(t *testing.T) {
	st := patchSite(t)
	var installs order
	a := addServer(t, st, "alpha", managed, &installs, nil)
	old := time.Now().Add(-answerWait - time.Minute).Unix()
	if _, err := st.s.db.Exec(`INSERT INTO linux_jobs (host_id, host_name, user, action, request, token, state, started_at)
		VALUES (?, 'alpha', 'ada', 'install-updates', '{}', 'token-1', 'running', ?)`, a.id, old); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		jobs, err := st.s.Jobs(t.Context(), a.id)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("jobs: %+v, %v", jobs, err)
		}
		return jobs[0].State
	}
	later := st.restart(0, a)
	st.s.Sweep(t.Context())
	if got := state(); got != "running" {
		t.Fatalf("right after the start the job is %q, want running", got)
	}
	// No answer came in the time an agent needs to find IBRAMENU again.
	later.Add(int64(st.s.away() + agentPause + time.Second))
	st.s.Sweep(t.Context())
	if got := state(); got != "unknown" {
		t.Fatalf("after the wait the job is %q, want unknown", got)
	}
}
