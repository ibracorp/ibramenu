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
}

// Storage is a place for disks, backups and images.
type Storage struct {
	Name string `json:"name"`
	// Node is empty for storage that all nodes share.
	Node   string `json:"node"`
	Kind   string `json:"kind"` // such as "dir", "lvmthin" or "zfspool"
	Active bool   `json:"active"`
	Used   int64  `json:"used"`
	Total  int64  `json:"total"`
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
	Type, Node, Name, Status, Storage, PluginType string
	VMID, CPU, MaxCPU, Mem, MaxMem, Disk, MaxDisk number
	Uptime, Template, Shared                      number
}

// Inventory reads the nodes, guests and storage with one request.
func (c *Client) Inventory(ctx context.Context) (Inventory, error) {
	var resources []resource
	if err := c.get(ctx, "/cluster/resources", &resources); err != nil {
		return Inventory{}, err
	}
	// Empty lists, not null, so the web interface can count on them.
	inventory := Inventory{Nodes: []Node{}, Guests: []Guest{}, Storage: []Storage{}}
	shared := map[string]bool{}
	for _, r := range resources {
		switch r.Type {
		case "node":
			inventory.Nodes = append(inventory.Nodes, Node{
				Name: r.Node, Online: r.Status == "online", CPU: float64(r.CPU), CPUs: int(r.MaxCPU),
				Memory: int64(r.Mem), MaxMemory: int64(r.MaxMem), Uptime: int64(r.Uptime),
			})
		case "qemu", "lxc":
			kind := "vm"
			if r.Type == "lxc" {
				kind = "container"
			}
			inventory.Guests = append(inventory.Guests, Guest{
				ID: int(r.VMID), Name: r.Name, Kind: kind, Node: r.Node, Status: r.Status, Template: r.Template != 0,
				CPU: float64(r.CPU), CPUs: int(r.MaxCPU), Memory: int64(r.Mem), MaxMemory: int64(r.MaxMem), Uptime: int64(r.Uptime),
			})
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
				Name: r.Storage, Node: node, Kind: r.PluginType, Active: r.Status == "available",
				Used: int64(r.Disk), Total: int64(r.MaxDisk),
			})
		}
	}
	slices.SortFunc(inventory.Nodes, func(a, b Node) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(inventory.Guests, func(a, b Guest) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(inventory.Storage, func(a, b Storage) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Node, b.Node))
	})
	return inventory, nil
}
