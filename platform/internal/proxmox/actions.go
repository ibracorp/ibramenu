package proxmox

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/store"
)

var (
	ErrNoPower        = errors.New("The token works, but it has none of the privileges IBRAMENU uses for actions. Give it the VM.PowerMgmt privilege.")
	ErrActionsOff     = errors.New("Actions are turned off for this server. Add an action token first.")
	ErrAction         = errors.New("Unknown action.")
	ErrNoGuest        = errors.New("Proxmox no longer has a virtual machine or container with this ID.")
	ErrTemplate       = errors.New("This is a template, so it can't be started or stopped.")
	ErrBusy           = errors.New("Another action for this guest is still running. Wait for it to finish.")
	ErrNotRunning     = errors.New("This guest isn't running.")
	ErrRunning        = errors.New("This guest is already running.")
	ErrSnapshotName   = errors.New("A snapshot name must start with a letter and be 2 to 40 letters, digits, dashes and underscores.")
	ErrDescription    = errors.New("The description can be up to 200 characters, on a single line.")
	ErrNoSnapshot     = errors.New("This guest no longer has a snapshot with this name.")
	ErrSnapshotExists = errors.New("This guest already has a snapshot with this name.")
	ErrConfirm        = errors.New("To confirm, type the guest's name exactly as shown.")
	ErrNoStorage      = errors.New("This storage can't hold a backup of this guest. Choose one that allows backups and is available on the guest's node.")
	ErrOwnRollback    = errors.New("IBRAMENU runs in this guest. Rolling it back would stop IBRAMENU and undo everything it saved since the snapshot. If you mean to, roll it back in Proxmox itself.")
	ErrOwnStopBackup  = errors.New("IBRAMENU runs in this guest, so a backup that shuts it down would stop IBRAMENU halfway. Choose the snapshot mode, or back it up in Proxmox itself.")
	ErrBackupMode     = errors.New("Choose a backup mode: snapshot (the guest keeps running) or stop.")
	ErrNodeOff        = errors.New("This guest's node isn't responding, so nothing can be done with it right now.")
)

// InstallRunning says that a guest can't be shut down, restarted, stopped
// or backed up in stop mode now, because IBRAMENU is installing updates on
// the Linux server that it is.
type InstallRunning struct{ Server string }

func (e InstallRunning) Error() string {
	return "IBRAMENU is installing updates on " + e.Server + " right now. Turning it off halfway can leave its package manager broken, so wait until the install has finished. If it can't wait, do it in Proxmox itself."
}

// MissingRight says that Proxmox refused an action, and which right the
// action token needs for it.
type MissingRight struct{ Right string }

func (e MissingRight) Error() string {
	if e.Right == "VM.Backup" {
		return "Proxmox won't let the action token do this. Give it the VM.Backup privilege on this guest, or on the path /vms, " +
			"and the Datastore.AllocateSpace privilege on the storage, or on the path /storage."
	}
	return "Proxmox won't let the action token do this. Give it the privilege " + e.Right + " on this guest, or on the path /vms."
}

// MoreThanNeeded says that an action token has rights IBRAMENU does not use.
// The person can decide to use it anyway.
type MoreThanNeeded struct{ Rights []string }

func (e MoreThanNeeded) Error() string { return "This token can do more than IBRAMENU needs." }

// action is something that can be done with a guest.
type action struct {
	// audit is what the audit log calls it.
	audit string
	// right is what the action token needs for it in Proxmox.
	right string
	// state is the state the guest has to be in, if that matters.
	state string
	// snapshot says that the action is about a snapshot, and exists says that
	// the snapshot must exist already.
	snapshot, exists bool
	// backup says that the action makes a backup on a storage.
	backup bool
	// restore says that the action restores a backup as a new guest. It has
	// its own way in, Restore, and uses the create token.
	restore bool
	// template says that the action downloads a container template to a
	// node. It is about no guest, has its own way in, DownloadTemplate, and
	// uses the create token.
	template bool
	// resize says that the action changes the processor, memory or disk of
	// a guest. It has its own way in, Resize, and uses the create token.
	resize bool
	// risky actions cannot be undone. The person types the name of the guest,
	// and the server asks for their password again.
	risky bool
}

