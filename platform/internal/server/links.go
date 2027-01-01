package server

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// A Linux server and a Proxmox guest are the same machine when they share a
// hardware address of a network interface. The agent reports the server's,
// and Proxmox keeps the guest's in its settings. Nothing is saved for this:
// a guest is linked as soon as its agent has called, and unlinked when
// either side is removed.

// How long the guests of all Proxmox servers are remembered for the list of
// Linux servers, which a page asks for every few seconds.
const (
	guestIndexLife  = time.Minute
	guestIndexFresh = 15 * time.Second
)

// guestIndex remembers the guests of all Proxmox servers with their
// hardware addresses.
type guestIndex struct {
	mu     sync.Mutex
	at     time.Time
	guests []proxmox.GuestAddresses
	// changing is until when a guest's state is expected to change,
	// because it was just started, shut down or restarted.
	changing time.Time
}

// allGuests returns every guest that has a hardware address. soon asks
// Proxmox for its guests again if the answer is older than a few seconds.
// fresh also reads the guests' hardware addresses again, which is one
// question to Proxmox for each guest.
func (s *server) allGuests(ctx context.Context, soon, fresh bool) []proxmox.GuestAddresses {
	s.guests.mu.Lock()
	defer s.guests.mu.Unlock()
	life := guestIndexLife
	if soon || fresh || time.Now().Before(s.guests.changing) {
		life = guestIndexFresh
	}
	if s.guests.at.IsZero() || time.Since(s.guests.at) >= life {
		s.guests.guests, s.guests.at = s.proxmox.AllGuestAddresses(ctx, fresh), time.Now()
	}
	return s.guests.guests
}

func hasMACs(host hosts.Host) bool { return host.Facts != nil && len(host.Facts.MACs) > 0 }

// sharesMAC reports whether a Linux server has one of these addresses.
func sharesMAC(host hosts.Host, macs []string) bool {
	return hasMACs(host) && slices.ContainsFunc(macs, func(mac string) bool { return slices.Contains(host.Facts.MACs, mac) })
}

// linkHosts names, on each Linux server, the Proxmox guest that it is. A
// Proxmox server that does not answer leaves its guests unnamed, and never
// keeps the list of Linux servers from showing.
func (s *server) linkHosts(ctx context.Context, list []hosts.Host) {
	defer s.markSelf(list)
	if !slices.ContainsFunc(list, hasMACs) {
		return // no server could match, so Proxmox is not asked
	}
	// The servers with an action token, whose guests can be started,
	// shut down and restarted from the list of Linux servers.
	canAct := map[int64]bool{}
	if connections, err := s.proxmox.List(ctx); err == nil {
		for _, c := range connections {
			canAct[c.ID] = c.ActionTokenID != ""
		}
	}
	// While a server is offline, its guest may have been shut down or
	// started a moment ago, and the page offers Start by the guest's state.
	offline := slices.ContainsFunc(list, func(host hosts.Host) bool { return hasMACs(host) && !host.Connected })
	match := func(fresh bool) (all bool) {
		guests := s.allGuests(ctx, offline, fresh)
		all = true
		for i := range list {
			for _, g := range guests {
				if sharesMAC(list[i], g.MACs) {
					list[i].Guest = &hosts.GuestRef{ConnectionID: g.Connection, Node: g.Guest.Node, ID: g.Guest.ID, Kind: g.Guest.Kind, Name: g.Guest.Name,
						Status: g.Guest.Status, CanAct: canAct[g.Connection]}
					break
				}
			}
			// A physical machine reports no kind of virtual machine, and
			// is not expected to be a guest.
			if list[i].Guest == nil && hasMACs(list[i]) && list[i].Facts.Virtualization != "" {
				all = false
			}
		}
		return all
	}
	// A server that matches nothing may be a guest that was made since
	// Proxmox was asked. Ask again, at most every few seconds.
	if !match(false) {
		match(true)
	}
}

// forgetGuests makes the list of Linux servers ask Proxmox for its guests
// again now, and every few seconds for a while. Call it when a guest was
// started, shut down or restarted: its state changes when Proxmox is done.
func (s *server) forgetGuests() {
	s.guests.mu.Lock()
	defer s.guests.mu.Unlock()
	s.guests.at, s.guests.changing = time.Time{}, time.Now().Add(3*time.Minute)
}

// linkGuests names, on each guest of a connection, the Linux server that
// it is, and marks the guest that IBRAMENU itself runs in.
func (s *server) linkGuests(ctx context.Context, connection int64, guests []proxmox.Guest) {
	m := s.machine()
	list, err := s.hosts.List(ctx)
	if err != nil {
		list = nil
	}
	if len(m.macs) == 0 && !slices.ContainsFunc(list, hasMACs) {
		return // nothing could match, so Proxmox is not asked
	}
	macs := s.proxmox.GuestMACs(ctx, connection, guests, false)
	for i := range guests {
		guests[i].Self = m.inGuest(macs[guests[i].ID], list)
		for _, host := range list {
			if sharesMAC(host, macs[guests[i].ID]) {
				guests[i].HostID, guests[i].HostName = host.ID, host.Name
				break
			}
		}
	}
}

// linkedHost returns the Linux server that a guest is, or false if no
// server with one of the guest's hardware addresses has been added. It asks
// Proxmox for the guest's addresses now, so it is right for a guest that was
// just made.
func (s *server) linkedHost(ctx context.Context, connection int64, guest int) (hosts.Host, bool) {
	list, err := s.hosts.List(ctx)
	if err != nil {
		return hosts.Host{}, false
	}
	s.proxmox.ForgetGuestNets(connection)
	for _, g := range s.proxmox.AllGuestAddresses(ctx, true) {
		if g.Connection != connection || g.Guest.ID != guest {
			continue
		}
		for _, host := range list {
			if sharesMAC(host, g.MACs) {
				return host, true
			}
		}
	}
	return hosts.Host{}, false
}

// installingGuest reports whether a guest is a Linux server on which
// updates are being installed right now, and names that server. Shutting
// the guest down then would cut the package manager off halfway.
func (s *server) installingGuest(ctx context.Context, connection int64, guest int) (string, bool) {
	list, err := s.hosts.Installing(ctx)
	if err != nil || len(list) == 0 {
		return "", false // nothing is being installed anywhere, so Proxmox is not asked
	}
	for _, g := range s.proxmox.GuestAddressesOf(ctx, connection, true) {
		if g.Guest.ID != guest {
			continue
		}
		for _, host := range list {
			if sharesMAC(host, g.MACs) {
				return host.Name, true
			}
		}
	}
	return "", false
}
