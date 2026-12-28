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
	answer := map[string]any{"jobs": jobs[:min(len(jobs), pageSize)], "more": len(jobs) > pageSize}
	// The first page also has the newest changes on Linux servers, so that
	// the Activity page shows both with one question.
	if before(r) == 0 {
		hostJobs, err := s.hosts.History(r.Context(), 0, pageSize+1)
		if err != nil {
			writeError(w, r, err)
			return
		}
		answer["hostJobs"], answer["moreHostJobs"] = hostJobs[:min(len(hostJobs), pageSize)], len(hostJobs) > pageSize
	}
	writeJSON(w, http.StatusOK, answer)
}

// hostJobHistory lists the changes on all Linux servers, which include
// their Docker containers, newest first.
func (s *server) hostJobHistory(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.hosts.History(r.Context(), before(r), pageSize+1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs[:min(len(jobs), pageSize)], "more": len(jobs) > pageSize})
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
