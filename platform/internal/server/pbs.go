package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

func (s *server) listBackupServers(w http.ResponseWriter, r *http.Request) {
	connections, err := s.backupServers.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"connections": connections})
}

// backupServerAnswer tells the web interface whether the server is
// connected, or what the person has to confirm first.
type backupServerAnswer struct {
	// State is "connected", "confirm-certificate" or "confirm-rights".
	State       string          `json:"state"`
	Connection  *pbs.Connection `json:"connection,omitempty"`
	Fingerprint string          `json:"fingerprint,omitempty"`
	Rights      []string        `json:"rights,omitempty"`
}

func (s *server) addBackupServer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address, TokenID, Secret, Fingerprint string
		AllowMore                             bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	connection, err := s.backupServers.Add(r.Context(), pbs.Request(in))
	var untrusted proxmox.Untrusted
	var more pbs.MoreThanRead
	switch {
	case errors.As(err, &untrusted):
		writeJSON(w, http.StatusOK, backupServerAnswer{State: "confirm-certificate", Fingerprint: untrusted.Fingerprint})
	case errors.As(err, &more):
		writeJSON(w, http.StatusOK, backupServerAnswer{State: "confirm-rights", Rights: more.Rights})
	case err != nil:
		// What was typed is not recorded: a secret could be in the wrong field.
		result := "failed"
		if pbs.ForPerson(err) {
			result = "failed: " + err.Error()
		}
		s.record(r, signedInUser(r).Name, "connect Proxmox Backup Server", "", result)
		writeError(w, r, err)
	default:
		s.record(r, signedInUser(r).Name, "connect Proxmox Backup Server", connection.Address, "ok")
		writeJSON(w, http.StatusOK, backupServerAnswer{State: "connected", Connection: &connection})
	}
}

func (s *server) removeBackupServer(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, pbs.ErrNotFound)
		return
	}
	address, err := s.backupServers.Remove(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, "remove Proxmox Backup Server", address, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *server) backupServerOverview(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, pbs.ErrNotFound)
		return
	}
	overview, err := s.backupServers.Overview(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

// backupServerContents lists the backups of one datastore. Reading them
// takes a large server a while, so the page only asks when a person opens
// the datastore.
func (s *server) backupServerContents(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, pbs.ErrNotFound)
		return
	}
	contents, err := s.backupServers.Contents(r.Context(), id, r.PathValue("store"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, contents)
}

// backupServerCertificate says which certificate a connected server shows
// now. Nothing is sent to that server.
func (s *server) backupServerCertificate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, pbs.ErrNotFound)
		return
	}
	seen, err := s.backupServers.SeenCertificate(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, seen)
}

// confirmBackupServerCertificate accepts the certificate that a connected
// server shows now. From then on the saved token goes to a server with that
// certificate, so it needs the password again.
func (s *server) confirmBackupServerCertificate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, pbs.ErrNotFound)
		return
	}
	var in struct{ Fingerprint, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	if !s.passwordAgain(w, r, in.Password, "Proxmox Backup Server connection "+strconv.FormatInt(id, 10)) {
		return
	}
	const action = "confirm a new certificate"
	address, err := s.backupServers.ConfirmCertificate(r.Context(), id, in.Fingerprint)
	if err != nil {
		result := "failed"
		if pbs.ForPerson(err) {
			result = "failed: " + err.Error()
		}
		s.record(r, signedInUser(r).Name, action, "Proxmox Backup Server "+strconv.FormatInt(id, 10), result)
		writeError(w, r, err)
		return
	}
	s.record(r, signedInUser(r).Name, action, address, "ok")
	writeJSON(w, http.StatusOK, struct{}{})
}
