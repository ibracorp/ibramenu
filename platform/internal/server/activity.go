package server

import (
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// pageSize is how many lines of history one request returns.
const pageSize = 50

// before reads which line the person has already seen, so that the next
// older ones follow. Anything that is not a number starts with the newest.
func before(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	return id
}

// jobHistory lists the actions on all servers, newest first. More is true if
// there are older ones.
func (s *server) jobHistory(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.proxmox.History(r.Context(), before(r), pageSize+1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	more := len(jobs) > pageSize
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs[:min(len(jobs), pageSize)], "more": more})
}

// auditLog lists who did what, newest first.
func (s *server) auditLog(w http.ResponseWriter, r *http.Request) {
	entries, err := store.AuditLog(r.Context(), s.db, before(r), pageSize+1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	more := len(entries) > pageSize
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries[:min(len(entries), pageSize)], "more": more})
}
