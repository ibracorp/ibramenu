package server

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/guestlink"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// A Linux server and a Proxmox guest are the same machine when they share a
// hardware address of a network interface. The agent reports the server's,
// and Proxmox keeps the guest's in its settings. The first match is saved,
// and a later change waits for an administrator: see the package guestlink.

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

// lookLinks works out which guest each server is from the saved links and
// the guests of every Proxmox server: see the package guestlink. soon and
// fresh are as for allGuests.
func (s *server) lookLinks(ctx context.Context, list []hosts.Host, soon, fresh bool) guestlink.View {
	view, err := s.links.Look(ctx, list, s.allGuests(ctx, soon, fresh))
	if err != nil {
		// The pages are worth more than the links.
		slog.Warn("could not work out which guest each Linux server is", "error", err)
	}
	return view
}

// linkHosts names, on each Linux server, the Proxmox guest that it is, and
// what an administrator has to decide about it. A Proxmox server that does
// not answer leaves its guests unnamed, and never keeps the list of Linux
// servers from showing.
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
		view := s.lookLinks(ctx, list, offline, fresh)
		all = true
		for i := range list {
			list[i].Guest, list[i].GuestQuestion = nil, nil
			if g, ok := view.Guest[list[i].ID]; ok {
				list[i].Guest = &hosts.GuestRef{ConnectionID: g.Connection, Node: g.Guest.Node, ID: g.Guest.ID, Kind: g.Guest.Kind, Name: g.Guest.Name,
					Status: g.Guest.Status, CanAct: canAct[g.Connection]}
			}
			if question, ok := view.Ask[list[i].ID]; ok {
				list[i].GuestQuestion = &question
			}
			// A physical machine reports no kind of virtual machine, and
			// is not expected to be a guest.
			if list[i].Guest == nil && list[i].GuestQuestion == nil && hasMACs(list[i]) && list[i].Facts.Virtualization != "" {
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
	view := s.lookLinks(ctx, list, false, false)
	for i := range guests {
		guests[i].Self = m.inGuest(macs[guests[i].ID], list)
		if id, ok := view.Host(connection, guests[i].ID); ok {
			if at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == id }); at >= 0 {
				guests[i].HostID, guests[i].HostName = id, list[at].Name
			}
		}
	}
}

// freshGuests asks every Proxmox server for its guests and their hardware
// addresses now: for a guest that was just made, and before a link is saved
// on a person's word.
func (s *server) freshGuests(ctx context.Context) []proxmox.GuestAddresses {
	if connections, err := s.proxmox.List(ctx); err == nil {
		for _, c := range connections {
			s.proxmox.ForgetGuestNets(c.ID)
		}
	}
	guests := s.proxmox.AllGuestAddresses(ctx, true)
	s.guests.mu.Lock()
	s.guests.guests, s.guests.at = guests, time.Now()
	s.guests.mu.Unlock()
	return guests
}

// linkedHost returns the Linux server that a guest is, or false. It asks
// Proxmox for the guests' addresses now, so it is right for a guest that
// was just made.
func (s *server) linkedHost(ctx context.Context, connection int64, guest int) (hosts.Host, bool) {
	list, err := s.hosts.List(ctx)
	if err != nil {
		return hosts.Host{}, false
	}
	view, err := s.links.Look(ctx, list, s.freshGuests(ctx))
	if err != nil {
		return hosts.Host{}, false
	}
	if id, ok := view.Host(connection, guest); ok {
		if at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == id }); at >= 0 {
			return list[at], true
		}
	}
	return hosts.Host{}, false
}

// answerGuestLink is an administrator's yes or no to a server that has a
// hardware address of a guest it is not linked to.
func (s *server) answerGuestLink(w http.ResponseWriter, r *http.Request) {
	host, ok := s.hostOf(w, r)
	if !ok {
		return
	}
	var in struct {
		ConnectionID int64  `json:"connectionId"`
		Guest        int    `json:"guest"`
		Answer       string `json:"answer"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Answer != "yes" && in.Answer != "no" {
		writeError(w, r, guestlink.ErrAnswer)
		return
	}
	if err := s.links.Answer(r.Context(), signedInUser(r).Name, host, in.ConnectionID, in.Guest, in.Answer == "yes", s.freshGuests(r.Context())); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// forgetGuestLink drops what is saved about a server's guest, so that
// IBRAMENU looks again as if the server were new.
func (s *server) forgetGuestLink(w http.ResponseWriter, r *http.Request) {
	host, ok := s.hostOf(w, r)
	if !ok {
		return
	}
	if err := s.links.Forget(r.Context(), signedInUser(r).Name, host); err != nil {
		writeError(w, r, err)
		return
	}
	s.freshGuests(r.Context())
	writeJSON(w, http.StatusOK, struct{}{})
}

// hostOf finds the Linux server that a request names. It answers the
// request itself if there is none.
func (s *server) hostOf(w http.ResponseWriter, r *http.Request) (hosts.Host, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, r, hosts.ErrNotFound)
		return hosts.Host{}, false
	}
	list, err := s.hosts.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return hosts.Host{}, false
	}
	at := slices.IndexFunc(list, func(host hosts.Host) bool { return host.ID == id })
	if at < 0 {
		writeError(w, r, hosts.ErrNotFound)
		return hosts.Host{}, false
	}
	return list[at], true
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
