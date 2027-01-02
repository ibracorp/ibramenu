// Package provision creates new virtual machines and containers, step by
// step. Every step is saved before it is taken, so that a run can be picked
// up after a restart, and so that a failure shows exactly how far it got.
package provision

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// Problem is why something cannot be done with a run, in words for the person.
type Problem string

func (e Problem) Error() string { return string(e) }

const (
	ErrNotFound    = Problem("That run no longer exists.")
	ErrBusy        = Problem("Another run is already working on a guest with this ID on this server. Wait for it to finish.")
	ErrNotFailed   = Problem("This is only possible for a run that has stopped and is waiting for you.")
	ErrConfirm     = Problem("To confirm, type the new guest's name exactly as shown.")
	ErrNotUnderWay = Problem("This run isn't in progress any more, so there's nothing to stop.")
)

// ForPerson reports whether the text of an error is meant for the person.
func ForPerson(err error) bool { return errors.As(err, new(Problem)) }

// giveUpAfter is how long a run keeps asking Proxmox about one task.
const giveUpAfter = 24 * time.Hour

// Step is one thing that a run does.
type Step struct {
	// Name is "create", "clone", "configure", "resize", "keyctl", "start",
	// "address", "agent", "docker", "key", "apps" or "backup", and "stop" or
	// "delete" when the person has the new guest removed again.
	Name string `json:"name"`
	// State is "waiting", "running", "ok", "skipped", "failed", "unknown"
	// if IBRAMENU could not find out how it ended, "asking" if the person
	// has to do something first, "attention" for a step that worked and
	// found something the person should know, or "stopped" for the step at
	// which a person stopped the run.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// Unix times, 0 until then.
	StartedAt  int64 `json:"startedAt,omitempty"`
	FinishedAt int64 `json:"finishedAt,omitempty"`

	position int
	upid     string
}

// done reports whether a step needs nothing more.
func (s Step) done() bool { return s.State == "ok" || s.State == "skipped" || s.State == "attention" }

// removes reports whether a step belongs to removing the guest again.
func (s Step) removes() bool { return s.Name == "stop" || s.Name == "delete" }

// Run is one request to create a guest.
type Run struct {
	ID           int64 `json:"id"`
	ConnectionID int64 `json:"connectionId"`
	// Address is the server, which stays known when the connection is removed.
	Address string `json:"address"`
	User    string `json:"user"`
	// Kind is "vm" or "container".
	Kind    string `json:"kind"`
	Node    string `json:"node"`
	GuestID int    `json:"guestId"`
	Name    string `json:"name"`
	// State is "running", "failed", "paused", "ok", "kept", "removing" or
	// "removed". A failed run waits for the person: try the step again,
	// keep what there is, or remove what the run created. A paused run
	// waits for something only the person can do.
	State string `json:"state"`
	// Setup is what was asked for beyond creating the guest.
	Setup *Setup `json:"setup,omitempty"`
	// HostAddress is where the new server was found on the network.
	HostAddress string `json:"hostAddress,omitempty"`
	// ConsolePassword says that the new machine was given a password for
	// its console. The password itself is never shown again.
	ConsolePassword bool `json:"consolePassword,omitempty"`
	// AsksAddress says that the person may have to say where the new
	// server is, and can correct that.
	AsksAddress bool `json:"asksAddress,omitempty"`
	// HostID is the Linux server that the new guest became, once its agent
	// is installed. AppSet is how installing its apps went.
	HostID     int64         `json:"hostId,omitempty"`
	AppSet     *hosts.AppSet `json:"appSet,omitempty"`
	StartedAt  int64         `json:"startedAt"`
	FinishedAt int64         `json:"finishedAt,omitempty"`
	Steps      []Step        `json:"steps"`

	mark    string
	spec    proxmox.Spec
	key     []byte // the temporary private key, encrypted
	hostKey string
	hostID  int64
	appSet  int64
}

// Service keeps the runs and takes their steps.
type Service struct {
	db      *sql.DB
	proxmox *proxmox.Service
	now     func() time.Time
	// One step at a time, also when a person and the clock ask at once.
	mu sync.Mutex
	// How often the work on each run crashed in a row.
	strikes guard.Strikes

	// What setting up a new server needs. Without box it is turned off.
	box       *secrets.Box
	hosts     Hosts
	agentPort string
	shell     Shell
	// How long a new server may take to get an address and to answer.
	addressWait, shellWait, shellPause time.Duration
	// settleWait is how long a machine gets to take in a change that was
	// made in Proxmox before IBRAMENU signs in to it again.
	settleWait time.Duration
	// working holds the runs that are setting up their server right now.
	wmu     sync.Mutex
	working map[int64]*serverWork
	jobs    sync.WaitGroup
}