var actions = map[string]action{
	"start":             {audit: "start guest", right: "VM.PowerMgmt", state: "stopped"},
	"shutdown":          {audit: "shut down guest", right: "VM.PowerMgmt", state: "running"},
	"reboot":            {audit: "restart guest", right: "VM.PowerMgmt", state: "running"},
	"stop":              {audit: "stop guest", right: "VM.PowerMgmt", state: "running"},
	"snapshot":          {audit: "take snapshot", right: "VM.Snapshot", snapshot: true},
	"rollback":          {audit: "roll back to snapshot", right: "VM.Snapshot.Rollback", snapshot: true, exists: true, risky: true},
	"delete-snapshot":   {audit: "delete snapshot", right: "VM.Snapshot", snapshot: true, exists: true, risky: true},
	"backup":            {audit: "back up guest", right: "VM.Backup", backup: true},
	"restore":           {audit: "restore backup", right: "VM.Allocate", restore: true},
	"download-template": {audit: "download template", right: templateRight, template: true},
	"resize":            {audit: "resize guest", right: "VM.Config.Disk", resize: true},
}

// byCreateToken reports whether the create token starts the action, and so
// is the one that may read how its task ended.
func (a action) byCreateToken() bool { return a.restore || a.template || a.resize }

// Risky reports whether an action cannot be undone.
func Risky(name string) bool { return actions[name].risky }

// actionRights is everything the action token can need. More rights than
// these are only accepted after a warning.
var actionRights = []string{"VM.PowerMgmt", "VM.Snapshot", "VM.Snapshot.Rollback", "VM.Backup", "Datastore.AllocateSpace"}

// Order is what a person asks for.
type Order struct {
	// Action is "start", "shutdown", "reboot", "stop", "snapshot", "rollback",
	// "delete-snapshot" or "backup".
	Action string
	// Storage is where a backup goes. Mode is how it is made: "snapshot"
	// while the guest keeps running, or "stop" with the guest off meanwhile.
	Storage, Mode string
	// Snapshot and Description are for the actions about snapshots.
	Snapshot, Description string
	// Confirm is the name of the guest as the person typed it, for risky actions.
	Confirm string
	// Confirmed takes the place of Confirm for something that runs with
	// nobody watching, and that a person allowed beforehand with their
	// password: a workflow that deletes its own older snapshots. It is never
	// read from a request.
	Confirmed bool
}

