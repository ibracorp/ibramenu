package hosts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
	"github.com/ibracorp/ibramenu/platform/internal/guard"
)

// How a server gets a newer agent.
const (
	// AgentByButton: IBRAMENU can ask the agent to update itself.
	AgentByButton = "button"
	// AgentNeedsManage: the server's own limit for its system is below
	// "manage", so IBRAMENU may not ask.
	AgentNeedsManage = "policy"
	// AgentByHand: the agent was built from the code and not released, so
	// it takes no release: it counts as newer than every preview of its
	// number. A person replaces it once on the server.
	AgentByHand = "by-hand"
	// AgentOffline is only used in a run: the server can't be asked now.
	AgentOffline = "offline"
)

// AgentUpdate says that a newer signed agent is at hand for a server.
type AgentUpdate struct {
	// Version is the release that IBRAMENU hands out.
	Version string `json:"version"`
	// Way is "button", "policy" or "by-hand".
	Way string `json:"way"`
}

// agentTrial is how long a new agent gets to connect before the old one
// takes over again (cmd/ibramenu-agent), and a margin for the old one to
// report it.
const agentTrial = 3*time.Minute + 90*time.Second

// These errors are written for the person.
var (
	ErrAgentRunning = errors.New("Agents are already being updated. Wait for that to finish, or stop it.")
	ErrAgentNone    = errors.New("No agent can be updated from here right now.")
	ErrAgentEnded   = errors.New("That agent update has already ended.")
	ErrAgentPatch   = errors.New("A patch run is in progress. Update the agents when it has finished.")
	ErrPatchAgents  = errors.New("Agents are being updated. Start the patch run when that has finished.")
)

// AgentRun updates the agents of several servers, one after the other, and
// stops at the first that fails. It lives in memory only: if IBRAMENU
// restarts, the update that is under way on one server still ends by itself,
// and the servers after it are simply not started.
type AgentRun struct {
	User string `json:"user"`
	// State is "running", "stopping", "ok", "failed" or "stopped".
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// Unix times.
	StartedAt  int64       `json:"startedAt"`
	FinishedAt int64       `json:"finishedAt,omitempty"`
	Steps      []AgentStep `json:"steps"`
	// Skipped are the servers with an older agent that this run leaves alone.
	Skipped []AgentSkip `json:"skipped"`
}

// AgentStep is one server in an AgentRun.
type AgentStep struct {
	HostID   int64  `json:"hostId"`
	HostName string `json:"hostName"`
	From     string `json:"from"`
	To       string `json:"to"`
	// State is "waiting", "updating", "ok", "failed" or "skipped". "skipped"
	// means that the run ended before this server's turn.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`

	job int64
	// noteBefore is what the agent said about an earlier update that was
	// undone, so that only a new note counts as this update's failure.
	noteBefore string
}

// AgentSkip is a server that a run leaves alone, and why.
type AgentSkip struct {
	HostID   int64  `json:"hostId"`
	HostName string `json:"hostName"`
	// Reason is "offline", "policy" or "by-hand".
	Reason string `json:"reason"`
}

// codeBuild reports whether a version is one that was built from the code:
// it has an ending that is not a preview's, such as "-dev".
func codeBuild(version string) bool {
	_, suffix, found := strings.Cut(version, "-")
	return found && !strings.HasPrefix(suffix, "preview.")
}

