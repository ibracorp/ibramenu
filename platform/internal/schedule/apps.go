package schedule

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// The step "apps" of a workflow updates the apps from the catalogue that
// have an update ready, on each server that is still in the chain, one app
// after the other.
//
// It asks a server for exactly what the Update button on the Apps page asks
// for: the agent checks the change, saves a restore point with a copy of the
// app's data, updates, and waits for the app to answer. An update that fails
// is put back by the agent. One that went through can be undone on the Apps
// page, from its restore point.
//
// It leaves to a person what a person should decide: an update that comes
// that its recipe marks as updated by hand, and an app whose data a restore point cannot cover
// unless the run took a snapshot or backup of the whole server first.

// Updating is what a finding about a workflow's app updates is about.
const Updating = StepApps

// appBusyWait is how long a workflow waits for another change on a server
// to finish before it gives up on that server's apps.
const appBusyWait = 10 * time.Minute

// Apps is what the step "apps" needs from the Linux servers. Checks never
// use it.
type Apps interface {
	Apps(ctx context.Context, id int64) (hosts.HostApps, error)
	AppPlan(ctx context.Context, id int64, app, mode string, values map[string]string, skipData bool) (ops.AppPlan, error)
	AppApply(ctx context.Context, id int64, user, app, mode, recipe string, values map[string]string, skipData bool) (hosts.Job, error)
	Jobs(ctx context.Context, id int64) ([]hosts.Job, error)
}

// flowApps updates the apps of every server that is still in the chain.
func (s *Service) flowApps(ctx context.Context, w *flowRun) error {
	w.detail = w.stepText(StepApps, "updating apps")
	if err := s.saveFlow(ctx, w); err != nil {
		return err
	}
	list, err := s.hosts.List(ctx)
	if err != nil {
		return err
	}
	for i := range w.flow.Servers {
		server, sys := &w.flow.Servers[i], &w.report.Systems[i]
		if server.Out || server.AppsDone {
			continue
		}
		at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == server.HostID })
		if at < 0 {
			server.Out = true
			sys.add(Attention, Updating, "Skipped: this server was removed from IBRAMENU.")
			continue
		}
		halted, err := s.appsOn(ctx, w, server, sys, list[at])
		if err != nil {
			return err
		}
		if halted != "" {
			w.flow.Halted = halted
			return s.saveFlow(ctx, w)
		}
		server.AppsDone = true
		if err := s.saveFlow(ctx, w); err != nil {
			return err
		}
	}
	w.flow.Apps = true
	return s.saveFlow(ctx, w)
}