// Job is an action that IBRAMENU asked a Proxmox server for.
type Job struct {
	ID           int64 `json:"id"`
	ConnectionID int64 `json:"connectionId"`
	// Address is the server, which stays known when the connection is removed.
	Address string `json:"address,omitempty"`
	User    string `json:"user"`
	// Action is one of the actions of Order, "restore", "resize" or
	// "download-template".
	// Subject is the snapshot, the storage of a backup, the ID of a restored
	// guest, the new size, or a template and its storage. A template download has no guest:
	// its GuestID is 0.
	Action    string `json:"action"`
	Subject   string `json:"subject,omitempty"`
	GuestID   int    `json:"guestId"`
	GuestName string `json:"guestName"`
	GuestKind string `json:"guestKind"`
	// State is "running", "ok", "failed", "stopped" if a person had Proxmox
	// stop it, or "unknown" if IBRAMENU could not find out how it ended.
	// While it runs, Detail says who asked for it to stop, if anyone did.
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

// Act asks a server to do something with a guest, for user. It returns as
// soon as Proxmox has accepted the task. The job is followed from then on by
// Watch, also after a restart of IBRAMENU.
func (s *Service) Act(ctx context.Context, id int64, guestID int, order Order, user string) (Job, error) {
	kind, known := actions[order.Action]
	if !known || kind.byCreateToken() {
		return Job{}, ErrAction
	}
	snapshot := ""
	if kind.snapshot {
		snapshot = order.Snapshot
		if !snapshotPattern.MatchString(snapshot) || snapshot == "current" {
			return Job{}, ErrSnapshotName
		}
	}
	subject := snapshot
	if kind.backup {
		subject = order.Storage
		if !storagePattern.MatchString(subject) {
			return Job{}, ErrNoStorage
		}
		if order.Mode != "snapshot" && order.Mode != "stop" {
			return Job{}, ErrBackupMode
		}
	}
	description := strings.TrimSpace(order.Description)
	if len(description) > 200 || description != clean(description) {
		return Job{}, ErrDescription
	}
	c, err := s.connection(ctx, id)
	if err != nil {
		return Job{}, err
	}
	target := targetText(c.Address, "guest", guestID, "", order.Action, subject)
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
	target = targetText(c.Address, guest.Kind, guest.ID, guest.Name, order.Action, subject)
	switch {
	case guest.Template:
		return refuse(ErrTemplate)
	case guest.Node == "" || guest.Status == "unknown":
		return refuse(ErrNodeOff)
	case kind.state == "running" && guest.Status != "running":
		return refuse(ErrNotRunning)
	case kind.state == "stopped" && guest.Status == "running":
		return refuse(ErrRunning)
	case kind.risky && !order.Confirmed && order.Confirm != confirmName(guest):
		return refuse(ErrConfirm)
	}
	// IBRAMENU would stop in the middle, and a rollback would also take its
	// own data back to the snapshot. Asked after the checks above, which
	// cost nothing.
	var own error
	switch {
	case order.Action == "rollback":
		own = ErrOwnRollback
	case kind.backup && order.Mode == "stop":
		own = ErrOwnStopBackup
	}
	if own != nil && s.OwnGuest != nil && s.OwnGuest(ctx, id, guest.ID) {
		return refuse(own)
	}
	// A package manager that is cut off halfway leaves a server that can
	// neither be patched nor repaired from IBRAMENU.
	if powersOff := order.Action == "shutdown" || order.Action == "reboot" || order.Action == "stop" || kind.backup && order.Mode == "stop"; powersOff && s.Installing != nil {
		if server, busy := s.Installing(ctx, id, guest.ID); busy {
			return refuse(InstallRunning{server})
		}
	}
	api := "/nodes/" + url.PathEscape(guest.Node) + "/qemu/" + strconv.Itoa(guest.ID)
	if guest.Kind == "container" {
		api = "/nodes/" + url.PathEscape(guest.Node) + "/lxc/" + strconv.Itoa(guest.ID)
	}
	if kind.snapshot {
		snapshots, err := reading.snapshots(ctx, api)
		if err != nil {
			return refuse(saved(err))
		}
		found := slices.ContainsFunc(snapshots, func(s Snapshot) bool { return s.Name == snapshot })
		if kind.exists && !found {
			return refuse(ErrNoSnapshot)
		} else if !kind.exists && found {
			return refuse(ErrSnapshotExists)
		}
		// Without this, Proxmox starts a task that fails with words of its own.
		if order.Action == "snapshot" {
			if can, known := reading.canSnapshot(ctx, api); known && !can {
				return refuse(CantSnapshot{guest.Kind})
			}
		}
	}

	if kind.backup {
		if err := reading.backupStorage(ctx, subject, guest.Node); err != nil {
			return refuse(saved(err))
		}
	}

	// From here on the job is finished even if the person's browser goes away.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	job, err := s.begin(ctx, Job{ConnectionID: id, Address: c.Address, User: user, Action: order.Action, Subject: subject,
		GuestID: guest.ID, GuestName: guest.Name, GuestKind: guest.Kind}, guest.Node)
	if errors.Is(err, ErrBusy) {
		return refuse(err)
	} else if err != nil {
		return Job{}, err
	}

	var upid string
	switch order.Action {
	case "snapshot":
		parameters := url.Values{"snapname": {snapshot}}
		if description != "" {
			parameters.Set("description", description)
		}
		err = acting.change(ctx, http.MethodPost, api+"/snapshot", parameters, &upid)
	case "rollback":
		err = acting.change(ctx, http.MethodPost, api+"/snapshot/"+snapshot+"/rollback", nil, &upid)
	case "delete-snapshot":
		err = acting.change(ctx, http.MethodDelete, api+"/snapshot/"+snapshot, nil, &upid)
	case "backup":
		// "remove" is 0 so that no older backup is ever deleted to make room,
		// whatever the storage is set to keep.
		parameters := url.Values{"vmid": {strconv.Itoa(guest.ID)}, "storage": {subject}, "mode": {order.Mode},
			"compress": {"zstd"}, "remove": {"0"}}
		err = acting.change(ctx, http.MethodPost, "/nodes/"+url.PathEscape(guest.Node)+"/vzdump", parameters, &upid)
	default:
		err = acting.change(ctx, http.MethodPost, api+"/status/"+order.Action, nil, &upid)
	}
	if err == nil && !strings.HasPrefix(upid, "UPID:") {
		err = ErrNotProxmox
	}
	if errors.Is(err, ErrActionForbidden) {
		err = MissingRight{kind.right}
	}
	if err != nil {
		return Job{}, s.notAccepted(ctx, job, target, saved(err))
	}
	return s.accepted(ctx, job, upid, target, "requested")
}

