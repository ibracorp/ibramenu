package hosts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const (
	// A change that the agent has not fetched after this long is called off,
	// so that it does not happen hours later when nobody expects it.
	fetchWait = 2 * time.Minute
	// A change that the agent has not answered after this long is given up.
	// It is longer than the agent allows itself for installing updates.
	answerWait = 70 * time.Minute

	maxOutput = 100 << 10 // bytes of program output that are kept for a job

	// maxRequest is the longest request that is sent to an agent, in bytes.
	// An agent reads 64 KiB and drops a request that is longer, without an
	// answer: the change would count as running, with nothing happening on
	// the server, until it is given up. So a longer one is never saved.
	// The rest is room for what is sent around the request.
	maxRequest = 60 << 10
)

// Actions that change a Linux server.
const (
	InstallUpdates = "install-updates"
	RefreshLists   = "refresh-lists"
	FinishInstall  = "finish-install"
	RestartService = "restart-service"
	UpdateAgent    = "update-agent"
	Reboot         = "reboot"
	ShutDown       = "shutdown"
)

// These errors are written for the person.
var (
	ErrBusy     = errors.New("Another change is in progress on this server. Wait for it to finish.")
	ErrPackages = errors.New("Choose at least one update, with the versions exactly as listed.")
	// ErrTooLong is for a request that an agent would not read to its end.
	ErrTooLong     = errors.New("This is too much to send to the server in one go. Choose less and try again.")
	ErrTooManyPkgs = errors.New("That's too many updates to install in one go. Install about 500 at a time from the server's tile: untick the rest, then come back for them.")
	errPower       = Refused{"Choose reboot or shutdown."}
)

// AgentProgram is where the installer puts the agent on a server.
const AgentProgram = "/usr/local/lib/ibramenu-agent/ibramenu-agent"

// AllowCommand is the command that sets one of a server's limits. It is run
// on that server as root: nothing that IBRAMENU sends can change a limit.
func AllowCommand(area ops.Area, level ops.Level) string {
	return fmt.Sprintf("%s allow %s=%s", AgentProgram, area, level)
}

// NotAllowed says that a server's own limit forbids a change.
type NotAllowed struct{ Area ops.Area }

func (e NotAllowed) Error() string {
	return fmt.Sprintf("Changes to %s are turned off for this server. To allow them, run this on that server, as root: %s",
		e.Area, AllowCommand(e.Area, ops.Manage))
}

// Job is one change that IBRAMENU asked a Linux server for.
type Job struct {
	ID       int64  `json:"id"`
	HostID   int64  `json:"hostId"`
	HostName string `json:"hostName"`
	User     string `json:"user"`
	Action   string `json:"action"`
	Subject  string `json:"subject,omitempty"`
	// State is "queued", "running", "ok", "failed" or "unknown". "unknown"
	// means that IBRAMENU could not find out how it ended.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// Output is what the programs on the server printed.
	Output         string `json:"output,omitempty"`
	RebootRequired bool   `json:"rebootRequired,omitempty"`
	// Unix times.
	StartedAt  int64 `json:"startedAt"`
	FinishedAt int64 `json:"finishedAt,omitempty"`
}

// target names a job in the audit log.
func (j Job) target() string {
	if j.Subject == "" {
		return j.HostName
	}
	return j.HostName + ": " + j.Subject
}

var actionWords = map[string]string{
	InstallUpdates: "install updates",
	RefreshLists:   "fetch package lists",
	FinishInstall:  "finish interrupted install",
	RestartService: "restart service",
	UpdateAgent:    "update agent",
	Reboot:         "reboot Linux server",
	ShutDown:       "shut down Linux server",
}

