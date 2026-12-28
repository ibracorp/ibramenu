package proxmox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/store"
)

var (
	ErrNoPower    = errors.New("The token works, but it cannot start or stop guests. Give it the right VM.PowerMgmt.")
	ErrActionsOff = errors.New("Actions are turned off for this server. Add an action token first.")
	ErrAction     = errors.New("IBRAMENU does not know this action.")
	ErrNoGuest    = errors.New("Proxmox has no virtual machine or container with this ID any more.")
	ErrTemplate   = errors.New("This is a template, so it cannot be started or stopped.")
	ErrBusy       = errors.New("Another action for this guest is still running. Wait until it has finished.")
	ErrNotRunning = errors.New("This guest is not running.")
	ErrRunning    = errors.New("This guest is already running.")
	ErrNodeOff    = errors.New("The node of this guest does not answer, so nothing can be done with it now.")
)

// actionRights is everything the action token needs. More rights than these
// are only accepted after a warning.
var actionRights = []string{"VM.PowerMgmt"}

// MoreThanNeeded says that an action token has rights IBRAMENU does not use.
// The person can decide to use it anyway.
type MoreThanNeeded struct{ Rights []string }

func (e MoreThanNeeded) Error() string { return "This token can do more than IBRAMENU needs." }

// actions are what can be done with a guest: the name Proxmox gives it, what
// the audit log calls it, and whether the guest has to be running for it.
var actions = map[string]struct {
	audit   string
	running bool
}{
	"start":    {"start guest", false},
	"shutdown": {"shut down guest", true},
	"reboot":   {"restart guest", true},
	"stop":     {"stop guest", true},
}

// Job is an action that IBRAMENU asked a Proxmox server for.
type Job struct {
	ID           int64  `json:"id"`
	ConnectionID int64  `json:"connectionId"`
	User         string `json:"user"`
	// Action is "start", "shutdown", "reboot" or "stop".
	Action    string `json:"action"`
	GuestID   int    `json:"guestId"`
	GuestName string `json:"guestName"`
	GuestKind string `json:"guestKind"`
	// State is "running", "ok", "failed", or "unknown" if IBRAMENU could not
	// find out how it ended.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// Unix times. FinishedAt is 0 while the job runs.
	StartedAt  int64 `json:"startedAt"`
	FinishedAt int64 `json:"finishedAt"`
}

// SetActionToken saves the token that may change things on a connected
// server. It returns MoreThanNeeded when the person has to confirm first.
func (s *Service) SetActionToken(ctx context.Context, id int64, tokenID, secret string, allowMore bool) (Connection, error) {
	tokenID, secret = strings.TrimSpace(tokenID), strings.TrimSpace(secret)
	if len(tokenID) > 200 || !tokenIDPattern.MatchString(tokenID) {
		return Connection{}, ErrTokenID
	}
	if !validSecret(secret) {
		return Connection{}, ErrSecret
	}
	c, err := s.connection(ctx, id)
	if err != nil {
		return Connection{}, err
	}
	// The same server and the same certificate as the connection.
	client := NewClient(c.Address, tokenID, secret, c.Fingerprint)
	defer client.Close()
	if c.Version, err = client.Version(ctx); err != nil {
		return Connection{}, saved(err)
	}
	_, changing, err := client.Rights(ctx)
	if err != nil {
		return Connection{}, saved(err)
	}
	var more []string
	for _, right := range changing {
		if !slices.Contains(actionRights, right) {
			more = append(more, right)
		}
	}
	if len(more) == len(changing) {
		return Connection{}, ErrNoPower
	}
	if len(more) > 0 && !allowMore {
		return Connection{}, MoreThanNeeded{more}
	}
	result, err := s.db.ExecContext(ctx, "UPDATE proxmox_connections SET action_token_id = ?, action_secret = ? WHERE id = ?",
		tokenID, s.box.Seal(secret, actionPurpose(c.Address)), id)
	if err != nil {
		return Connection{}, err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return Connection{}, err
	} else if changed == 0 {
		return Connection{}, ErrNotFound
	}
	c.ActionTokenID = tokenID
	return c, nil
}

// RemoveActionToken forgets the action token, so that IBRAMENU can only read
// the server again. It returns the address of the server.
func (s *Service) RemoveActionToken(ctx context.Context, id int64) (string, error) {
	var address string
	err := s.db.QueryRowContext(ctx,
		"UPDATE proxmox_connections SET action_token_id = '', action_secret = NULL WHERE id = ? RETURNING address", id).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return address, err
}

func actionPurpose(address string) string { return "proxmox-actions:" + address }

