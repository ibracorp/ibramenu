package server

import (
	"log/slog"
	"net/http"

	"github.com/ibracorp/ibramenu/platform/internal/overview"
)

// getOverview answers with what the home page shows: how every server is,
// pending updates and backups. It changes nothing.
func (s *server) getOverview(w http.ResponseWriter, r *http.Request) {
	read, err := s.overview.Read(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	// Alerts that don't get out are worth a line where people look first:
	// otherwise the only trace is on the Alerts page.
	answer := struct {
		overview.Overview
		Alerts *alertsNotSent `json:"alerts,omitempty"`
	}{Overview: read}
	if waiting, failed, err := s.alerts.NotSent(r.Context()); err != nil {
		slog.Error("the alerts that weren't sent could not be counted", "error", err)
	} else if waiting+failed > 0 {
		answer.Alerts = &alertsNotSent{Waiting: waiting, Failed: failed}
	}
	writeJSON(w, http.StatusOK, answer)
}

// alertsNotSent counts the alerts that some place hasn't got.
type alertsNotSent struct {
	// Waiting is how many are still tried, for a day after each was raised.
	Waiting int `json:"waiting"`
	// Failed is how many were given up in the last day.
	Failed int `json:"failed"`
}
