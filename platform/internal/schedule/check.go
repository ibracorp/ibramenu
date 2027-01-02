package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

const (
	// fullFrom is the part of a disk or storage in use from which it is
	// called nearly full. The Proxmox page uses the same.
	fullFrom = 0.9
	// staleLists is how old a server's package lists may be before the
	// report says that newer updates may exist.
	staleLists = 7 * 24 * time.Hour
	// maxNamed is how many names one line of a report lists.
	maxNamed = 5
)

// Levels of a finding.
const (
	Attention = "attention" // a person should look at it
	Info      = "info"      // worth knowing, and nothing is wrong
	Fine      = "ok"
)

// Finding is one line of a report.
type Finding struct {
	// Level is "attention", "info" or "ok".
	Level string `json:"level"`
	// Check is what was looked at: "health", "updates", "docker" or "proxmox".
	Check string `json:"check"`
	Text  string `json:"text"`
}

// System is one Linux server or one Proxmox connection in a report.
type System struct {
	// Kind is "linux" or "proxmox".
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Findings []Finding `json:"findings"`
}

// Report is what a check found. Nothing in it was changed by the check.
type Report struct {
	Systems []System `json:"systems"`
}

func (r Report) attention() int {
	count := 0
	for _, system := range r.Systems {
		for _, finding := range system.Findings {
			if finding.Level == Attention {
				count++
			}
		}
	}
	return count
}

func (sys *System) add(level, check, format string, args ...any) {
	sys.Findings = append(sys.Findings, Finding{level, check, fmt.Sprintf(format, args...)})
}

// problemText is an error's text if it is written for the person.
func problemText(err error) string {
	if hosts.ForPerson(err) || errors.Is(err, hosts.ErrNotFound) || proxmox.ForPerson(err) {
		return err.Error()
	}
	slog.Error("a scheduled check could not read something", "error", err)
	return "Something went wrong in IBRAMENU. The server's log has the details."
}

// named lists a few names, and says how many more there are.
func named(names []string) string {
	if len(names) > maxNamed {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamed], ", "), len(names)-maxNamed)
	}
	return strings.Join(names, ", ")
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func percent(used, total int64) int { return int(min(float64(used)/float64(total), 1) * 100) }

// check looks at everything a schedule names. It changes nothing: every
// question it asks is one that a server answers at its read-only level.
func (s *Service) check(ctx context.Context, sch Schedule) Report {
	report := Report{Systems: []System{}}
	linux := slices.ContainsFunc(sch.Checks, func(name string) bool { return name != Proxmox })
	if linux {
		list, err := s.hosts.List(ctx)
		if err != nil {
			sys := System{Kind: "linux", Name: "Linux servers"}
			sys.add(Attention, Health, "Couldn't read the list of Linux servers. %s", problemText(err))
			report.Systems = append(report.Systems, sys)
		}
		for _, host := range list {
			if ctx.Err() != nil {
				return report
			}
			if sch.AllServers || slices.Contains(sch.Servers, host.ID) {
				report.Systems = append(report.Systems, s.checkHost(ctx, sch, host))
			}
		}
		if sys, ok := removedServers(sch, list, Health); ok && err == nil {
			report.Systems = append(report.Systems, sys)
		}
	}
	if slices.Contains(sch.Checks, Proxmox) && ctx.Err() == nil {
		report.Systems = append(report.Systems, s.checkProxmox(ctx, sch)...)
	}
	return report
}

func level(text string) ops.Level {
	l, _ := ops.ParseLevel(text)
	return l
}

func (s *Service) checkHost(ctx context.Context, sch Schedule, host hosts.Host) System {
	sys := System{Kind: "linux", Name: host.Name, Findings: []Finding{}}
	if !host.Connected {
		since := "It has never connected."
		if host.LastSeen > 0 {
			since = "It last connected on " + time.Unix(host.LastSeen, 0).In(location(sch.Zone)).Format("2 January at 15:04") + "."
		}
		sys.add(Attention, Health, "Its agent is offline, so nothing could be checked. %s", since)
		return sys
	}
	limits := ops.Limits{}
	if host.Limits != nil {
		limits = *host.Limits
	}
	for _, name := range sch.Checks {
		if ctx.Err() != nil {
			break
		}
		switch name {
		case Health:
			s.checkHealth(ctx, &sys, host, limits)
		case Updates:
			s.checkUpdates(ctx, &sys, host, limits)
		case Docker:
			s.checkDocker(ctx, &sys, host, limits)
		}
	}
	return sys
}

