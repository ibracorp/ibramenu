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
	// Levels says how each further token of a setup code went.
	Levels []proxmox.LevelResult `json:"levels,omitempty"`
}

func (s *server) addProxmox(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address, TokenID, Secret, Fingerprint string
		AllowChanges                          bool
		Code                                  string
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
		answer := addAnswer{State: "connected", Connection: &connection}
		// A setup code can also hold the tokens for control and creating.
		if code, err := proxmox.ParseSetupCode(in.Code); err == nil && (code.Control.ID != "" || code.Create.ID != "") {
			if with, levels, err := s.proxmox.UseSetupCode(r.Context(), connection.ID, code, false); err == nil {
				with.Version = connection.Version
				answer.Connection, answer.Levels = &with, levels
				s.recordLevels(r, connection.Address, levels)
			}
		}
		writeJSON(w, http.StatusOK, answer)
	}
}

// recordLevels writes down which tokens of a setup code were saved.
func (s *server) recordLevels(r *http.Request, address string, levels []proxmox.LevelResult) {
	actions := map[string]string{
		proxmox.LevelLook:    "replace read token",
		proxmox.LevelControl: "turn on actions",
		proxmox.LevelCreate:  "turn on creating",
	}
	for _, level := range levels {
		result := "ok"
		if level.Problem != "" {
			result = "failed: " + level.Problem
		}
		s.record(r, signedInUser(r).Name, actions[level.Level], address, result)
	}
}

// setupCommand makes the command that sets up IBRAMENU's accounts on a
// Proxmox server. It only writes text: nothing is sent to any server.
func (s *server) setupCommand(w http.ResponseWriter, r *http.Request) {
	var in proxmox.SetupChoice
	if !readJSON(w, r, &in) {
		return
	}
	command, err := proxmox.SetupCommand(in)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"command": command})
}

// useSetupCode saves the tokens of a setup code for a server that is
// already connected.
func (s *server) useSetupCode(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	var in struct{ Code string }
	if !readJSON(w, r, &in) {
		return
	}
	code, err := proxmox.ParseSetupCode(in.Code)
	if err != nil {
		writeError(w, r, err)
		return
	}
	connection, levels, err := s.proxmox.UseSetupCode(r.Context(), id, code, true)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.recordLevels(r, connection.Address, levels)
	writeJSON(w, http.StatusOK, map[string]any{"connection": connection, "levels": levels})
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
	// What cannot be undone is for administrators, and needs the password
	// again, so that an open browser is not enough.
	if proxmox.Risky(in.Action) {
		if !s.adminOnly(w, r, "roll back or delete snapshots") {
			return
		}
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
	s.forgetGuests() // the list of Linux servers shows the guest's new state
	writeJSON(w, http.StatusAccepted, job)
}

// guestSize reads the processor, memory and disk of a guest. It only reads.
func (s *server) guestSize(w http.ResponseWriter, r *http.Request) {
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
	size, err := s.proxmox.GuestSize(r.Context(), id, guest)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, size)
}

// resizeGuest changes the processor, memory and disk of a guest. A disk only
// grows and that cannot be undone, so growing one needs the password again
// and the name of the guest. The audit log is written where the guest is
// looked up, in the proxmox package.
func (s *server) resizeGuest(w http.ResponseWriter, r *http.Request) {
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
	var in struct {
		Cores, MemoryMB, DiskGB int
		Confirm, Password       string
	}
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	order := proxmox.SizeOrder{Cores: in.Cores, MemoryMB: in.MemoryMB, DiskGB: in.DiskGB, Confirm: in.Confirm}
	if order.GrowsDisk() {
		if err := s.auth.Confirm(r.Context(), r.RemoteAddr, user, in.Password); err != nil {
			// Someone at an open browser who guesses the password leaves a trace.
			if errors.Is(err, auth.ErrNotConfirmed) {
				s.record(r, user.Name, "confirm with password", "guest "+strconv.Itoa(guest), "refused: "+err.Error())
			}
			writeError(w, r, err)
			return
		}
	}
	job, err := s.proxmox.Resize(r.Context(), id, guest, order, user.Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.forgetGuests() // the list of Linux servers shows the guest's new size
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
	answer := map[string]any{"snapshots": snapshots}
	// Said before anyone tries: Proxmox cannot take a snapshot of this guest.
	if problem := s.proxmox.SnapshotProblem(r.Context(), id, guest); problem != nil {
		answer["unavailable"] = problem.Error()
	}
	writeJSON(w, http.StatusOK, answer)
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

// restoreBackup restores a backup of a guest as a new guest. Nothing that
// exists is changed, so it needs no password. The audit log is written
// where the backup is looked up, in the proxmox package.
func (s *server) restoreBackup(w http.ResponseWriter, r *http.Request) {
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
	var in struct {
		Volume, Storage string
		NewID           int `json:"newId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	job, err := s.proxmox.Restore(r.Context(), id, guest, proxmox.RestoreOrder{Volume: in.Volume, NewID: in.NewID, Storage: in.Storage},
		signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}
