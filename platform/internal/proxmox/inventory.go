package proxmox

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Inventory is what a Proxmox server or cluster holds.
type Inventory struct {
	Nodes   []Node    `json:"nodes"`
	Guests  []Guest   `json:"guests"`
	Storage []Storage `json:"storage"`
	// BackupJobs are the scheduled backups. BackupProblem says why they could
	// not be read, and then nothing is known about which guests have a backup.
	BackupJobs    []BackupJob `json:"backupJobs"`
	BackupProblem string      `json:"backupProblem,omitempty"`
}

// BackupJob is a scheduled backup of guests.
type BackupJob struct {
	ID       string `json:"id"`
	Enabled  bool   `json:"enabled"`
	Schedule string `json:"schedule"`
	Storage  string `json:"storage"`
	// Covers says which guests it backs up, in words.
	Covers string `json:"covers"`
	// NextRun is a Unix time, or 0 if Proxmox does not say.
	NextRun int64 `json:"nextRun"`
}

// Node is a machine that runs Proxmox VE.
type Node struct {
	Name   string `json:"name"`
	Online bool   `json:"online"`
	// CPU is the part of the processors in use, from 0 to 1.
	CPU       float64 `json:"cpu"`
	CPUs      int     `json:"cpus"`
	Memory    int64   `json:"memory"` // bytes in use
	MaxMemory int64   `json:"maxMemory"`
	Uptime    int64   `json:"uptime"` // seconds
}

// Guest is a virtual machine or a container.
type Guest struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// Kind is "vm" or "container".
	Kind string `json:"kind"`
	Node string `json:"node"`
	// Status is what Proxmox calls it, such as "running" or "stopped".
	Status    string  `json:"status"`
	Template  bool    `json:"template"`
	CPU       float64 `json:"cpu"`
	CPUs      int     `json:"cpus"`
	Memory    int64   `json:"memory"`
	MaxMemory int64   `json:"maxMemory"`
	Uptime    int64   `json:"uptime"`
	// Tags are the tags the guest has in Proxmox, sorted.
	Tags []string `json:"tags,omitempty"`
	// NoBackup is true if no backup job that is turned on covers the guest.
	// BackupOff is true as well if a job covers it, but every such job is
	// turned off, so that nothing backs it up either.
	NoBackup  bool `json:"noBackup"`
	BackupOff bool `json:"backupOff,omitempty"`
	// HostID and HostName name the Linux server that runs IBRAMENU's agent
	// inside this guest, if there is one.
	HostID   int64  `json:"hostId,omitempty"`
	HostName string `json:"hostName,omitempty"`
	// Self is true if IBRAMENU itself appears to run in this guest, so that
	// the page can warn before it is shut down. It is a best guess.
	Self bool `json:"self,omitempty"`
}

// Storage is a place for disks, backups and images.
type Storage struct {
	Name string `json:"name"`
	// Node is empty for storage that all nodes share.
	Node   string `json:"node"`
	Kind   string `json:"kind"` // such as "dir", "lvmthin" or "zfspool"
	Active bool   `json:"active"`
	// Backups is true if the storage is allowed to hold backups.
	Backups bool  `json:"backups"`
	Used    int64 `json:"used"`
	Total   int64 `json:"total"`
}

// number reads a number that Proxmox may write as a number or as text.
type number float64

func (n *number) UnmarshalJSON(text []byte) error {
	value, err := strconv.ParseFloat(strings.Trim(string(text), `"`), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		value = 0 // a missing detail must not hide the whole inventory
	}
	*n = number(value)
	return nil
}

// resource is one line of Proxmox's list of everything in a cluster.
type resource struct {
	Type, Node, Name, Status, Storage, PluginType, Content string
	Tags, Pool                                             string
	VMID, CPU, MaxCPU, Mem, MaxMem, Disk, MaxDisk          number
	Uptime, Template, Shared                               number
}

// holdsBackups reports whether a storage is allowed to hold backups.
func (r resource) holdsBackups() bool {
	return slices.Contains(strings.Split(r.Content, ","), "backup")
}

