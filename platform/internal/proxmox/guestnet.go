package proxmox

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
)

// How long the hardware addresses of a connection's guests are remembered.
// They change only when someone edits a guest's network.
const guestNetsLife = 5 * time.Minute

// guestAddresses remembers, for each connection, the hardware addresses of
// its guests by guest ID.
type guestAddresses struct {
	mu    sync.Mutex
	known map[int64]guestNets
}

type guestNets struct {
	at   time.Time
	macs map[int][]string
}

var macPattern = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

// configMACs reads the hardware addresses out of a guest's settings. A
// virtual machine has "net0: virtio=BC:24:11:2E:C5:4A,bridge=vmbr0", and a
// container has "net0: name=eth0,bridge=vmbr0,hwaddr=BC:24:11:2E:C5:4B".
func configMACs(config map[string]any) []string {
	var macs []string
	for key, value := range config {
		text, ok := value.(string)
		if !ok || !strings.HasPrefix(key, "net") {
			continue
		}
		for _, part := range strings.Split(text, ",") {
			_, mac, _ := strings.Cut(part, "=")
			if mac = strings.ToLower(mac); macPattern.MatchString(mac) && !slices.Contains(macs, mac) {
				macs = append(macs, mac)
			}
		}
	}
	slices.Sort(macs)
	return macs
}

// guestNets reads the settings of every guest, a few at a time. A guest
// whose settings cannot be read is left out.
func (c *Client) guestNets(ctx context.Context, guests []Guest) map[int][]string {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		macs = map[int][]string{}
		turn = make(chan struct{}, 6)
	)
	for _, guest := range guests {
		kind := "qemu"
		if guest.Kind == "container" {
			kind = "lxc"
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer guard.Recover("reading a guest's network cards", nil)
			turn <- struct{}{}
			defer func() { <-turn }()
			var config map[string]any
			if err := c.get(ctx, fmt.Sprintf("/nodes/%s/%s/%d/config", guest.Node, kind, guest.ID), &config); err != nil {
				return
			}
			if found := configMACs(config); len(found) > 0 {
				mu.Lock()
				macs[guest.ID] = found
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return macs
}

// GuestMACs returns the hardware addresses of a connection's guests, by
// guest ID. They are read from Proxmox at most every few minutes. fresh
// reads them now if they are older than a few seconds: for when a Linux
// server has appeared that matches no guest yet.
func (s *Service) GuestMACs(ctx context.Context, id int64, guests []Guest, fresh bool) map[int][]string {
	a := &s.addresses
	// One reader at a time, so that a page that many people open asks
	// Proxmox once.
	a.mu.Lock()
	defer a.mu.Unlock()
	life := guestNetsLife
	if fresh {
		life = 15 * time.Second
	}
	if nets, ok := a.known[id]; ok && time.Since(nets.at) < life {
		return nets.macs
	}
	client, err := s.client(ctx, id)
	if err != nil {
		return a.known[id].macs
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	macs := client.guestNets(ctx, guests)
	if a.known == nil {
		a.known = map[int64]guestNets{}
	}
	a.known[id] = guestNets{at: time.Now(), macs: macs}
	return macs
}

// ForgetGuestNets makes the next GuestMACs of a connection read Proxmox
// again. Call it after a guest was made or its network was changed.
func (s *Service) ForgetGuestNets(id int64) {
	s.addresses.mu.Lock()
	defer s.addresses.mu.Unlock()
	delete(s.addresses.known, id)
}

// GuestAddresses is one guest of a connection with its hardware addresses.
type GuestAddresses struct {
	Connection int64
	Guest      Guest
	MACs       []string
}

// AllGuestAddresses returns the guests of every connection that answers,
// with their hardware addresses. A connection that does not answer is left
// out. fresh is as for GuestMACs.
func (s *Service) AllGuestAddresses(ctx context.Context, fresh bool) []GuestAddresses {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM proxmox_connections ORDER BY id")
	if err != nil {
		return nil
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	var all []GuestAddresses
	for _, id := range ids {
		all = append(all, s.GuestAddressesOf(ctx, id, fresh)...)
	}
	return all
}

// GuestAddressesOf returns the guests of one connection with their hardware
// addresses, or nothing if it does not answer. fresh is as for GuestMACs.
func (s *Service) GuestAddressesOf(ctx context.Context, id int64, fresh bool) []GuestAddresses {
	guests, err := s.guests(ctx, id)
	if err != nil {
		return nil
	}
	macs := s.GuestMACs(ctx, id, guests, fresh)
	var all []GuestAddresses
	for _, guest := range guests {
		if len(macs[guest.ID]) > 0 {
			all = append(all, GuestAddresses{Connection: id, Guest: guest, MACs: macs[guest.ID]})
		}
	}
	return all
}

// guests lists the guests of a connection, and nothing else about it.
func (s *Service) guests(ctx context.Context, id int64) ([]Guest, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var resources []resource
	if err := client.get(ctx, "/cluster/resources?type=vm", &resources); err != nil {
		return nil, err
	}
	var guests []Guest
	for _, r := range resources {
		if r.Type == "qemu" || r.Type == "lxc" {
			guests = append(guests, r.guest())
		}
	}
	return guests, nil
}
