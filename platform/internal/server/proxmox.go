package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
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
	// Which guests are Linux servers that IBRAMENU also reaches from inside.
	s.linkGuests(r.Context(), id, inventory.Guests)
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

// tokenAnswer tells the web interface whether the action token is saved, or
// what the person has to confirm first.
type tokenAnswer struct {
	// State is "saved" or "confirm-rights".
	State      string              `json:"state"`
	Connection *proxmox.Connection `json:"connection,omitempty"`
	Rights     []string            `json:"rights,omitempty"`
}

func (s *server) setActionToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	var in struct {
		TokenID, Secret string
		AllowMore       bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	connection, err := s.proxmox.SetActionToken(r.Context(), id, in.TokenID, in.Secret, in.AllowMore)
	var more proxmox.MoreThanNeeded
	switch {
	case errors.As(err, &more):
		writeJSON(w, http.StatusOK, tokenAnswer{State: "confirm-rights", Rights: more.Rights})
	case err != nil:
		result := "failed"
		if proxmox.ForPerson(err) {
			result = "failed: " + err.Error()
		}
		s.record(r, signedInUser(r).Name, "turn on actions", "", result)
		writeError(w, r, err)
	default:
		s.record(r, signedInUser(r).Name, "turn on actions", connection.Address, "ok")
		writeJSON(w, http.StatusOK, tokenAnswer{State: "saved", Connection: &connection})
	}
}

func (s *server) removeActionToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	address, err := s.proxmox.RemoveActionToken(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "turn off actions", address, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}

// actOnGuest does something with a guest, such as starting it or taking a
// snapshot. The audit log is written where the guest is looked up, in the
// proxmox package.
func (s *server) actOnGuest(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	guest, err := strconv.Atoi(r.PathValue("guest"))
	if err != nil || guest <= 0 {
		writeError(w, r, proxmox.ErrNoGuest)
		return
	}
	var in struct{ Action, Snapshot, Description, Confirm, Password, Storage, Mode string }
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	// What cannot be undone needs the password again, so that an open browser
	// is not enough.
	if proxmox.Risky(in.Action) {
		if err := s.auth.Confirm(r.Context(), r.RemoteAddr, user, in.Password); err != nil {
			// Someone at an open browser who guesses the password leaves a trace.
			if errors.Is(err, auth.ErrNotConfirmed) {
				s.record(r, user.Name, "confirm with password", "guest "+strconv.Itoa(guest), "refused: "+err.Error())
			}
			writeError(w, r, err)
			return
		}
	}
	job, err := s.proxmox.Act(r.Context(), id, guest,
		proxmox.Order{Action: in.Action, Snapshot: in.Snapshot, Description: in.Description, Confirm: in.Confirm,
			Storage: in.Storage, Mode: in.Mode}, user.Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *server) proxmoxJobs(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	jobs, err := s.proxmox.Jobs(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *server) guestSnapshots(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	guest, err := strconv.Atoi(r.PathValue("guest"))
	if err != nil || guest <= 0 {
		writeError(w, r, proxmox.ErrNoGuest)
		return
	}
	snapshots, err := s.proxmox.Snapshots(r.Context(), id, guest)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": snapshots})
}

func (s *server) guestBackups(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	guest, err := strconv.Atoi(r.PathValue("guest"))
	if err != nil || guest <= 0 {
		writeError(w, r, proxmox.ErrNoGuest)
		return
	}
	backups, err := s.proxmox.Backups(r.Context(), id, guest)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": backups})
}