func (r resource) guest() Guest {
	kind := "vm"
	if r.Type == "lxc" {
		kind = "container"
	}
	return Guest{
		ID: int(r.VMID), Name: r.Name, Kind: kind, Node: r.Node, Status: r.Status, Template: r.Template != 0,
		CPU: float64(r.CPU), CPUs: int(r.MaxCPU), Memory: int64(r.Mem), MaxMemory: int64(r.MaxMem), Uptime: int64(r.Uptime),
		Tags: tags(r.Tags),
	}
}

// The most tags of one guest that are passed on, and the longest tag. Proxmox
// allows far fewer of both.
const (
	maxTags   = 30
	maxTagLen = 60
)

// tags splits the tags of a guest, which Proxmox writes as "media;prod".
// Older versions also accepted commas and spaces between them.
func tags(text string) []string {
	var list []string
	for _, tag := range strings.FieldsFunc(text, func(r rune) bool { return r == ';' || r == ',' || r == ' ' }) {
		if tag = clean(tag); tag != "" && len(tag) <= maxTagLen && !slices.Contains(list, tag) && len(list) < maxTags {
			list = append(list, tag)
		}
	}
	slices.Sort(list)
	return list
}

// Inventory reads the nodes, guests and storage with one request.
func (c *Client) Inventory(ctx context.Context) (Inventory, error) {
	var resources []resource
	if err := c.get(ctx, "/cluster/resources", &resources); err != nil {
		return Inventory{}, err
	}
	// Empty lists, not null, so the web interface can count on them.
	inventory := Inventory{Nodes: []Node{}, Guests: []Guest{}, Storage: []Storage{}, BackupJobs: []BackupJob{}}
	shared := map[string]bool{}
	// What the backup jobs go by: each guest's pool, and the pools that the
	// token may see.
	placed := places{pool: map[int]string{}, pools: map[string]bool{}}
	for _, r := range resources {
		switch r.Type {
		case "pool":
			placed.pools[r.Pool] = true
		case "node":
			inventory.Nodes = append(inventory.Nodes, Node{
				Name: r.Node, Online: r.Status == "online", CPU: float64(r.CPU), CPUs: int(r.MaxCPU),
				Memory: int64(r.Mem), MaxMemory: int64(r.MaxMem), Uptime: int64(r.Uptime),
			})
		case "qemu", "lxc":
			inventory.Guests = append(inventory.Guests, r.guest())
			placed.pool[int(r.VMID)] = r.Pool
		case "storage":
			node := r.Node
			if r.Shared != 0 {
				// Proxmox lists shared storage once for every node.
				if shared[r.Storage] {
					continue
				}
				shared[r.Storage] = true
				node = ""
			}
			inventory.Storage = append(inventory.Storage, Storage{
				Name: r.Storage, Node: node, Kind: r.PluginType, Active: r.Status == "available", Backups: r.holdsBackups(),
				Used: int64(r.Disk), Total: int64(r.MaxDisk),
			})
		}
	}
	slices.SortFunc(inventory.Nodes, func(a, b Node) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(inventory.Guests, func(a, b Guest) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(inventory.Storage, func(a, b Storage) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Node, b.Node))
	})
	if err := c.backups(ctx, &inventory, placed); err != nil {
		// The rest of the inventory is still worth showing.
		inventory.BackupProblem = "Couldn't read the backup jobs. " + err.Error()
	}
	return inventory, nil
}

// BackupOffLine says that guests are only in backup jobs that are turned off.
// names is their list in words.
func BackupOffLine(guests int, names string) string {
	if guests == 1 {
		return "The only backup job for " + names + " is turned off. Turn it on in Proxmox, under Datacenter, Backup."
	}
	return "The only backup jobs for " + strconv.Itoa(guests) + " guests are turned off: " + names + ". Turn them on in Proxmox, under Datacenter, Backup."
}

// places is where the guests are, as far as a backup job cares.
type places struct {
	// pool is the resource pool of each guest that is in one.
	pool map[int]string
	// pools are the pools that the token may see. A guest's pool is only
	// reported for those.
	pools map[string]bool
}

