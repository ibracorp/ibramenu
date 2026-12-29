package pbs

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// Contents is what a datastore holds: its backups, grouped by what was
// backed up, and whether each one was verified.
type Contents struct {
	Groups []Group `json:"groups"`
	// How many backups there are in all, and how their last verification went.
	Snapshots  int `json:"snapshots"`
	Verified   int `json:"verified"`
	Failed     int `json:"failed"`
	Unverified int `json:"unverified"`
	// Skipped names the namespaces that could not be read.
	Skipped []string `json:"skipped,omitempty"`
}

// Group is every backup of one guest or one computer.
type Group struct {
	// Namespace is empty for the top of the datastore.
	Namespace string `json:"namespace,omitempty"`
	// Kind is "vm", "ct" or "host".
	Kind string `json:"kind"`
	// ID is the guest's number in Proxmox VE, or the name of a computer.
	ID    string `json:"id"`
	Owner string `json:"owner,omitempty"`
	// Note is the first line of the newest backup's notes. Proxmox VE puts
	// the guest's name there.
	Note       string `json:"note,omitempty"`
	Count      int    `json:"count"`
	LastBackup int64  `json:"lastBackup"`
	Verified   int    `json:"verified"`
	Failed     int    `json:"failed"`
	Unverified int    `json:"unverified"`
	// Snapshots are the newest backups first, at most snapshotLimit of them.
	Snapshots []Snapshot `json:"snapshots"`
}

// Snapshot is one backup.
type Snapshot struct {
	Time int64 `json:"time"`
	// Size is the size as the guest sees it, before deduplication.
	Size int64 `json:"size,omitempty"`
	// Verify is "ok", "failed", or empty if it was never verified.
	Verify     string `json:"verify,omitempty"`
	VerifiedAt int64  `json:"verifiedAt,omitempty"`
	// Protected backups are never pruned.
	Protected bool   `json:"protected,omitempty"`
	Encrypted bool   `json:"encrypted,omitempty"`
	Note      string `json:"note,omitempty"`
}

const (
	// More backups than this of one group are counted but not listed.
	snapshotLimit = 100
	// More namespaces than this are not read, and named as skipped.
	namespaceLimit = 200
)

var storePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)

// Contents reads the backups of one datastore of a connected server. On a
// large datastore this takes the server a while.
func (s *Service) Contents(ctx context.Context, id int64, store string) (Contents, error) {
	if !storePattern.MatchString(store) {
		return Contents{}, ErrNoStore
	}
	client, err := s.client(ctx, id)
	if err != nil {
		return Contents{}, err
	}
	defer client.close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	contents, err := client.contents(ctx, store)
	return contents, saved(err)
}

func (c *client) contents(ctx context.Context, store string) (Contents, error) {
	base := "/admin/datastore/" + url.PathEscape(store)
	// Namespaces came with version 2.2. The top of the datastore is always read.
	namespaces := []string{""}
	var listed []struct {
		NS string `json:"ns"`
	}
	if _, err := c.optional(ctx, base+"/namespace", nil, &listed); err != nil {
		return Contents{}, err
	}
	for _, l := range listed {
		if l.NS != "" && !slices.Contains(namespaces, l.NS) {
			namespaces = append(namespaces, l.NS)
		}
	}
	slices.Sort(namespaces)

	contents := Contents{Groups: []Group{}}
	groups := map[string]*Group{}
	var order []string
	for i, namespace := range namespaces {
		if i >= namespaceLimit {
			contents.Skipped = append(contents.Skipped, proxmox.Clean(namespace))
			continue
		}
		var snapshots []struct {
			Type         string `json:"backup-type"`
			ID           string `json:"backup-id"`
			Time         int64  `json:"backup-time"`
			Comment      string `json:"comment"`
			Size         int64  `json:"size"`
			Owner        string `json:"owner"`
			Protected    bool   `json:"protected"`
			Fingerprint  string `json:"fingerprint"`
			Verification *struct {
				UPID  string `json:"upid"`
				State string `json:"state"`
			} `json:"verification"`
		}
		query := url.Values{}
		if namespace != "" {
			query.Set("ns", namespace)
		}
		if err := c.get(ctx, base+"/snapshots", query, &snapshots); err != nil {
			// The top must be readable. A namespace below it may be closed
			// to this token.
			if namespace != "" && (errors.Is(err, ErrForbidden) || errors.As(err, new(Answered))) {
				contents.Skipped = append(contents.Skipped, proxmox.Clean(namespace))
				continue
			}
			var answered Answered
			if errors.As(err, &answered) && i == 0 && strings.Contains(strings.ToLower(answered.Reason), "datastore") {
				return Contents{}, ErrNoStore
			}
			return Contents{}, err
		}
		for _, snap := range snapshots {
			key := namespace + "\x00" + snap.Type + "\x00" + snap.ID
			group := groups[key]
			if group == nil {
				group = &Group{Namespace: proxmox.Clean(namespace), Kind: proxmox.Clean(snap.Type), ID: proxmox.Clean(snap.ID), Owner: proxmox.Clean(snap.Owner)}
				groups[key] = group
				order = append(order, key)
			}
			one := Snapshot{Time: snap.Time, Size: snap.Size, Protected: snap.Protected, Encrypted: snap.Fingerprint != "", Note: proxmox.Clean(snap.Comment)}
			group.Count++
			contents.Snapshots++
			switch {
			case snap.Verification == nil:
				group.Unverified++
				contents.Unverified++
			case snap.Verification.State == "ok":
				one.Verify, one.VerifiedAt = "ok", upidTime(snap.Verification.UPID)
				group.Verified++
				contents.Verified++
			default:
				one.Verify, one.VerifiedAt = "failed", upidTime(snap.Verification.UPID)
				group.Failed++
				contents.Failed++
			}
			group.Snapshots = append(group.Snapshots, one)
		}
	}
	for _, key := range order {
		group := groups[key]
		slices.SortFunc(group.Snapshots, func(a, b Snapshot) int { return int(b.Time - a.Time) })
		group.LastBackup, group.Note = group.Snapshots[0].Time, group.Snapshots[0].Note
		if len(group.Snapshots) > snapshotLimit {
			group.Snapshots = group.Snapshots[:snapshotLimit]
		}
		contents.Groups = append(contents.Groups, *group)
	}
	// Guests by number, then computers by name, each namespace together.
	slices.SortFunc(contents.Groups, func(a, b Group) int {
		if c := strings.Compare(a.Namespace, b.Namespace); c != 0 {
			return c
		}
		if c := kindOrder(a.Kind) - kindOrder(b.Kind); c != 0 {
			return c
		}
		if len(a.ID) != len(b.ID) {
			return len(a.ID) - len(b.ID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return contents, nil
}

func kindOrder(kind string) int {
	switch kind {
	case "vm":
		return 0
	case "ct":
		return 1
	}
	return 2
}
