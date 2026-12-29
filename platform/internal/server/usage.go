package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/usage"
)

// sendUsage answers with the history for the graphs. The address says how
// far back with hours=24 (the default) or hours=168.
func (s *server) sendUsage(w http.ResponseWriter, r *http.Request, q usage.Query) {
	q.Hours = 24
	if text := r.URL.Query().Get("hours"); text != "" {
		q.Hours, _ = strconv.Atoi(text)
	}
	history, err := s.usage.Read(r.Context(), q)
	if errors.Is(err, usage.ErrRange) {
		writeJSON(w, http.StatusBadRequest, problem{"Choose 24 hours or 7 days."})
		return
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

// proxmoxUsage answers with the history of a Proxmox server's nodes
// (show=nodes, the default), of its storage (show=storage), or of one
// guest (show=guest&guest=101).
func (s *server) proxmoxUsage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, problem{"Not found."})
		return
	}
	q := usage.Query{Owner: id}
	switch show := r.URL.Query().Get("show"); show {
	case "", "nodes":
		q.Kind = usage.Node
	case "storage":
		q.Kind = usage.Storage
	case "guest":
		guest, err := strconv.Atoi(r.URL.Query().Get("guest"))
		if err != nil || guest <= 0 {
			writeJSON(w, http.StatusBadRequest, problem{"Choose a guest."})
			return
		}
		q.Kind, q.Ref = usage.Guest, strconv.Itoa(guest)
	default:
		writeJSON(w, http.StatusBadRequest, problem{"Choose nodes, storage or a guest."})
		return
	}
	s.sendUsage(w, r, q)
}

// hostUsage answers with the history of one Linux server.
func (s *server) hostUsage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, problem{"Not found."})
		return
	}
	s.sendUsage(w, r, usage.Query{Kind: usage.Linux, Owner: id})
}
