package hosts

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
	"github.com/ibracorp/ibramenu/platform/internal/guard"
)

// crashes makes every look at the clock crash while a run is worked on,
// which stands for any fault of IBRAMENU's own there. The agents of the
// test servers read the same clock at any moment, so the crash is only for
// a caller inside the guard that counts crashes, and ending the run, which
// comes after it, reads the real time.
func (st *site) crashes() {
	st.s.now = func() time.Time {
		pcs := make([]uintptr, 32)
		frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
		for {
			frame, more := frames.Next()
			if strings.HasSuffix(frame.Function, "guard.(*Strikes).Try") {
				panic("a fault of IBRAMENU's own")
			}
			if !more {
				return time.Now()
			}
		}
	}
}

// A run that IBRAMENU can't work on without crashing used to be tried for
// good: it counted as running, so no other patch run could start, and the
// crash held up every other change on Linux servers.
func TestARunThatKeepsCrashingIsEnded(t *testing.T) {
	st := patchSite(t)
	var installs order
	a := addServer(t, st, "alpha", managed, &installs, nil)
	b := addServer(t, st, "beta", managed, &installs, nil)
	run, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b))
	if err != nil {
		t.Fatal(err)
	}
	state := func() PatchRun {
		t.Helper()
		runs, err := st.s.PatchRuns(t.Context())
		if err != nil || len(runs) == 0 || runs[0].ID != run.ID {
			t.Fatal(runs, err)
		}
		return runs[0]
	}
	st.crashes()
	for try := 1; try < guard.Limit; try++ {
		st.s.Advance(t.Context())
		if got := state(); got.State != "running" {
			t.Fatalf("after %d crashes the run is %s", try, got.State)
		}
	}
	st.s.Advance(t.Context())
	got := state()
	if got.State != "failed" || got.Detail != guard.GaveUp || got.FinishedAt == 0 {
		t.Fatalf("after %d crashes: %+v", guard.Limit, got)
	}
	for _, step := range got.Steps {
		if step.State != "skipped" && step.State != "failed" {
			t.Errorf("%s is left as %s", step.HostName, step.State)
		}
	}
	if installs.String() != "" {
		t.Errorf("updates were installed on %s", installs.String())
	}
	// The servers are free again.
	if _, err := st.s.StartPatchRun(t.Context(), "ada", targets(a, b)); err != nil {
		t.Errorf("a new run after the one that was ended: %v", err)
	}
}

func TestAnAppSetThatKeepsCrashingIsEnded(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, _, _ := appHost(t, st, policy.Policy{System: "read-only", Services: "off", Docker: "manage"})
	set, err := st.s.StartAppSet(ctx, host.ID, "ada", []SetApp{{ID: "sonarr"}, {ID: "radarr"}})
	if err != nil {
		t.Fatal(err)
	}
	st.crashes()
	for range guard.Limit {
		st.s.AdvanceAppSets(ctx)
	}
	got, err := st.s.AppSetByID(ctx, set.ID)
	if err != nil || got.State != "failed" || got.Detail != guard.GaveUp {
		t.Fatalf("after %d crashes: %+v %v", guard.Limit, got, err)
	}
	if states := setStates(got); states != "failed: sonarr=skipped radarr=skipped" {
		t.Errorf("the set is %s", states)
	}
	if _, err := st.s.StartAppSet(ctx, host.ID, "ada", []SetApp{{ID: "sonarr"}}); err != nil {
		t.Errorf("a new set after the one that was ended: %v", err)
	}
}

func TestAnAgentRunThatKeepsCrashingIsEnded(t *testing.T) {
	st := newSite(t)
	st.offer("3.0.0-preview.2")
	st.agent("alpha", "3.0.0-preview.1", "manage")
	if _, err := st.s.StartAgentRun(t.Context(), "ada"); err != nil {
		t.Fatal(err)
	}
	st.crashes()
	for range guard.Limit {
		st.s.watchAgentRun(t.Context())
	}
	run := st.s.AgentRun()
	if run == nil || run.State != "failed" || run.Detail == "" || run.Detail[:len(guard.GaveUp)] != guard.GaveUp {
		t.Fatalf("after %d crashes: %+v", guard.Limit, run)
	}
	if _, err := st.s.StartAgentRun(t.Context(), "ada"); err != nil {
		t.Errorf("a new run after the one that was ended: %v", err)
	}
}
