package proxmox

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	ErrNoBackup = CreateProblem("That backup is no longer on the storage. Refresh the list and choose another one.")
	// What the setup command gives the create token since restoring was added.
	ErrRestoreRights = CreateProblem("Proxmox won't let the create token read this backup. It needs the VM.Backup privilege, which earlier versions of IBRAMENU didn't ask for. " +
		"Open \"Change permissions\" for this server, generate the command again with \"Create guests\" ticked, and run it on Proxmox.")
	ErrPrivileged = CreateProblem("This is a backup of a privileged container, and Proxmox only lets root restore those. Restore it in Proxmox itself.")
)

// RestoreOrder is a backup that a person wants back, as a new guest.
type RestoreOrder struct {
	// Volume is the backup, as Backups names it.
	Volume string
	// NewID is the ID of the guest that the backup becomes. It must be free:
	// IBRAMENU never restores over a guest that exists.
	NewID int
	// Storage holds the disks of the new guest.
	Storage string
}

// Restore asks a server to restore a backup of a guest as a new guest, for
// user. The guest that was backed up is not changed, and the new one is not
// started. It returns as soon as Proxmox has accepted the task. The job is
// followed from then on by Watch, like the jobs of Act.
func (s *Service) Restore(ctx context.Context, id int64, guestID int, order RestoreOrder, user string) (Job, error) {
	const action = "restore"
	c, err := s.connection(ctx, id)
	if err != nil {
		return Job{}, err
	}
	subject := strconv.Itoa(order.NewID)
	target := targetText(c.Address, "guest", guestID, "", action, subject)
	refuse := func(err error) (Job, error) {
		s.audit(ctx, user, actions[action].audit, target, "refused: "+forLog(err))
		return Job{}, err
	}
	switch {
	case order.NewID < 100 || order.NewID > 999999999:
		return refuse(ErrGuestID)
	case !storagePattern.MatchString(order.Storage):
		return refuse(ErrDiskStorage)
	case !backupVolume.MatchString(order.Volume):
		return refuse(ErrNoBackup)
	}
	creating, err := s.createClient(ctx, id)
	if err != nil {
		return refuse(err)
	}
	defer creating.Close()

	// Which backups the guest has, where it is and what the node offers comes
	// from Proxmox, with the token that only reads, and never from the request.
	reading, err := s.client(ctx, id)
	if err != nil {
		return refuse(err)
	}
	defer reading.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	guest, err := reading.guest(ctx, guestID)
	if err != nil {
		return refuse(saved(err))
	}
	target = targetText(c.Address, guest.Kind, guest.ID, guest.Name, action, subject)
	if guest.Node == "" || guest.Status == "unknown" {
		return refuse(ErrNodeOff)
	}
	backups, err := reading.guestBackups(ctx, guest)
	if err != nil {
		return refuse(saved(err))
	}
	if !slices.ContainsFunc(backups, func(b Backup) bool { return b.Volume == order.Volume }) {
		return refuse(ErrNoBackup)
	}
	var resources []resource
	if err := reading.get(ctx, "/cluster/resources", &resources); err != nil {
		return refuse(saved(err))
	}
	content := "images"
	if guest.Kind == "container" {
		content = "rootdir"
	}
	if !slices.ContainsFunc(resources, func(r resource) bool {
		return r.Type == "storage" && r.Storage == order.Storage && r.Node == guest.Node && r.Status == "available" && hasContent(r, content)
	}) {
		return refuse(ErrDiskStorage)
	}
	// The ID must be free in the whole cluster, also on nodes that are off.
	if slices.ContainsFunc(resources, func(r resource) bool { return (r.Type == "qemu" || r.Type == "lxc") && int(r.VMID) == order.NewID }) {
		return refuse(ErrIDTaken)
	}

	// From here on the job is finished even if the person's browser goes away.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	job, err := s.begin(ctx, Job{ConnectionID: id, Address: c.Address, User: user, Action: action, Subject: subject,
		GuestID: guest.ID, GuestName: guest.Name, GuestKind: guest.Kind}, guest.Node)
	if errors.Is(err, ErrBusy) {
		return refuse(err)
	} else if err != nil {
		return Job{}, err
	}

	// "unique" gives the new guest network cards of its own, so that it can
	// run beside the guest that was backed up. Neither call can replace a
	// guest: without "force", Proxmox refuses an ID that is taken.
	node := "/nodes/" + url.PathEscape(guest.Node)
	var upid string
	if guest.Kind == "container" {
		err = creating.change(ctx, http.MethodPost, node+"/lxc", url.Values{"vmid": {subject}, "ostemplate": {order.Volume},
			"restore": {"1"}, "storage": {order.Storage}, "unique": {"1"}}, &upid)
	} else {
		err = creating.change(ctx, http.MethodPost, node+"/qemu", url.Values{"vmid": {subject}, "archive": {order.Volume},
			"storage": {order.Storage}, "unique": {"1"}}, &upid)
	}
	if err == nil && !strings.HasPrefix(upid, "UPID:") {
		err = ErrNotProxmox
	}
	if err != nil {
		return Job{}, s.notAccepted(ctx, job, target, restoring(err))
	}
	return s.accepted(ctx, job, upid, target, "requested, from "+order.Volume)
}

// restoring explains why Proxmox would not start a restore.
func restoring(err error) error {
	var refused forbidden
	if errors.As(err, &refused) {
		switch {
		case strings.Contains(refused.reason, "Sys.Modify"):
			return ErrPrivileged
		case strings.Contains(refused.reason, "VM.Backup"):
			return ErrRestoreRights
		}
	}
	return creating(err)
}