func (s *Service) audit(ctx context.Context, user, action, target, result string) {
	slog.Info("audit", "user", user, "action", action, "target", target, "result", result)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.Record(ctx, s.db, user, action, target, result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
}

// start saves a change and offers it to the server's agent. Only one change
// is under way on a server at a time.
func (s *Service) start(ctx context.Context, id int64, user, action, subject string, req ops.Request) (Job, error) {
	return s.startWith(ctx, id, user, action, subject, req, nil)
}

// startWith is start, and saves what belongs to the new job together with it.
func (s *Service) startWith(ctx context.Context, id int64, user, action, subject string, req ops.Request, also func(tx *sql.Tx, job int64) error) (Job, error) {
	spec := ops.Catalogue[req.Op]
	raw, err := json.Marshal(req)
	if err != nil {
		return Job{}, err
	}
	if len(raw) > maxRequest {
		if req.Op == ops.UpdatesInstall {
			return Job{}, ErrTooManyPkgs
		}
		return Job{}, ErrTooLong
	}
	now := s.now()
	job := Job{HostID: id, User: user, Action: action, Subject: subject, State: "queued", StartedAt: now.Unix()}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()
	var lastSeen, clashAt int64
	var limits string
	err = tx.QueryRowContext(ctx, "SELECT name, last_seen, limits, clash_at FROM linux_hosts WHERE id = ?", id).Scan(&job.HostName, &lastSeen, &limits, &clashAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	// Say no early where the server would. The agent decides in the end.
	var allowed ops.Limits
	json.Unmarshal([]byte(limits), &allowed)
	level := map[ops.Area]string{ops.System: allowed.System, ops.Services: allowed.Services, ops.Docker: allowed.Docker}[spec.Area]
	if parsed, _ := ops.ParseLevel(level); parsed < spec.Min {
		tx.Rollback()
		s.audit(ctx, user, actionWords[action], job.target(), "refused: the server does not allow it")
		return Job{}, NotAllowed{spec.Area}
	}
	if now.Sub(time.Unix(lastSeen, 0)) >= s.away() {
		return Job{}, ErrNotConnected
	}
	if clashes(clashAt, now) {
		tx.Rollback()
		s.audit(ctx, user, actionWords[action], job.target(), "refused: two machines are using this server's key")
		return Job{}, ErrTwoMachines
	}
	var busy int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM linux_jobs WHERE host_id = ? AND state IN ('queued', 'running')", id).Scan(&busy); err != nil {
		return Job{}, err
	}
	if busy > 0 {
		return Job{}, ErrBusy
	}
	result, err := tx.ExecContext(ctx,
		"INSERT INTO linux_jobs (host_id, host_name, user, action, subject, request, token, state, started_at) VALUES (?, ?, ?, ?, ?, ?, ?, 'queued', ?)",
		id, job.HostName, user, action, subject, s.sealRequest(req.Op, raw), rand.Text(), job.StartedAt)
	if err != nil {
		return Job{}, err
	}
	if job.ID, err = result.LastInsertId(); err != nil {
		return Job{}, err
	}
	if also != nil {
		if err := also(tx, job.ID); err != nil {
			return Job{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Job{}, err
	}
	s.audit(ctx, user, actionWords[action], job.target(), "asked")
	s.wakeAgent(id)
	return job, nil
}

// Installing returns the servers on which updates are being installed
// right now, or are about to be.
func (s *Service) Installing(ctx context.Context) ([]Host, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT host_id FROM linux_jobs WHERE action = ? AND state IN ('queued', 'running')", InstallUpdates)
	if err != nil {
		return nil, err
	}
	busy := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		busy[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(busy) == 0 {
		return nil, err
	}
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(host Host) bool { return !busy[host.ID] }), nil
}

// wakeAgent ends the waiting call of a server's agent, so that it fetches
// its work at once.
func (s *Service) wakeAgent(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if wake, ok := s.wake[id]; ok {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// nextJob hands the oldest waiting change of a server to its agent, once.
func (s *Service) nextJob(ctx context.Context, id int64) (*request, error) {
	var jobID int64
	var token, raw string
	// From now on it counts as running. If the answer never comes, it is
	// not sent again: doing a change twice is worse than asking a person.
	err := s.db.QueryRowContext(ctx, `UPDATE linux_jobs SET state = 'running'
		WHERE id = (SELECT id FROM linux_jobs WHERE host_id = ? AND state = 'queued' AND started_at > ? ORDER BY id LIMIT 1)
		RETURNING id, token, request`, id, s.now().Add(-fetchWait).Unix()).Scan(&jobID, &token, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var req ops.Request
	raw, err = s.openRequest(raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &req)
	}
	// It is handed out once, so it need not be kept. It may hold a
	// password that the person typed for an app.
	if _, err := s.db.ExecContext(ctx, "UPDATE linux_jobs SET request = '' WHERE id = ? AND request LIKE 'sealed:%'", jobID); err != nil {
		slog.Error("a handed-out request could not be removed", "job", jobID, "error", err)
	}
	if err != nil {
		s.finish(ctx, jobID, "failed", "Couldn't read the saved request.", ops.Outcome{})
		return nil, nil
	}
	return &request{id: token, host: id, req: req}, nil
}

// jobResult takes an agent's answer to a change. It reports whether the
// answer belonged to one.
func (s *Service) jobResult(ctx context.Context, host int64, token string, result ops.Result) (bool, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, "SELECT id FROM linux_jobs WHERE token = ? AND host_id = ? AND state = 'running'", token, host).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var outcome ops.Outcome
	json.Unmarshal(result.Data, &outcome) // also sent with some failures
	state, detail := "ok", ""
	if !result.OK {
		state, detail = "failed", cleanLine(result.Error, 600)
		switch {
		case result.Code == ops.CodeRefused && strings.Contains(result.Error, "not on the list of operations"):
			detail = "The agent on this server is older than this IBRAMENU and can't do this yet. Update the agent first."
		case result.Code == ops.CodeRefused:
			detail = "The server refused: " + detail
		}
	}
	s.finishAs(ctx, id, state, detail, outcome, result)
	// The change may show in the facts, such as a restart that is now needed.
	if _, err := s.db.ExecContext(ctx, "UPDATE linux_hosts SET facts_at = 0 WHERE id = ?", host); err != nil {
		slog.Error("a Linux server could not be updated", "error", err)
	}
	return true, nil
}

// cleanOutput keeps line breaks and tabs, and drops what a terminal would act on.
func cleanOutput(text string, max int) string {
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= ' ' && r != 0x7f && (r < 0x80 || r > 0x9f) {
			return r
		}
		return -1
	}, strings.ToValidUTF8(text, "\uFFFD"))
	if len(text) > max {
		text = strings.ToValidUTF8(text[len(text)-max:], "")
	}
	return text
}

// finishAs is finish for an agent's own answer: a refusal that the person
// can do something about is put into words that say what.
func (s *Service) finishAs(ctx context.Context, id int64, state, detail string, outcome ops.Outcome, result ops.Result) {
	var action string
	if !result.OK && s.db.QueryRowContext(ctx, "SELECT action FROM linux_jobs WHERE id = ?", id).Scan(&action) == nil {
		if text, ok := agentRefusal(action, result); ok {
			detail = text
		}
	}
	s.finish(ctx, id, state, detail, outcome)
}

// finish records how a change ended, once.
func (s *Service) finish(ctx context.Context, id int64, state, detail string, outcome ops.Outcome) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var job Job
	err := s.db.QueryRowContext(ctx, `UPDATE linux_jobs SET state = ?, detail = ?, output = ?, reboot_required = ?, finished_at = ?,
		request = CASE WHEN request LIKE 'sealed:%' THEN '' ELSE request END
		WHERE id = ? AND state IN ('queued', 'running') RETURNING host_name, user, action, subject`,
		state, detail, cleanOutput(outcome.Output, maxOutput), outcome.RebootRequired, s.now().Unix(), id).
		Scan(&job.HostName, &job.User, &job.Action, &job.Subject)
	if errors.Is(err, sql.ErrNoRows) {
		return // already finished
	}
	if err != nil {
		slog.Error("a job on a Linux server could not be finished", "job", id, "error", err)
		return
	}
	result := state
	if detail != "" {
		result += ": " + detail
	}
	s.audit(ctx, job.User, actionWords[job.Action], job.target(), result)
}

// Sweep gives up the changes that an agent never fetched or never answered.
func (s *Service) Sweep(ctx context.Context) {
	now := s.now()
	for _, old := range []struct {
		from          string
		before        time.Time
		state, detail string
	}{
		{"queued", now.Add(-fetchWait), "failed", "The server's agent didn't pick this up in time, so it wasn't done."},
		{"running", now.Add(-answerWait), "unknown", "The server's agent never reported how this went. Check on the server whether it was done."},
	} {
		// An agent keeps its answer while IBRAMENU is off and delivers it
		// when it finds IBRAMENU again. Giving up before that would throw
		// the answer away.
		if old.from == "running" && s.startingUp() {
			continue
		}
		rows, err := s.db.QueryContext(ctx, "SELECT id FROM linux_jobs WHERE state = ? AND started_at <= ?", old.from, old.before.Unix())
		if err != nil {
			slog.Error("the jobs on Linux servers could not be checked", "error", err)
			return
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			s.finish(ctx, id, old.state, old.detail, ops.Outcome{})
		}
	}
}

// Watch runs Sweep now and then and moves a patch run and the app sets
// along, until ctx ends.
func (s *Service) Watch(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for tick := 0; ; tick++ {
		// Each part is guarded by itself, so that a crash in one, say in a
		// patch run, does not hold up single changes or app installs.
		if tick%10 == 0 {
			guard.Try("ending changes that were never answered", func() { s.Sweep(ctx) })
		}
		guard.Try("following the patch run", func() { s.Advance(ctx) })
		guard.Try("following the update of all agents", func() { s.watchAgentRun(ctx) })
		guard.Try("following the installs of several apps", func() { s.AdvanceAppSets(ctx) })
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Jobs returns the latest changes that were asked of one server, newest first.
func (s *Service) Jobs(ctx context.Context, id int64) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, host_id, host_name, user, action, subject, state, detail, output, reboot_required, started_at, finished_at
		FROM linux_jobs WHERE host_id = ? ORDER BY id DESC LIMIT 20`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.HostID, &j.HostName, &j.User, &j.Action, &j.Subject, &j.State, &j.Detail, &j.Output,
			&j.RebootRequired, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// Job returns one change that was asked of a server, without what the
// programs printed.
func (s *Service) Job(ctx context.Context, id int64) (Job, error) {
	var j Job
	err := s.db.QueryRowContext(ctx, `SELECT id, host_id, host_name, user, action, subject, state, detail, reboot_required, started_at, finished_at
		FROM linux_jobs WHERE id = ?`, id).Scan(&j.ID, &j.HostID, &j.HostName, &j.User, &j.Action, &j.Subject, &j.State, &j.Detail,
		&j.RebootRequired, &j.StartedAt, &j.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return j, err
}

// Updates asks a server which package updates are waiting.
func (s *Service) Updates(ctx context.Context, id int64) (ops.UpdateList, error) {
	var answer ops.UpdateList
	if err := s.askFor(ctx, id, ops.UpdatesList, nil, &answer); err != nil {
		return ops.UpdateList{}, err
	}
	list := ops.UpdateList{Updates: []ops.Update{}, RebootRequired: answer.RebootRequired, ListsAt: answer.ListsAt, Busy: answer.Busy, Interrupted: answer.Interrupted}
	for _, update := range answer.Updates {
		// Only what could be sent back for installing is listed.
		check := ops.InstallRequest{Packages: []ops.Package{{Name: update.Name, Version: update.New}}}
		if check.Validate() != nil || len(list.Updates) == ops.MaxPackages {
			continue
		}
		update.Current = cut(cleanName(update.Current), 100)
		if update.Current == "unnamed" {
			update.Current = ""
		}
		list.Updates = append(list.Updates, update)
	}
	return list, nil
}

// FetchLists asks a server to fetch its package lists again.
func (s *Service) FetchLists(ctx context.Context, id int64, user string) (Job, error) {
	return s.start(ctx, id, user, RefreshLists, "", ops.Request{Op: ops.UpdatesRefresh})
}

// FinishInstall asks a server to finish a package install that was stopped
// halfway, which blocks every other install until it is done.
func (s *Service) FinishInstall(ctx context.Context, id int64, user string) (Job, error) {
	return s.start(ctx, id, user, FinishInstall, "", ops.Request{Op: ops.UpdatesRepair})
}

// InstallUpdates asks a server to install exactly these versions, which a
// person approved. The agent installs nothing if one is no longer on offer.
func (s *Service) InstallUpdates(ctx context.Context, id int64, user string, packages []ops.Package) (Job, error) {
	request := ops.InstallRequest{Packages: packages}
	if request.Validate() != nil {
		return Job{}, ErrPackages
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	subject := fmt.Sprintf("%d packages", len(packages))
	if len(packages) == 1 {
		subject = packages[0].Name + " " + packages[0].Version
	}
	return s.start(ctx, id, user, InstallUpdates, subject, ops.Request{Op: ops.UpdatesInstall, Params: raw})
}

// RestartService asks a server to restart one of its services.
func (s *Service) RestartService(ctx context.Context, id int64, user, unit string) (Job, error) {
	request := ops.RestartRequest{Unit: unit}
	if request.Validate() != nil {
		return Job{}, ErrUnit
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	return s.start(ctx, id, user, RestartService, unit, ops.Request{Op: ops.ServiceRestart, Params: raw})
}

// Power asks a server to reboot or to shut down, through its agent. The
// agent answers first and the server goes down a few seconds later, so the
// job says that it was asked, not that the server is back.
func (s *Service) Power(ctx context.Context, id int64, user, action string) (Job, error) {
	request := ops.PowerRequest{Action: action}
	if request.Validate() != nil {
		return Job{}, errPower
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	return s.start(ctx, id, user, map[string]string{ops.PowerReboot: Reboot, ops.PowerShutdown: ShutDown}[action], "", ops.Request{Op: ops.SystemPower, Params: raw})
}

// UpdateAgent asks a server's agent to replace itself with the release that
// IBRAMENU hands out. The agent takes it only if the project signed it and
// it is newer, and goes back if the new version cannot reach IBRAMENU.
func (s *Service) UpdateAgent(ctx context.Context, id int64, user string) (Job, error) {
	return s.start(ctx, id, user, UpdateAgent, "", ops.Request{Op: ops.AgentUpdate})
}
