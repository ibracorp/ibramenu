package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

func (s *server) setCreateToken(w http.ResponseWriter, r *http.Request) {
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
	connection, err := s.proxmox.SetCreateToken(r.Context(), id, in.TokenID, in.Secret, in.AllowMore)
	var more proxmox.MoreThanNeeded
	switch {
	case errors.As(err, &more):
		writeJSON(w, http.StatusOK, tokenAnswer{State: "confirm-rights", Rights: more.Rights})
	case err != nil:
		result := "failed"
		if proxmox.ForPerson(err) {
			result = "failed: " + err.Error()
		}
		s.record(r, signedInUser(r).Name, "turn on creating", "", result)
		writeError(w, r, err)
	default:
		s.record(r, signedInUser(r).Name, "turn on creating", connection.Address, "ok")
		writeJSON(w, http.StatusOK, tokenAnswer{State: "saved", Connection: &connection})
	}
}

func (s *server) removeCreateToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	address, err := s.proxmox.RemoveCreateToken(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "turn off creating", address, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}

// createOptions lists what a new guest can be made from. It only reads.
func (s *server) createOptions(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	options, err := s.proxmox.CreateOptions(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, options)
}

// templateCatalogue lists the container templates that a node can download,
// and whether the create token may download them. It only reads.
func (s *server) templateCatalogue(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	catalogue, err := s.proxmox.TemplateCatalogue(r.Context(), id, r.PathValue("node"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, catalogue)
}

// downloadTemplate asks a node to download a container template. The audit
// log is written in the proxmox package, where the request is checked.
func (s *server) downloadTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, proxmox.ErrNotFound)
		return
	}
	var in struct{ Storage, Template string }
	if !readJSON(w, r, &in) {
		return
	}
	job, err := s.proxmox.DownloadTemplate(r.Context(), id, r.PathValue("node"), in.Storage, in.Template, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *server) createRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.create.Runs(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	answer := map[string]any{"runs": runs}
	// Without the agent port, or without agent programs to hand out, a new
	// server cannot be set up, and the page does not offer it.
	if s.agentPort != "" {
		if port := s.hosts.Port(s.agentPort); len(port.Architectures) > 0 {
			answer["setupPort"] = port.Port
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// startCreateRun saves a request for a new guest. The audit log is written
// where the run is saved, in the provision package.
func (s *server) startCreateRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConnectionID int64
		proxmox.Spec
		// Setup is left out to only create the guest.
		Setup *provision.Setup
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Setup != nil {
		in.Setup.Key = "" // made here, never taken from a request
	}
	run, err := s.create.Start(r.Context(), in.ConnectionID, in.Spec, in.Setup, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *server) retryCreateRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, provision.ErrNotFound)
		return
	}
	run, err := s.create.Retry(r.Context(), id, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

// stopCreateRun ends the work on a run at the step it is at. Nothing is
// removed: the run then waits for the person, like one that failed.
func (s *server) stopCreateRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, provision.ErrNotFound)
		return
	}
	run, err := s.create.Stop(r.Context(), id, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// removeCreateRun deletes the guest that a failed run created. That cannot
// be undone, so it needs the password again and the name of the guest.
func (s *server) removeCreateRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, provision.ErrNotFound)
		return
	}
	var in struct{ Confirm, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	if err := s.auth.Confirm(r.Context(), r.RemoteAddr, user, in.Password); err != nil {
		if errors.Is(err, auth.ErrNotConfirmed) {
			s.record(r, user.Name, "confirm with password", "create run "+strconv.FormatInt(id, 10), "refused: "+err.Error())
		}
		writeError(w, r, err)
		return
	}
	run, err := s.create.Remove(r.Context(), id, in.Confirm, user.Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

// keepCreateRun ends a run that stopped, with the guest as it is.
func (s *server) keepCreateRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, provision.ErrNotFound)
		return
	}
	run, err := s.create.Keep(r.Context(), id, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// addressCreateRun takes where a new virtual machine is on the network,
// which Proxmox cannot say, and lets the run go on.
func (s *server) addressCreateRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, provision.ErrNotFound)
		return
	}
	var in struct{ Address string }
	if !readJSON(w, r, &in) {
		return
	}
	run, err := s.create.SetAddress(r.Context(), id, in.Address, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}