// NewService returns a Service that creates guests through proxmoxService.
func NewService(db *sql.DB, proxmoxService *proxmox.Service) *Service {
	return &Service{db: db, proxmox: proxmoxService, now: time.Now, shell: sshShell{}, working: map[int64]*serverWork{},
		addressWait: 3 * time.Minute, shellWait: 5 * time.Minute, shellPause: 5 * time.Second, settleWait: 5 * time.Second}
}

func stepsFor(spec proxmox.Spec, setup *Setup) []string {
	steps := []string{"create"}
	if spec.Kind == "vm" {
		steps = []string{"clone", "configure", "resize"}
	} else if setup != nil && setup.Docker {
		steps = append(steps, "keyctl")
	}
	steps = append(steps, "start")
	if setup != nil {
		steps = append(steps, "address", "agent")
		if setup.Docker {
			steps = append(steps, "docker")
		}
		steps = append(steps, "key")
		if len(setup.Apps) > 0 {
			steps = append(steps, "apps")
		}
	}
	return append(steps, "backup")
}

func auditName(kind string) string {
	if kind == "vm" {
		return "create virtual machine"
	}
	return "create container"
}

func (r Run) target() string {
	kind := "container"
	if r.Kind == "vm" {
		kind = "vm"
	}
	return fmt.Sprintf("%s %s %d (%s)", r.Address, kind, r.GuestID, r.Name)
}