func (s *Service) checkHealth(ctx context.Context, sys *System, host hosts.Host, limits ops.Limits) {
	switch {
	case level(limits.System) < ops.ReadOnly:
		sys.add(Info, Health, "Its disk wasn't checked, because system access is off on this server.")
	case host.Facts == nil:
		why := host.Problem
		if why == "" {
			why = "The server hasn't sent them yet."
		}
		sys.add(Attention, Health, "Couldn't check its disk. %s", why)
	default:
		facts := host.Facts
		if facts.DiskTotal > 0 {
			free := float64(facts.DiskTotal-facts.DiskUsed) / (1 << 30)
			if float64(facts.DiskUsed)/float64(facts.DiskTotal) >= fullFrom {
				sys.add(Attention, Health, "Its disk is %d%% full, with %.1f GB free.", percent(facts.DiskUsed, facts.DiskTotal), free)
			} else {
				sys.add(Fine, Health, "Its disk is %d%% full.", percent(facts.DiskUsed, facts.DiskTotal))
			}
		}
		for _, note := range hosts.DiskNotes(*facts, fullFrom) {
			sys.add(Attention, Health, "%s", note)
		}
		if facts.RebootRequired {
			sys.add(Attention, Health, "It needs a reboot to finish earlier updates.")
		}
	}
	if level(limits.Services) < ops.ReadOnly {
		sys.add(Info, Health, "Its services weren't checked, because services access is off on this server.")
		return
	}
	services, err := s.hosts.Services(ctx, host.ID)
	if err != nil {
		sys.add(Attention, Health, "Couldn't check its services. %s", problemText(err))
		return
	}
	var failed []string
	for _, service := range services {
		if service.Active == "failed" {
			failed = append(failed, service.Unit)
		}
	}
	if len(failed) == 0 {
		sys.add(Fine, Health, "No failed services.")
		return
	}
	sys.add(Attention, Health, "%s failed: %s.", count(len(failed), "service has", "services have"), named(failed))
}

func (s *Service) checkUpdates(ctx context.Context, sys *System, host hosts.Host, limits ops.Limits) {
	if level(limits.System) < ops.ReadOnly {
		sys.add(Info, Updates, "Its updates weren't checked, because system access is off on this server.")
		return
	}
	list, err := s.hosts.Updates(ctx, host.ID)
	if err != nil {
		sys.add(Attention, Updates, "Couldn't check its updates. %s", problemText(err))
		return
	}
	security := 0
	for _, update := range list.Updates {
		if update.Security {
			security++
		}
	}
	waiting := count(len(list.Updates), "update is", "updates are") + " pending"

	switch {
	case security > 0:
		sys.add(Attention, Updates, "%s, %s.", waiting, count(security, "of them a security update", "of them security updates"))
	case len(list.Updates) > 0:
		sys.add(Info, Updates, "%s. None are security updates.", waiting)
	default:
		sys.add(Fine, Updates, "No pending updates.")
	}
	// A server only knows of updates that were on its lists when it last fetched them.
	if list.ListsAt > 0 && s.now().Sub(time.Unix(list.ListsAt, 0)) > staleLists {
		days := int(s.now().Sub(time.Unix(list.ListsAt, 0)).Hours() / 24)
		sys.add(Info, Updates, "It last refreshed its package lists %d days ago, so there may be newer updates it doesn't know about.", days)
	}
	// The health check says so too, from the same fact.
	if list.RebootRequired && !slices.Contains(sys.checks(), Health) {
		sys.add(Attention, Updates, "It needs a reboot to finish earlier updates.")
	}
}

// checks lists what this system's findings so far are about.
func (sys *System) checks() []string {
	var names []string
	for _, finding := range sys.Findings {
		names = append(names, finding.Check)
	}
	return names
}

func (s *Service) checkDocker(ctx context.Context, sys *System, host hosts.Host, limits ops.Limits) {
	if level(limits.Docker) < ops.ReadOnly {
		// Most servers without Docker keep this area off, so it is not worth a line.
		return
	}
	view, err := s.hosts.Docker(ctx, host.ID)
	if err != nil {
		sys.add(Attention, Docker, "Couldn't check Docker. %s", problemText(err))
		return
	}
	if !view.Facts.Installed {
		return
	}
	if !view.Facts.Running {
		sys.add(Attention, Docker, "Docker is installed but isn't responding.")
		return
	}
	var troubled []string
	for _, container := range view.Containers {
		switch {
		case container.Health == "unhealthy":
			troubled = append(troubled, container.Name+" (unhealthy)")
		case container.State == "restarting" || container.State == "dead":
			troubled = append(troubled, container.Name+" ("+container.State+")")
		}
	}
	if len(troubled) > 0 {
		sys.add(Attention, Docker, "%s unhealthy or restarting: %s.", count(len(troubled), "container is", "containers are"), named(troubled))
	} else {
		sys.add(Fine, Docker, "None of the %d containers are unhealthy or restarting.", len(view.Containers))
	}
	if len(view.Containers) == 0 {
		return
	}
	// Asks the registries, and downloads nothing.
	images, err := s.hosts.DockerImageCheck(ctx, host.ID)
	if err != nil {
		sys.add(Attention, Docker, "Couldn't check its images for updates. %s", problemText(err))
		return
	}
	var newer []string
	unknown := 0
	for _, image := range images.Images {
		switch image.State {
		case "update":
			newer = append(newer, image.Image)
		case "unknown":
			unknown++
		}
	}
	if len(newer) > 0 {
		sys.add(Info, Docker, "%s an update available: %s.", count(len(newer), "image has", "images have"), named(newer))
	} else if unknown < len(images.Images) {
		sys.add(Fine, Docker, "All images are up to date.")
	}
	if unknown > 0 {
		sys.add(Info, Docker, "%s couldn't be checked against the registry.", count(unknown, "image", "images"))
	}
}

