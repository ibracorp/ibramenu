package overview

import (
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/schedule"
)

const (
	// NightSpan is how far back the home page looks for what ran by itself.
	NightSpan = 24 * time.Hour
	// maxNight is how many runs it lists. The rest are counted.
	maxNight = 6
)

// NightRun is one scheduled check, patch window or workflow that ran in the
// last day, is running now, or should have run and did not.
type NightRun struct {
	RunID int64  `json:"runId"`
	Name  string `json:"name"`
	// Kind is "check", "patch" or "workflow".
	Kind string `json:"kind"`
	// State is "running", "ok", "attention", "failed", "missed" or "skipped".
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// At is the Unix time at which it ended, or began if it is still running.
	At int64 `json:"at"`
	// Attention is how many things it found that need attention.
	Attention int `json:"attention"`
	// Slow is true for a run that is still going long after it should have ended.
	Slow bool `json:"slow,omitempty"`
	// ByHand is true when a person started it with Run now.
	ByHand bool `json:"byHand,omitempty"`
}

// Night picks, from runs that are newest first, what the home page says
// about the last day: for each schedule its run that is still going, or else
// its latest one that ended within the day. more counts the schedules that
// did not fit.
func Night(runs []schedule.Run, now time.Time) (night []NightRun, more int) {
	since := now.Add(-NightSpan).Unix()
	type key struct {
		id   int64
		name string
	}
	at := map[key]int{}
	night = []NightRun{}
	for _, run := range runs {
		running := run.State == "running"
		if !running && run.FinishedAt < since {
			continue
		}
		line := NightRun{RunID: run.ID, Name: run.ScheduleName, Kind: run.Kind, State: run.State, Detail: run.Detail, At: run.FinishedAt,
			Attention: run.Attention, Slow: run.Slow, ByHand: run.StartedBy != "schedule"}
		if running {
			line.At = run.StartedAt
		}
		// A removed schedule keeps its results, and its number is never
		// given to another one.
		k := key{run.ScheduleID, run.ScheduleName}
		if i, seen := at[k]; seen {
			// "Skipped" only says that the one before it is still going:
			// that one is the news.
			if running {
				night[i] = line
			}
			continue
		}
		at[k] = len(night)
		night = append(night, line)
	}
	if len(night) > maxNight {
		more = len(night) - maxNight
		night = night[:maxNight]
	}
	return night, more
}
