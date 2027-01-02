package overview

import (
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/schedule"
)

func TestNight(t *testing.T) {
	now := time.Date(2027, 1, 2, 7, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	// Newest first, as the schedules hand them out.
	runs := []schedule.Run{
		{ID: 9, ScheduleID: 3, ScheduleName: "Safe update night", Kind: schedule.Workflow, State: "skipped", StartedBy: "schedule", FinishedAt: ago(time.Hour)},
		{ID: 8, ScheduleID: 1, ScheduleName: "Nightly check", Kind: schedule.Check, State: "attention", StartedBy: "ada", FinishedAt: ago(2 * time.Hour), Attention: 2},
		{ID: 7, ScheduleID: 2, ScheduleName: "Sunday updates", Kind: schedule.Patch, State: "missed", StartedBy: "schedule", FinishedAt: ago(3 * time.Hour)},
		{ID: 6, ScheduleID: 1, ScheduleName: "Nightly check", Kind: schedule.Check, State: "ok", StartedBy: "schedule", FinishedAt: ago(4 * time.Hour)},
		{ID: 5, ScheduleID: 3, ScheduleName: "Safe update night", Kind: schedule.Workflow, State: "running", StartedBy: "schedule", StartedAt: ago(30 * time.Hour), Slow: true,
			Detail: "Step 1 of 3"},
		{ID: 4, ScheduleID: 4, ScheduleName: "Weekly check", Kind: schedule.Check, State: "ok", StartedBy: "schedule", FinishedAt: ago(25 * time.Hour)},
	}
	night, more := Night(runs, now)
	if more != 0 || len(night) != 3 {
		t.Fatalf("night: %+v, more %d", night, more)
	}
	// The run that is still going stands for its schedule, not the skipped one after it.
	if night[0].RunID != 5 || night[0].State != "running" || !night[0].Slow || night[0].At != ago(30*time.Hour) || night[0].Detail != "Step 1 of 3" {
		t.Errorf("the workflow: %+v", night[0])
	}
	// The latest run of a schedule, with who started it.
	if night[1].RunID != 8 || !night[1].ByHand || night[1].Attention != 2 {
		t.Errorf("the check: %+v", night[1])
	}
	if night[2].RunID != 7 || night[2].State != "missed" || night[2].ByHand {
		t.Errorf("the patch window: %+v", night[2])
	}

	// Many schedules: the first few, and a count.
	var many []schedule.Run
	for i := range 9 {
		many = append(many, schedule.Run{ID: int64(20 - i), ScheduleID: int64(i + 1), ScheduleName: "Check", Kind: schedule.Check, State: "ok", FinishedAt: ago(time.Hour)})
	}
	if night, more = Night(many, now); len(night) != 6 || more != 3 || night[0].RunID != 20 {
		t.Errorf("many: %d listed, %d more", len(night), more)
	}
	if night, more = Night(nil, now); night == nil || len(night) != 0 || more != 0 {
		t.Errorf("nothing ran: %+v %d", night, more)
	}
}