// connection reads a saved connection, without asking the server anything.
func (s *Service) connection(ctx context.Context, id int64) (Connection, error) {
	c := Connection{ID: id}
	err := s.db.QueryRowContext(ctx, "SELECT address, token_id, action_token_id, fingerprint FROM proxmox_connections WHERE id = ?", id).
		Scan(&c.Address, &c.TokenID, &c.ActionTokenID, &c.Fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// actionClient returns a client that uses the action token.
func (s *Service) actionClient(ctx context.Context, id int64) (*Client, error) {
	var address, tokenID, fingerprint string
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT address, action_token_id, action_secret, fingerprint FROM proxmox_connections WHERE id = ?", id).
		Scan(&address, &tokenID, &sealed, &fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if tokenID == "" {
		return nil, ErrActionsOff
	}
	secret, err := s.box.Open(sealed, actionPurpose(address))
	if err != nil {
		return nil, ErrUnsealed
	}
	return NewClient(address, tokenID, secret, fingerprint), nil
}

// Act asks a server to start, shut down, restart or stop a guest, for user.
// It returns as soon as Proxmox has accepted the task. The job is followed
// from then on by Watch, also after a restart of IBRAMENU.
func (s *Service) Act(ctx context.Context, id int64, guestID int, action, user string) (Job, error) {
	kind, known := actions[action]
	if !known {
		return Job{}, ErrAction
	}
	c, err := s.connection(ctx, id)
	if err != nil {
		return Job{}, err
	}
	// Told apart in the audit log from what a person may have typed.
	target := fmt.Sprintf("%s guest %d", c.Address, guestID)
	refuse := func(err error) (Job, error) {
		s.audit(ctx, user, kind.audit, target, "refused: "+forLog(err))
		return Job{}, err
	}
	acting, err := s.actionClient(ctx, id)
	if err != nil {
		return refuse(err)
	}
	defer acting.Close()

	// Where the guest is and what it is comes from Proxmox, with the token
	// that only reads, and never from the request.
	reading, err := s.client(ctx, id)
	if err != nil {
		return refuse(err)
	}
	defer reading.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	guest, err := reading.guest(ctx, guestID)
	if err != nil {
		return refuse(saved(err))
	}
	target = fmt.Sprintf("%s %s %d (%s)", c.Address, guest.Kind, guest.ID, guest.Name)
	switch {
	case guest.Template:
		return refuse(ErrTemplate)
	case guest.Node == "" || guest.Status == "unknown":
		return refuse(ErrNodeOff)
	case kind.running && guest.Status != "running":
		return refuse(ErrNotRunning)
	case !kind.running && guest.Status == "running":
		return refuse(ErrRunning)
	}

	// From here on the job is finished even if the person's browser goes away.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	job := Job{ConnectionID: id, User: user, Action: action, GuestID: guest.ID, GuestName: guest.Name, GuestKind: guest.Kind,
		State: "running", StartedAt: time.Now().Unix()}
	// Saved before Proxmox is asked, and only if the guest has no other job.
	result, err := s.db.ExecContext(ctx, `INSERT INTO jobs (connection_id, address, user, action, guest_id, guest_name, guest_kind, node, state, started_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, 'starting', ?
		WHERE NOT EXISTS (SELECT 1 FROM jobs WHERE connection_id = ? AND guest_id = ? AND state IN ('starting', 'running'))`,
		id, c.Address, user, action, guest.ID, guest.Name, guest.Kind, guest.Node, job.StartedAt, id, guest.ID)
	if err != nil {
		return Job{}, err
	}
	if added, err := result.RowsAffected(); err != nil {
		return Job{}, err
	} else if added == 0 {
		return refuse(ErrBusy)
	}
	if job.ID, err = result.LastInsertId(); err != nil {
		return Job{}, err
	}

	api := "qemu"
	if guest.Kind == "container" {
		api = "lxc"
	}
	var upid string
	err = acting.post(ctx, fmt.Sprintf("/nodes/%s/%s/%d/status/%s", url.PathEscape(guest.Node), api, guest.ID, action), &upid)
	if err == nil && !strings.HasPrefix(upid, "UPID:") {
		err = ErrNotProxmox
	}
	if err != nil {
		err = saved(err)
		job.State, job.Detail, job.FinishedAt = "failed", forLog(err), time.Now().Unix()
		if _, dbErr := s.db.ExecContext(ctx, "UPDATE jobs SET state = 'failed', detail = ?, finished_at = ? WHERE id = ?",
			job.Detail, job.FinishedAt, job.ID); dbErr != nil {
			return Job{}, dbErr
		}
		s.audit(ctx, user, kind.audit, target, "failed: "+job.Detail)
		return Job{}, err
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET state = 'running', upid = ? WHERE id = ?", upid, job.ID); err != nil {
		return Job{}, err
	}
	s.audit(ctx, user, kind.audit, target, "requested")
	return job, nil
}

// guest finds one virtual machine or container by its ID.
func (c *Client) guest(ctx context.Context, id int) (Guest, error) {
	var resources []resource
	if err := c.get(ctx, "/cluster/resources?type=vm", &resources); err != nil {
		return Guest{}, err
	}
	for _, r := range resources {
		if (r.Type == "qemu" || r.Type == "lxc") && int(r.VMID) == id {
			return r.guest(), nil
		}
	}
	return Guest{}, ErrNoGuest
}

// forLog is what the history and the audit log say about an error.
func forLog(err error) string {
	if ForPerson(err) {
		return err.Error()
	}
	slog.Error("an action failed", "error", err)
	return "Something went wrong. The server's log has the details."
}

func (s *Service) audit(ctx context.Context, user, action, target, result string) {
	slog.Info("audit", "user", user, "action", action, "target", target, "result", result)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.Record(ctx, s.db, user, action, target, result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
}

// Jobs returns the latest actions on a server, newest first.
func (s *Service) Jobs(ctx context.Context, id int64) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, connection_id, user, action, guest_id, guest_name, guest_kind,
		CASE state WHEN 'starting' THEN 'running' ELSE state END, detail, started_at, finished_at
		FROM jobs WHERE connection_id = ? ORDER BY id DESC LIMIT 10`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.ConnectionID, &j.User, &j.Action, &j.GuestID, &j.GuestName, &j.GuestKind,
			&j.State, &j.Detail, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// Resume is called once when IBRAMENU starts, before it answers requests.
// A job that Proxmox had accepted is simply followed again by Watch. A job
// that was cut off before Proxmox answered cannot be followed, and says so.
func (s *Service) Resume(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM jobs WHERE state = 'starting'")
	if err != nil {
		return err
	}
	var cut []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		cut = append(cut, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range cut {
		s.finish(ctx, id, "starting", "unknown",
			"IBRAMENU stopped before Proxmox answered. Check in Proxmox whether the action happened.")
	}
	return nil
}

// Watch follows the running jobs until ctx ends.
func (s *Service) Watch(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.CheckJobs(ctx)
		}
	}
}

// giveUpAfter is how long IBRAMENU keeps asking about a job.
const giveUpAfter = 24 * time.Hour

// CheckJobs asks Proxmox once how each running job is doing.
func (s *Service) CheckJobs(ctx context.Context) {
	type running struct {
		id, connection, started int64
		node, upid              string
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, connection_id, node, upid, started_at FROM jobs WHERE state = 'running' ORDER BY id")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("the running jobs could not be read", "error", err)
		}
		return
	}
	var jobs []running
	for rows.Next() {
		var j running
		if err := rows.Scan(&j.id, &j.connection, &j.node, &j.upid, &j.started); err != nil {
			slog.Error("a running job could not be read", "error", err)
			continue
		}
		jobs = append(jobs, j)
	}
	rows.Close()

	clients := map[int64]*Client{}
	defer func() {
		for _, client := range clients {
			if client != nil {
				client.Close()
			}
		}
	}()
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		client, tried := clients[j.connection]
		if !tried {
			// The action token made the task, so Proxmox lets it read the task.
			client, err = s.actionClient(ctx, j.connection)
			if errors.Is(err, ErrActionsOff) {
				client, err = s.client(ctx, j.connection)
			}
			if errors.Is(err, ErrNotFound) {
				err = nil // client stays nil
			} else if err != nil {
				slog.Warn("a job could not be checked", "job", j.id, "error", err)
				continue
			}
			clients[j.connection] = client
		}
		if client == nil {
			s.finish(ctx, j.id, "running", "unknown", "The connection was removed before the action finished.")
			continue
		}
		var task struct{ Status, ExitStatus string }
		taskCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := client.get(taskCtx, "/nodes/"+url.PathEscape(j.node)+"/tasks/"+url.PathEscape(j.upid)+"/status", &task)
		cancel()
		switch {
		case err != nil && time.Since(time.Unix(j.started, 0)) > giveUpAfter:
			s.finish(ctx, j.id, "running", "unknown", "Proxmox did not say how this ended. Check the task history in Proxmox.")
		case err != nil:
			slog.Warn("a job could not be checked", "job", j.id, "error", err)
		case task.Status != "stopped":
			// Still running.
		case task.ExitStatus == "OK":
			s.finish(ctx, j.id, "running", "ok", "")
		case strings.HasPrefix(task.ExitStatus, "WARNINGS"):
			s.finish(ctx, j.id, "running", "ok", "Proxmox finished it with warnings. Its task history has the details.")
		default:
			s.finish(ctx, j.id, "running", "failed", clean(task.ExitStatus))
		}
	}
}

// finish records how a job ended, once, and adds it to the audit log.
func (s *Service) finish(ctx context.Context, id int64, from, state, detail string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var user, action, address, kind, name string
	var guest int
	err := s.db.QueryRowContext(ctx, `UPDATE jobs SET state = ?, detail = ?, finished_at = ? WHERE id = ? AND state = ?
		RETURNING user, action, address, guest_kind, guest_id, guest_name`, state, detail, time.Now().Unix(), id, from).
		Scan(&user, &action, &address, &kind, &guest, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return // already finished
	} else if err != nil {
		slog.Error("the end of a job could not be saved", "job", id, "error", err)
		return
	}
	result := state
	if detail != "" {
		result += ": " + detail
	}
	s.audit(ctx, user, actions[action].audit, fmt.Sprintf("%s %s %d (%s)", address, kind, guest, name), result)
}
