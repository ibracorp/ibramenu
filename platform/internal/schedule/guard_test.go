package schedule

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// crashingHosts is a list of Linux servers that can't be read without a crash.
type crashingHosts struct {
	*fakeHosts
	crash *bool
}

func (c crashingHosts) List(ctx context.Context) ([]hosts.Host, error) {
	if *c.crash {
		var list []hosts.Host
		return append(list, list[7]), nil // index out of range
	}
	return c.fakeHosts.List(ctx)
}

// Before, a crash while working on a run ended all of IBRAMENU. On every
// start the run was picked up and crashed it again.
func TestARunThatCrashesDoesNotStopIbramenuAndIsEndedAfterThreeTimes(t *testing.T) {
	st := newSite(t)
	crash := true
	st.s.hosts = crashingHosts{st.hosts, &crash}
	sch := daily()
	sch.Checks = []string{Health}
	st.save(sch)
	other := daily()
	other.Name, other.Checks, other.AllServers = "Proxmox only", []string{Proxmox}, false
	st.save(other)
	st.clock.set(monday.Add(time.Hour))

	// The first two crashes leave the run to be picked up again.
	for range 2 {
		st.tick()
		for _, run := range st.runs() {
			if run.ScheduleName == "Daily check" && run.State != "running" {
				t.Fatalf("after a crash the run is %+v", run)
			}
		}
	}
	st.tick()
	var daily, proxmox Run
	for _, run := range st.runs() {
		if run.ScheduleName == "Daily check" {
			daily = run
		} else {
			proxmox = run
		}
	}
	if daily.State != "failed" || !strings.Contains(daily.Detail, "ran into an error of its own 3 times") {
		t.Errorf("the run that crashed: %+v", daily)
	}
	// The other schedule was never held up.
	if proxmox.State != "attention" {
		t.Errorf("the other schedule's run: %+v", proxmox)
	}
	// Its schedule is free again: the next day it runs, and goes well once the cause is gone.
	crash = false
	st.clock.set(monday.Add(25 * time.Hour))
	st.tick()
	if run := st.runs()[0]; run.State == "skipped" || run.State == "running" {
		t.Errorf("the day after: %+v", run)
	}
}

// Right after a start every server looks offline, so a run then would
// report healthy servers as gone.
func TestNothingRunsByItselfWhileTheServersAreStillReconnecting(t *testing.T) {
	st := newSite(t)
	reconnecting := true
	st.s.WaitWhile(func(context.Context) bool { return reconnecting })
	sch := daily()
	sch.Checks = []string{Health}
	saved := st.save(sch)
	st.clock.set(monday.Add(time.Hour))
	st.tick()
	if runs := st.runs(); len(runs) != 0 {
		t.Fatalf("a run started while the servers were reconnecting: %+v", runs)
	}
	// A person who presses Run now is not kept waiting.
	if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	st.s.working.Wait()
	if runs := st.runs(); len(runs) != 1 || runs[0].StartedBy != "admin" || runs[0].State == "running" {
		t.Fatalf("run now: %+v", runs)
	}
	// The servers are back: the run that was due starts, a little late.
	reconnecting = false
	st.tick()
	if runs := st.runs(); len(runs) != 2 || runs[0].StartedBy != "schedule" || runs[0].State == "running" {
		t.Fatalf("after the servers are back: %+v", runs)
	}
}