// begin saves a job before Proxmox is asked, and only if its guest has no
// other job. Otherwise it returns ErrBusy.
func (s *Service) begin(ctx context.Context, job Job, node string) (Job, error) {
	job.State, job.StartedAt = "running", time.Now().Unix()
	result, err := s.db.ExecContext(ctx, `INSERT INTO jobs (connection_id, address, user, action, subject, guest_id, guest_name, guest_kind, node, state, started_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, 'starting', ?
		WHERE NOT EXISTS (SELECT 1 FROM jobs WHERE connection_id = ? AND guest_id = ? AND state IN ('starting', 'running'))`,
		job.ConnectionID, job.Address, job.User, job.Action, job.Subject, job.GuestID, job.GuestName, job.GuestKind, node, job.StartedAt,
		job.ConnectionID, job.GuestID)
	if err != nil {
		return Job{}, err
	}
	if added, err := result.RowsAffected(); err != nil {
		return Job{}, err
	} else if added == 0 {
		return Job{}, ErrBusy
	}
	job.ID, err = result.LastInsertId()
	// The address is only for the history of all servers.
	job.Address = ""
	return job, err
}

// notAccepted ends a job that Proxmox would not start, and returns why.
func (s *Service) notAccepted(ctx context.Context, job Job, target string, err error) error {
	detail := forLog(err)
	if _, dbErr := s.db.ExecContext(ctx, "UPDATE jobs SET state = 'failed', detail = ?, finished_at = ? WHERE id = ?",
		detail, time.Now().Unix(), job.ID); dbErr != nil {
		return dbErr
	}
	s.audit(ctx, job.User, actions[job.Action].audit, target, "failed: "+detail)
	return err
}

// accepted notes the task that Proxmox started for a job, so that Watch can
// follow it.
func (s *Service) accepted(ctx context.Context, job Job, upid, target, result string) (Job, error) {
	if _, err := s.db.ExecContext(ctx, "UPDATE jobs SET state = 'running', upid = ? WHERE id = ?", upid, job.ID); err != nil {
		return Job{}, err
	}
	s.audit(ctx, job.User, actions[job.Action].audit, target, result)
	return job, nil
}

// snapshotPattern is what Proxmox accepts as the name of a snapshot. A name
// of this form is also safe inside an address of the API.
var snapshotPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{1,39}$`)

// confirmName is what a person types to confirm a risky action on a guest.
func confirmName(guest Guest) string {
	if guest.Name == "" {
		return strconv.Itoa(guest.ID)
	}
	return guest.Name
}

// storagePattern is the form of the name of a storage in Proxmox.
var storagePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,98}[A-Za-z0-9]$`)

// backupStorage checks that a storage can take a backup of a guest on node.
func (c *Client) backupStorage(ctx context.Context, name, node string) error {
	var resources []resource
	if err := c.get(ctx, "/cluster/resources?type=storage", &resources); err != nil {
		return err
	}
	// Proxmox lists a storage once for every node that can use it.
	for _, r := range resources {
		if r.Type == "storage" && r.Storage == name && r.Node == node && r.Status == "available" && r.holdsBackups() {
			return nil
		}
	}
	return ErrNoStorage
}

