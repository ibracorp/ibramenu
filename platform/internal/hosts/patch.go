package hosts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/guard"
)

const (
	// MaxPatchServers is the most servers in one patch run.
	MaxPatchServers = 50
	// minFreeDisk is what a server's root file system must have free before
	// updates are installed on it, in bytes.
	minFreeDisk = 500 << 20
	// settleWait is how long a server gets after its updates before its
	// health is checked, so that restarted services have come up or failed.
	settleWait = 15 * time.Second
	// healthWait is how long a server may take to answer the health check.
	healthWait = 2 * time.Minute
)

// These errors are written for the person.
var (
	ErrPatchRunning = errors.New("A patch run is already in progress. Wait for it to finish, or stop it.")
	ErrPatchServers = errors.New("Choose at least one server with updates, each server only once, with the versions exactly as listed.")
	ErrPatchEnded   = errors.New("This patch run has already ended.")
)

// PatchTarget is one server of a new patch run, with what was approved for it.
type PatchTarget struct {
	HostID   int64         `json:"hostId"`
	Packages []ops.Package `json:"packages"`
}

// PatchStep is one server's turn in a patch run.
type PatchStep struct {
	HostID   int64  `json:"hostId"`
	HostName string `json:"hostName"`
	Packages int    `json:"packages"`
	// State is "waiting", "installing", "checking", "ok", "failed" or "skipped".
	State          string `json:"state"`
	Detail         string `json:"detail,omitempty"`
	RebootRequired bool   `json:"rebootRequired,omitempty"`
	FinishedAt     int64  `json:"finishedAt,omitempty"`

	id        int64
	position  int
	approved  string
	jobID     int64
	failed    string
	checkFrom int64
	// containers are the containers that ran before the updates, as JSON.
	// Empty if they are not looked at.
	containers string
}

// PatchRun installs approved updates on several servers, one after the
// other, and stops at the first one that fails a check.
type PatchRun struct {
	ID   int64  `json:"id"`
	User string `json:"user"`
	// State is "running", "stopping", "ok", "failed" or "stopped".
	State      string      `json:"state"`
	Detail     string      `json:"detail,omitempty"`
	StartedAt  int64       `json:"startedAt"`
	FinishedAt int64       `json:"finishedAt,omitempty"`
	Steps      []PatchStep `json:"steps"`
}

// StartPatchRun saves a patch run. The servers are patched in the order given.
func (s *Service) StartPatchRun(ctx context.Context, user string, targets []PatchTarget) (PatchRun, error) {
	return s.StartPatchRunWith(ctx, user, targets, nil)
}