// backupJob is a scheduled backup as Proxmox lists it.
type backupJob struct {
	ID, Schedule, Storage, VMID, Exclude, Pool, Node string
	All                                              number
	Enabled                                          *number // left out means enabled
	NextRun                                          number  `json:"next-run"`
}

func (j backupJob) enabled() bool { return j.Enabled == nil || *j.Enabled != 0 }

// ids reads a list of guests such as "100, 101".
func ids(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
}

// includes reports whether the job backs up a guest, the way Proxmox chooses
// them (get_included_guests in PVE/VZDump.pm): by pool if the job names one,
// otherwise by its list of guests, otherwise all guests except the excluded
// ones. A job for one node leaves out the guests of the others. sure is false
// if the job goes by a pool whose guests the token may not see.
func (j backupJob) includes(guest Guest, placed places) (included, sure bool) {
	if j.Node != "" && j.Node != guest.Node {
		return false, true
	}
	id := strconv.Itoa(guest.ID)
	switch {
	case j.Pool != "":
		if !placed.pools[j.Pool] {
			return false, false
		}
		return placed.pool[guest.ID] == j.Pool, true
	case j.VMID != "":
		return slices.Contains(ids(j.VMID), id), true
	case j.All != 0:
		return !slices.Contains(ids(j.Exclude), id), true
	}
	return false, true
}

// backups adds the backup jobs, and marks the guests that none of them backs
// up: those that no job covers, and those that only a turned-off job covers.
func (c *Client) backups(ctx context.Context, inventory *Inventory, placed places) error {
	var jobs []backupJob
	if err := c.get(ctx, "/cluster/backup", &jobs); err != nil {
		return err
	}
	// Proxmox works this out itself, including pools and excluded guests.
	// It counts every job, also one that is turned off.
	var uncovered []struct{ VMID number }
	if err := c.get(ctx, "/cluster/backup-info/not-backed-up", &uncovered); err != nil {
		return err
	}
	anyOff := false
	for _, job := range jobs {
		list := func(text string) string { return strings.Join(ids(text), ", ") }
		// In the order in which Proxmox itself reads a job.
		covers := "Nothing"
		switch {
		case job.Pool != "":
			covers = "Pool " + job.Pool
		case job.VMID != "":
			covers = "Guests " + list(job.VMID)
		case job.All != 0 && job.Exclude != "":
			covers = "All guests except " + list(job.Exclude)
		case job.All != 0:
			covers = "All guests"
		}
		if job.Node != "" && covers != "Nothing" {
			covers += " on node " + clean(job.Node)
		}
		anyOff = anyOff || !job.enabled()
		inventory.BackupJobs = append(inventory.BackupJobs, BackupJob{
			ID: job.ID, Enabled: job.enabled(), Schedule: job.Schedule,
			Storage: job.Storage, Covers: covers, NextRun: int64(job.NextRun),
		})
	}
	slices.SortFunc(inventory.BackupJobs, func(a, b BackupJob) int { return cmp.Compare(a.ID, b.ID) })
	for _, guest := range uncovered {
		if i, found := slices.BinarySearchFunc(inventory.Guests, int(guest.VMID), func(g Guest, id int) int { return cmp.Compare(g.ID, id) }); found {
			inventory.Guests[i].NoBackup = true
		}
	}
	if !anyOff {
		return nil
	}
	// The guests that are left are in some job. With a job turned off, that
	// may be the only one: look for a job that is on and includes the guest.
	// Where that can't be told, Proxmox's answer stands.
	for i, guest := range inventory.Guests {
		if guest.NoBackup {
			continue
		}
		on := false
		for _, job := range jobs {
			if !job.enabled() {
				continue
			}
			if included, sure := job.includes(guest, placed); included || !sure {
				on = true
				break
			}
		}
		if !on {
			inventory.Guests[i].NoBackup, inventory.Guests[i].BackupOff = true, true
		}
	}
	return nil
}