// targetText is how the audit log names what an action was about. kind is
// "guest" as long as nothing is known about the guest but its ID.
func targetText(address, kind string, id int, name, action, subject string) string {
	if actions[action].template {
		return address + ", " + subject // no guest: the template and its storage
	}
	text := fmt.Sprintf("%s %s %d", address, kind, id)
	if kind != "guest" {
		text += " (" + name + ")"
	}
	switch {
	case subject == "":
	case actions[action].backup:
		text += " to storage " + subject
	case actions[action].restore:
		text += " as new guest " + subject
	case actions[action].resize:
		text += " " + subject
	default:
		text += " snapshot " + subject
	}
	return text
}

// Backup is a backup of a guest on a storage.
type Backup struct {
	Storage string `json:"storage"`
	// Volume is how Proxmox names the backup, such as
	// backups:backup/vzdump-qemu-100-2026_12_28-02_30_00.vma.zst.
	Volume string `json:"volume"`
	// Time is the Unix time at which it was made.
	Time  int64  `json:"time"`
	Size  int64  `json:"size"` // bytes
	Notes string `json:"notes"`
	// Protected backups are kept when older ones are cleared away.
	Protected bool `json:"protected"`
}

// Backups lists the backups of a guest on the storage its node can reach,
// newest first. It only reads.
func (s *Service) Backups(ctx context.Context, id int64, guestID int) ([]Backup, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	guest, err := client.guest(ctx, guestID)
	if err != nil {
		return nil, saved(err)
	}
	if guest.Node == "" || guest.Status == "unknown" {
		return nil, ErrNodeOff
	}
	backups, err := s.guestBackups(ctx, id, client, guest)
	return backups, saved(err)
}

