package server

import (
	"log/slog"
	"net/http"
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
	writeJSON(w, http.StatusOK, answer)
}
