package proxmox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The limits of what a guest can be resized to, beyond what its node has.
const (
	minMemoryMB = 64
	maxDiskGB   = 16384
)

var (
	ErrResizeTemplate = CreateProblem("This is a template, so its size isn't changed here. Change it in Proxmox, or set the size when you create a guest from it.")
	ErrResizeNothing  = CreateProblem("Nothing to change: the guest already has this processor, memory and disk.")
	ErrResizeSockets  = CreateProblem("This virtual machine has more than one processor socket, so change its processor in Proxmox.")
	ErrResizeShrink   = CreateProblem("A disk can only grow. Proxmox can't make one smaller.")
	ErrResizeNoDisk   = CreateProblem("IBRAMENU couldn't tell which disk this guest starts from, so grow its disk in Proxmox.")
)

// GuestSize is how large a guest is, and how large it could be.
type GuestSize struct {
	// Kind is "vm" or "container".
	Kind    string `json:"kind"`
	Running bool   `json:"running"`
	// Cores is the number of processor cores of the guest. For a container
	// with no limit it is the number the node has.
	Cores    int `json:"cores"`
	MemoryMB int `json:"memoryMb"`
	// Disk is the disk the guest starts from, such as scsi0, or rootfs for
	// a container. Empty if it could not be told. DiskStorage is where it is.
	Disk        string `json:"disk"`
	DiskStorage string `json:"diskStorage"`
	DiskGB      int    `json:"diskGb"`
	// Sockets is more than 1 for a virtual machine whose processor
	// IBRAMENU does not change.
	Sockets int `json:"sockets"`
	// MaxCores and MaxMemoryMB are what the node has.
	MaxCores    int `json:"maxCores"`
	MaxMemoryMB int `json:"maxMemoryMb"`
	// PendingCores and PendingMemoryMB are set while Proxmox holds a change
	// back until the virtual machine is restarted.
	PendingCores    int `json:"pendingCores,omitempty"`
	PendingMemoryMB int `json:"pendingMemoryMb,omitempty"`
	// Confirm is what the person types before the disk grows: the guest's name.
	Confirm string `json:"confirm"`
}

// SizeOrder is the size a person asks for. A value of 0 leaves that part as it is.
type SizeOrder struct {
	Cores, MemoryMB, DiskGB int
	// Confirm is the name of the guest as the person typed it. It is needed
	// when the disk grows, because that cannot be undone.
	Confirm string
}

// gigabytes reads the size of a disk from its line in the settings of a
// guest. A part of a gigabyte counts as a whole one, so that the size shown
// is never more than the disk has.
func gigabytes(line string) int {
	size := sizePattern.FindStringSubmatch(line)
	if size == nil {
		return 0
	}
	n, _ := strconv.Atoi(size[1])
	switch size[2] {
	case "T":
		return n << 10
	case "G":
		return n
	case "M":
		return n >> 10
	default:
		return 0
	}
}

// memoryMB reads the memory of a guest from its settings.
func memoryMB(value string) int {
	if n, err := strconv.Atoi(value); err == nil {
		return n
	}
	// A newer form: current=4096,...
	for _, part := range strings.Split(value, ",") {
		if text, found := strings.CutPrefix(part, "current="); found {
			n, _ := strconv.Atoi(text)
			return n
		}
	}
	return 0
}