// agentUpdate works out whether a release is newer than a server's agent.
func agentUpdate(host Host, releases map[string]string) *AgentUpdate {
	if host.AgentVersion == "" || len(releases) == 0 {
		return nil
	}
	var version string
	if host.Facts != nil {
		version = releases[host.Facts.Arch]
	} else {
		// A server that keeps its system to itself does not say what kind
		// of processor it has. Every kind normally has the same release.
		for _, other := range releases {
			if version != "" && other != version {
				return nil
			}
			version = other
		}
	}
	if version == "" || version == host.AgentVersion {
		return nil
	}
	newer, err := release.Newer(version, host.AgentVersion)
	if err != nil {
		return nil
	}
	if !newer {
		// "3.0.0-dev" stands after "3.0.0-preview.2" and equal to "3.0.0",
		// so such an agent refuses both.
		core, _, _ := strings.Cut(host.AgentVersion, "-")
		target, _, _ := strings.Cut(version, "-")
		if ahead, err := release.Newer(core, target); !codeBuild(host.AgentVersion) || err != nil || ahead {
			return nil
		}
		return &AgentUpdate{Version: version, Way: AgentByHand}
	}
	if host.Limits == nil || host.Limits.System != "manage" {
		return &AgentUpdate{Version: version, Way: AgentNeedsManage}
	}
	return &AgentUpdate{Version: version, Way: AgentByButton}
}

// AgentRun returns the newest update of several agents since IBRAMENU
// started, if there was one.
func (s *Service) AgentRun() *AgentRun {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	return s.copyAgentRun()
}

func (s *Service) copyAgentRun() *AgentRun {
	if s.agentRun == nil {
		return nil
	}
	run := *s.agentRun
	run.Steps = append([]AgentStep{}, run.Steps...)
	run.Skipped = append([]AgentSkip{}, run.Skipped...)
	return &run
}

func agentRunActive(run *AgentRun) bool {
	return run != nil && (run.State == "running" || run.State == "stopping")
}

// StartAgentRun updates every agent that can be updated from here, one
// server at a time. The others are listed as skipped.
func (s *Service) StartAgentRun(ctx context.Context, user string) (AgentRun, error) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if agentRunActive(s.agentRun) {
		return AgentRun{}, ErrAgentRunning
	}
	var patching int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM linux_patch_runs WHERE state IN ('running', 'stopping')").Scan(&patching); err != nil {
		return AgentRun{}, err
	}
	if patching > 0 {
		return AgentRun{}, ErrAgentPatch
	}
	list, err := s.List(ctx)
	if err != nil {
		return AgentRun{}, err
	}
	run := AgentRun{User: user, State: "running", StartedAt: s.now().Unix(), Steps: []AgentStep{}, Skipped: []AgentSkip{}}
	var names []string
	for _, host := range list {
		update := host.AgentUpdate
		switch {
		case update == nil:
		case update.Way == AgentByHand || update.Way == AgentNeedsManage:
			run.Skipped = append(run.Skipped, AgentSkip{HostID: host.ID, HostName: host.Name, Reason: update.Way})
		case !host.Connected:
			run.Skipped = append(run.Skipped, AgentSkip{HostID: host.ID, HostName: host.Name, Reason: AgentOffline})
		default:
			run.Steps = append(run.Steps, AgentStep{HostID: host.ID, HostName: host.Name, From: host.AgentVersion, To: update.Version, State: "waiting"})
			names = append(names, host.Name)
		}
	}
	if len(run.Steps) == 0 {
		return AgentRun{}, ErrAgentNone
	}
	s.agentRun = &run
	s.audit(ctx, user, "update all agents", strings.Join(names, ", "), "asked")
	return *s.copyAgentRun(), nil
}

// StopAgentRun ends the run after the server whose agent is being updated
// now. That update itself is not interrupted.
func (s *Service) StopAgentRun(ctx context.Context, user string) error {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if s.agentRun == nil || s.agentRun.State != "running" {
		return ErrAgentEnded
	}
	s.agentRun.State = "stopping"
	s.audit(ctx, user, "stop updating agents", "", "asked")
	return nil
}

// endAgentRun closes the run. The servers whose turn never came are marked.
func (s *Service) endAgentRun(ctx context.Context, state, detail string) {
	run := s.agentRun
	var left []string
	for i := range run.Steps {
		if run.Steps[i].State == "waiting" {
			run.Steps[i].State = "skipped"
			left = append(left, run.Steps[i].HostName)
		}
	}
	if len(left) > 0 && state != "ok" {
		detail = strings.TrimSpace(detail + " Not started: " + strings.Join(left, ", ") + ".")
	}
	run.State, run.Detail, run.FinishedAt = state, detail, s.now().Unix()
	result := state
	if detail != "" {
		result += ": " + detail
	}
	s.audit(ctx, run.User, "update all agents", "", result)
}