// backupVolume is the form of the name of a backup: storage:backup/file.
var backupVolume = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,98}[A-Za-z0-9]:backup/[A-Za-z0-9][A-Za-z0-9._:/+-]{0,250}$`)

// guestBackups lists the backups of a guest on the storage its node can reach,
// newest first.
//
// Proxmox leaves a backup out of the list, without an error, unless the
// token has VM.Backup on the guest and Datastore.AllocateSpace on the
// storage. The read-only token has neither, so the action token and the
// create token are asked as well. Here they only read.
func (s *Service) guestBackups(ctx context.Context, id int64, reading *Client, guest Guest) ([]Backup, error) {
	var resources []resource
	if err := reading.get(ctx, "/cluster/resources?type=storage", &resources); err != nil {
		return nil, err
	}
	clients := []*Client{reading}
	for _, open := range []func(context.Context, int64) (*Client, error){s.actionClient, s.createClient} {
		if client, err := open(ctx, id); err == nil {
			defer client.Close()
			clients = append(clients, client)
		}
	}
	backups := []Backup{}
	seen := map[string]bool{}
	for _, r := range resources {
		if r.Type != "storage" || r.Node != guest.Node || r.Status != "available" || !r.holdsBackups() || !storagePattern.MatchString(r.Storage) {
			continue
		}
		path := fmt.Sprintf("/nodes/%s/storage/%s/content?content=backup&vmid=%d", url.PathEscape(guest.Node), r.Storage, guest.ID)
		for _, client := range clients {
			var list []struct {
				VolID, Notes           string
				CTime, Size, Protected number
			}
			if err := client.get(ctx, path, &list); err != nil {
				// A token that may not look at this storage adds nothing.
				if client != reading || errors.Is(err, ErrForbidden) {
					continue
				}
				return nil, err
			}
			for _, entry := range list {
				if key := r.Storage + " " + entry.VolID; seen[key] {
					continue
				} else {
					seen[key] = true
				}
				// A name of another form is listed, but can't be restored from here.
				if !backupVolume.MatchString(entry.VolID) || !strings.HasPrefix(entry.VolID, r.Storage+":") || strings.Contains(entry.VolID, "..") {
					entry.VolID = ""
				}
				backups = append(backups, Backup{r.Storage, entry.VolID, int64(entry.CTime), int64(entry.Size), clean(entry.Notes), entry.Protected != 0})
			}
		}
	}
	slices.SortStableFunc(backups, func(a, b Backup) int { return cmp.Compare(b.Time, a.Time) })
	return backups, nil
}

// Snapshot is a saved state of a guest that it can be rolled back to.
type Snapshot struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Time is the Unix time at which it was taken.
	Time int64 `json:"time"`
	// Memory is true if it holds the memory of a running virtual machine.
	Memory bool `json:"memory"`
}

// Snapshots lists the snapshots of a guest, oldest first. It only reads.
func (s *Service) Snapshots(ctx context.Context, id int64, guestID int) ([]Snapshot, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	guest, err := client.guest(ctx, guestID)
	if err != nil {
		return nil, saved(err)
	}
	if guest.Node == "" || guest.Status == "unknown" {
		return nil, ErrNodeOff
	}
	api := "/qemu/"
	if guest.Kind == "container" {
		api = "/lxc/"
	}
	snapshots, err := client.snapshots(ctx, "/nodes/"+url.PathEscape(guest.Node)+api+strconv.Itoa(guest.ID))
	return snapshots, saved(err)
}

// snapshots reads the snapshots of the guest at an address of the API.
func (c *Client) snapshots(ctx context.Context, api string) ([]Snapshot, error) {
	var list []struct {
		Name, Description string
		SnapTime, VMState number
	}
	if err := c.get(ctx, api+"/snapshot", &list); err != nil {
		return nil, err
	}
	snapshots := []Snapshot{}
	for _, entry := range list {
		// Proxmox adds "current" for the state of the guest now.
		if entry.Name != "current" {
			snapshots = append(snapshots, Snapshot{entry.Name, clean(entry.Description), int64(entry.SnapTime), entry.VMState != 0})
		}
	}
	slices.SortStableFunc(snapshots, func(a, b Snapshot) int { return cmp.Compare(a.Time, b.Time) })
	return snapshots, nil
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

// ErrNoJob means that an action is no longer in the history.
var ErrNoJob = errors.New("this action is no longer in the history")

// JobByID returns one action, for whoever started it and waits for its end.
func (s *Service) JobByID(ctx context.Context, id int64) (Job, error) {
	jobs, err := s.jobs(ctx, "id = ?", id, 1)
	if err != nil {
		return Job{}, err
	}
	if len(jobs) == 0 {
		return Job{}, ErrNoJob
	}
	return jobs[0], nil
}

// Jobs returns the latest actions on a server, newest first.
func (s *Service) Jobs(ctx context.Context, id int64) ([]Job, error) {
	return s.jobs(ctx, "connection_id = ?", id, 10)
}

// History returns actions on all servers, newest first, also for servers that
// are not connected any more. before is the ID of the oldest job the person
// has already seen, or 0 to start with the newest.
func (s *Service) History(ctx context.Context, before int64, limit int) ([]Job, error) {
	if before <= 0 {
		before = math.MaxInt64
	}
	return s.jobs(ctx, "id < ?", before, limit)
}

func (s *Service) jobs(ctx context.Context, where string, value int64, limit int) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, connection_id, address, user, action, subject, guest_id, guest_name, guest_kind,
		CASE state WHEN 'starting' THEN 'running' ELSE state END, detail, started_at, finished_at
		FROM jobs WHERE `+where+` ORDER BY id DESC LIMIT ?`, value, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.ConnectionID, &j.Address, &j.User, &j.Action, &j.Subject, &j.GuestID, &j.GuestName, &j.GuestKind,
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
			"IBRAMENU stopped before Proxmox responded. Check in Proxmox whether the action went through.")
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
		id, connection, started                   int64
		node, upid, action, kind, subject, detail string
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, connection_id, node, upid, started_at, action, guest_kind, subject, detail FROM jobs WHERE state = 'running' ORDER BY id")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("the running jobs could not be read", "error", err)
		}
		return
	}
	var jobs []running
	for rows.Next() {
		var j running
		if err := rows.Scan(&j.id, &j.connection, &j.node, &j.upid, &j.started, &j.action, &j.kind, &j.subject, &j.detail); err != nil {
			slog.Error("a running job could not be read", "error", err)
			continue
		}
		jobs = append(jobs, j)
	}
	rows.Close()

	// One client for each connection and token.
	type by struct {
		connection int64
		create     bool
	}
	clients := map[by]*Client{}
	defer func() {
		for _, client := range clients {
			if client != nil {
				client.Close()
			}
		}
	}()
	check := func(j running) {
		key := by{j.connection, actions[j.action].byCreateToken()}
		client, tried := clients[key]
		if !tried {
			// The token that made the task may read it: the create token for a
			// restore or a template, the action token for everything else.
			if key.create {
				client, err = s.createClient(ctx, j.connection)
			} else {
				client, err = s.actionClient(ctx, j.connection)
			}
			if errors.Is(err, ErrActionsOff) || errors.Is(err, ErrCreateOff) {
				client, err = s.client(ctx, j.connection)
			}
			if errors.Is(err, ErrNotFound) {
				err = nil // client stays nil
			} else if err != nil {
				slog.Warn("a job could not be checked", "job", j.id, "error", err)
				return
			}
			clients[key] = client
		}
		if client == nil {
			s.finish(ctx, j.id, "running", "unknown", "The connection was removed before the action finished.")
			return
		}
		var task struct{ Status, ExitStatus string }
		taskCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := client.get(taskCtx, "/nodes/"+url.PathEscape(j.node)+"/tasks/"+url.PathEscape(j.upid)+"/status", &task)
		cancel()
		switch {
		case err != nil && time.Since(time.Unix(j.started, 0)) > giveUpAfter:
			s.finish(ctx, j.id, "running", "unknown", "Proxmox didn't report how this ended. Check the task history in Proxmox.")
		case err != nil:
			slog.Warn("a job could not be checked", "job", j.id, "error", err)
		case task.Status != "stopped":
			// Still running.
		case task.ExitStatus == "OK" || strings.HasPrefix(task.ExitStatus, "WARNINGS"):
			// It ended before a request to stop it arrived, if there was one.
			detail := ""
			if task.ExitStatus != "OK" {
				detail = "Proxmox finished with warnings. See its task history for details."
			}
			if actions[j.action].restore {
				detail = strings.TrimSpace(detail + " " + s.afterRestore(ctx, j.connection, j.node, j.kind, j.subject))
			}
			s.finish(ctx, j.id, "running", "ok", detail)
		case strings.HasPrefix(j.detail, stopAsked):
			s.finish(ctx, j.id, "running", "stopped", "Stopped by "+strings.TrimPrefix(j.detail, stopAsked)+stoppedNote(j.action))
		default:
			s.finish(ctx, j.id, "running", "failed", snapshotFailure(j.action, j.kind, clean(task.ExitStatus)))
		}
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		// A job whose answer IBRAMENU can't cope with must not keep the
		// jobs after it from being followed, or block its guest for good.
		if s.jobStrikes.Try("following a job in Proxmox", j.id, func() { check(j) }) {
			s.finish(ctx, j.id, "running", "unknown", "IBRAMENU ran into an error of its own while following this, and stopped. Check the task history in Proxmox, and please report the lines in IBRAMENU's log.")
		}
	}
}

// stoppedNote says what is left of a job that was stopped.
func stoppedNote(action string) string {
	switch kind := actions[action]; {
	case kind.backup:
		return " Proxmox removes the unfinished backup file, and starts the guest again if the backup had shut it down."
	case kind.restore:
		return " Proxmox removes the half-restored guest. If it is still in the list, delete it in Proxmox."
	}
	return ""
}

// finish records how a job ended, once, and adds it to the audit log.
func (s *Service) finish(ctx context.Context, id int64, from, state, detail string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var user, action, address, kind, name, subject string
	var guest int
	err := s.db.QueryRowContext(ctx, `UPDATE jobs SET state = ?, detail = ?, finished_at = ? WHERE id = ? AND state = ?
		RETURNING user, action, address, guest_kind, guest_id, guest_name, subject`, state, detail, time.Now().Unix(), id, from).
		Scan(&user, &action, &address, &kind, &guest, &name, &subject)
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
	s.audit(ctx, user, actions[action].audit, targetText(address, kind, guest, name, action, subject), result)
}