// size reads how large a guest is now. resources is Proxmox's list of
// everything, for what the guest's node has.
func (c *Client) size(ctx context.Context, guest Guest, resources []resource) (GuestSize, error) {
	config, err := c.config(ctx, guest.Node, guest.Kind, guest.ID)
	if err != nil {
		return GuestSize{}, err
	}
	size := GuestSize{Kind: guest.Kind, Running: guest.Status == "running", Sockets: 1, Confirm: confirmName(guest)}
	for _, r := range resources {
		if r.Type == "node" && r.Node == guest.Node {
			size.MaxCores, size.MaxMemoryMB = int(r.MaxCPU), int(int64(r.MaxMem)>>20)
		}
	}
	size.MemoryMB = memoryMB(config["memory"])
	cores, _ := strconv.Atoi(config["cores"])
	if guest.Kind == "container" {
		if size.MemoryMB == 0 {
			size.MemoryMB = 512 // what Proxmox gives a container that names none
		}
		if size.Cores = cores; cores == 0 {
			size.Cores = size.MaxCores // no limit
		}
		if rootfs := config["rootfs"]; rootfs != "" {
			size.Disk, size.DiskGB = "rootfs", gigabytes(rootfs)
			size.DiskStorage, _, _ = strings.Cut(rootfs, ":")
		}
	} else {
		if sockets, _ := strconv.Atoi(config["sockets"]); sockets > 1 {
			size.Sockets = sockets
		}
		size.Cores = max(1, cores) * size.Sockets
		if size.MemoryMB == 0 {
			size.MemoryMB = 512
		}
		// The same disk that a new machine is grown by: see vmTemplate.
		if from, err := c.vmTemplate(ctx, guest.Node, guest.ID); err == nil && from.disk != "" {
			size.Disk, size.DiskGB = from.disk, gigabytes(config[from.disk])
			size.DiskStorage, _, _ = strings.Cut(config[from.disk], ":")
		}
	}
	if !storagePattern.MatchString(size.DiskStorage) {
		size.DiskStorage = ""
	}
	// What Proxmox holds back until the next restart. Not being able to read
	// it must not hide the size.
	var pending []struct {
		Key     string
		Pending any
	}
	if err := c.get(ctx, guestAPI(guest.Node, guest.Kind, guest.ID)+"/pending", &pending); err == nil {
		for _, one := range pending {
			if one.Pending == nil {
				continue
			}
			text := fmt.Sprint(one.Pending)
			switch one.Key {
			case "cores":
				if n, err := strconv.Atoi(text); err == nil && n*size.Sockets != size.Cores {
					size.PendingCores = n * size.Sockets
				}
			case "memory":
				if n := memoryMB(text); n != 0 && n != size.MemoryMB {
					size.PendingMemoryMB = n
				}
			}
		}
	}
	return size, nil
}

// guestAndSize looks a guest up and reads its size, with the read-only token.
func (s *Service) guestAndSize(ctx context.Context, id int64, guestID int) (Guest, GuestSize, error) {
	reading, err := s.client(ctx, id)
	if err != nil {
		return Guest{}, GuestSize{}, err
	}
	defer reading.Close()
	var resources []resource
	if err := reading.get(ctx, "/cluster/resources", &resources); err != nil {
		return Guest{}, GuestSize{}, saved(err)
	}
	var guest Guest
	for _, r := range resources {
		if (r.Type == "qemu" || r.Type == "lxc") && int(r.VMID) == guestID {
			guest = r.guest()
		}
	}
	switch {
	case guest.ID == 0:
		return Guest{}, GuestSize{}, ErrNoGuest
	case guest.Node == "" || guest.Status == "unknown":
		return guest, GuestSize{}, ErrNodeOff
	case guest.Template:
		return guest, GuestSize{}, ErrResizeTemplate
	}
	size, err := reading.size(ctx, guest, resources)
	return guest, size, saved(err)
}

// GuestSize reads the processor, memory and disk of a guest. It only reads.
func (s *Service) GuestSize(ctx context.Context, id int64, guestID int) (GuestSize, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, size, err := s.guestAndSize(ctx, id, guestID)
	return size, err
}

// GrowsDisk reports whether an order would make the disk of a guest larger,
// which cannot be undone. The server asks for the password again if so.
func (o SizeOrder) GrowsDisk() bool { return o.DiskGB != 0 }