func (s *Service) checkProxmox(ctx context.Context, sch Schedule) []System {
	connections, err := s.proxmox.List(ctx)
	if err != nil {
		sys := System{Kind: "proxmox", Name: "Proxmox"}
		sys.add(Attention, Proxmox, "Couldn't read the Proxmox connections. %s", problemText(err))
		return []System{sys}
	}
	systems := []System{}
	for _, connection := range connections {
		if ctx.Err() != nil {
			break
		}
		sys := System{Kind: "proxmox", Name: connection.Address, Findings: []Finding{}}
		inventory, err := s.proxmox.Inventory(ctx, connection.ID)
		if err != nil {
			sys.add(Attention, Proxmox, "Couldn't reach it, so nothing could be checked. %s", problemText(err))
			systems = append(systems, sys)
			continue
		}
		checkInventory(&sys, inventory)
		if ctx.Err() == nil {
			s.checkNodeUpdates(ctx, &sys, connection.ID)
		}
		systems = append(systems, sys)
	}
	return systems
}

// checkNodeUpdates says how many updates of Proxmox itself are pending on
// each node. A node whose updates can't be seen gets a line that says so,
// because that is not the same as none pending.
func (s *Service) checkNodeUpdates(ctx context.Context, sys *System, id int64) {
	nodes, err := s.proxmox.NodeUpdates(ctx, id)
	if err != nil {
		sys.add(Attention, Proxmox, "Couldn't check the pending updates of its nodes. %s", problemText(err))
		return
	}
	for _, node := range nodes {
		switch {
		case node.State == proxmox.UpdatesStale:
			sys.add(Attention, Proxmox, "%s", proxmox.StaleUpdatesLine(node))
		case node.State == proxmox.UpdatesHidden:
			sys.add(Info, Proxmox, "Can't see pending updates on node %s. %s", node.Node, node.Problem)
		case node.State != proxmox.UpdatesRead:
			sys.add(Attention, Proxmox, "Couldn't check pending updates on node %s. %s", node.Node, node.Problem)
		case node.Count > 0:
			sys.add(Info, Proxmox, "%s pending on node %s. Install them from that node's Updates page in Proxmox.",
				count(node.Count, "update is", "updates are"), node.Node)
		default:
			sys.add(Fine, Proxmox, "No pending updates on node %s.", node.Node)
		}
	}
}

// checkInventory lists what the Proxmox page calls "needs attention", in
// the same order.
func checkInventory(sys *System, inventory proxmox.Inventory) {
	offline := 0
	for _, node := range inventory.Nodes {
		if !node.Online {
			offline++
			sys.add(Attention, Proxmox, "Node %s is offline.", node.Name)
		}
	}
	if offline == 0 {
		sys.add(Fine, Proxmox, "%s online.", count(len(inventory.Nodes), "node is", "nodes are"))
	}
	full := 0
	for _, place := range inventory.Storage {
		where := ""
		if place.Node != "" {
			where = " on " + place.Node
		}
		if !place.Active {
			full++
			sys.add(Attention, Proxmox, "Storage %s%s is unavailable.", place.Name, where)
		} else if place.Total > 0 && float64(place.Used)/float64(place.Total) >= fullFrom {
			full++
			sys.add(Attention, Proxmox, "Storage %s%s is %d%% full.", place.Name, where, percent(place.Used, place.Total))
		}
	}
	if full == 0 {
		sys.add(Fine, Proxmox, "No storage is nearly full or unavailable.")
	}
	if inventory.BackupProblem != "" {
		sys.add(Attention, Proxmox, "%s", inventory.BackupProblem)
		return
	}
	// A template can be made again, so it is not counted.
	var bare, off []string
	guests := 0
	for _, guest := range inventory.Guests {
		if guest.Template {
			continue
		}
		guests++
		if guest.NoBackup {
			name := fmt.Sprint(guest.ID)
			if guest.Name != "" {
				name = fmt.Sprintf("%s (%d)", guest.Name, guest.ID)
			}
			if guest.BackupOff {
				off = append(off, name)
			} else {
				bare = append(bare, name)
			}
		}
	}
	if len(bare) > 0 {
		sys.add(Attention, Proxmox, "No backup job covers %s: %s.", count(len(bare), "guest", "guests"), named(bare))
	}
	if len(off) > 0 {
		sys.add(Attention, Proxmox, "%s", proxmox.BackupOffLine(len(off), named(off)))
	}
	if len(bare)+len(off) == 0 && guests > 0 {
		sys.add(Fine, Proxmox, "Every guest is covered by a backup job.")
	}
}
