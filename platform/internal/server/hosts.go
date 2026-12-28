package server

import (
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// linuxAnswer is the list of Linux servers, and what the web interface needs
// to show the command that adds one.
type linuxAnswer struct {
	Hosts []hosts.Host `json:"hosts"`
	// AgentPort is left out when the agent port is turned off.
	AgentPort *hosts.AgentPort `json:"agentPort,omitempty"`
}

func (s *server) listHosts(w http.ResponseWriter, r *http.Request) {
	list, err := s.hosts.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	answer := linuxAnswer{Hosts: list}
	if s.agentPort != "" {
		port := s.hosts.Port(s.agentPort)
		answer.AgentPort = &port
	}
	writeJSON(w, http.StatusOK, answer)
}

// newHostCode makes the single-use code for adding one Linux server.
func (s *server) newHostCode(w http.ResponseWriter, r *http.Request) {
	user := signedInUser(r)
	code, expires, err := s.hosts.NewCode(r.Context(), user.Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	// The code itself is not recorded.
	s.record(r, user.Name, "make a code for a Linux server", "", "ok")
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "expiresAt": expires.Unix()})
}

func (s *server) removeHost(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, hosts.ErrNotFound)
		return
	}
	name, err := s.hosts.Remove(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "remove Linux server", name, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}
