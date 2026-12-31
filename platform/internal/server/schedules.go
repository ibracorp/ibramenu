package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
)

// latestRuns is how many results the Maintenance page lists.
const latestRuns = 30

// serverChoice is a Linux server that a schedule can name.
type serverChoice struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// CanPatch says whether the server allows changes to its system, so
	// that a patch window can install updates on it.
	CanPatch bool `json:"canPatch"`
	// Guest names the guest in Proxmox that this server is, so that a
	// workflow can take a snapshot of it. Empty: it matches none.
	Guest string `json:"guest,omitempty"`
	// NoSnapshot says why Proxmox cannot take a snapshot of that guest, so
	// that a workflow would skip this server. Empty: it can, or Proxmox
	// did not say.
	NoSnapshot string `json:"noSnapshot,omitempty"`
}

// listSchedules answers with everything the Maintenance page shows: the
// schedules, their latest results and the servers that one can name.
func (s *server) listSchedules(w http.ResponseWriter, r *http.Request) {
	list, err := s.schedules.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	runs, err := s.schedules.Runs(r.Context(), latestRuns)
	if err != nil {
		writeError(w, r, err)
		return
	}
	linux, err := s.hosts.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.linkHosts(r.Context(), linux)
	servers := []serverChoice{}
	// The page does not wait long for a Proxmox server that is slow to say.
	asking, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	for _, host := range linux {
		choice := serverChoice{ID: host.ID, Name: host.Name, CanPatch: host.Limits != nil && host.Limits.System == "manage"}
		if host.Guest != nil {
			choice.Guest = fmt.Sprintf("%s (%d)", host.Guest.Name, host.Guest.ID)
			if problem := s.proxmox.SnapshotProblem(asking, host.Guest.ConnectionID, host.Guest.ID); problem != nil {
				choice.NoSnapshot = problem.Error()
			}
		}
		servers = append(servers, choice)
	}
	// Where a workflow's backups can go.
	storages := s.proxmox.BackupStorages(asking)
	writeJSON(w, http.StatusOK, map[string]any{"schedules": list, "runs": runs, "servers": servers, "backupStorages": storages})
}

// scheduleID reads the schedule's number from the address.
func scheduleID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, schedule.ErrNotFound
	}
	return id, nil
}

// saveSchedule adds a schedule, or changes the one that the address names.
func (s *server) saveSchedule(w http.ResponseWriter, r *http.Request) {
	var id int64
	if r.PathValue("id") != "" {
		var err error
		if id, err = scheduleID(r); err != nil {
			writeError(w, r, err)
			return
		}
	}
	var in struct {
		Name       string   `json:"name"`
		Kind       string   `json:"kind"`
		Enabled    bool     `json:"enabled"`
		Days       []int    `json:"days"`
		Time       string   `json:"time"`
		Zone       string   `json:"zone"`
		Checks     []string `json:"checks"`
		AllServers bool     `json:"allServers"`
		Servers    []int64  `json:"servers"`
		// Only for a patch.
		WindowMinutes int  `json:"windowMinutes"`
		SecurityOnly  bool `json:"securityOnly"`
		// Only for a workflow.
		Steps         []string `json:"steps"`
		KeepSnapshots int      `json:"keepSnapshots"`
		Protect       string   `json:"protect"`
		BackupStorage string   `json:"backupStorage"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	// A patch and a workflow are saved turned off, whatever was sent: see switchSchedule.
	saved, err := s.schedules.Save(r.Context(), signedInUser(r).Name, schedule.Schedule{ID: id, Name: in.Name, Kind: in.Kind, Enabled: in.Enabled,
		Days: in.Days, Time: in.Time, Zone: in.Zone, Checks: in.Checks, AllServers: in.AllServers, Servers: in.Servers,
		WindowMinutes: in.WindowMinutes, SecurityOnly: in.SecurityOnly, Steps: in.Steps, KeepSnapshots: in.KeepSnapshots,
		Protect: in.Protect, BackupStorage: in.BackupStorage})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// switchSchedule turns a schedule on or off.
//
// Turning on a patch or a workflow lets IBRAMENU change servers with nobody
// watching, so it needs the password again: an open browser is not enough.
func (s *server) switchSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := scheduleID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		Enabled  bool   `json:"enabled"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	user := signedInUser(r)
	if in.Enabled {
		current, err := s.schedules.Get(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		if current.Kind != schedule.Check && !s.confirmSchedule(w, r, current, in.Password) {
			return
		}
	}
	saved, err := s.schedules.SetEnabled(r.Context(), id, user.Name, in.Enabled)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *server) removeSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := scheduleID(r)
	if err == nil {
		_, err = s.schedules.Remove(r.Context(), id, signedInUser(r).Name)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// confirmSchedule checks the person's password before a schedule may change
// servers. It reports false after it has answered that the password is wrong.
func (s *server) confirmSchedule(w http.ResponseWriter, r *http.Request, sch schedule.Schedule, password string) bool {
	user := signedInUser(r)
	err := s.auth.Confirm(r.Context(), r.RemoteAddr, user, password)
	if err == nil {
		return true
	}
	// Someone at an open browser who guesses the password leaves a trace.
	if errors.Is(err, auth.ErrNotConfirmed) {
		s.record(r, user.Name, "confirm with password", "schedule "+sch.Name, "refused: "+err.Error())
	}
	writeError(w, r, err)
	return false
}

// runSchedule runs a check or a workflow now, without waiting for its time.
//
// A workflow changes servers, so running it needs the password again, like
// turning it on.
func (s *server) runSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := scheduleID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	current, err := s.schedules.Get(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if current.Kind == schedule.Workflow && !s.confirmSchedule(w, r, current, in.Password) {
		return
	}
	run, err := s.schedules.RunNow(r.Context(), id, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

// scheduleRun answers with one result and its report.
func (s *server) scheduleRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		err = schedule.ErrNoRun
	}
	if err == nil {
		var run schedule.Run
		if run, err = s.schedules.Run(r.Context(), id); err == nil {
			writeJSON(w, http.StatusOK, run)
			return
		}
	}
	writeError(w, r, err)
}

// scheduleProblem answers a request that the schedules refused. It reports
// false for an error that is not theirs.
func scheduleProblem(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, schedule.ErrNotFound), errors.Is(err, schedule.ErrNoRun):
		writeJSON(w, http.StatusNotFound, problem{err.Error()})
	case errors.Is(err, schedule.ErrRunning), errors.Is(err, schedule.ErrTooMany), errors.Is(err, schedule.ErrWindow):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case schedule.ForPerson(err):
		writeJSON(w, http.StatusUnprocessableEntity, problem{err.Error()})
	default:
		return false
	}
	return true
}
