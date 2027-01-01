package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// Patching is what a finding of a patch window is about.
const Patching = "patch"

// listsWait is how long a server gets to fetch its package lists before the
// lists it already has are used.
const listsWait = 5 * time.Minute

// errStop means that IBRAMENU is stopping, or that the run has ended.
var errStop = errors.New("stop")

// pause waits one poll. It reports false if IBRAMENU is stopping.
func (s *Service) pause(ctx context.Context) bool {
	timer := time.NewTimer(s.poll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// patch runs a patch window: it finds out what each server has waiting,
// starts one patch run for them, and stops it when the window ends.
//
// Everything it needs is saved, so that after a restart of IBRAMENU it goes
// on: before the patch run has started it plans again, and after that it
// follows the run, which the hosts package continues by itself.
func (s *Service) patch(ctx context.Context, run Run, sch Schedule) error {
	var windowEnd, patchRun int64
	err := s.db.QueryRowContext(ctx, "SELECT window_end, patch_run_id FROM schedule_runs WHERE id = ?", run.ID).Scan(&windowEnd, &patchRun)
	if err != nil {
		return err
	}
	end := time.Unix(windowEnd, 0)
	who := actor(sch.Name)

	if patchRun == 0 {
		if !s.now().Before(end) {
			return s.finish(ctx, run, "missed", "Nothing was installed: the window ended before the updates could start.", nil)
		}
		if !sch.Enabled {
			return s.finish(ctx, run, "skipped", "Nothing was installed, because the schedule was turned off before the updates started.", nil)
		}
		report, targets, err := s.plan(ctx, sch, end)
		if errors.Is(err, errStop) {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if len(targets) == 0 {
			state, detail := "ok", "Nothing was installed: no server had pending updates."
			if report.attention() > 0 {
				state, detail = "attention", "Nothing was installed. "+count(report.attention(), "server was", "servers were")+" skipped."
			}
			return s.finish(ctx, run, state, detail, &report)
		}
		raw, err := json.Marshal(report)
		if err != nil {
			return err
		}
		for {
			// The schedule may have been turned off or removed while the servers were asked.
			if now, err := s.schedule(ctx, sch.ID); errors.Is(err, ErrNotFound) || err == nil && !now.Enabled {
				return s.finish(ctx, run, "skipped", "Nothing was installed, because the schedule was turned off or removed before the updates started.", &report)
			} else if err != nil {
				return err
			}
			if !s.now().Before(end) {
				return s.finish(ctx, run, "missed", "Nothing was installed: the window ended before the updates could start.", &report)
			}
			started, err := s.patcher.StartPatchRunWith(ctx, who, targets, func(tx *sql.Tx, id int64) error {
				// The link is saved with the patch run, so that a restart
				// can never start a second one for the same window.
				result, err := tx.ExecContext(ctx, "UPDATE schedule_runs SET patch_run_id = ?, report = ? WHERE id = ? AND state = 'running' AND patch_run_id = 0",
					id, string(raw), run.ID)
				if err != nil {
					return err
				}
				if n, _ := result.RowsAffected(); n != 1 {
					return errStop
				}
				return nil
			})
			if err == nil {
				patchRun = started.ID
				break
			}
			if errors.Is(err, errStop) {
				return nil
			}
			if !errors.Is(err, hosts.ErrPatchRunning) {
				if hosts.ForPerson(err) || errors.Is(err, hosts.ErrNotFound) {
					return s.finish(ctx, run, "failed", "Couldn't start the updates. "+err.Error(), &report)
				}
				return err
			}
			// Another patch run is under way. It may end inside the window.
			if !s.pause(ctx) {
				return ctx.Err()
			}
		}
	}

	stopped := ""
	for {
		current, err := s.patcher.PatchRunByID(ctx, patchRun)
		if errors.Is(err, hosts.ErrNotFound) {
			return s.finish(ctx, run, "failed", "This window's patch run no longer exists.", nil)
		}
		if err != nil {
			return err
		}
		if current.State != "running" && current.State != "stopping" {
			return s.finishPatch(ctx, run, current, stopped)
		}
		if current.State == "running" && stopped == "" {
			why := ""
			if now, err := s.schedule(ctx, sch.ID); errors.Is(err, ErrNotFound) || err == nil && !now.Enabled {
				why = "the schedule was turned off or removed"
			} else if err != nil {
				return err
			} else if !s.now().Before(end) {
				why = "the window ended"
			}
			if why != "" {
				// The server that is being patched finishes. No further one is begun.
				if err := s.patcher.StopPatchRun(ctx, patchRun, who); err != nil && !errors.Is(err, hosts.ErrPatchEnded) {
					return err
				}
				stopped = why
				s.audit(ctx, who, "scheduled patch", sch.Name, "stopping: "+why)
			}
		}
		if !s.pause(ctx) {
			return ctx.Err()
		}
	}
}

// plan asks every server of a patch window what it has waiting. A server
// that cannot be patched now is left out, and the report says why. It
// changes nothing but the servers' package lists.
func (s *Service) plan(ctx context.Context, sch Schedule, end time.Time) (Report, []hosts.PatchTarget, error) {
	report := Report{Systems: []System{}}
	list, err := s.hosts.List(ctx)
	if err != nil {
		return report, nil, err
	}
	var chosen []hosts.Host
	if sch.AllServers {
		chosen = list
	} else {
		// In the order that the person gave them.
		for _, id := range sch.Servers {
			if at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == id }); at >= 0 {
				chosen = append(chosen, list[at])
			}
		}
	}
	var targets []hosts.PatchTarget
	for _, host := range chosen {
		if ctx.Err() != nil {
			return report, nil, errStop
		}
		sys := System{Kind: "linux", Name: host.Name, Findings: []Finding{}}
		switch {
		case !s.now().Before(end):
			sys.add(Attention, Patching, "Skipped: the window ended before this server's turn.")
		case len(targets) == hosts.MaxPatchServers:
			sys.add(Attention, Patching, "Skipped: one window patches at most %d servers.", hosts.MaxPatchServers)
		default:
			packages, err := s.planHost(ctx, sch, host, &sys)
			if err != nil {
				return report, nil, err
			}
			if len(packages) > 0 {
				targets = append(targets, hosts.PatchTarget{HostID: host.ID, Packages: packages})
			}
		}
		report.Systems = append(report.Systems, sys)
	}
	if sys, ok := removedServers(sch, list, Patching); ok {
		report.Systems = append(report.Systems, sys)
	}
	return report, targets, nil
}

// planHost returns the updates to install on one server, or none.
func (s *Service) planHost(ctx context.Context, sch Schedule, host hosts.Host, sys *System) ([]ops.Package, error) {
	limits := ops.Limits{}
	if host.Limits != nil {
		limits = *host.Limits
	}
	if level(limits.System) < ops.Manage {
		// Only root on that server can allow it. With "every server" this is
		// expected for some, so it is not a problem. A server that was
		// chosen by name and cannot be patched is one.
		how := Info
		if !sch.AllServers {
			how = Attention
		}
		sys.add(how, Patching, "Skipped: system access on this server is read-only.")
		return nil, nil
	}
	if !host.Connected {
		sys.add(Attention, Patching, "Skipped: its agent is offline.")
		return nil, nil
	}
	// The server only knows of updates that are on its lists, so it fetches them first.
	job, err := s.patcher.FetchLists(ctx, host.ID, actor(sch.Name))
	switch {
	case err == nil:
		deadline := s.now().Add(listsWait)
		for job.State == "queued" || job.State == "running" {
			if !s.pause(ctx) {
				return nil, errStop
			}
			if job, err = s.patcher.Job(ctx, job.ID); err != nil {
				return nil, err
			}
			if s.now().After(deadline) {
				break
			}
		}
		if job.State != "ok" {
			sys.add(Info, Patching, "Couldn't refresh its package lists just now, so it may be missing the newest updates.")
		}
	case errors.Is(err, hosts.ErrBusy):
		sys.add(Attention, Patching, "Skipped: another change is in progress on this server.")
		return nil, nil
	case hosts.ForPerson(err) || errors.Is(err, hosts.ErrNotFound):
		sys.add(Attention, Patching, "Skipped: %s", err.Error())
		return nil, nil
	default:
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, errStop
	}
	list, err := s.hosts.Updates(ctx, host.ID)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errStop
		}
		sys.add(Attention, Patching, "Skipped: couldn't read its updates. %s", problemText(err))
		return nil, nil
	}
	if list.Busy {
		sys.add(Attention, Patching, "Skipped: another process is using the package manager on this server.")
		return nil, nil
	}
	packages := []ops.Package{}
	other := 0
	for _, update := range list.Updates {
		if sch.SecurityOnly && !update.Security {
			other++
			continue
		}
		packages = append(packages, ops.Package{Name: update.Name, Version: update.New})
	}
	switch {
	case len(packages) > 0 && other > 0:
		sys.add(Info, Patching, "%s to install. %s skipped, because this schedule only installs security updates.",
			count(len(packages), "security update", "security updates"), count(other, "other update", "other updates"))
	case len(packages) > 0:
		sys.add(Info, Patching, "%s to install.", count(len(packages), "update", "updates"))
	case other > 0:
		sys.add(Fine, Patching, "No pending security updates. %s not installed, because this schedule only installs security updates.",
			count(other, "other update", "other updates"))
	default:
		sys.add(Fine, Patching, "No pending updates.")
	}
	return packages, nil
}

