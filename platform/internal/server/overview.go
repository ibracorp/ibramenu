package server

import (
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/overview"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// homeAnswer is the overview, what the last start ended instead of going on
// with it, while that is recent, and the alerts that some place hasn't got.
type homeAnswer struct {
	overview.Overview
	Interrupted *store.Interruption `json:"interrupted,omitempty"`
	Alerts      *alertsNotSent      `json:"alerts,omitempty"`
	Automation  *automation         `json:"automation,omitempty"`
	// GuestQuestions names the Linux servers that have a hardware address
	// of a Proxmox guest they are not linked to. Until an administrator
	// answers, nothing is done to a guest on such a server's behalf.
	GuestQuestions []string `json:"guestQuestions,omitempty"`
}

// automation is what ran by itself in the last day: scheduled checks, patch
// windows and workflows, and the backup of IBRAMENU itself. Left out when
// there is nothing to say.
type automation struct {
	Runs []overview.NightRun `json:"runs"`
	// More counts the schedules that ran as well and are not listed.
	More   int        `json:"more,omitempty"`
	Backup *ownBackup `json:"backup,omitempty"`
}

// ownBackup is how the latest backup of IBRAMENU to its folder went. It is
// there when one was made in the last day, when the latest one failed, and
// when a planned one is overdue.
type ownBackup struct {
	// At is the Unix time of the latest try. 0 if there was none.
	At int64 `json:"at,omitempty"`
	OK bool  `json:"ok"`
	// Checked is true when the backup was read back and passed.
	Checked bool   `json:"checked,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// RetryAt is the Unix time at which a failed one is tried again.
	RetryAt int64 `json:"retryAt,omitempty"`
	// Overdue is true when a planned backup is hours late without a reason.
	Overdue bool `json:"overdue,omitempty"`
}

// nightly gathers what ran by itself in the last day.
func (s *server) nightly(r *http.Request, now time.Time) (*automation, error) {
	runs, err := s.schedules.Runs(r.Context(), 100)
	if err != nil {
		return nil, err
	}
	answer := &automation{}
	answer.Runs, answer.More = overview.Night(runs, now)
	if s.scheduled != nil {
		status, err := s.scheduled.Status(r.Context())
		if err != nil {
			return nil, err
		}
		last := status.Last
		switch {
		case last != nil && (!last.OK || last.At >= now.Add(-overview.NightSpan).Unix()):
			answer.Backup = &ownBackup{At: last.At, OK: last.OK, Checked: last.Checked, Detail: last.Detail, RetryAt: last.RetryAt, Overdue: status.Overdue}
		case status.Overdue:
			answer.Backup = &ownBackup{Overdue: true}
			if last != nil {
				answer.Backup.At, answer.Backup.OK = last.At, true
			}
		}
	}
	if len(answer.Runs) == 0 && answer.Backup == nil {
		return nil, nil
	}
	return answer, nil
}

// alertsNotSent counts the alerts that some place hasn't got.
type alertsNotSent struct {
	// Waiting is how many are still tried, for a day after each was raised.
	Waiting int `json:"waiting"`
	// Failed is how many were given up in the last day.
	Failed int `json:"failed"`
}

// getOverview answers with what the home page shows: how every server is,
// pending updates and backups. It changes nothing.
func (s *server) getOverview(w http.ResponseWriter, r *http.Request) {
	overview, err := s.overview.Read(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	interrupted, err := store.LastInterruption(r.Context(), s.db, time.Now())
	if err != nil {
		// Home is worth more than this one line.
		slog.Warn("could not read what the last start ended", "error", err)
	}
	answer := homeAnswer{Overview: overview, Interrupted: interrupted}
	// Alerts that don't get out are worth a line where people look first:
	// otherwise the only trace is on the Alerts page.
	if waiting, failed, err := s.alerts.NotSent(r.Context()); err != nil {
		slog.Warn("the alerts that weren't sent could not be counted", "error", err)
	} else if waiting+failed > 0 {
		answer.Alerts = &alertsNotSent{Waiting: waiting, Failed: failed}
	}
	// What ran overnight, so that one page says whether the night went well.
	if answer.Automation, err = s.nightly(r, time.Now()); err != nil {
		slog.Warn("what ran by itself in the last day could not be read", "error", err)
	}
	if list, err := s.hosts.List(r.Context()); err == nil && slices.ContainsFunc(list, hasMACs) {
		view := s.lookLinks(r.Context(), list, false, false)
		for _, host := range list {
			if _, asks := view.Ask[host.ID]; asks {
				answer.GuestQuestions = append(answer.GuestQuestions, host.Name)
			}
		}
	}
	writeJSON(w, http.StatusOK, answer)
}
