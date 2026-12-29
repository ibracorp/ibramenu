package server

import "net/http"

// getOverview answers with what the home page shows: how every server is,
// pending updates and backups. It changes nothing.
func (s *server) getOverview(w http.ResponseWriter, r *http.Request) {
	overview, err := s.overview.Read(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}
