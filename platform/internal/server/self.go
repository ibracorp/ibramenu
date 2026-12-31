package server

import (
	"net"
	"os"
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

// markSelf marks the Linux server that IBRAMENU itself runs on.
func (s *server) markSelf(list []hosts.Host) {
	m := thisMachine(time.Now())
	for i := range list {
		list[i].Self = m.runsOn(list[i])
	}
}