func (s *Service) audit(ctx context.Context, user, action, target, result string) {
	slog.Info("audit", "user", user, "action", action, "target", target, "result", result)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.Record(ctx, s.db, user, action, target, result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
}

// Start checks what the person asked for and saves a run for it. The steps
// are then taken by Watch.
func (s *Service) Start(ctx context.Context, connectionID int64, spec proxmox.Spec, setup *Setup, user string) (Run, error) {
	address, err := s.proxmox.Address(ctx, connectionID)
	if err != nil {
		return Run{}, err
	}
	if err := s.proxmox.CreateReady(ctx, connectionID); err != nil {
		return Run{}, err
	}
	if err := s.proxmox.CheckSpec(ctx, connectionID, &spec); err != nil {
		return Run{}, err
	}
	// The console password is kept apart from the rest, encrypted.
	var password []byte
	if spec.Password != "" {
		if s.box == nil {
			return Run{}, errors.New("no key to keep a console password with")
		}
		password = s.box.Seal(spec.Password, passwordPurpose)
		spec.Password = ""
	}
	saved, err := json.Marshal(spec)
	if err != nil {
		return Run{}, err
	}
	run := Run{ConnectionID: connectionID, Address: address, User: user, Kind: spec.Kind, Node: spec.Node, GuestID: spec.ID,
		Name: spec.Name, State: "running", StartedAt: s.now().Unix(), Steps: []Step{}, mark: rand.Text(), spec: spec, ConsolePassword: spec.HasPassword}
	if setup != nil && setup.Level == "" {
		setup = nil
	}
	savedSetup := ""
	if setup != nil {
		if run.key, err = s.checkSetup(spec, setup, run.mark); err != nil {
			return Run{}, err
		}
		text, err := json.Marshal(setup)
		if err != nil {
			return Run{}, err
		}
		run.Setup, savedSetup = setup, string(text)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	var busy int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM create_runs WHERE connection_id = ? AND guest_id = ? AND state IN ('running', 'removing')",
		connectionID, spec.ID).Scan(&busy); err != nil {
		return Run{}, err
	}
	if busy > 0 {
		return Run{}, ErrBusy
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO create_runs (connection_id, address, user, kind, node, guest_id, name, mark, spec, setup, setup_key, console_password, state, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'running', ?)`,
		connectionID, address, user, run.Kind, run.Node, run.GuestID, run.Name, run.mark, string(saved), savedSetup, run.key, password, run.StartedAt)
	if err != nil {
		return Run{}, err
	}
	if run.ID, err = result.LastInsertId(); err != nil {
		return Run{}, err
	}
	for i, name := range stepsFor(spec, setup) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO create_steps (run_id, position, name, state) VALUES (?, ?, ?, 'waiting')", run.ID, i, name); err != nil {
			return Run{}, err
		}
		run.Steps = append(run.Steps, Step{Name: name, State: "waiting", position: i})
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	s.audit(ctx, user, auditName(run.Kind), run.target(), "requested")
	return run, nil
}

// Runs returns the latest runs, newest first.
func (s *Service) Runs(ctx context.Context) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM create_runs ORDER BY id DESC LIMIT 20")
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
	runs := []Run{}
	for _, id := range ids {
		run, err := s.run(ctx, id)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

func (s *Service) run(ctx context.Context, id int64) (Run, error) {
	run := Run{ID: id, Steps: []Step{}}
	var spec, setup string
	err := s.db.QueryRowContext(ctx, `SELECT connection_id, address, user, kind, node, guest_id, name, mark, spec, setup, setup_key, host_address, host_key,
		state, started_at, finished_at, host_id, app_set FROM create_runs WHERE id = ?`, id).Scan(&run.ConnectionID, &run.Address, &run.User, &run.Kind, &run.Node,
		&run.GuestID, &run.Name, &run.mark, &spec, &setup, &run.key, &run.HostAddress, &run.hostKey, &run.State, &run.StartedAt, &run.FinishedAt, &run.hostID, &run.appSet)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	} else if err != nil {
		return Run{}, err
	}
	if err := json.Unmarshal([]byte(spec), &run.spec); err != nil {
		return Run{}, err
	}
	if setup != "" {
		run.Setup = &Setup{}
		if err := json.Unmarshal([]byte(setup), run.Setup); err != nil {
			return Run{}, err
		}
	}
	run.HostID = run.hostID
	if run.appSet != 0 && s.hosts != nil {
		// A set whose record is gone is simply not shown.
		if set, err := s.hosts.AppSetByID(ctx, run.appSet); err == nil {
			run.AppSet = &set
		} else if !errors.Is(err, hosts.ErrNotFound) {
			return Run{}, err
		}
	}
	run.AsksAddress = run.asksAddress()
	run.ConsolePassword = run.spec.HasPassword
	rows, err := s.db.QueryContext(ctx, `SELECT position, name, CASE state WHEN 'starting' THEN 'running' ELSE state END, upid, detail, started_at, finished_at
		FROM create_steps WHERE run_id = ? ORDER BY position`, id)
	if err != nil {
		return Run{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var step Step
		if err := rows.Scan(&step.position, &step.Name, &step.State, &step.upid, &step.Detail, &step.StartedAt, &step.FinishedAt); err != nil {
			return Run{}, err
		}
		run.Steps = append(run.Steps, step)
	}
	return run, rows.Err()
}

// Resume is called once when IBRAMENU starts, before it answers requests. A
// step that Proxmox had accepted is simply followed again. A step that was
// cut off before Proxmox answered cannot be followed, and says so.
func (s *Service) Resume(ctx context.Context) error {
	// Setting up a server is work of IBRAMENU itself, which a restart ends.
	rows, err := s.db.QueryContext(ctx, `SELECT run_id, position FROM create_steps
		WHERE state = 'starting' OR state = 'running' AND upid = ''`)
	if err != nil {
		return err
	}
	type cut struct {
		run      int64
		position int
	}
	var cuts []cut
	for rows.Next() {
		var c cut
		if err := rows.Scan(&c.run, &c.position); err != nil {
			rows.Close()
			return err
		}
		cuts = append(cuts, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range cuts {
		run, err := s.run(ctx, c.run)
		if err != nil {
			return err
		}
		if err := s.fail(ctx, run, run.Steps[slices.IndexFunc(run.Steps, func(s Step) bool { return s.position == c.position })], "unknown",
			"IBRAMENU stopped before this step finished. Retry the step: IBRAMENU checks what already exists first."); err != nil {
			return err
		}
	}
	return nil
}

// Watch takes the steps of the runs until ctx ends.
func (s *Service) Watch(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Advance(ctx)
		}
	}
}

// Advance takes the next step of every run that is under way, or asks
// Proxmox how the step is doing.
func (s *Service) Advance(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM create_runs WHERE state IN ('running', 'removing') ORDER BY id")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("the runs could not be read", "error", err)
		}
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
		if ctx.Err() != nil {
			return
		}
		giveUp := s.strikes.Try("creating a guest", id, func() {
			if err := s.advance(ctx, id); err != nil && ctx.Err() == nil {
				slog.Error("a run could not go on", "run", id, "error", err)
			}
		})
		if giveUp {
			if err := s.giveUp(ctx, id); err != nil {
				slog.Error("a run that kept crashing could not be ended", "run", id, "error", err)
			}
		}
	}
}

// giveUp stops a run after the work on it crashed again and again, so that
// the runs after it go on. It reads as little as it can, because something
// about this run is what crashes. The step it stopped at can be retried.
func (s *Service) giveUp(ctx context.Context, id int64) error {
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var user, name, kind, state string
	if err := tx.QueryRowContext(ctx, "SELECT user, name, kind, state FROM create_runs WHERE id = ? AND state IN ('running', 'removing')", id).
		Scan(&user, &name, &kind, &state); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE create_runs SET state = 'failed', finished_at = ? WHERE id = ?", now, id); err != nil {
		return err
	}
	// The step that was under way, or else the one that was next. The steps
	// that remove the guest wait until someone asks for that.
	removing := "name NOT IN ('stop', 'delete')"
	if state == "removing" {
		removing = "name IN ('stop', 'delete')"
	}
	if _, err := tx.ExecContext(ctx, `UPDATE create_steps SET state = 'failed', detail = ?, finished_at = ? WHERE run_id = ? AND position =
		(SELECT min(position) FROM create_steps WHERE run_id = ? AND state IN ('waiting', 'starting', 'running') AND `+removing+")",
		guard.GaveUp, now, id, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.audit(ctx, user, auditName(kind), name, "failed: "+guard.GaveUp)
	return nil
}

func (s *Service) advance(ctx context.Context, id int64) error {
	run, err := s.run(ctx, id)
	if err != nil {
		return err
	}
	removing := run.State == "removing"
	for _, step := range run.Steps {
		if step.removes() != removing || step.done() {
			continue
		}
		switch {
		case step.State == "waiting":
			return s.begin(ctx, run, step)
		case step.State == "running" && step.upid != "":
			return s.follow(ctx, run, step)
		case step.State == "running":
			if s.isWorking(run.ID) {
				return nil
			}
			return s.fail(ctx, run, step, "unknown", "IBRAMENU stopped before this step finished. Retry the step.")
		}
		// A step that failed while the run still counted as under way.
		return s.fail(ctx, run, step, step.State, step.Detail)
	}
	state := "ok"
	if removing {
		state = "removed"
	}
	return s.end(ctx, run, state)
}

// begin takes a step. It is saved as begun before Proxmox is asked.
func (s *Service) begin(ctx context.Context, run Run, step Step) error {
	// From here on the step is finished even if IBRAMENU is asked to stop.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	// A step that waits for something keeps the time at which it began.
	if step.StartedAt == 0 {
		step.StartedAt = s.now().Unix()
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE create_steps SET state = 'starting', detail = '', started_at = ?, finished_at = 0 WHERE run_id = ? AND position = ?",
		step.StartedAt, run.ID, step.position); err != nil {
		return err
	}
	upid, note, skipped, err := s.take(ctx, run, step)
	var ask asking
	var look heed
	switch {
	case errors.As(err, &look):
		_, err := s.db.ExecContext(ctx, "UPDATE create_steps SET state = 'attention', detail = ?, finished_at = ? WHERE run_id = ? AND position = ?",
			string(look), s.now().Unix(), run.ID, step.position)
		return err
	case errors.Is(err, errNotYet):
		_, err := s.db.ExecContext(ctx, "UPDATE create_steps SET state = 'waiting', detail = ? WHERE run_id = ? AND position = ?", note, run.ID, step.position)
		return err
	case errors.Is(err, errInBackground):
		_, err := s.db.ExecContext(ctx, "UPDATE create_steps SET state = 'running', upid = '', detail = ? WHERE run_id = ? AND position = ?", note, run.ID, step.position)
		if err == nil {
			s.work(run, step)
		}
		return err
	case errors.As(err, &ask):
		return s.stop(ctx, run, step, "asking", "paused", string(ask))
	case err != nil && !proxmox.ForPerson(err) && !ForPerson(err):
		slog.Error("a step of a run failed", "run", run.ID, "step", step.Name, "error", err)
		return s.fail(ctx, run, step, "failed", "Something went wrong. The server's log has the details.")
	case err != nil:
		return s.fail(ctx, run, step, "failed", err.Error())
	case upid != "":
		_, err := s.db.ExecContext(ctx, "UPDATE create_steps SET state = 'running', upid = ? WHERE run_id = ? AND position = ?", upid, run.ID, step.position)
		return err
	}
	state := "ok"
	if skipped {
		state = "skipped"
	} else if step.Name == "backup" && note != "" {
		state = "attention"
	}
	_, err = s.db.ExecContext(ctx, "UPDATE create_steps SET state = ?, detail = ?, finished_at = ? WHERE run_id = ? AND position = ?",
		state, note, s.now().Unix(), run.ID, step.position)
	return err
}

// take does what a step stands for. It returns the task that Proxmox
// started, or a note if there was nothing to wait for.
func (s *Service) take(ctx context.Context, run Run, step Step) (upid, note string, skipped bool, err error) {
	id, spec := run.ConnectionID, run.spec
	if step.Name == "apps" {
		// Apps are installed through the new server's agent. Proxmox is not asked.
		note, err = s.installApps(ctx, run, step)
		return "", note, false, err
	}
	// What is there now decides, so that a step can be taken a second time.
	found, err := s.proxmox.Find(ctx, id, run.Node, run.Kind, run.GuestID, run.mark)
	if err != nil {
		return "", "", false, err
	}
	switch step.Name {
	case "create", "clone":
		switch {
		case found.Exists && !found.Ours:
			return "", "", false, proxmox.ErrIDTaken
		case found.Busy:
			return "", "", false, proxmox.ErrStillCreated
		case found.Exists:
			return "", "Proxmox had already created it.", false, nil
		case step.Name == "create":
			if spec.Password, err = s.consolePassword(ctx, run, "container"); err != nil {
				return "", "", false, err
			}
			upid, err = s.proxmox.CreateContainer(ctx, id, spec, proxmox.Mark(run.mark), run.setupKey())
		default:
			upid, err = s.proxmox.CloneVM(ctx, id, spec, proxmox.Mark(run.mark))
		}
		return upid, "", false, err
	case "stop", "delete":
		switch {
		case !found.Exists:
			return "", "Proxmox has no guest with this ID, so there was nothing to do.", true, nil
		case !found.Ours:
			return "", "", false, proxmox.ErrNotOurs
		case step.Name == "stop" && !found.Running:
			return "", "It wasn't running.", true, nil
		case step.Name == "stop":
			upid, err = s.proxmox.Power(ctx, id, run.Node, run.Kind, run.GuestID, "stop")
		default:
			upid, err = s.proxmox.Delete(ctx, id, run.Node, run.Kind, run.GuestID, run.mark)
		}
		return upid, "", false, err
	}
	// Every other step changes the new guest, and only that.
	switch {
	case !found.Exists:
		return "", "", false, proxmox.ErrNoGuest
	case !found.Ours:
		return "", "", false, proxmox.ErrNotOurs
	case found.Busy:
		return "", "", false, proxmox.ErrStillCreated
	}
	switch step.Name {
	case "keyctl", "address", "agent", "docker", "key", "backup":
		note, err = s.setUp(ctx, run, step)
		return "", note, false, err
	case "configure":
		if spec.Password, err = s.consolePassword(ctx, run, "machine"); err != nil {
			return "", "", false, err
		}
		upid, err = s.proxmox.ConfigureVM(ctx, id, spec, run.setupKey())
	case "resize":
		var done bool
		upid, done, err = s.proxmox.GrowDisk(ctx, id, spec)
		if done {
			return "", "The disk is already this size.", true, nil
		}
	case "start":
		// Proxmox has the console password by now, so it is destroyed here.
		if _, err := s.db.ExecContext(ctx, "UPDATE create_runs SET console_password = NULL WHERE id = ?", run.ID); err != nil {
			return "", "", false, err
		}
		if found.Running {
			return "", "It was already running.", false, nil
		}
		upid, err = s.proxmox.Power(ctx, id, run.Node, run.Kind, run.GuestID, "start")
	default:
		err = fmt.Errorf("unknown step %q", step.Name)
	}
	return upid, "", false, err
}

// consolePassword reads the console password of a run for the step that
// hands it to Proxmox. It is "" for a run without one. what is "machine" or
// "container".
func (s *Service) consolePassword(ctx context.Context, run Run, what string) (string, error) {
	if !run.spec.HasPassword {
		return "", nil
	}
	var sealed []byte
	if err := s.db.QueryRowContext(ctx, "SELECT console_password FROM create_runs WHERE id = ?", run.ID).Scan(&sealed); err != nil {
		return "", err
	}
	if len(sealed) == 0 || s.box == nil {
		where := "under Cloud-Init"
		if what == "container" {
			where = "from the node's shell, with pct enter and passwd"
		}
		return "", Problem("The console password of this run is gone, so the " + what + " cannot be given it any more. Keep the " + what + " and set a password in Proxmox, " + where + ", or remove it and start again.")
	}
	return s.box.Open(sealed, passwordPurpose)
}

// Stop ends the work on a run at the step it is at, because a person asked.
// What Proxmox is doing for that step is stopped as well, and so is a
// sign-in to the new server. Nothing is undone: the run then waits like one
// that failed, and the person can try the step again, keep the guest as it
// is, or have it removed.
func (s *Service) Stop(ctx context.Context, id int64, user string) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.run(ctx, id)
	if err != nil {
		return Run{}, err
	}
	// Taking a guest away again is short, and half of it helps nobody.
	if run.State != "running" {
		return Run{}, ErrNotUnderWay
	}
	at := slices.IndexFunc(run.Steps, func(step Step) bool { return !step.removes() && !step.done() })
	if at < 0 {
		return Run{}, ErrNotUnderWay // the next look ends it
	}
	step := run.Steps[at]
	detail := "Stopped by " + user + ", before this step began."
	switch {
	case step.State == "running" && step.upid != "":
		if err := s.proxmox.StopTask(ctx, run.ConnectionID, run.Node, step.upid); err != nil {
			s.audit(ctx, user, "stop a create run", run.target(), "failed: "+proxmox.Explain(err))
			return Run{}, err
		}
		detail = "Stopped by " + user + ". Proxmox was told to stop what it was doing for this step, and clears away what it had half made."
	case step.State == "running":
		s.wmu.Lock()
		if work := s.working[run.ID]; work != nil {
			work.stopped = true
			work.cancel()
		}
		s.wmu.Unlock()
		detail = "Stopped by " + user + ", in the middle of this step on the new server. What it had begun there may be half done."
	case step.Name == "apps" && run.appSet != 0:
		detail = "Stopped by " + user + ". The apps that were already being installed carry on: the Apps page shows them."
	case step.StartedAt != 0:
		detail = "Stopped by " + user + ", while this step was waiting."
	}
	if err := s.stop(ctx, run, step, "stopped", "failed", detail); err != nil {
		return Run{}, err
	}
	s.audit(ctx, user, "stop a create run", run.target(), "ok: at step "+step.Name)
	return s.run(ctx, id)
}

// follow asks Proxmox how the task of a step is doing.
func (s *Service) follow(ctx context.Context, run Run, step Step) error {
	task, err := s.proxmox.Task(ctx, run.ConnectionID, run.Node, step.upid)
	switch {
	case errors.Is(err, proxmox.ErrNotFound), errors.Is(err, proxmox.ErrCreateOff):
		return s.fail(ctx, run, step, "unknown", "The connection or its create token was removed before this ended. Check in Proxmox.")
	case err != nil && s.now().Sub(time.Unix(step.StartedAt, 0)) > giveUpAfter:
		return s.fail(ctx, run, step, "unknown", "Proxmox didn't report how this ended. Check the task history in Proxmox.")
	case err != nil:
		slog.Warn("a step could not be checked", "run", run.ID, "step", step.Name, "error", err)
		return nil
	case !task.Done:
		return nil
	case !task.OK:
		detail := task.Detail
		// Proxmox keeps the reason for a failed start out of the task: it
		// only shows with the debug switch, in the node's shell.
		if step.Name == "start" {
			tool := map[string]string{"container": "pct", "vm": "qm"}[run.Kind]
			detail += fmt.Sprintf(". Proxmox doesn't say why. To see the reason, run this in the node's shell: %s start %d", tool, run.GuestID)
			if run.Kind == "container" {
				detail += " --debug"
			}
		}
		return s.fail(ctx, run, step, "failed", detail)
	}
	_, err = s.db.ExecContext(ctx, "UPDATE create_steps SET state = 'ok', detail = ?, finished_at = ? WHERE run_id = ? AND position = ?",
		task.Detail, s.now().Unix(), run.ID, step.position)
	return err
}

// fail stops a run at a step. Nothing is undone: the person decides.
func (s *Service) fail(ctx context.Context, run Run, step Step, state, detail string) error {
	return s.stop(ctx, run, step, state, "failed", detail)
}

// stop ends the work on a run until the person says how to go on.
func (s *Service) stop(ctx context.Context, run Run, step Step, state, runState, detail string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE create_steps SET state = ?, detail = ?, finished_at = ? WHERE run_id = ? AND position = ?",
		state, detail, now, run.ID, step.position); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "UPDATE create_runs SET state = ?, finished_at = ? WHERE id = ? AND state IN ('running', 'removing')", runState, now, run.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed > 0 {
		action := auditName(run.Kind)
		if step.removes() {
			action = "remove created guest"
		}
		if runState == "paused" {
			state = "paused"
		}
		s.audit(ctx, run.User, action, run.target(), state+" at step "+step.Name+": "+detail)
	}
	return nil
}

func (s *Service) end(ctx context.Context, run Run, state string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// The temporary key is of no use any more, so its private half goes.
	result, err := s.db.ExecContext(ctx, "UPDATE create_runs SET state = ?, finished_at = ?, setup_key = NULL, console_password = NULL WHERE id = ? AND state IN ('running', 'removing')",
		state, s.now().Unix(), run.ID)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed > 0 {
		action := auditName(run.Kind)
		if state == "removed" {
			action = "remove created guest"
		}
		s.audit(ctx, run.User, action, run.target(), state)
	}
	return nil
}

// Retry takes the failed step of a run again. Each step first looks at
// what is there, so nothing is made twice.
func (s *Service) Retry(ctx context.Context, id int64, user string) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.run(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if run.State != "failed" && run.State != "paused" {
		return Run{}, ErrNotFailed
	}
	state := "running"
	if slices.ContainsFunc(run.Steps, Step.removes) {
		state = "removing"
	}
	if err := s.again(ctx, run, state); err != nil {
		return Run{}, err
	}
	s.audit(ctx, user, "try a create run again", run.target(), "requested")
	return s.run(ctx, id)
}

// again lets a failed run go on in state. Steps of that part that did not
// end well wait again.
func (s *Service) again(ctx context.Context, run Run, state string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, step := range run.Steps {
		if step.removes() == (state == "removing") && !step.done() {
			if _, err := tx.ExecContext(ctx, "UPDATE create_steps SET state = 'waiting', upid = '', detail = '', started_at = 0, finished_at = 0 WHERE run_id = ? AND position = ?",
				run.ID, step.position); err != nil {
				return err
			}
		}
	}
	result, err := tx.ExecContext(ctx, "UPDATE create_runs SET state = ?, finished_at = 0 WHERE id = ? AND state IN ('failed', 'paused')", state, run.ID)
	if err != nil {
		return err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return ErrNotFailed
	}
	return tx.Commit()
}

// Remove has a failed run take back what it created: the new guest is
// stopped and deleted, with its disks. Only a guest that carries the mark of
// this run is touched. confirm is the name of the guest as the person typed it.
func (s *Service) Remove(ctx context.Context, id int64, confirm, user string) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.run(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if run.State != "failed" && run.State != "paused" {
		return Run{}, ErrNotFailed
	}
	if confirm != run.Name {
		s.audit(ctx, user, "remove created guest", run.target(), "refused: "+string(ErrConfirm))
		return Run{}, ErrConfirm
	}
	if !slices.ContainsFunc(run.Steps, Step.removes) {
		for i, name := range []string{"stop", "delete"} {
			if _, err := s.db.ExecContext(ctx, "INSERT INTO create_steps (run_id, position, name, state) VALUES (?, ?, ?, 'waiting')",
				run.ID, len(run.Steps)+i, name); err != nil {
				return Run{}, err
			}
		}
	}
	if err := s.again(ctx, run, "removing"); err != nil {
		return Run{}, err
	}
	s.audit(ctx, user, "remove created guest", run.target(), "requested")
	return s.run(ctx, id)
}