// Resize changes the processor, memory and disk of a guest, for user, with
// the create token. Processor and memory are changed at once; Proxmox holds
// them back for a running virtual machine until it is restarted. A disk only
// grows, and its job is followed by Watch until Proxmox has finished.
func (s *Service) Resize(ctx context.Context, id int64, guestID int, order SizeOrder, user string) (Job, error) {
	const action = "resize"
	c, err := s.connection(ctx, id)
	if err != nil {
		return Job{}, err
	}
	target := targetText(c.Address, "guest", guestID, "", action, "")
	refuse := func(err error) (Job, error) {
		s.audit(ctx, user, actions[action].audit, target, "refused: "+forLog(err))
		return Job{}, err
	}
	creator, err := s.createClient(ctx, id)
	if err != nil {
		return refuse(err)
	}
	defer creator.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// Where the guest is and how large it is comes from Proxmox, never from the request.
	guest, now, err := s.guestAndSize(ctx, id, guestID)
	if guest.ID != 0 {
		target = targetText(c.Address, guest.Kind, guest.ID, guest.Name, action, "")
	}
	if err != nil {
		return refuse(err)
	}

	// Only what differs from now is sent to Proxmox.
	settings := url.Values{}
	var parts []string
	if order.Cores != 0 && order.Cores != now.Cores {
		switch {
		case now.Sockets > 1:
			return refuse(ErrResizeSockets)
		case order.Cores < 1 || now.MaxCores > 0 && order.Cores > now.MaxCores:
			return refuse(CreateProblem(fmt.Sprintf("Choose 1 to %d CPU cores: that is what node %s has.", max(1, now.MaxCores), guest.Node)))
		}
		settings.Set("cores", strconv.Itoa(order.Cores))
		parts = append(parts, plural(order.Cores, "CPU core"))
	}
	if order.MemoryMB != 0 && order.MemoryMB != now.MemoryMB {
		if order.MemoryMB < minMemoryMB || now.MaxMemoryMB > 0 && order.MemoryMB > now.MaxMemoryMB {
			return refuse(CreateProblem(fmt.Sprintf("Choose %d to %d MB of memory: node %s has no more.", minMemoryMB, max(minMemoryMB, now.MaxMemoryMB), guest.Node)))
		}
		settings.Set("memory", strconv.Itoa(order.MemoryMB))
		parts = append(parts, strconv.Itoa(order.MemoryMB)+" MB memory")
	}
	grow := order.DiskGB != 0 && order.DiskGB != now.DiskGB
	if grow {
		switch {
		case now.Disk == "" || now.DiskGB == 0:
			return refuse(ErrResizeNoDisk)
		case order.DiskGB < now.DiskGB:
			return refuse(ErrResizeShrink)
		case order.DiskGB > maxDiskGB:
			return refuse(CreateProblem(fmt.Sprintf("A disk can be up to %d GB here. Grow it further in Proxmox.", maxDiskGB)))
		case order.Confirm != confirmName(guest):
			return refuse(ErrConfirm)
		}
		parts = append(parts, fmt.Sprintf("disk %s from %d to %d GB", now.Disk, now.DiskGB, order.DiskGB))
	}
	if len(parts) == 0 {
		return refuse(ErrResizeNothing)
	}
	subject := "to " + strings.Join(parts, ", ")
	target = targetText(c.Address, guest.Kind, guest.ID, guest.Name, action, subject)

	// From here on the job is finished even if the person's browser goes away.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()
	job, err := s.begin(ctx, Job{ConnectionID: id, Address: c.Address, User: user, Action: action, Subject: subject,
		GuestID: guest.ID, GuestName: guest.Name, GuestKind: guest.Kind}, guest.Node)
	if errors.Is(err, ErrBusy) {
		return refuse(err)
	} else if err != nil {
		return Job{}, err
	}
	api := guestAPI(guest.Node, guest.Kind, guest.ID)
	if len(settings) > 0 {
		// Nothing but what changes is sent: see ForgetSetupKey for what else can happen.
		var done any // Proxmox answers with nothing
		if err := creator.change(ctx, http.MethodPut, api+"/config", settings, &done); err != nil {
			return Job{}, s.notAccepted(ctx, job, target, creating(err))
		}
	}
	if !grow {
		s.finish(ctx, job.ID, "starting", "ok", "")
		return s.JobByID(ctx, job.ID)
	}
	var answer any
	err = creator.change(ctx, http.MethodPut, api+"/resize", url.Values{"disk": {now.Disk}, "size": {strconv.Itoa(order.DiskGB) + "G"}}, &answer)
	if err != nil {
		err = creating(err)
		if len(settings) > 0 {
			err = CreateProblem("The processor and memory were changed, but the disk wasn't. " + forLog(err))
		}
		return Job{}, s.notAccepted(ctx, job, target, err)
	}
	// Growing a disk is a task on one version of Proxmox and immediate on another.
	if upid, ok := answer.(string); ok && strings.HasPrefix(upid, "UPID:") {
		return s.accepted(ctx, job, upid, target, "requested")
	}
	s.finish(ctx, job.ID, "starting", "ok", "")
	return s.JobByID(ctx, job.ID)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
