package server

import (
	"context"
	"net/http"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/diagnostics"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// WithDiagnostics tells the diagnostics file how this IBRAMENU was started.
func WithDiagnostics(setup diagnostics.Setup) Option {
	return func(s *server) { s.setup = setup }
}

// How long the diagnostics file waits for the servers. One that is slow or
// gone is exactly what the file is for, so it doesn't wait long.
const diagnosticsTime = 12 * time.Second

// getDiagnostics answers with the diagnostics file: versions, counts and
// states for a report of a problem, and nothing that names this
// installation. The page shows it to the person before they save it. It is
// for administrators, because it describes the whole installation.
func (s *server) getDiagnostics(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), diagnosticsTime)
	defer cancel()
	setup := s.setup
	setup.AgentPort, setup.Migrations = s.agentPort != "", store.Migrations()
	writeJSON(w, http.StatusOK, diagnostics.Collect(ctx, s.version, setup,
		diagnostics.Sources{DB: s.db, Proxmox: s.proxmox, BackupServers: s.backupServers, Linux: s.hosts}, time.Now()))
}
