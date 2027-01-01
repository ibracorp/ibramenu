package server

import (
	"context"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// IBRAMENU can run on a server that it also manages. A reboot or a shutdown
// of that server stops IBRAMENU as well, so the page warns before it. This
// is a best guess from what the agent already reports: it can miss a
// machine, and the page never relies on it for more than the warning.

// machine is what IBRAMENU can tell about the machine it runs on.
type machine struct {
	// macs are the hardware addresses of its network interfaces.
	macs []string
	// container is true inside a Docker or Podman container, where the
	// interfaces are the container's own.
	container bool
	// kernel is the kernel's release, and bootedAt when it started.
	kernel   string
	bootedAt time.Time
}

// How far apart two readings of the same kernel's start may be. The agent
// reports whole seconds, and its report is read a moment later.
const sameBoot = 3 * time.Second

// thisMachine reads the machine that IBRAMENU runs on. What cannot be read
// stays empty, and then matches nothing.
func thisMachine(now time.Time) machine {
	var m machine
	if interfaces, err := net.Interfaces(); err == nil {
		for _, i := range interfaces {
			if mac := strings.ToLower(i.HardwareAddr.String()); len(i.HardwareAddr) == 6 && i.Flags&net.FlagLoopback == 0 {
				m.macs = append(m.macs, mac)
			}
		}
	}
	for _, mark := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(mark); err == nil {
			m.container = true
		}
	}
	if release, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		m.kernel = strings.TrimSpace(string(release))
	}
	if uptime, err := os.ReadFile("/proc/uptime"); err == nil {
		if seconds, err := strconv.ParseFloat(strings.Fields(string(uptime) + " x")[0], 64); err == nil {
			m.bootedAt = now.Add(-time.Duration(seconds * float64(time.Second)))
		}
	}
	return m
}

// runsOn reports whether IBRAMENU appears to run on a Linux server.
func (m machine) runsOn(host hosts.Host) bool {
	if host.Facts == nil {
		return false
	}
	// Installed on the server itself, or in a container that uses the
	// server's network.
	if sharesMAC(host, m.macs) {
		return true
	}
	// In a container with a network of its own. It still shares the
	// server's kernel, and so the moment that kernel started. A container
	// (LXC) beside this one on the same Proxmox node shares the kernel too,
	// but reports its own start.
	if !m.container || m.kernel == "" || m.bootedAt.IsZero() || host.FactsAt == 0 || host.Facts.Kernel != m.kernel {
		return false
	}
	booted := time.Unix(host.FactsAt-host.Facts.UptimeSeconds, 0)
	return booted.Sub(m.bootedAt).Abs() <= sameBoot
}

// machine reads the machine that IBRAMENU runs on. A test sets its own.
func (s *server) machine() machine {
	if s.self != nil {
		return s.self()
	}
	return thisMachine(time.Now())
}

// markSelf marks the Linux server that IBRAMENU itself runs on.
func (s *server) markSelf(list []hosts.Host) {
	m := s.machine()
	for i := range list {
		list[i].Self = m.runsOn(list[i])
	}
}

// The Proxmox side of the same question: IBRAMENU can run in a guest of a
// Proxmox server that it manages, which the one-command install on a node
// sets up. Shutting that guest down stops IBRAMENU, and rolling it back
// also takes IBRAMENU's own data back.

// inGuest reports whether IBRAMENU appears to run in a guest with these
// hardware addresses: it has one of them itself, or it runs on a Linux
// server that has one (IBRAMENU in a container with a network of its own,
// on a server whose agent was added). servers may be nil. Where neither
// holds, IBRAMENU can't tell, and the guest is treated like any other.
func (m machine) inGuest(macs []string, servers []hosts.Host) bool {
	if slices.ContainsFunc(macs, func(mac string) bool { return slices.Contains(m.macs, mac) }) {
		return true
	}
	return slices.ContainsFunc(servers, func(host hosts.Host) bool { return sharesMAC(host, macs) && m.runsOn(host) })
}

// ownGuest reports whether IBRAMENU appears to run in a guest of a Proxmox
// server. It asks Proxmox for the guests' addresses if they are older than
// a few seconds, because an action is refused by its answer.
func (s *server) ownGuest(ctx context.Context, connection int64, guest int) bool {
	m := s.machine()
	servers, _ := s.hosts.List(ctx)
	for _, g := range s.proxmox.GuestAddressesOf(ctx, connection, true) {
		if g.Guest.ID == guest {
			return m.inGuest(g.MACs, servers)
		}
	}
	return false
}
