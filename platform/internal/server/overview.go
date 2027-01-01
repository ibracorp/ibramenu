package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/overview"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// homeAnswer is the overview, and what the last start ended instead of
// going on with it, while that is recent.
type homeAnswer struct {
	overview.Overview
	Interrupted *store.Interruption `json:"interrupted,omitempty"`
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
	writeJSON(w, http.StatusOK, homeAnswer{overview, interrupted})
}