// appsOn updates the apps of one server. It returns why the run should stop
// early, if it should.
func (s *Service) appsOn(ctx context.Context, w *flowRun, server *flowServer, sys *System, host hosts.Host) (halted string, err error) {
	limits := ops.Limits{}
	if host.Limits != nil {
		limits = *host.Limits
	}
	if level(limits.Docker) < ops.Manage {
		// Expected with "every server", and a problem for a server that was
		// chosen by name.
		how := Info
		if !w.sch.AllServers {
			how = Attention
		}
		sys.add(how, Updating, "Its apps weren't updated: Docker access on this server is read-only.")
		return "", nil
	}
	told, waits := false, false
	busyFrom := s.now()
	for {
		if ctx.Err() != nil {
			return "", errStop
		}
		if why, err := s.halted(ctx, w); err != nil || why != "" {
			return why, err
		}
		view, err := s.apps.Apps(ctx, host.ID)
		if err != nil {
			if ctx.Err() != nil {
				return "", errStop
			}
			sys.add(Attention, Updating, "Couldn't read this server's apps, so none were updated. %s", problemText(err))
			return "", nil
		}
		sort.SliceStable(view.Apps, func(i, j int) bool { return strings.ToLower(view.Apps[i].Name) < strings.ToLower(view.Apps[j].Name) })
		if !told {
			told = true
			var waiting []string
			for _, app := range view.Apps {
				if app.UpdateWaits {
					waiting = append(waiting, app.Name)
				}
			}
			if len(waiting) > 0 && len(server.AppsTried) == 0 && server.AppID == "" {
				waits = true
				sys.add(Attention, Updating, "%s for %s can't be installed until the agent on this server is updated.",
					map[bool]string{true: "The update", false: "The updates"}[len(waiting) == 1], named(waiting))
			}
		}

		// The app to update now: the one this run was at before a restart, or
		// the next one with an update ready.
		var app *hosts.HostApp
		left := 0
		for i := range view.Apps {
			candidate := &view.Apps[i]
			if candidate.ID == server.AppID {
				app = candidate
				break
			}
			if candidate.UpdateReady && !slices.Contains(server.AppsTried, candidate.ID) {
				if app == nil {
					app = candidate
				}
				left++
			}
		}
		if server.AppID != "" && server.AppJob == 0 && app != nil {
			// A restart of IBRAMENU may have come between asking the server
			// and saving that it was asked.
			jobs, err := s.apps.Jobs(ctx, host.ID)
			if err != nil {
				return "", err
			}
			for _, job := range jobs {
				if job.Action == hosts.AppUpdate && job.Subject == app.Name && job.User == w.who && job.StartedAt >= w.run.StartedAt {
					server.AppJob = job.ID
					break
				}
			}
			if server.AppJob == 0 && !app.UpdateReady {
				app = nil
			}
		}
		if app == nil {
			if server.AppID != "" {
				// It was removed, or no longer needs the update.
				server.AppsTried, server.AppID, server.AppJob = append(server.AppsTried, server.AppID), "", 0
				continue
			}
			if len(server.AppsTried) == 0 && !waits {
				sys.add(Fine, Updating, "No app updates to install.")
			}
			return "", nil
		}
		done := func() error {
			server.AppsTried, server.AppID, server.AppJob = append(server.AppsTried, app.ID), "", 0
			return s.saveFlow(ctx, w)
		}

		images := ""
		if server.AppJob == 0 {
			known, _ := hosts.CatalogueEntry(app.ID)
			if why := s.leftToAPerson(known, server); why != "" {
				sys.add(Attention, Updating, "%s wasn't updated: %s Update it on the Apps page.", app.Name, why)
				if err := done(); err != nil {
					return "", err
				}
				continue
			}
			// The same check as on the Apps page, with the settings the app has.
			plan, err := s.apps.AppPlan(ctx, host.ID, app.ID, ops.AppUpdate, nil, false)
			if err != nil || !plan.OK {
				if ctx.Err() != nil {
					return "", errStop
				}
				why := "The server's check of the update didn't pass."
				if err != nil {
					why = problemText(err)
				}
				for _, check := range plan.Checks {
					if check.State == ops.CheckStop {
						why = check.Text
						break
					}
				}
				sys.add(Attention, Updating, "%s wasn't updated. %s", app.Name, why)
				if err := done(); err != nil {
					return "", err
				}
				continue
			}
			images = named(plan.Images)
			server.AppID, server.AppImages = app.ID, images
			if err := s.saveFlow(ctx, w); err != nil {
				return "", err
			}
			job, err := s.apps.AppApply(ctx, host.ID, w.who, app.ID, ops.AppUpdate, known.Recipe, nil, false)
			switch {
			case err == nil:
			case ctx.Err() != nil:
				return "", errStop
			case errors.Is(err, hosts.ErrBusy) && s.now().Sub(busyFrom) <= appBusyWait:
				// Another change on this server gets time to end.
				server.AppID = ""
				if !s.pause(ctx) {
					return "", errStop
				}
				continue
			case hosts.ForPerson(err) || errors.Is(err, hosts.ErrNotFound) || errors.Is(err, hosts.ErrBusy):
				// Whatever stopped this one stops the next one too.
				sys.add(Attention, Updating, "%s wasn't updated. %s%s", app.Name, err.Error(), skippedWords(left-1))
				server.AppID = ""
				return "", nil
			default:
				return "", err
			}
			server.AppJob = job.ID
			if err := s.saveFlow(ctx, w); err != nil {
				return "", err
			}
		}
		if images == "" {
			images = server.AppImages
		}

		job, err := s.appJob(ctx, server.AppJob)
		if err != nil {
			return "", err
		}
		if job.State != "ok" {
			why := job.Detail
			if why == "" {
				why = "The server didn't say why."
			}
			if job.State == "unknown" {
				why = "IBRAMENU couldn't find out how it ended."
			}
			// A failed update is put back by the agent. The next app is not
			// tried: the same may be wrong for it.
			sys.add(Attention, Updating, "The update of %s failed. %s Look at it on the Apps page.%s", app.Name, why, skippedWords(left-1))
			return "", done()
		}
		w.flow.AppsUpdated++
		if images != "" {
			images = " (" + images + ")"
		}
		// A change is worth a line of its own in the report, also when all went well.
		sys.add(Info, Updating, "%s was updated%s. A restore point was saved first, so you can undo it on the Apps page.", app.Name, images)
		if err := done(); err != nil {
			return "", err
		}
		busyFrom = s.now()
	}
}

// skippedWords says how many more updates of a server were not tried.
func skippedWords(n int) string {
	if n <= 0 {
		return ""
	}
	return " " + count(n, "other app update", "other app updates") + " on this server " + map[bool]string{true: "was", false: "were"}[n == 1] + " skipped."
}

// leftToAPerson says why an app's update is not installed by a workflow, or
// nothing if it can be.
func (s *Service) leftToAPerson(app hosts.CatalogueApp, server *flowServer) string {
	if app.UpdateByHand {
		return "its updates are installed by hand, because there are notes to read first."
	}
	for _, storage := range app.Storage {
		// A restore point copies folders. With a snapshot or backup of the
		// whole server, the volume is covered as well.
		if storage.Backup && strings.HasPrefix(storage.Where, "Docker volume ") && !server.Taken {
			return "it keeps data in a Docker volume, which a restore point doesn't cover, and this run took no snapshot or backup of the server first."
		}
	}
	return ""
}

// appJob waits for a change on a Linux server to end, and returns how it did.
func (s *Service) appJob(ctx context.Context, id int64) (hosts.Job, error) {
	for {
		job, err := s.patcher.Job(ctx, id)
		if errors.Is(err, hosts.ErrNotFound) {
			return hosts.Job{State: "unknown"}, nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return hosts.Job{}, errStop
			}
			return hosts.Job{}, err
		}
		if job.State != "queued" && job.State != "running" {
			return job, nil
		}
		if !s.pause(ctx) {
			return hosts.Job{}, errStop
		}
	}
}
