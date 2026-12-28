package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

func (s *server) listProxmox(w http.ResponseWriter, r *http.Request) {
	connections, err := s.proxmox.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": connections})
}

// addAnswer tells the web interface whether the server is connected, or what
// the person has to confirm first.
type addAnswer struct {
	// State is "connected", "confirm-certificate" or "confirm-rights".
	State       string              `json:"state"`
	Connection  *proxmox.Connection `json:"connection,omitempty"`
	Fingerprint string              `json:"fingerprint,omitempty"`
	Rights      []string            `json:"rights,omitempty"`
}

func (s *server) addProxmox(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address, TokenID, Secret, Fingerprint string
		AllowChanges                          bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	connection, err := s.proxmox.Add(r.Context(), proxmox.Request(in))
	var untrusted proxmox.Untrusted
	var canChange proxmox.CanChange
	switch {
	case errors.As(err, &untrusted):
		writeJSON(w, http.StatusOK, addAnswer{State: "confirm-certificate", Fingerprint: untrusted.Fingerprint})
	case errors.As(err, &canChange):
		writeJSON(w, http.StatusOK, addAnswer{State: "confirm-rights", Rights: canChange.Rights})
	case err != nil:
		// What was typed is not recorded: a secret could be in the wrong field.
		result := "failed"
		if proxmox.ForPerson(err) {
			result = "failed: " + err.Error()
		}
		s.record(r, signedInUser(r).Name, "connect Proxmox", "", result)
		writeError(w, r, err)
	default:
		s.record(r, signedInUser(r).Name, "connect Proxmox", connection.Address, "ok")
		writeJSON(w, http.StatusOK, addAnswer{State: "connected", Connection: &connection})
	}
}

func (s *server) proxmoxInventory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	inventory, err := s.proxmox.Inventory(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, inventory)
}

func (s *server) removeProxmox(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	address, err := s.proxmox.Remove(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "remove Proxmox", address, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}
