package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// linuxAnswer is the list of Linux servers, and what the web interface needs
// to show the command that adds one.
type linuxAnswer struct {
	Hosts []hosts.Host `json:"hosts"`
	// AgentPort is left out when the agent port is turned off.
	AgentPort *hosts.AgentPort `json:"agentPort,omitempty"`
	// PatchRun is the newest patch run, if there ever was one.
	PatchRun *hosts.PatchRun `json:"patchRun,omitempty"`
	// AgentRun is the newest update of several agents since IBRAMENU started.
	AgentRun *hosts.AgentRun `json:"agentRun,omitempty"`
}

func (s *server) listHosts(w http.ResponseWriter, r *http.Request) {
	list, err := s.hosts.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.linkHosts(r.Context(), list)
	answer := linuxAnswer{Hosts: list}
	// The newest patch run comes along, so the page shows it without asking again.
	runs, err := s.hosts.PatchRuns(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	if len(runs) > 0 {
		answer.PatchRun = &runs[0]
	}
	answer.AgentRun = s.hosts.AgentRun()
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
	user := signedInUser(r).Name
	s.record(r, user, "remove Linux server", name, "ok")
	// The server leaves the schedules that named it, and one that is left
	// with no server is turned off. The server is gone either way: if this
	// fails, a run of such a schedule says that a chosen server was removed.
	if err := s.schedules.ServerRemoved(r.Context(), id, name, user); err != nil {
		slog.Error("a removed server could not be taken out of its schedules", "server", name, "error", err)
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// hostID reads the server's number from the address.
func hostID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, hosts.ErrNotFound
	}
	return id, nil
}

// hostServices asks a Linux server for its services, now.
func (s *server) hostServices(w http.ResponseWriter, r *http.Request) {
	id, err := hostID(r)
	if err == nil {
		var list any
		if list, err = s.hosts.Services(r.Context(), id); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"services": list})
			return
		}
	}
	writeError(w, r, err)
}

// hostServiceLog asks a Linux server for the latest log lines of one service.
func (s *server) hostServiceLog(w http.ResponseWriter, r *http.Request) {
	id, err := hostID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	lines, err := strconv.Atoi(r.URL.Query().Get("lines"))
	if err != nil {
		lines = 200
	}
	log, err := s.hosts.ServiceLog(r.Context(), id, r.PathValue("unit"), lines)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, log)
}

// hostUpdates asks a Linux server which package updates are waiting, now.
func (s *server) hostUpdates(w http.ResponseWriter, r *http.Request) {
	id, err := hostID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	updates, err := s.hosts.Updates(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updates)
}

// hostJobs lists the latest changes that were asked of a Linux server.
func (s *server) hostJobs(w http.ResponseWriter, r *http.Request) {
	id, err := hostID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	jobs, err := s.hosts.Jobs(r.Context(), id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

// changeHost starts a change on a Linux server. The audit log is written
// where the change is saved, in the hosts package.
func (s *server) changeHost(w http.ResponseWriter, r *http.Request, start func(id int64, user string) (any, error)) {
	id, err := hostID(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	job, err := start(id, signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *server) fetchHostLists(w http.ResponseWriter, r *http.Request) {
	s.changeHost(w, r, func(id int64, user string) (any, error) { return s.hosts.FetchLists(r.Context(), id, user) })
}

// finishHostInstall finishes a package install that was stopped halfway.
func (s *server) finishHostInstall(w http.ResponseWriter, r *http.Request) {
	s.changeHost(w, r, func(id int64, user string) (any, error) { return s.hosts.FinishInstall(r.Context(), id, user) })
}

// installHostUpdates installs the exact versions that the person approved.
func (s *server) installHostUpdates(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Packages []ops.Package `json:"packages"`
	}
	// A long list of packages is larger than other requests.
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{"Couldn't read the request."})
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.InstallUpdates(r.Context(), id, user, in.Packages)
	})
}

func (s *server) restartHostService(w http.ResponseWriter, r *http.Request) {
	s.changeHost(w, r, func(id int64, user string) (any, error) {
		return s.hosts.RestartService(r.Context(), id, user, r.PathValue("unit"))
	})
}

// powerHost reboots a Linux server or shuts it down, through its agent. A
// server that is a Proxmox guest is rebooted through Proxmox instead, with
// the guest's actions.
func (s *server) powerHost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.changeHost(w, r, func(id int64, user string) (any, error) { return s.hosts.Power(r.Context(), id, user, in.Action) })
}

// patchRuns lists the latest patch runs with their servers.
func (s *server) patchRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.hosts.PatchRuns(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

// startPatchRun installs approved updates on several servers, in the order
// given, and stops at the first one that fails a check.
func (s *server) startPatchRun(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Servers []hosts.PatchTarget `json:"servers"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, problem{"Couldn't read the request."})
		return
	}
	run, err := s.hosts.StartPatchRun(r.Context(), signedInUser(r).Name, in.Servers)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, run)
}

func (s *server) stopPatchRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusNotFound, problem{"That patch run doesn't exist."})
		return
	}
	if err := s.hosts.StopPatchRun(r.Context(), id, signedInUser(r).Name); err != nil {
		if errors.Is(err, hosts.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, problem{"That patch run doesn't exist."})
			return
		}
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *server) updateHostAgent(w http.ResponseWriter, r *http.Request) {
	s.changeHost(w, r, func(id int64, user string) (any, error) { return s.hosts.UpdateAgent(r.Context(), id, user) })
}

// updateAgents updates every agent that can be updated, one server at a time.
func (s *server) updateAgents(w http.ResponseWriter, r *http.Request) {
	run, err := s.hosts.StartAgentRun(r.Context(), signedInUser(r).Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *server) stopAgentUpdates(w http.ResponseWriter, r *http.Request) {
	if err := s.hosts.StopAgentRun(r.Context(), signedInUser(r).Name); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}
