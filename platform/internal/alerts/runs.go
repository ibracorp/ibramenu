package alerts

import (
	"fmt"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/schedule"
)

// maxFindings is how many findings of a report an alert lists.
const maxFindings = 12

// FromRun says what to tell people about how a scheduled check, a patch
// window or a workflow ended. It reports false for a run that needs nobody's
// attention.
func FromRun(run schedule.Run) (Event, bool) {
	e := Event{Kind: Check, Level: Problem}
	// A workflow changes servers, as a patch window does, so whoever hears
	// about the one hears about the other.
	if run.Kind != schedule.Check {
		e.Kind = Patch
	}
	switch run.State {
	case "attention":
		e.Title = run.ScheduleName + " needs attention"
		if run.Kind == schedule.Check && run.Attention == 1 {
			e.Title = run.ScheduleName + ": 1 thing needs attention"
		} else if run.Kind == schedule.Check {
			e.Title = fmt.Sprintf("%s: %d things need attention", run.ScheduleName, run.Attention)
		}
	case "failed":
		e.Title = run.ScheduleName + " failed"
	case "missed":
		e.Title = run.ScheduleName + " was missed"
	default:
		// "ok" needs nobody, and "skipped" means the run before it is
		// still going and will report for itself.
		return Event{}, false
	}
	// A check that found something says so in its title already.
	if run.Detail != "" && (run.Kind != schedule.Check || run.State != "attention") {
		e.Lines = append(e.Lines, run.Detail)
	}
	listed, more := 0, 0
	if run.Report != nil {
		for _, system := range run.Report.Systems {
			for _, finding := range system.Findings {
				if finding.Level != schedule.Attention {
					continue
				}
				if listed == maxFindings {
					more++
					continue
				}
				listed++
				// A Proxmox server is named by its address.
				e.Lines = append(e.Lines, shown(system.Name)+": "+finding.Text)
			}
		}
	}
	if more > 0 {
		e.Lines = append(e.Lines, fmt.Sprintf("And %d more.", more))
	}
	if run.Report != nil {
		e.Lines = append(e.Lines, "The full report is on the Maintenance page.")
	}
	return e, true
}

// SlowRunKey names a run that hangs, for RaiseOnce and Forget.
func SlowRunKey(run schedule.Run) string {
	return fmt.Sprintf("slowrun:%d:%d", run.ID, run.StartedAt)
}

// FromSlowRun says what to tell people about a run that is still going long
// after it should have ended.
func FromSlowRun(run schedule.Run, now time.Time) Event {
	e := Event{Kind: Check, Level: Problem}
	if run.Kind != schedule.Check {
		e.Kind = Patch
	}
	e.Title = fmt.Sprintf("%s is still running after %s", run.ScheduleName, schedule.Lasted(now.Sub(time.Unix(run.StartedAt, 0))))
	if run.Detail != "" {
		e.Lines = append(e.Lines, "Where it is: "+run.Detail)
	}
	e.Lines = append(e.Lines,
		"It should have finished by now. Nothing was stopped, and until it ends its next runs are skipped.",
		"Open Maintenance to see how far it got. If a task in Proxmox or an update on a server is stuck, end it there and the run carries on.")
	return e
}
