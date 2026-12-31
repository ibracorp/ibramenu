package proxmox

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

// CantSnapshot means that Proxmox cannot take a snapshot of a guest as it is
// set up. Its text says why that usually is and what to do about it, for
// the person.
type CantSnapshot struct {
	// Kind is "vm" or "container".
	Kind string
}

func (e CantSnapshot) Error() string {
	if e.Kind == "container" {
		return "Proxmox can't take snapshots of this container. That usually means its disk is on storage without snapshot support, " +
			"such as a directory or plain LVM, or the container has a bind mount. To allow snapshots, move its disk to ZFS, LVM-thin, Btrfs or Ceph storage " +
			"(in Proxmox: Resources, Volume Action, Move Storage), or remove the bind mount."
	}
	return "Proxmox can't take snapshots of this virtual machine. That usually means one of its disks is in raw format on storage without snapshot support, " +
		"such as a directory or plain LVM. To allow snapshots, move that disk to ZFS, LVM-thin or Ceph storage, or to a directory in qcow2 format " +
		"(in Proxmox: Hardware, Disk Action, Move Storage)."
}

// rawNoSnapshot is how a task of Proxmox says the same.
const rawNoSnapshot = "snapshot feature is not available"

// snapshotFailure puts the explanation in place of Proxmox's own words for
// a snapshot that failed because the guest cannot have one.
func snapshotFailure(action, kind, detail string) string {
	if action == "snapshot" && strings.Contains(detail, rawNoSnapshot) {
		return CantSnapshot{kind}.Error()
	}
	return detail
}

// IsCantSnapshot reports whether the detail of a failed action is the
// explanation of CantSnapshot.
func IsCantSnapshot(detail string) bool {
	return detail == CantSnapshot{"container"}.Error() || detail == CantSnapshot{"vm"}.Error()
}

// canSnapshot asks Proxmox whether the guest at an address of the API can
// have a snapshot. known is false if Proxmox did not say: the token may not
// ask, or the server did not answer.
func (c *Client) canSnapshot(ctx context.Context, api string) (can, known bool) {
	var answer struct {
		HasFeature json.RawMessage `json:"hasFeature"`
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.get(ctx, api+"/feature?feature=snapshot", &answer); err != nil {
		return false, false
	}
	// Proxmox writes yes and no as 1 and 0. Anything else is not an answer.
	switch strings.Trim(string(answer.HasFeature), `"`) {
	case "1", "true":
		return true, true
	case "0", "false":
		return false, true
	}
	return false, false
}

// BackupStorages names the storage that holds backups and is available on
// at least one node, over all connected servers. It only reads, and
// remembers the answer for a couple of minutes.
func (s *Service) BackupStorages(ctx context.Context) []string {
	checks := &s.snapshotChecks
	checks.mu.Lock()
	defer checks.mu.Unlock()
	if checks.storages != nil && time.Since(checks.storagesAt) < snapshotChecksLife {
		return checks.storages
	}
	names := []string{}
	connections, err := s.List(ctx)
	if err != nil {
		return names
	}
	whole := true
	for _, connection := range connections {
		client, err := s.client(ctx, connection.ID)
		if err != nil {
			whole = false
			continue
		}
		var resources []resource
		limited, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = client.get(limited, "/cluster/resources?type=storage", &resources)
		cancel()
		client.Close()
		if err != nil {
			whole = false
			continue
		}
		for _, r := range resources {
			if r.Type == "storage" && r.Status == "available" && r.holdsBackups() && !slices.Contains(names, r.Storage) {
				names = append(names, r.Storage)
			}
		}
	}
	slices.Sort(names)
	if whole {
		checks.storages, checks.storagesAt = names, time.Now()
	}
	return names
}

// snapshotChecksLife is how long an answer of Proxmox about a guest is kept.
// Moving a disk changes it, which is rare.
const snapshotChecksLife = 2 * time.Minute

type snapshotCheck struct {
	at   time.Time
	cant error
}

type snapshotChecks struct {
	mu    sync.Mutex
	known map[[2]int64]snapshotCheck
	// The storage that holds backups, and when it was read.
	storages   []string
	storagesAt time.Time
}

// SnapshotProblem returns a CantSnapshot if Proxmox says that it cannot take
// a snapshot of a guest, and nil if it can or did not say. It only reads,
// and remembers the answer for a couple of minutes, because pages ask often.
func (s *Service) SnapshotProblem(ctx context.Context, id int64, guestID int) error {
	key := [2]int64{id, int64(guestID)}
	checks := &s.snapshotChecks
	checks.mu.Lock()
	defer checks.mu.Unlock()
	if check, ok := checks.known[key]; ok && time.Since(check.at) < snapshotChecksLife {
		return check.cant
	}
	var cant error
	if client, err := s.client(ctx, id); err == nil {
		defer client.Close()
		limited, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if guest, err := client.guest(limited, guestID); err == nil && guest.Node != "" && !guest.Template {
			if can, known := client.canSnapshot(limited, guestAPI(guest.Node, guest.Kind, guest.ID)); !known {
				return nil
			} else if !can {
				cant = CantSnapshot{guest.Kind}
			}
		} else {
			return nil
		}
	} else {
		return nil
	}
	if checks.known == nil {
		checks.known = map[[2]int64]snapshotCheck{}
	}
	checks.known[key] = snapshotCheck{time.Now(), cant}
	return cant
}