// watchAgentRun moves the run one step along and ends it if that keeps
// crashing, because no other update of all agents and no patch run can
// start while it is under way. Watch calls it every few seconds.
func (s *Service) watchAgentRun(ctx context.Context) {
	if !s.agentStrikes.Try("the update of all agents", 0, func() { s.advanceAgentRun(ctx) }) {
		return
	}
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if !agentRunActive(s.agentRun) {
		return
	}
	for i := range s.agentRun.Steps {
		if step := &s.agentRun.Steps[i]; step.State == "updating" {
			step.State, step.Detail = "failed", "IBRAMENU stopped following this server. Its tile shows which agent it has now."
		}
	}
	s.endAgentRun(ctx, "failed", guard.GaveUp)
}

// advanceAgentRun moves the run one step along, if it can.
func (s *Service) advanceAgentRun(ctx context.Context) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	run := s.agentRun
	if !agentRunActive(run) {
		return
	}
	var step *AgentStep
	for i := range run.Steps {
		if run.Steps[i].State == "waiting" || run.Steps[i].State == "updating" {
			step = &run.Steps[i]
			break
		}
	}
	if step == nil {
		s.endAgentRun(ctx, "ok", "")
		return
	}
	if run.State == "stopping" && step.State == "waiting" {
		s.endAgentRun(ctx, "stopped", "")
		return
	}
	fail := func(detail string) {
		step.State, step.Detail = "failed", detail
		s.endAgentRun(ctx, "failed", fmt.Sprintf("Stopped at %s.", step.HostName))
	}
	list, err := s.List(ctx)
	if err != nil {
		slog.Error("the Linux servers could not be read for the agent updates", "error", err)
		return
	}
	var host *Host
	for i := range list {
		if list[i].ID == step.HostID {
			host = &list[i]
		}
	}
	if host == nil {
		fail(ErrNotFound.Error())
		return
	}
	if s.reconnecting(ctx, step.HostID) {
		return // IBRAMENU has just started, and the server has not found it again yet
	}
	arrived := host.Connected && host.AgentVersion == step.To

	if step.State == "waiting" {
		if arrived {
			step.State = "ok"
			return
		}
		job, err := s.UpdateAgent(ctx, step.HostID, run.User)
		if err != nil {
			fail(personText(err))
			return
		}
		step.State, step.job, step.noteBefore = "updating", job.ID, host.AgentNote
		return
	}

	job, err := s.Job(ctx, step.job)
	if err != nil {
		slog.Error("an agent update could not be read", "job", step.job, "error", err)
		return
	}
	switch {
	case job.State == "queued" || job.State == "running":
	case job.State != "ok":
		fail(job.Detail)
	case arrived:
		step.State = "ok"
	case host.AgentNote != "" && host.AgentNote != step.noteBefore:
		// The old agent is back and says why.
		fail(host.AgentNote)
	case s.now().Sub(time.Unix(job.FinishedAt, 0)) > s.agentTrial:
		fail(fmt.Sprintf("The server didn't come back with agent %s in time. Check that the service ibramenu-agent is running on it.", step.To))
	}
}

// agentRefusal puts an agent's reason for not updating itself into words
// that say what to do.
func agentRefusal(action string, result ops.Result) (string, bool) {
	if action != UpdateAgent || result.Code != ops.CodeRefused {
		return "", false
	}
	if strings.Contains(result.Error, "built without a release key") || strings.Contains(result.Error, "is not newer than") && codeBuild(textBetween(result.Error, "is not newer than ", ",")) {
		return "This agent is from a code build, so it can't update itself. Replace it once by hand: see \"Update the agent\" in the guide.", true
	}
	return "", false
}

// textBetween is the part of text after from and before to.
func textBetween(text, from, to string) string {
	_, rest, _ := strings.Cut(text, from)
	part, _, _ := strings.Cut(rest, to)
	return part
}