// StartPatchRunWith is StartPatchRun, and saves what belongs to the new run
// together with it: either both are saved or neither.
func (s *Service) StartPatchRunWith(ctx context.Context, user string, targets []PatchTarget, also func(tx *sql.Tx, run int64) error) (PatchRun, error) {
	if len(targets) == 0 || len(targets) > MaxPatchServers {
		return PatchRun{}, ErrPatchServers
	}
	seen := map[int64]bool{}
	for _, target := range targets {
		if seen[target.HostID] || (ops.InstallRequest{Packages: target.Packages}).Validate() != nil {
			return PatchRun{}, ErrPatchServers
		}
		seen[target.HostID] = true
	}
	if agentRunActive(s.AgentRun()) {
		return PatchRun{}, ErrPatchAgents
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PatchRun{}, err
	}
	defer tx.Rollback()
	var busy int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM linux_patch_runs WHERE state IN ('running', 'stopping')").Scan(&busy); err != nil {
		return PatchRun{}, err
	}
	if busy > 0 {
		return PatchRun{}, ErrPatchRunning
	}
	now := s.now().Unix()
	result, err := tx.ExecContext(ctx, "INSERT INTO linux_patch_runs (user, state, started_at) VALUES (?, 'running', ?)", user, now)
	if err != nil {
		return PatchRun{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return PatchRun{}, err
	}
	var names []string
	for i, target := range targets {
		var name string
		err := tx.QueryRowContext(ctx, "SELECT name FROM linux_hosts WHERE id = ?", target.HostID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return PatchRun{}, ErrNotFound
		}
		if err != nil {
			return PatchRun{}, err
		}
		raw, err := json.Marshal(target.Packages)
		if err != nil {
			return PatchRun{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO linux_patch_steps (run_id, position, host_id, host_name, packages) VALUES (?, ?, ?, ?, ?)",
			id, i, target.HostID, name, string(raw)); err != nil {
			return PatchRun{}, err
		}
		names = append(names, name)
	}
	if also != nil {
		if err := also(tx, id); err != nil {
			return PatchRun{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return PatchRun{}, err
	}
	s.audit(ctx, user, "start patch run", strings.Join(names, ", "), "asked")
	return s.patchRun(ctx, id)
}

// PatchRunByID returns one patch run with its servers.
func (s *Service) PatchRunByID(ctx context.Context, id int64) (PatchRun, error) {
	return s.patchRun(ctx, id)
}

// StopPatchRun lets the server that is being patched finish, and leaves the
// servers after it alone.
func (s *Service) StopPatchRun(ctx context.Context, id int64, user string) error {
	result, err := s.db.ExecContext(ctx, "UPDATE linux_patch_runs SET state = 'stopping', detail = ? WHERE id = ? AND state = 'running'",
		"Stopped by "+user+".", id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		var state string
		if err := s.db.QueryRowContext(ctx, "SELECT state FROM linux_patch_runs WHERE id = ?", id).Scan(&state); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if state == "stopping" {
			return nil
		}
		return ErrPatchEnded
	}
	s.audit(ctx, user, "stop patch run", fmt.Sprintf("patch run %d", id), "asked")
	return nil
}

func (s *Service) patchRun(ctx context.Context, id int64) (PatchRun, error) {
	var run PatchRun
	err := s.db.QueryRowContext(ctx, "SELECT id, user, state, detail, started_at, finished_at FROM linux_patch_runs WHERE id = ?", id).
		Scan(&run.ID, &run.User, &run.State, &run.Detail, &run.StartedAt, &run.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PatchRun{}, ErrNotFound
	}
	if err != nil {
		return PatchRun{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, position, host_id, host_name, packages, state, detail, job_id, failed_before, check_from,
		reboot_required, finished_at, containers_before FROM linux_patch_steps WHERE run_id = ? ORDER BY position`, id)
	if err != nil {
		return PatchRun{}, err
	}
	defer rows.Close()
	run.Steps = []PatchStep{}
	for rows.Next() {
		var step PatchStep
		if err := rows.Scan(&step.id, &step.position, &step.HostID, &step.HostName, &step.approved, &step.State, &step.Detail, &step.jobID,
			&step.failed, &step.checkFrom, &step.RebootRequired, &step.FinishedAt, &step.containers); err != nil {
			return PatchRun{}, err
		}
		var packages []ops.Package
		json.Unmarshal([]byte(step.approved), &packages)
		step.Packages = len(packages)
		run.Steps = append(run.Steps, step)
	}
	return run, rows.Err()
}

// PatchRuns returns the latest patch runs, newest first.
func (s *Service) PatchRuns(ctx context.Context) ([]PatchRun, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM linux_patch_runs ORDER BY id DESC LIMIT 10")
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	runs := []PatchRun{}
	for _, id := range ids {
		run, err := s.patchRun(ctx, id)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// Advance moves the patch run that is under way one step along, if it can.
// Everything it needs is saved, so it can be called again after a restart.
func (s *Service) Advance(ctx context.Context) {
	var id int64
	err := s.db.QueryRowContext(ctx, "SELECT id FROM linux_patch_runs WHERE state IN ('running', 'stopping') ORDER BY id LIMIT 1").Scan(&id)
	if errors.Is(err, sql.ErrNoRows) || ctx.Err() != nil {
		return
	}
	if err != nil {
		slog.Error("the patch run could not go on", "error", err)
		return
	}
	giveUp := s.patchStrikes.Try("a patch run", id, func() {
		if err := s.advance(ctx, id); err != nil && ctx.Err() == nil {
			slog.Error("the patch run could not go on", "error", err)
		}
	})
	if giveUp {
		if err := s.giveUpPatchRun(ctx, id); err != nil {
			slog.Error("a patch run that kept crashing could not be ended", "run", id, "error", err)
		}
	}
}

// giveUpPatchRun ends a run after the work on it crashed again and again.
// While it counts as running, no other patch run can start. It reads as
// little as it can, because something about this run is what crashes.
func (s *Service) giveUpPatchRun(ctx context.Context, id int64) error {
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var user string
	if err := tx.QueryRowContext(ctx, "UPDATE linux_patch_runs SET state = 'failed', detail = ?, finished_at = ? WHERE id = ? AND state IN ('running', 'stopping') RETURNING user",
		guard.GaveUp, now, id).Scan(&user); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE linux_patch_steps SET state = 'failed', finished_at = ?,
		detail = 'IBRAMENU stopped following this server. Check on the server whether its updates were installed.'
		WHERE run_id = ? AND state IN ('installing', 'checking')`, now, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE linux_patch_steps SET state = 'skipped', detail = 'Not touched, because the run was stopped.', finished_at = ?
		WHERE run_id = ? AND state = 'waiting'`, now, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, user, "patch run", fmt.Sprintf("patch run %d", id), "failed: "+guard.GaveUp)
	return nil
}

func (s *Service) advance(ctx context.Context, id int64) error {
	run, err := s.patchRun(ctx, id)
	if err != nil {
		return err
	}
	var step *PatchStep
	for i := range run.Steps {
		if state := run.Steps[i].State; state == "waiting" || state == "installing" || state == "checking" {
			step = &run.Steps[i]
			break
		}
	}
	if step == nil {
		return s.endPatchRun(ctx, run, "ok", "")
	}
	if step.State != "installing" && s.reconnecting(ctx, step.HostID) {
		// IBRAMENU has just started: the server gets time to find it again
		// before its checks count.
		return nil
	}
	switch step.State {
	case "waiting":
		if run.State == "stopping" {
			return s.endPatchRun(ctx, run, "stopped", run.Detail+" "+step.HostName+" and the servers after it weren't touched.")
		}
		return s.patchInstall(ctx, run, step)
	case "installing":
		var state, detail string
		var reboot bool
		err := s.db.QueryRowContext(ctx, "SELECT state, detail, reboot_required FROM linux_jobs WHERE id = ?", step.jobID).Scan(&state, &detail, &reboot)
		if err != nil {
			return err
		}
		switch state {
		case "queued", "running":
			return nil
		case "ok":
			_, err := s.db.ExecContext(ctx, "UPDATE linux_patch_steps SET state = 'checking', check_from = ?, reboot_required = ? WHERE id = ?",
				s.now().Add(s.settle).Unix(), reboot, step.id)
			return err
		case "unknown":
			return s.failPatchStep(ctx, run, step, "The server never reported how the updates went. Check on the server.")
		}
		return s.failPatchStep(ctx, run, step, "The updates weren't installed. "+detail)
	}
	return s.patchHealth(ctx, run, step)
}

// patchInstall checks a server before its updates and then starts them.
func (s *Service) patchInstall(ctx context.Context, run PatchRun, step *PatchStep) error {
	var facts ops.SystemFacts
	if err := s.askFor(ctx, step.HostID, ops.SystemInfo, nil, &facts); err != nil {
		if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
			return err
		}
		return s.failPatchStep(ctx, run, step, "Pre-update check: "+personText(err))
	}
	if free := facts.DiskTotal - facts.DiskUsed; facts.DiskTotal > 0 && free < minFreeDisk {
		return s.failPatchStep(ctx, run, step, fmt.Sprintf("Pre-update check: only %d MB free on its disk. Updates need at least %d MB.",
			free>>20, minFreeDisk>>20))
	}
	// Packages are downloaded to /var and unpacked from there, and /var is
	// a disk of its own on some servers.
	if d, ok := facts.DiskFor("/var/cache/apt"); ok && d.Mount != "/" && d.Total-d.Used < minFreeDisk {
		return s.failPatchStep(ctx, run, step, fmt.Sprintf("Pre-update check: only %d MB free on its disk at %s. Updates need at least %d MB.",
			(d.Total-d.Used)>>20, d.Mount, minFreeDisk>>20))
	}
	// Which services had failed already is noted, so that only new failures count.
	// Another program that installs packages right now would make the updates fail halfway.
	waiting, err := s.Updates(ctx, step.HostID)
	if err != nil {
		if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
			return err
		}
		return s.failPatchStep(ctx, run, step, "Pre-update check: "+personText(err))
	}
	if waiting.Busy {
		return s.failPatchStep(ctx, run, step, "Pre-update check: another process is using the package manager on this server.")
	}
	// A server that keeps its services to itself is patched without that check.
	var limits string
	if err := s.db.QueryRowContext(ctx, "SELECT limits FROM linux_hosts WHERE id = ?", step.HostID).Scan(&limits); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var allowed ops.Limits
	json.Unmarshal([]byte(limits), &allowed)
	before := ""
	if level, _ := ops.ParseLevel(allowed.Services); level >= ops.ReadOnly {
		services, err := s.Services(ctx, step.HostID)
		if err != nil {
			if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
				return err
			}
			return s.failPatchStep(ctx, run, step, "Pre-update check: couldn't read its services. "+personText(err))
		}
		raw, _ := json.Marshal(failedUnits(services))
		before = string(raw)
	}
	// An update of Docker or of what it runs on restarts every container,
	// and not all of them come back. Which ones ran is noted, so that the
	// check afterwards can ask for them again. A server without Docker, or
	// one that keeps Docker to itself, is patched without that check.
	containers := ""
	if level, _ := ops.ParseLevel(allowed.Docker); level >= ops.ReadOnly {
		view, err := s.Docker(ctx, step.HostID)
		if err != nil {
			if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
				return err
			}
			return s.failPatchStep(ctx, run, step, "Pre-update check: couldn't read its containers. "+personText(err))
		}
		if view.Facts.Installed && view.Facts.Running {
			raw, _ := json.Marshal(runningWell(view.Containers))
			containers = string(raw)
		}
	}
	var packages []ops.Package
	if err := json.Unmarshal([]byte(step.approved), &packages); err != nil {
		return s.failPatchStep(ctx, run, step, "Couldn't read the approved updates.")
	}
	request := ops.InstallRequest{Packages: packages}
	raw, err := json.Marshal(request)
	if err != nil {
		return err
	}
	subject := fmt.Sprintf("%d packages, patch run %d", len(packages), run.ID)
	if len(packages) == 1 {
		subject = fmt.Sprintf("1 package, patch run %d", run.ID)
	}
	_, err = s.startWith(ctx, step.HostID, run.User, InstallUpdates, subject, ops.Request{Op: ops.UpdatesInstall, Params: raw},
		func(tx *sql.Tx, job int64) error {
			_, err := tx.ExecContext(ctx, "UPDATE linux_patch_steps SET state = 'installing', job_id = ?, failed_before = ?, containers_before = ? WHERE id = ? AND state = 'waiting'",
				job, before, containers, step.id)
			return err
		})
	if err != nil {
		if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
			return err
		}
		return s.failPatchStep(ctx, run, step, personText(err))
	}
	return nil
}

// patchHealth checks a server after its updates: its agent answers, no
// service has failed that had not failed before, and the containers that
// ran before run again.
func (s *Service) patchHealth(ctx context.Context, run PatchRun, step *PatchStep) error {
	now := s.now()
	from := time.Unix(step.checkFrom, 0)
	if now.Before(from) {
		return nil
	}
	late := now.Sub(from) > s.health
	var facts ops.SystemFacts
	if err := s.askFor(ctx, step.HostID, ops.SystemInfo, nil, &facts); err != nil {
		if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
			return err
		}
		if !late && !errors.Is(err, ErrNotFound) {
			return nil // it gets more time to come back
		}
		return s.failPatchStep(ctx, run, step, "Post-update health check: "+personText(err))
	}
	if step.failed != "" {
		services, err := s.Services(ctx, step.HostID)
		if err != nil {
			if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
				return err
			}
			if !late && !errors.Is(err, ErrNotFound) {
				return nil
			}
			return s.failPatchStep(ctx, run, step, "Post-update health check: "+personText(err))
		}
		var before []string
		json.Unmarshal([]byte(step.failed), &before)
		was := map[string]bool{}
		for _, unit := range before {
			was[unit] = true
		}
		var broken []string
		for _, unit := range failedUnits(services) {
			if !was[unit] {
				broken = append(broken, unit)
			}
		}
		if len(broken) > 0 {
			more := ""
			if len(broken) > 5 {
				more = fmt.Sprintf(" and %d more", len(broken)-5)
				broken = broken[:5]
			}
			return s.failPatchStep(ctx, run, step, "Post-update health check: these services have failed since: "+strings.Join(broken, ", ")+more+".")
		}
	}
	ran := 0
	if step.containers != "" {
		view, err := s.Docker(ctx, step.HostID)
		if err != nil {
			if !ForPerson(err) && !errors.Is(err, ErrNotFound) {
				return err
			}
			if !late && !errors.Is(err, ErrNotFound) {
				return nil
			}
			return s.failPatchStep(ctx, run, step, "Post-update health check: couldn't read its containers. "+personText(err))
		}
		before := watchedFrom(step.containers)
		ran = len(before)
		down, starting := notBack(before, view.Containers)
		if !view.Facts.Running || len(down) > 0 || starting {
			// Containers take longer than services to come back, and one
			// with a health check says "starting" for a while.
			if !late {
				return nil
			}
			if !view.Facts.Running {
				return s.failPatchStep(ctx, run, step, "Post-update health check: Docker ran before the updates and isn't responding now.")
			}
			if len(down) > 0 {
				more := ""
				if len(down) > 5 {
					more = fmt.Sprintf(" and %d more", len(down)-5)
					down = down[:5]
				}
				return s.failPatchStep(ctx, run, step, "Post-update health check: these containers ran before the updates and aren't running well now: "+strings.Join(down, ", ")+more+".")
			}
		}
	}
	detail := "Updates installed. The agent is responding"
	if step.failed != "" {
		detail += ", and no service has failed since."
	} else {
		detail += ". Its services weren't checked, because services access is off on this server."
	}
	if ran == 1 {
		detail += " The container that ran before is running again."
	} else if ran > 1 {
		detail += fmt.Sprintf(" The %d containers that ran before are running again.", ran)
	}
	reboot := step.RebootRequired || facts.RebootRequired
	if _, err := s.db.ExecContext(ctx, "UPDATE linux_patch_steps SET state = 'ok', detail = ?, reboot_required = ?, finished_at = ? WHERE id = ?",
		detail, reboot, now.Unix(), step.id); err != nil {
		return err
	}
	s.audit(ctx, run.User, "patch run", step.HostName, "ok")
	return nil
}

// maxWatched is the most containers of one server that a patch run asks
// for again.
const maxWatched = 300

// runningWell names the containers that run and are not unhealthy.
func runningWell(containers []ops.Container) []watched {
	list := []watched{}
	for _, c := range containers {
		if c.State == "running" && c.Health != "unhealthy" && c.Name != "" && len(list) < maxWatched {
			list = append(list, watched{Name: c.Name, Restarts: c.Restarts})
		}
	}
	return list
}

// watched is a container that ran well before a step's updates, and how
// often Docker had started it again by then.
type watched struct {
	Name     string `json:"name"`
	Restarts int    `json:"restarts,omitempty"`
}

// watchedFrom reads a step's saved list. A step that began before restarts
// were counted saved the names alone.
func watchedFrom(saved string) []watched {
	var list []watched
	if json.Unmarshal([]byte(saved), &list) == nil {
		return list
	}
	list = nil
	var names []string
	json.Unmarshal([]byte(saved), &names)
	for _, name := range names {
		list = append(list, watched{Name: name})
	}
	return list
}

// notBack names the containers of before that are gone, not running or
// unhealthy now, or that Docker has had to start again since: one that
// keeps failing is "running" between two tries. starting is true if one of
// them runs and its health check has not made up its mind yet.
func notBack(before []watched, now []ops.Container) (down []string, starting bool) {
	by := map[string]ops.Container{}
	for _, c := range now {
		by[c.Name] = c
	}
	for _, was := range before {
		c, found := by[was.Name]
		switch {
		case !found || c.State != "running" || c.Health == "unhealthy":
			down = append(down, was.Name)
		case c.Restarts > was.Restarts:
			down = append(down, was.Name+" (keeps restarting)")
		case c.Health == "starting":
			starting = true
		}
	}
	return down, starting
}

func failedUnits(services []ops.Service) []string {
	units := []string{}
	for _, service := range services {
		if service.Active == "failed" {
			units = append(units, service.Unit)
		}
	}
	return units
}

// personText is an error's text if it is written for the person.
func personText(err error) string {
	if ForPerson(err) || errors.Is(err, ErrNotFound) {
		return err.Error()
	}
	return "Something went wrong in IBRAMENU."
}

// failPatchStep stops the run at this server. The servers after it are not touched.
func (s *Service) failPatchStep(ctx context.Context, run PatchRun, step *PatchStep, detail string) error {
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE linux_patch_steps SET state = 'failed', detail = ?, finished_at = ? WHERE id = ?", detail, now, step.id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE linux_patch_steps SET state = 'skipped', detail = ?, finished_at = ?
		WHERE run_id = ? AND state = 'waiting'`, "Skipped, because the run stopped at "+step.HostName+".", now, run.ID); err != nil {
		return err
	}
	summary := "Stopped at " + step.HostName + ". " + detail
	if _, err := tx.ExecContext(ctx, "UPDATE linux_patch_runs SET state = 'failed', detail = ?, finished_at = ? WHERE id = ?", summary, now, run.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, run.User, "patch run", step.HostName, "failed: "+detail)
	s.audit(ctx, run.User, "patch run", fmt.Sprintf("patch run %d", run.ID), "failed: "+summary)
	return nil
}

// endPatchRun closes a run that has no server left to patch.
func (s *Service) endPatchRun(ctx context.Context, run PatchRun, state, detail string) error {
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE linux_patch_steps SET state = 'skipped', detail = 'Not touched, because the run was stopped.', finished_at = ?
		WHERE run_id = ? AND state = 'waiting'`, now, run.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE linux_patch_runs SET state = ?, detail = ?, finished_at = ? WHERE id = ?", state, strings.TrimSpace(detail), now, run.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, run.User, "patch run", fmt.Sprintf("patch run %d", run.ID), strings.TrimSpace(state+" "+detail))
	return nil
}
