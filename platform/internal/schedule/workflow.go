package schedule

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// A workflow chains steps on each of its Linux servers, always in this
// order: a snapshot of the server in Proxmox, its pending updates, the
// updates of its apps, a check. It ends with one report of all of them.
//
// The chain is per server: a server whose snapshot could not be taken gets
// no updates, and the other servers go on. Nothing is ever rolled back by a
// workflow: the report names the snapshot and the restore points, and a
// person decides.
//
// Everything a run has done is saved before the next thing is begun, so that
// after a restart of IBRAMENU it goes on where it was, and takes no snapshot
// and starts no patch run twice.

// The steps of a workflow, in the order they run.
const (
	StepSnapshot = "snapshot"
	StepPatch    = "patch"
	StepApps     = "apps"
	StepCheck    = "check"
)

// AllSteps lists the steps a workflow can have, in the order they run.
var AllSteps = []string{StepSnapshot, StepPatch, StepApps, StepCheck}

// Snapshotting is what a finding about a workflow's snapshot or backup is
// about.
const Snapshotting = "snapshot"

// How the step "snapshot" protects a server before anything is changed.
const (
	ProtectSnapshot = "snapshot"
	ProtectBackup   = "backup"
	// ProtectEither takes a snapshot where Proxmox can take one, and a
	// backup where it cannot.
	ProtectEither = "either"
)

