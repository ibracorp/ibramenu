package proxmox

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

var (
	ErrNotStoppable = errors.New("Only a backup, a restore or a template download can be stopped from here.")
	ErrJobEnded     = errors.New("This has already ended, so there's nothing to stop.")
	ErrJobStarting  = errors.New("Proxmox hasn't taken this on yet. Try again in a moment.")
)

// stopAsked is what a running job says once somebody asked Proxmox to stop
// it, followed by who.
const stopAsked = "Stop requested by "

// Stoppable reports whether a running job of this action can be stopped: the
// ones that can run for a long time. Stopping a snapshot or a rollback
// halfway would leave the guest worse off than letting it end.
func Stoppable(action string) bool {
	kind := actions[action]
	return kind.backup || kind.restore || kind.template
}

// stopTask asks a node to stop one of its tasks. Proxmox lets the token
// that started a task stop it with no further privilege, and answers the
// same for a task that has already ended.
func (c *Client) stopTask(ctx context.Context, node, upid string) error {
	var nothing any
	return c.change(ctx, http.MethodDelete, "/nodes/"+url.PathEscape(node)+"/tasks/"+url.PathEscape(upid), nil, &nothing)
}

// StopTask stops a task that the create token started, for a create run.
func (s *Service) StopTask(ctx context.Context, id int64, node, upid string) error {
	client, err := s.createClient(ctx, id)
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return creating(client.stopTask(ctx, node, upid))
}

// StopJob asks Proxmox to stop a running backup, restore or template
// download, for user. Proxmox then clears away what it had begun: a backup
// file that is half written, a guest that is half restored. A guest that a
// backup had shut down is started again by Proxmox. The job ends as
// "stopped" once Proxmox says that its task has ended.
func (s *Service) StopJob(ctx context.Context, id int64, user string) (Job, error) {
	var (
		connection                                           int64
		node, upid, state, action, address, kind, name, what string
		guest                                                int
	)
	err := s.db.QueryRowContext(ctx, `SELECT connection_id, node, upid, state, action, address, guest_kind, guest_id, guest_name, subject
		FROM jobs WHERE id = ?`, id).Scan(&connection, &node, &upid, &state, &action, &address, &kind, &guest, &name, &what)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNoJob
	} else if err != nil {
		return Job{}, err
	}
	const audit = "stop a running action"
	target := actions[action].audit + ": " + targetText(address, kind, guest, name, action, what)
	refuse := func(err error) (Job, error) {
		s.audit(ctx, user, audit, target, "refused: "+forLog(err))
		return Job{}, err
	}
	switch {
	case !Stoppable(action):
		return refuse(ErrNotStoppable)
	case state == "starting":
		return refuse(ErrJobStarting)
	case state != "running":
		return refuse(ErrJobEnded)
	}
	// The token that started the task is the one that may stop it.
	open := s.actionClient
	if actions[action].byCreateToken() {
		open = s.createClient
	}
	client, err := open(ctx, connection)
	if err != nil {
		return refuse(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := client.stopTask(ctx, node, upid); err != nil {
		if errors.Is(err, ErrActionForbidden) {
			err = Declined{"the token that started it may not stop it. Stop the task in Proxmox itself, under Tasks at the bottom of its page"}
		}
		s.audit(ctx, user, audit, target, "failed: "+forLog(saved(err)))
		return Job{}, saved(err)
	}
	// Only a note: how it ended is what Proxmox says about the task.
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET detail = ? WHERE id = ? AND state = 'running'", stopAsked+user+".", id); err != nil {
		return Job{}, err
	}
	s.audit(ctx, user, audit, target, "requested")
	return s.JobByID(ctx, id)
}

// afterRestore turns "start at boot" off for a guest that was just restored
// from a backup, and returns what the job says about it. Proxmox gives the
// copy every setting of the guest that was backed up. Left alone, the copy
// would start beside the original at the node's next boot, with the same
// name and, if it is static, the same address.
func (s *Service) afterRestore(ctx context.Context, connection int64, node, kind, newID string) string {
	id, err := strconv.Atoi(newID)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	const byHand = " Turn off \"Start at boot\" under the new guest's Options in Proxmox before the node's next reboot, or both would start then."
	reading, err := s.client(ctx, connection)
	if err != nil {
		return "The copy may start at boot like the original: IBRAMENU couldn't check." + byHand
	}
	config, err := reading.config(ctx, node, kind, id)
	reading.Close()
	if err != nil {
		return "The copy may start at boot like the original: IBRAMENU couldn't read its settings." + byHand
	}
	if config["onboot"] != "1" {
		return ""
	}
	if _, err := s.step(ctx, connection, http.MethodPut, guestAPI(node, kind, id)+"/config", url.Values{"onboot": {"0"}}); err != nil {
		return "The copy still starts at boot like the original: IBRAMENU couldn't turn that off. " + forLog(err) + byHand
	}
	return "\"Start at boot\" is turned off for the copy, so that it doesn't start beside the original at the node's next reboot. Turn it on in Proxmox once only one of them is left."
}