// finishPatch saves how a patch window ended, with what happened on each server.
// stopped says why this window stopped the patch run, if it did.
func (s *Service) finishPatch(ctx context.Context, run Run, patched hosts.PatchRun, stopped string) error {
	report := Report{Systems: []System{}}
	var saved string
	if err := s.db.QueryRowContext(ctx, "SELECT report FROM schedule_runs WHERE id = ?", run.ID).Scan(&saved); err != nil {
		return err
	}
	json.Unmarshal([]byte(saved), &report)
	done, untouched, restart := patchFindings(&report, patched)
	detail := "Updates installed on " + count(done, "server", "servers") + "."
	state := "ok"
	switch {
	case patched.State == "failed":
		state = "failed"
		detail = patched.Detail + " " + detail
	case patched.State == "stopped" && stopped != "":
		detail += " Then " + stopped + ", so " + count(untouched, "server was", "servers were") + " skipped."
	case patched.State == "stopped":
		detail += " " + patched.Detail
	}
	if restart > 0 {
		detail += " " + count(restart, "server needs", "servers need") + " a reboot."
	}
	if state == "ok" && report.attention() > 0 {
		state = "attention"
	}
	return s.finish(ctx, run, state, detail, &report)
}

// patchFindings adds to a report what a patch run did on each of its
// servers. It returns how many servers were patched, how many were left
// alone, and how many need a reboot.
func patchFindings(report *Report, patched hosts.PatchRun) (done, untouched, restart int) {
	for _, step := range patched.Steps {
		at := slices.IndexFunc(report.Systems, func(sys System) bool { return sys.Name == step.HostName })
		if at < 0 {
			report.Systems = append(report.Systems, System{Kind: "linux", Name: step.HostName, Findings: []Finding{}})
			at = len(report.Systems) - 1
		}
		sys := &report.Systems[at]
		switch step.State {
		case "ok":
			done++
			sys.add(Fine, Patching, "%s", step.Detail)
		case "failed":
			sys.add(Attention, Patching, "Failed. %s", step.Detail)
		default:
			untouched++
			sys.add(Attention, Patching, "%s", step.Detail)
		}
		if step.RebootRequired {
			restart++
			sys.add(Attention, Patching, "It needs a reboot to finish these updates. IBRAMENU never reboots a server on its own.")
		}
	}
	return done, untouched, restart
}