// storageName is what Proxmox allows as the name of a storage.
var storageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,99}$`)

// snapshots and backups report whether a workflow may take them.
func (s *Schedule) snapshots() bool { return s.has(StepSnapshot) && s.Protect != ProtectBackup }
func (s *Schedule) backups() bool {
	return s.has(StepSnapshot) && (s.Protect == ProtectBackup || s.Protect == ProtectEither)
}

const (
	// MaxKeepSnapshots is the most of its own snapshots that a workflow can
	// be told to keep on each guest.
	MaxKeepSnapshots = 10
	// workflowLate is how much later than planned a workflow may still start.
	workflowLate = time.Hour
	// guestBusyWait is how long a workflow waits for another action on a
	// guest to finish before it gives up on that guest.
	guestBusyWait = 5 * time.Minute
	// patchWait is how long a workflow waits for a patch run of someone else
	// to finish before it gives up on its updates.
	patchWait = 2 * time.Hour
)

// has reports whether a workflow has a step.
func (s *Schedule) has(step string) bool { return slices.Contains(s.Steps, step) }

// checkSteps reads the steps that a person chose for a workflow. Other
// schedules have none.
func (s *Schedule) checkSteps() error {
	if s.Kind != Workflow {
		s.Steps, s.KeepSnapshots, s.Protect, s.BackupStorage = nil, 0, "", ""
		return nil
	}
	chosen := []string{}
	for _, step := range AllSteps {
		if slices.Contains(s.Steps, step) {
			chosen = append(chosen, step)
		}
	}
	if len(chosen) != len(slices.Compact(slices.Sorted(slices.Values(s.Steps)))) {
		return Invalid{"Unknown workflow step."}
	}
	// App updates are the one step that no other kind of schedule has.
	if len(chosen) < 2 && !slices.Equal(chosen, []string{StepApps}) {
		return Invalid{"Choose at least two steps, or only app updates. For a check or system updates alone, add a scheduled check or a patch window."}
	}
	s.Steps = chosen
	switch {
	case !s.has(StepSnapshot):
		s.Protect = ""
	case s.Protect == "":
		s.Protect = ProtectSnapshot
	case s.Protect != ProtectSnapshot && s.Protect != ProtectBackup && s.Protect != ProtectEither:
		return Invalid{"Choose a snapshot, a backup, or a snapshot with a backup where Proxmox can't take one."}
	}
	if !s.backups() {
		s.BackupStorage = ""
	} else if !storageName.MatchString(s.BackupStorage) {
		return Invalid{"Choose the storage in Proxmox that the backups go to."}
	}
	if !s.snapshots() {
		s.KeepSnapshots = 0
	} else if s.KeepSnapshots < 0 || s.KeepSnapshots > MaxKeepSnapshots {
		return Invalid{fmt.Sprintf("Keep between 1 and %d snapshots, or all of them.", MaxKeepSnapshots)}
	}
	return nil
}

// snapshotPrefix starts the name of every snapshot that a workflow takes.
// Only snapshots with this prefix are ever deleted by it.
func snapshotPrefix(workflow int64) string { return fmt.Sprintf("ibramenu-wf%d-", workflow) }

// snapshotName is the name of the snapshots of one run. It is the same after
// a restart, so that a run finds the snapshot it has already asked for.
func snapshotName(workflow, run int64) string {
	return fmt.Sprintf("%srun%d", snapshotPrefix(workflow), run)
}

// flow is how far a workflow's run has come. It is saved as JSON.
type flow struct {
	// Chosen is true once the servers of this run are known.
	Chosen  bool         `json:"chosen"`
	Servers []flowServer `json:"servers"`
	// Snapshots and Patched are true once that step has ended.
	Snapshots bool `json:"snapshots,omitempty"`
	Patched   bool `json:"patched,omitempty"`
	// PatchFrom is the Unix time at which the updates were first tried.
	PatchFrom int64 `json:"patchFrom,omitempty"`
	// What the summary says about the updates.
	Installed int    `json:"installed,omitempty"`
	Reboots   int    `json:"reboots,omitempty"`
	Failed    string `json:"failed,omitempty"`
	// Apps is true once the step "apps" has ended, and AppsUpdated is how
	// many apps it updated.
	Apps        bool `json:"apps,omitempty"`
	AppsUpdated int  `json:"appsUpdated,omitempty"`
	// Halted says why the run stopped early, if it did.
	Halted string `json:"halted,omitempty"`
}

// flowServer is one server of a run. The report's systems are in the same order.
type flowServer struct {
	HostID int64  `json:"hostId"`
	Name   string `json:"name"`
	// Out means that the chain has ended for this server: no later step
	// changes it. The report says why.
	Out bool `json:"out,omitempty"`
	// Gone marks the entry that stands for the chosen servers that were
	// removed from IBRAMENU before the run. It is always Out.
	Gone bool `json:"gone,omitempty"`
	// The guest in Proxmox that this server is, once it was found.
	Connection int64  `json:"connection,omitempty"`
	Guest      int    `json:"guest,omitempty"`
	GuestName  string `json:"guestName,omitempty"`
	// Job is the action in Proxmox that takes the snapshot, Taken is true
	// once it is there, and Pruned once older ones were deleted.
	Job    int64 `json:"job,omitempty"`
	Taken  bool  `json:"taken,omitempty"`
	Pruned bool  `json:"pruned,omitempty"`
	// NoSnapshot is true once Proxmox could not take a snapshot of the
	// guest and the workflow backs it up instead. BackupJob is the action
	// in Proxmox that makes the backup, and BackedUp is true once it is made.
	NoSnapshot bool  `json:"noSnapshot,omitempty"`
	BackupJob  int64 `json:"backupJob,omitempty"`
	BackedUp   bool  `json:"backedUp,omitempty"`
	// AppsDone is true once this server's apps were looked at. AppsTried
	// lists the apps whose update has ended or was left alone, AppID is the
	// app that is being updated, AppJob the change on the server that does
	// it, and AppImages what it changes, for the report.
	AppsDone  bool     `json:"appsDone,omitempty"`
	AppsTried []string `json:"appsTried,omitempty"`
	AppID     string   `json:"appId,omitempty"`
	AppJob    int64    `json:"appJob,omitempty"`
	AppImages string   `json:"appImages,omitempty"`
}

// flowRun is a workflow's run while it is worked on.
type flowRun struct {
	run    Run
	sch    Schedule
	who    string
	flow   flow
	report Report
	detail string
}

// saveFlow saves how far a run has come. It returns errStop if the run has
// ended in the meantime.
func (s *Service) saveFlow(ctx context.Context, w *flowRun) error {
	progress, report, err := w.encode()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	result, err := s.db.ExecContext(ctx, "UPDATE schedule_runs SET progress = ?, report = ?, detail = ? WHERE id = ? AND state = 'running'",
		progress, report, w.detail, w.run.ID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return errStop
	}
	return nil
}

func (w *flowRun) encode() (progress, report string, err error) {
	rawFlow, err := json.Marshal(w.flow)
	if err != nil {
		return "", "", err
	}
	rawReport, err := json.Marshal(w.report)
	return string(rawFlow), string(rawReport), err
}

// stepText says which step a run is at, for the page.
func (w *flowRun) stepText(step, doing string) string {
	return fmt.Sprintf("Step %d of %d: %s", slices.Index(w.sch.Steps, step)+1, len(w.sch.Steps), doing)
}

// halted says why a run should stop early: its workflow was removed, or it
// started by itself and its workflow was turned off since. A run that a
// person started goes on while the workflow is off.
func (s *Service) halted(ctx context.Context, w *flowRun) (string, error) {
	now, err := s.schedule(ctx, w.sch.ID)
	if errors.Is(err, ErrNotFound) {
		return "the workflow was removed", nil
	}
	if err != nil {
		return "", err
	}
	if !now.Enabled && w.run.StartedBy == "schedule" {
		return "the workflow was turned off", nil
	}
	return "", nil
}

// workflow runs the steps of a workflow and saves how they ended.
func (s *Service) workflow(ctx context.Context, run Run, sch Schedule) error {
	w := &flowRun{run: run, sch: sch, who: actor(sch.Name), report: Report{Systems: []System{}}}
	var progress, report string
	var patchRun int64
	err := s.db.QueryRowContext(ctx, "SELECT progress, report, patch_run_id FROM schedule_runs WHERE id = ?", run.ID).Scan(&progress, &report, &patchRun)
	if err != nil {
		return err
	}
	if progress != "" {
		if err := json.Unmarshal([]byte(progress), &w.flow); err != nil {
			return s.finish(ctx, run, "failed", "Couldn't read how far this run had come, so it was stopped.", nil)
		}
		json.Unmarshal([]byte(report), &w.report)
	}
	err = s.flowSteps(ctx, w, patchRun)
	if errors.Is(err, errStop) {
		// IBRAMENU is stopping, or the run has ended elsewhere.
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	state, detail := w.summary()
	return s.finish(ctx, run, state, detail, &w.report)
}

func (s *Service) flowSteps(ctx context.Context, w *flowRun, patchRun int64) error {
	if !w.flow.Chosen {
		if err := s.flowChoose(ctx, w); err != nil {
			return err
		}
	}
	if w.sch.has(StepSnapshot) && !w.flow.Snapshots && w.flow.Halted == "" {
		if err := s.flowSnapshots(ctx, w); err != nil {
			return err
		}
	}
	if w.sch.has(StepPatch) && !w.flow.Patched && w.flow.Halted == "" {
		if err := s.flowPatch(ctx, w, patchRun); err != nil {
			return err
		}
	}
	if w.sch.has(StepApps) && !w.flow.Apps && w.flow.Halted == "" {
		if err := s.flowApps(ctx, w); err != nil {
			return err
		}
	}
	if w.sch.has(StepCheck) && w.flow.Halted == "" {
		return s.flowCheck(ctx, w)
	}
	return nil
}

// flowChoose notes the servers of a run, and leaves out the ones that the
// chain cannot start on.
func (s *Service) flowChoose(ctx context.Context, w *flowRun) error {
	list, err := s.hosts.List(ctx)
	if err != nil {
		return err
	}
	var chosen []hosts.Host
	if w.sch.AllServers {
		chosen = list
	} else {
		// In the order that the person gave them.
		for _, id := range w.sch.Servers {
			if at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == id }); at >= 0 {
				chosen = append(chosen, list[at])
			}
		}
	}
	// What a server is skipped for is filed under the first step.
	first := w.sch.Steps[0]
	if first == StepCheck {
		first = Health
	}
	for i, host := range chosen {
		server := flowServer{HostID: host.ID, Name: host.Name}
		sys := System{Kind: "linux", Name: host.Name, Findings: []Finding{}}
		limits := ops.Limits{}
		if host.Limits != nil {
			limits = *host.Limits
		}
		switch {
		case i >= hosts.MaxPatchServers:
			server.Out = true
			sys.add(Attention, first, "Skipped: one workflow handles at most %d servers.", hosts.MaxPatchServers)
		case w.sch.has(StepPatch) && level(limits.System) < ops.Manage:
			// As for a patch window: expected with "every server", and a
			// problem for a server that was chosen by name.
			how := Info
			if !w.sch.AllServers {
				how = Attention
			}
			server.Out = true
			sys.add(how, Patching, "Skipped: system access on this server is read-only.")
		case !host.Connected:
			server.Out = true
			// The check says so itself.
			if !w.sch.has(StepCheck) {
				sys.add(Attention, first, "Skipped: its agent is offline.")
			}
		}
		w.flow.Servers = append(w.flow.Servers, server)
		w.report.Systems = append(w.report.Systems, sys)
	}
	// The report's systems stay in the order of the servers, so the chosen
	// servers that are gone get an entry in both.
	if sys, ok := removedServers(w.sch, list, first); ok {
		w.flow.Servers = append(w.flow.Servers, flowServer{Name: sys.Name, Out: true, Gone: true})
		w.report.Systems = append(w.report.Systems, sys)
	}
	w.flow.Chosen = true
	return s.saveFlow(ctx, w)
}

// label names a guest in a report.
func (server flowServer) label() string {
	if server.GuestName == "" {
		return fmt.Sprintf("guest %d", server.Guest)
	}
	return fmt.Sprintf("%s (%d)", server.GuestName, server.Guest)
}

// flowSnapshots takes a snapshot of every server that is a guest in Proxmox,
// one after the other. A server without a snapshot leaves the chain.
func (s *Service) flowSnapshots(ctx context.Context, w *flowRun) error {
	w.detail = w.stepText(StepSnapshot, map[string]string{ProtectBackup: "backing up", ProtectEither: "taking snapshots or backups"}[w.sch.Protect])
	if w.sch.snapshots() && !w.sch.backups() {
		w.detail = w.stepText(StepSnapshot, "taking snapshots")
	}
	if err := s.saveFlow(ctx, w); err != nil {
		return err
	}
	list, err := s.hosts.List(ctx)
	if err != nil {
		return err
	}
	// Which guest a server is: the link that was saved when they first
	// shared the hardware address of a network interface. Proxmox is asked
	// now, so that a guest that was just made is found. A server that only
	// claims to be a guest is left out: see the package guestlink.
	links, err := s.links.Look(ctx, list, s.proxmox.AllGuestAddresses(ctx, true))
	if err != nil {
		return err
	}
	for i := range w.flow.Servers {
		server, sys := &w.flow.Servers[i], &w.report.Systems[i]
		if server.Out || server.Taken && server.Pruned {
			continue
		}
		if ctx.Err() != nil {
			return errStop
		}
		if why, err := s.halted(ctx, w); err != nil {
			return err
		} else if why != "" {
			w.flow.Halted = why
			return s.saveFlow(ctx, w)
		}
		if server.Guest == 0 {
			guest, found := links.Guest[server.HostID]
			if found {
				server.Connection, server.Guest, server.GuestName = guest.Connection, guest.Guest.ID, guest.Guest.Name
			}
			if _, asked := links.Ask[server.HostID]; !found && asked {
				server.Out = true
				what := "snapshot"
				if w.sch.Protect == ProtectBackup {
					what = "backup"
				}
				sys.add(Attention, Snapshotting, "Skipped: this server has a network hardware address of a Proxmox guest that it isn't linked to, so there was no %s to take first. An administrator can confirm the guest on the Linux servers page.", what)
				if err := s.saveFlow(ctx, w); err != nil {
					return err
				}
				continue
			}
			if !found {
				how := Info
				if !w.sch.AllServers {
					how = Attention
				}
				server.Out = true
				what := "snapshot"
				if w.sch.Protect == ProtectBackup {
					what = "backup"
				}
				sys.add(how, Snapshotting, "Skipped: IBRAMENU couldn't match this server to a guest on a connected Proxmox server, so there was no %s to take first.", what)
				if err := s.saveFlow(ctx, w); err != nil {
					return err
				}
				continue
			}
		}
		if !server.Taken && !server.NoSnapshot && w.sch.Protect != ProtectBackup {
			if err := s.flowSnapshot(ctx, w, server, sys); err != nil {
				return err
			}
			if err := s.saveFlow(ctx, w); err != nil {
				return err
			}
		}
		if !server.Taken && !server.Out && (server.NoSnapshot || w.sch.Protect == ProtectBackup) {
			if err := s.flowBackup(ctx, w, server, sys); err != nil {
				return err
			}
		}
		if server.Taken && !server.Pruned {
			if err := s.flowPrune(ctx, w, server, sys); err != nil {
				return err
			}
		}
		if err := s.saveFlow(ctx, w); err != nil {
			return err
		}
	}
	w.flow.Snapshots = true
	return s.saveFlow(ctx, w)
}

// guestAct asks Proxmox for an action on a server's guest. While another
// action on that guest is under way, it waits for a few minutes.
func (s *Service) guestAct(ctx context.Context, w *flowRun, server *flowServer, order proxmox.Order) (proxmox.Job, error) {
	deadline := s.now().Add(guestBusyWait)
	for {
		job, err := s.proxmox.Act(ctx, server.Connection, server.Guest, order, w.who)
		if !errors.Is(err, proxmox.ErrBusy) || s.now().After(deadline) {
			return job, err
		}
		if !s.pause(ctx) {
			return proxmox.Job{}, errStop
		}
	}
}

// guestJob waits for an action in Proxmox to end, and returns how it did.
func (s *Service) guestJob(ctx context.Context, id int64) (proxmox.Job, error) {
	for {
		job, err := s.proxmox.JobByID(ctx, id)
		if errors.Is(err, proxmox.ErrNoJob) {
			return proxmox.Job{State: "unknown", Detail: "IBRAMENU no longer knows how this ended."}, nil
		}
		if err != nil {
			return proxmox.Job{}, err
		}
		if job.State != "running" {
			return job, nil
		}
		if !s.pause(ctx) {
			return proxmox.Job{}, errStop
		}
	}
}

// noSnapshotText is the report's line for a server whose guest cannot have
// a snapshot at all. It takes the guest and Proxmox's explanation.
const noSnapshotText = "Skipped: nothing was changed on this server, because %s can't be snapshotted first. %s " +
	"Or change this workflow to take a backup where Proxmox can't take a snapshot."

// flowSnapshot takes the snapshot of one server's guest and waits for it.
func (s *Service) flowSnapshot(ctx context.Context, w *flowRun, server *flowServer, sys *System) error {
	name := snapshotName(w.sch.ID, w.run.ID)
	out := func(format string, args ...any) error {
		server.Out = true
		sys.add(Attention, Snapshotting, format, args...)
		return nil
	}
	if server.Job == 0 {
		// A restart of IBRAMENU may have come between asking Proxmox and
		// saving that it was asked.
		jobs, err := s.proxmox.Jobs(ctx, server.Connection)
		if err != nil {
			return err
		}
		for _, job := range jobs {
			if job.Action == "snapshot" && job.Subject == name && job.GuestID == server.Guest {
				server.Job = job.ID
				break
			}
		}
	}
	if server.Job == 0 {
		job, err := s.guestAct(ctx, w, server, proxmox.Order{Action: "snapshot", Snapshot: name,
			Description: "Taken by IBRAMENU before the workflow " + snapshotWords(w.sch.Name)})
		switch {
		case errors.Is(err, errStop) || err != nil && ctx.Err() != nil:
			return errStop
		case errors.Is(err, proxmox.ErrSnapshotExists):
			// Only this run uses this name, so it is the one it asked for.
			server.Taken = true
			sys.add(Fine, Snapshotting, "Snapshot %s of %s was taken before anything was changed.", name, server.label())
			return nil
		case errors.As(err, new(proxmox.CantSnapshot)):
			if w.sch.Protect == ProtectEither {
				server.NoSnapshot = true
				return nil
			}
			return out(noSnapshotText, server.label(), err.Error())
		case err != nil:
			return out("Skipped: couldn't take a snapshot of %s, so nothing was changed on this server. %s", server.label(), problemText(err))
		}
		server.Job = job.ID
		if err := s.saveFlow(ctx, w); err != nil {
			return err
		}
	}
	job, err := s.guestJob(ctx, server.Job)
	if err != nil {
		return err
	}
	if job.State == "unknown" {
		// Proxmox may have taken it all the same.
		if snapshots, err := s.proxmox.Snapshots(ctx, server.Connection, server.Guest); err == nil &&
			slices.ContainsFunc(snapshots, func(snapshot proxmox.Snapshot) bool { return snapshot.Name == name }) {
			job.State, job.Detail = "ok", ""
		}
	}
	if job.State != "ok" {
		why := job.Detail
		if why == "" {
			why = "Proxmox didn't say why."
		}
		if proxmox.IsCantSnapshot(why) {
			if w.sch.Protect == ProtectEither {
				server.NoSnapshot = true
				return nil
			}
			return out(noSnapshotText, server.label(), why)
		}
		return out("Skipped: the snapshot of %s failed, so nothing was changed on this server. %s", server.label(), why)
	}
	server.Taken = true
	text := fmt.Sprintf("Snapshot %s of %s was taken before anything was changed.", name, server.label())
	if job.Detail != "" {
		text += " " + job.Detail
	}
	sys.add(Fine, Snapshotting, "%s", text)
	return nil
}

// flowBackup backs up one server's guest to the workflow's storage and
// waits for it, however long Proxmox takes. The guest keeps running where
// Proxmox can do that. No backup is ever deleted.
func (s *Service) flowBackup(ctx context.Context, w *flowRun, server *flowServer, sys *System) error {
	storage := w.sch.BackupStorage
	out := func(format string, args ...any) error {
		server.Out = true
		sys.add(Attention, Snapshotting, format, args...)
		return nil
	}
	if server.BackupJob == 0 {
		// A restart of IBRAMENU may have come between asking Proxmox and
		// saving that it was asked.
		jobs, err := s.proxmox.Jobs(ctx, server.Connection)
		if err != nil {
			return err
		}
		for _, job := range jobs {
			if job.Action == "backup" && job.Subject == storage && job.GuestID == server.Guest && job.User == w.who && job.StartedAt >= w.run.StartedAt {
				server.BackupJob = job.ID
				break
			}
		}
	}
	if server.BackupJob == 0 {
		w.detail = w.stepText(StepSnapshot, "backing up "+server.label())
		job, err := s.guestAct(ctx, w, server, proxmox.Order{Action: "backup", Storage: storage, Mode: "snapshot"})
		switch {
		case errors.Is(err, errStop) || err != nil && ctx.Err() != nil:
			return errStop
		case err != nil:
			return out("Skipped: couldn't back up %s to %s, so nothing was changed on this server. %s", server.label(), storage, problemText(err))
		}
		server.BackupJob = job.ID
		if err := s.saveFlow(ctx, w); err != nil {
			return err
		}
	}
	job, err := s.guestJob(ctx, server.BackupJob)
	if err != nil {
		return err
	}
	if job.State != "ok" {
		why := job.Detail
		if why == "" {
			why = "Proxmox didn't say why."
		}
		return out("Skipped: the backup of %s to %s failed, so nothing was changed on this server. %s", server.label(), storage, why)
	}
	server.Taken, server.BackedUp, server.Pruned = true, true, true
	w.detail = w.stepText(StepSnapshot, "taking snapshots or backups")
	if w.sch.Protect == ProtectBackup {
		w.detail = w.stepText(StepSnapshot, "backing up")
	}
	text := fmt.Sprintf("%s was backed up to %s before anything was changed.", server.label(), storage)
	if server.NoSnapshot {
		text = fmt.Sprintf("Proxmox can't take snapshots of %s, so it was backed up to %s before anything was changed.", server.label(), storage)
	}
	sys.add(Fine, Snapshotting, "%s", text)
	return nil
}

// snapshotWords makes a workflow's name fit the description of a snapshot,
// which is a single line of plain characters.
func snapshotWords(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '?'
		}
		return r
	}, name)
	return name
}

// snapshotSlack is how far the clocks of IBRAMENU and of a Proxmox server
// may differ before a snapshot no longer counts as taken during a run.
const snapshotSlack = 15 * time.Minute

// tookSnapshot reports whether this workflow took a snapshot that has its
// prefix. The name alone can't tell: before numbers were given out only
// once, a removed workflow's number went to the next one, and after a
// restore of an older backup of IBRAMENU numbers repeat too. So the
// snapshot also needs a run of this workflow with the number in its name,
// started after the workflow was added and not after the snapshot was taken.
func (s *Service) tookSnapshot(ctx context.Context, w *flowRun, snapshot proxmox.Snapshot) (bool, error) {
	run, err := strconv.ParseInt(strings.TrimPrefix(snapshot.Name, snapshotPrefix(w.sch.ID)+"run"), 10, 64)
	if err != nil || run <= 0 {
		return false, nil
	}
	var started int64
	err = s.db.QueryRowContext(ctx, "SELECT started_at FROM schedule_runs WHERE id = ? AND schedule_id = ? AND kind = ?", run, w.sch.ID, Workflow).Scan(&started)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if started < w.sch.CreatedAt {
		return false, nil
	}
	return snapshot.Time == 0 || snapshot.Time >= started-int64(snapshotSlack.Seconds()), nil
}

// flowPrune deletes the older snapshots that this workflow took of a guest,
// so that they don't pile up. It never touches a snapshot of another name,
// or one that it can't show to be its own.
func (s *Service) flowPrune(ctx context.Context, w *flowRun, server *flowServer, sys *System) error {
	server.Pruned = true
	if w.sch.KeepSnapshots == 0 {
		return nil
	}
	snapshots, err := s.proxmox.Snapshots(ctx, server.Connection, server.Guest)
	if err != nil {
		if ctx.Err() != nil {
			return errStop
		}
		sys.add(Info, Snapshotting, "Couldn't look for this workflow's older snapshots to delete. %s", problemText(err))
		return nil
	}
	// Oldest first.
	var own, others []string
	for _, snapshot := range snapshots {
		if !strings.HasPrefix(snapshot.Name, snapshotPrefix(w.sch.ID)) {
			continue
		}
		mine, err := s.tookSnapshot(ctx, w, snapshot)
		if err != nil {
			if ctx.Err() != nil {
				return errStop
			}
			return err
		}
		if mine {
			own = append(own, snapshot.Name)
		} else {
			others = append(others, snapshot.Name)
		}
	}
	if len(others) > 0 {
		if len(others) == 1 {
			sys.add(Info, Snapshotting, "Left the snapshot %s alone: it's named like this workflow's, but IBRAMENU has no record of taking it. Delete it on the Proxmox page if you don't need it.", others[0])
		} else {
			sys.add(Info, Snapshotting, "Left %d snapshots alone (%s): they're named like this workflow's, but IBRAMENU has no record of taking them. Delete them on the Proxmox page if you don't need them.", len(others), named(others))
		}
	}
	deleted := 0
	for i := 0; i < len(own)-w.sch.KeepSnapshots; i++ {
		// The one of this run always stays.
		if own[i] == snapshotName(w.sch.ID, w.run.ID) {
			continue
		}
		job, err := s.guestAct(ctx, w, server, proxmox.Order{Action: "delete-snapshot", Snapshot: own[i], Confirmed: true})
		if err == nil {
			job, err = s.guestJob(ctx, job.ID)
		}
		switch {
		case errors.Is(err, errStop) || err != nil && ctx.Err() != nil:
			// It is looked at again after the restart.
			server.Pruned = false
			return errStop
		case errors.Is(err, proxmox.ErrNoSnapshot):
			// Someone deleted it in the meantime.
		case err != nil:
			sys.add(Info, Snapshotting, "Couldn't delete this workflow's older snapshot %s. %s", own[i], problemText(err))
		case job.State != "ok":
			sys.add(Info, Snapshotting, "Couldn't delete this workflow's older snapshot %s. %s", own[i], job.Detail)
		default:
			deleted++
		}
	}
	if deleted > 0 {
		sys.add(Fine, Snapshotting, "Deleted %s that this workflow took earlier. It keeps the latest %d.",
			count(deleted, "older snapshot", "older snapshots"), w.sch.KeepSnapshots)
	}
	return nil
}

// flowPatch installs the pending updates on the servers that are still in
// the chain, with one patch run, and waits for it.
func (s *Service) flowPatch(ctx context.Context, w *flowRun, patchRun int64) error {
	w.detail = w.stepText(StepPatch, "installing updates")
	if w.flow.PatchFrom == 0 {
		w.flow.PatchFrom = s.now().Unix()
	}
	if patchRun == 0 {
		if why, err := s.halted(ctx, w); err != nil {
			return err
		} else if why != "" {
			w.flow.Halted = why
			return s.saveFlow(ctx, w)
		}
		if err := s.saveFlow(ctx, w); err != nil {
			return err
		}
		list, err := s.hosts.List(ctx)
		if err != nil {
			return err
		}
		var targets []hosts.PatchTarget
		var planned []int
		for i := range w.flow.Servers {
			server, sys := &w.flow.Servers[i], &w.report.Systems[i]
			if server.Out {
				continue
			}
			// After a restart the servers are asked again.
			sys.Findings = slices.DeleteFunc(sys.Findings, func(finding Finding) bool { return finding.Check == Patching })
			at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == server.HostID })
			if at < 0 {
				server.Out = true
				sys.add(Attention, Patching, "Skipped: this server was removed from IBRAMENU.")
				continue
			}
			packages, err := s.planHost(ctx, w.sch, list[at], sys)
			if err != nil {
				return err
			}
			if len(packages) > 0 {
				targets = append(targets, hosts.PatchTarget{HostID: server.HostID, Packages: packages})
				planned = append(planned, i)
			} else if last := len(sys.Findings) - 1; last >= 0 && sys.Findings[last].Text == "No pending updates." {
				// The check at the end says the same in these words.
				sys.Findings[last].Text = "There were no updates to install."
			}
		}
		if len(targets) == 0 {
			w.flow.Patched = true
			return s.saveFlow(ctx, w)
		}
		giveUp := func(why string) error {
			for _, i := range planned {
				w.report.Systems[i].add(Attention, Patching, "Its updates weren't installed. %s", why)
			}
			w.flow.Patched = true
			return s.saveFlow(ctx, w)
		}
		for patchRun == 0 {
			progress, report, err := w.encode()
			if err != nil {
				return err
			}
			started, err := s.patcher.StartPatchRunWith(ctx, w.who, targets, func(tx *sql.Tx, id int64) error {
				// The link is saved with the patch run, so that a restart
				// can never start a second one for the same run.
				result, err := tx.ExecContext(ctx, `UPDATE schedule_runs SET patch_run_id = ?, progress = ?, report = ?, detail = ?
					WHERE id = ? AND state = 'running' AND patch_run_id = 0`, id, progress, report, w.detail, w.run.ID)
				if err != nil {
					return err
				}
				if n, _ := result.RowsAffected(); n != 1 {
					return errStop
				}
				return nil
			})
			switch {
			case err == nil:
				patchRun = started.ID
			case errors.Is(err, errStop):
				return errStop
			case errors.Is(err, hosts.ErrPatchRunning):
				// Another patch run is under way. It gets time to end.
				if s.now().Sub(time.Unix(w.flow.PatchFrom, 0)) > patchWait {
					return giveUp(fmt.Sprintf("Another patch run was still in progress after %d hours.", int(patchWait.Hours())))
				}
				if why, err := s.halted(ctx, w); err != nil {
					return err
				} else if why != "" {
					w.flow.Halted = why
					return s.saveFlow(ctx, w)
				}
				if !s.pause(ctx) {
					return errStop
				}
			case hosts.ForPerson(err) || errors.Is(err, hosts.ErrNotFound):
				return giveUp(err.Error())
			default:
				return err
			}
		}
	}

	stopped := ""
	for {
		current, err := s.patcher.PatchRunByID(ctx, patchRun)
		if errors.Is(err, hosts.ErrNotFound) {
			w.flow.Failed = "This run's patch run no longer exists."
			break
		}
		if err != nil {
			return err
		}
		if current.State != "running" && current.State != "stopping" {
			// A server keeps its line in the report if it was renamed meanwhile.
			for i, step := range current.Steps {
				if at := slices.IndexFunc(w.flow.Servers, func(server flowServer) bool { return server.HostID == step.HostID }); at >= 0 {
					current.Steps[i].HostName = w.report.Systems[at].Name
				}
			}
			done, _, restart := patchFindings(&w.report, current)
			w.flow.Installed, w.flow.Reboots = done, restart
			switch {
			case current.State == "failed":
				w.flow.Failed = current.Detail
			case stopped != "":
				w.flow.Halted = stopped
			}
			break
		}
		if current.State == "running" && stopped == "" {
			why, err := s.halted(ctx, w)
			if err != nil {
				return err
			}
			if why != "" {
				// The server that is being patched finishes. No further one is begun.
				if err := s.patcher.StopPatchRun(ctx, patchRun, w.who); err != nil && !errors.Is(err, hosts.ErrPatchEnded) {
					return err
				}
				stopped = why
				s.audit(ctx, w.who, "scheduled workflow", w.sch.Name, "stopping: "+why)
			}
		}
		if !s.pause(ctx) {
			return errStop
		}
	}
	w.flow.Patched = true
	return s.saveFlow(ctx, w)
}

// flowCheck looks at every server of the run, also the ones that left the
// chain. It changes nothing.
func (s *Service) flowCheck(ctx context.Context, w *flowRun) error {
	w.detail = w.stepText(StepCheck, "checking the servers")
	if err := s.saveFlow(ctx, w); err != nil {
		return err
	}
	limited, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	list, err := s.hosts.List(limited)
	if err != nil {
		return err
	}
	for i, server := range w.flow.Servers {
		sys := &w.report.Systems[i]
		if limited.Err() != nil {
			break
		}
		if server.Gone {
			continue
		}
		at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == server.HostID })
		if at < 0 {
			sys.add(Attention, Health, "It couldn't be checked, because this server was removed from IBRAMENU.")
			continue
		}
		sys.Findings = append(sys.Findings, s.checkHost(limited, w.sch, list[at]).Findings...)
	}
	if ctx.Err() != nil {
		// IBRAMENU is stopping. The check starts again, and nothing of it is saved.
		return errStop
	}
	if limited.Err() != nil {
		w.flow.Failed = strings.TrimSpace(w.flow.Failed + fmt.Sprintf(" The check timed out after %d minutes, before every server was checked.", int(checkTime.Minutes())))
	}
	return nil
}

// summary says in a few words how a run went.
func (w *flowRun) summary() (state, detail string) {
	var parts []string
	if w.sch.has(StepSnapshot) {
		taken, backups := 0, 0
		for _, server := range w.flow.Servers {
			if server.BackedUp {
				backups++
			} else if server.Taken {
				taken++
			}
		}
		switch {
		case taken > 0:
			parts = append(parts, count(taken, "snapshot", "snapshots")+" taken.")
		case backups == 0 && w.sch.Protect == ProtectBackup:
			parts = append(parts, "No backup was made.")
		case backups == 0 && w.sch.Protect == ProtectEither:
			parts = append(parts, "No snapshot or backup was made.")
		case backups == 0:
			parts = append(parts, "No snapshot was taken.")
		}
		if backups > 0 {
			parts = append(parts, count(backups, "backup", "backups")+" made.")
		}
	}
	if w.sch.has(StepPatch) && (w.flow.Patched || w.flow.Installed > 0) {
		if w.flow.Installed == 0 {
			parts = append(parts, "No updates were installed.")
		} else {
			parts = append(parts, "Updates installed on "+count(w.flow.Installed, "server", "servers")+".")
		}
		if w.flow.Reboots > 0 {
			parts = append(parts, count(w.flow.Reboots, "server needs", "servers need")+" a reboot.")
		}
	}
	if w.sch.has(StepApps) && (w.flow.Apps || w.flow.AppsUpdated > 0) {
		if w.flow.AppsUpdated == 0 {
			parts = append(parts, "No apps were updated.")
		} else {
			parts = append(parts, count(w.flow.AppsUpdated, "app", "apps")+" updated.")
		}
	}
	if len(w.flow.Servers) == 0 {
		parts = []string{"There was nothing to do: none of its servers are connected to IBRAMENU."}
	}
	state = "ok"
	switch n := w.report.attention(); {
	case n == 1:
		state = "attention"
		parts = append(parts, "1 thing needs attention.")
	case n > 1:
		state = "attention"
		parts = append(parts, fmt.Sprintf("%d things need attention.", n))
	}
	if w.flow.Halted != "" {
		state = "attention"
		parts = append(parts, "It stopped early, because "+w.flow.Halted+".")
	}
	if w.flow.Failed != "" {
		state = "failed"
		parts = append([]string{w.flow.Failed}, parts...)
	}
	return state, strings.Join(parts, " ")
}
