package schedule

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Before, a run that hung held its schedule for as long as it liked: every
// later run was skipped, and a skipped run tells nobody.
func TestARunThatHangsIsToldOnce(t *testing.T) {
	st := newSite(t)
	st.hosts.hold = make(chan struct{})
	var told []Run
	st.s.OnSlow(func(_ context.Context, run Run) { told = append(told, run) })
	st.save(daily())
	st.clock.set(monday.Add(time.Hour))
	st.s.Tick(t.Context()) // the check starts and waits for a server
	for st.hosts.questions() == "" {
		time.Sleep(5 * time.Millisecond)
	}
	st.clock.set(monday.Add(time.Hour + 59*time.Minute))
	st.s.Tick(t.Context())
	if runs := st.runs(); len(told) != 0 || runs[0].Slow {
		t.Fatalf("told within the hour: %+v, run %+v", told, runs[0])
	}
	st.clock.set(monday.Add(2 * time.Hour))
	st.s.Tick(t.Context())
	st.s.Tick(t.Context())
	if len(told) != 1 || told[0].ScheduleName != "Daily check" || !told[0].Slow || told[0].State != "running" {
		t.Fatalf("told: %+v", told)
	}
	if runs := st.runs(); !runs[0].Slow {
		t.Fatalf("the list doesn't say that it hangs: %+v", runs[0])
	}
	if list, err := st.s.List(t.Context()); err != nil || list[0].LastRun == nil || !list[0].LastRun.Slow {
		t.Fatalf("the schedule's last run doesn't say that it hangs: %+v %v", list, err)
	}
	if log := st.audit(); strings.Count(log, "still in progress after 60 minutes") != 1 {
		t.Fatalf("audit log:\n%s", log)
	}
	// Nothing was ended: it goes on, and ends by itself.
	close(st.hosts.hold)
	st.s.working.Wait()
	if runs := st.runs(); runs[0].State != "attention" || runs[0].Slow {
		t.Fatalf("after it ended: %+v", runs[0])
	}
	st.s.Tick(t.Context())
	if len(told) != 1 {
		t.Fatalf("told again: %+v", told)
	}
}

func TestWhenARunCountsAsHanging(t *testing.T) {
	start := monday.Unix()
	for name, c := range map[string]struct {
		run  Run
		want time.Duration
	}{
		"a check":                        {Run{Kind: Check, StartedAt: start}, time.Hour},
		"a workflow":                     {Run{Kind: Workflow, StartedAt: start}, 6 * time.Hour},
		"a patch window of two hours":    {Run{Kind: Patch, StartedAt: start, windowEnd: start + 2*3600}, 4 * time.Hour},
		"a patch window that began late": {Run{Kind: Patch, StartedAt: start, windowEnd: start + 600}, 2*time.Hour + 10*time.Minute},
		"a patch window without its end": {Run{Kind: Patch, StartedAt: start}, 2 * time.Hour},
	} {
		if got := c.run.SlowAt().Sub(monday); got != c.want {
			t.Errorf("%s hangs after %s, want %s", name, got, c.want)
		}
	}
	if got := Lasted(6*time.Hour + 20*time.Minute); got != "6 hours" {
		t.Errorf("lasted: %q", got)
	}
	if got := Lasted(75 * time.Minute); got != "75 minutes" {
		t.Errorf("lasted: %q", got)
	}
}
