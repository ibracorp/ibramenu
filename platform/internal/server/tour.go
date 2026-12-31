package server

import (
	"context"
	"net/http"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
)

// tourStep is one thing worth setting up on a new installation, and whether
// it has been done. The web interface has the words for each.
type tourStep struct {
	ID   string `json:"id"`
	Done bool   `json:"done"`
}

// tour is what the web interface needs for the first look around.
type tour struct {
	// State is auth.TourNew, auth.TourGuide or auth.TourDone.
	State string `json:"state"`
	// Steps is what is left to set up. Only an administrator can do these,
	// so nobody else gets any.
	Steps []tourStep `json:"steps"`
}

// tourSteps looks at what is already set up. The steps count for the whole
// installation, apart from two-factor codes, which are the person's own.
func (s *server) tourSteps(ctx context.Context, user auth.User) ([]tourStep, error) {
	var server, twoFactor, schedule, alerts, backup bool
	err := s.db.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM proxmox_connections) OR EXISTS (SELECT 1 FROM linux_hosts),
		EXISTS (SELECT 1 FROM users WHERE id = ? AND totp_secret IS NOT NULL),
		EXISTS (SELECT 1 FROM schedules),
		EXISTS (SELECT 1 FROM alert_channels),
		EXISTS (SELECT 1 FROM audit_log WHERE action = 'download a backup' AND result = 'ok')
			OR EXISTS (SELECT 1 FROM settings WHERE name = 'self_backup' AND json_extract(value, '$.enabled'))`, user.ID).
		Scan(&server, &twoFactor, &schedule, &alerts, &backup)
	if err != nil {
		return nil, err
	}
	return []tourStep{{"server", server}, {"two-factor", twoFactor}, {"schedule", schedule}, {"alerts", alerts}, {"backup", backup}}, nil
}

// getTour says how far the person is with the first look around, and for an
// administrator what is left to set up. It changes nothing.
func (s *server) getTour(w http.ResponseWriter, r *http.Request) {
	user := signedInUser(r)
	state, err := s.auth.Tour(r.Context(), user)
	if err != nil {
		writeError(w, r, err)
		return
	}
	answer := tour{State: state, Steps: []tourStep{}}
	if user.Role.Allows(auth.Admin) {
		if answer.Steps, err = s.tourSteps(r.Context(), user); err != nil {
			writeError(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// setTour remembers that the person finished, hid or restarted the tour. It
// is a preference of their own, so every role may set it and the audit log
// leaves it out.
func (s *server) setTour(w http.ResponseWriter, r *http.Request) {
	var in struct {
		State string `json:"state"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.auth.SetTour(r.Context(), signedInUser(r), in.State); err != nil {
		writeError(w, r, err)
		return
	}
	s.getTour(w, r)
}
