// Package overview gathers what the home page shows: how every server is,
// which updates are pending and how the backups stand. It only reads.
package overview

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
)

const (
	// fullFrom is the part of a disk or storage in use from which it is
	// called nearly full. The Proxmox page and the scheduled checks use the same.
	fullFrom = 0.9
	// keep is how long one reading is handed out again. Several open pages
	// then cost the servers one round of questions.
	keep = 10 * time.Second
	// readWait is how long one reading may take as a whole, and serverWait
	// how long one Linux server gets to answer.
	readWait   = 15 * time.Second
	serverWait = 8 * time.Second
	// atOnce is how many Linux servers are asked at the same time.
	atOnce = 8
	// maxNamed is how many names one line lists.
	maxNamed = 5
)

// Levels of an issue, and of a server: the worst of its issues.
const (
	Attention = "attention" // a person should look at it
	Info      = "info"      // worth knowing, and nothing is wrong
	Fine      = "ok"
)

// Areas that an issue can be about.
const (
	Health  = "health"
	Updates = "updates"
	Docker  = "docker"
	Backups = "backups"
)

// Issue is one thing about a server that is worth a line.
type Issue struct {
	// Level is "attention" or "info".
	Level string `json:"level"`
	// Area is "health", "updates", "docker" or "backups".
	Area string `json:"area"`
	Text string `json:"text"`
	// Fix names what the person can do about it from the server's page.
	// "reboot" is the only one so far.
	Fix string `json:"fix,omitempty"`
}

// LinuxServer is one Linux server at a glance. A number that could not be
// read, or that the server does not allow to be read, is left out.
type LinuxServer struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// OS is its system in words, such as "Debian GNU/Linux 12 (bookworm)".
	OS        string `json:"os,omitempty"`
	Connected bool   `json:"connected"`
	// LastSeen is a Unix time. 0 if its agent never connected.
	LastSeen int64 `json:"lastSeen"`
	// Level is "attention", "info" or "ok".
	Level string `json:"level"`
	// Disk is the part of the root file system in use, from 0 to 1.
	Disk           *float64 `json:"disk,omitempty"`
	RebootRequired bool     `json:"rebootRequired,omitempty"`
	// Updates is how many updates are pending, and Security how many of
	// them are security updates.
	Updates  *int `json:"updates,omitempty"`
	Security *int `json:"security,omitempty"`
	// FailedServices is how many systemd services have failed.
	FailedServices *int `json:"failedServices,omitempty"`
	// Containers is how many Docker containers it has, and Troubled how
	// many of them are unhealthy or keep restarting. Left out without Docker.
	Containers *int    `json:"containers,omitempty"`
	Troubled   *int    `json:"troubled,omitempty"`
	Issues     []Issue `json:"issues"`
}

// ProxmoxServer is one Proxmox connection at a glance.
type ProxmoxServer struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Reachable is false when nothing below could be read.
	Reachable bool   `json:"reachable"`
	Version   string `json:"version,omitempty"`
	Level     string `json:"level"`
	Nodes     int    `json:"nodes"`
	// NodesOnline counts the nodes that answer.
	NodesOnline int `json:"nodesOnline"`
	// Guests counts virtual machines and containers, without templates.
	Guests        int `json:"guests"`
	GuestsRunning int `json:"guestsRunning"`
	// BackupsKnown is false when the backup jobs could not be read. Then
	// Unprotected and BackupJobs say nothing.
	BackupsKnown bool `json:"backupsKnown"`
	// BackupJobs counts the backup jobs that are on, and NextBackup is the
	// Unix time of the next one, or 0 if Proxmox does not say.
	BackupJobs int   `json:"backupJobs"`
	NextBackup int64 `json:"nextBackup,omitempty"`
	// Unprotected counts the guests that no backup job covers, or only one
	// that is turned off.
	Unprotected int `json:"unprotected"`
	// LastBackup is the Unix time when the latest backup that worked
	// ended, or 0 if Proxmox's list of recent tasks has none.
	LastBackup int64 `json:"lastBackup,omitempty"`
	// FailedBackups counts the guests and jobs whose latest backup failed.
	FailedBackups int `json:"failedBackups"`
	// Updates is how many updates of Proxmox itself are pending on its
	// nodes. Left out when no node's updates could be read, which is not
	// the same as none pending.
	Updates *int `json:"updates,omitempty"`
	// UpdateNotes says, for each node whose updates Proxmox does not show
	// to IBRAMENU, why and what to do about it.
	UpdateNotes []string `json:"updateNotes"`
	Issues      []Issue  `json:"issues"`
}

// Check is the latest scheduled check that finished.
type Check struct {
	RunID      int64  `json:"runId"`
	Name       string `json:"name"`
	FinishedAt int64  `json:"finishedAt"`
	// Attention is how many things it found that need attention.
	Attention int `json:"attention"`
}

// Overview is everything the home page shows.
type Overview struct {
	// At is the Unix time when this was read.
	At      int64           `json:"at"`
	Linux   []LinuxServer   `json:"linux"`
	Proxmox []ProxmoxServer `json:"proxmox"`
	// LastCheck is left out if no scheduled check has finished yet.
	LastCheck *Check `json:"lastCheck,omitempty"`
	// Agents is left out while no Linux server has an agent older than the
	// one this IBRAMENU hands out.
	Agents *Agents `json:"agents,omitempty"`
}

// Agents counts the Linux servers whose agent is out of date.
type Agents struct {
	// Outdated is how many servers have an older agent.
	Outdated int `json:"outdated"`
	// Ready is how many of them can be updated from the Linux servers page
	// right now: connected, and their system set to manage.
	Ready int `json:"ready"`
	// Version is the newest agent that is handed out.
	Version string `json:"version"`
}

// Linux is what the overview needs from the Linux servers. Nothing in it
// changes a server: every question is one that a server answers at its
// read-only level.
type Linux interface {
	List(ctx context.Context) ([]hosts.Host, error)
	Services(ctx context.Context, id int64) ([]ops.Service, error)
	Updates(ctx context.Context, id int64) (ops.UpdateList, error)
	Docker(ctx context.Context, id int64) (hosts.DockerView, error)
}

// Servers is what the overview needs from the Proxmox connections.
type Servers interface {
	List(ctx context.Context) ([]proxmox.Connection, error)
	Inventory(ctx context.Context, id int64) (proxmox.Inventory, error)
	BackupTasks(ctx context.Context, id int64) ([]proxmox.BackupTask, error)
	NodeUpdates(ctx context.Context, id int64) ([]proxmox.NodeUpdates, error)
}

// Checks is what the overview needs from the schedules.
type Checks interface {
	Runs(ctx context.Context, limit int) ([]schedule.Run, error)
}

// Service reads the overview, and keeps each reading for a few seconds.
type Service struct {
	linux   Linux
	servers Servers
	checks  Checks
	now     func() time.Time

	mu   sync.Mutex
	last *Overview
}

// New returns a service. checks may be nil.
func New(linux Linux, servers Servers, checks Checks) *Service {
	return &Service{linux: linux, servers: servers, checks: checks, now: time.Now}
}

// Read returns the overview. People who ask at the same moment share one
// reading, and so do people who ask within a few seconds of each other.
func (s *Service) Read(ctx context.Context) (Overview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last != nil && s.now().Sub(time.Unix(s.last.At, 0)) < keep {
		return *s.last, nil
	}
	// A reading is shared, so it does not end when the first asker leaves.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readWait)
	defer cancel()
	overview, err := s.read(ctx)
	if err != nil {
		return Overview{}, err
	}
	s.last = &overview
	return overview, nil
}

func (s *Service) read(ctx context.Context) (Overview, error) {
	overview := Overview{At: s.now().Unix()}
	var linuxErr, proxmoxErr error
	var wg sync.WaitGroup
	wg.Go(func() { overview.Linux, overview.Agents, linuxErr = s.readLinux(ctx) })
	wg.Go(func() { overview.Proxmox, proxmoxErr = s.readProxmox(ctx) })
	wg.Wait()
	if err := errors.Join(linuxErr, proxmoxErr); err != nil {
		return Overview{}, err
	}
	if s.checks != nil {
		runs, err := s.checks.Runs(ctx, 50)
		if err != nil {
			return Overview{}, err
		}
		for _, run := range runs {
			if run.Kind == schedule.Check && (run.State == "ok" || run.State == "attention") {
				overview.LastCheck = &Check{RunID: run.ID, Name: run.ScheduleName, FinishedAt: run.FinishedAt, Attention: run.Attention}
				break
			}
		}
	}
	return overview, nil
}

// worst is the level of a server with these issues.
func worst(issues []Issue) string {
	level := Fine
	for _, issue := range issues {
		if issue.Level == Attention {
			return Attention
		}
		level = Info
	}
	return level
}

// problemText is an error's text if it is written for the person.
func problemText(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "It took too long to respond."
	}
	if hosts.ForPerson(err) || errors.Is(err, hosts.ErrNotFound) || proxmox.ForPerson(err) {
		return err.Error()
	}
	slog.Error("the overview could not read something", "error", err)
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

func percent(part float64) int { return int(min(part, 1) * 100) }

func level(text string) ops.Level {
	l, _ := ops.ParseLevel(text)
	return l
}

func (s *Service) readLinux(ctx context.Context) ([]LinuxServer, *Agents, error) {
	list, err := s.linux.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	var agents *Agents
	for _, host := range list {
		if host.AgentUpdate == nil {
			continue
		}
		if agents == nil {
			agents = &Agents{}
		}
		agents.Outdated++
		agents.Version = host.AgentUpdate.Version
		if host.Connected && host.AgentUpdate.Way == hosts.AgentByButton {
			agents.Ready++
		}
	}
	servers := make([]LinuxServer, len(list))
	room := make(chan struct{}, atOnce)
	var wg sync.WaitGroup
	for i, host := range list {
		wg.Go(func() {
			room <- struct{}{}
			defer func() { <-room }()
			servers[i] = s.readHost(ctx, host)
		})
	}
	wg.Wait()
	return servers, agents, nil
}

func (s *Service) readHost(ctx context.Context, host hosts.Host) LinuxServer {
	server := LinuxServer{ID: host.ID, Name: host.Name, Connected: host.Connected, LastSeen: host.LastSeen, Issues: []Issue{}}
	add := func(level, area, format string, args ...any) {
		server.Issues = append(server.Issues, Issue{Level: level, Area: area, Text: fmt.Sprintf(format, args...)})
	}
	if host.Facts != nil {
		server.OS = host.Facts.OS
	}
	if !host.Connected {
		if host.LastSeen == 0 {
			add(Attention, Health, "Its agent has never connected.")
		} else {
			add(Attention, Health, "Its agent is offline, so it can't be checked or managed.")
		}
		server.Level = Attention
		return server
	}
	limits := ops.Limits{}
	if host.Limits != nil {
		limits = *host.Limits
	}

	// What the server sent by itself, without a question.
	if level(limits.System) >= ops.ReadOnly {
		if facts := host.Facts; facts == nil {
			if host.Problem != "" {
				add(Attention, Health, "Couldn't read its system. %s", host.Problem)
			}
		} else {
			if facts.DiskTotal > 0 {
				part := min(float64(facts.DiskUsed)/float64(facts.DiskTotal), 1)
				server.Disk = &part
				if part >= fullFrom {
					add(Attention, Health, "Its disk is %d%% full, with %.1f GB free.", percent(part), float64(facts.DiskTotal-facts.DiskUsed)/(1<<30))
				}
			}
			for _, note := range hosts.DiskNotes(*facts, fullFrom) {
				add(Attention, Health, "%s", note)
			}
			server.RebootRequired = facts.RebootRequired
		}
	}

	// The three questions go out together, and one slow answer does not
	// keep the page waiting for long.
	ctx, cancel := context.WithTimeout(ctx, serverWait)
	defer cancel()
	var (
		wg          sync.WaitGroup
		updates     ops.UpdateList
		services    []ops.Service
		docker      hosts.DockerView
		updatesErr  = errSkipped
		servicesErr = errSkipped
		dockerErr   = errSkipped
	)
	if level(limits.System) >= ops.ReadOnly {
		wg.Go(func() { updates, updatesErr = s.linux.Updates(ctx, host.ID) })
	}
	if level(limits.Services) >= ops.ReadOnly {
		wg.Go(func() { services, servicesErr = s.linux.Services(ctx, host.ID) })
	}
	if level(limits.Docker) >= ops.ReadOnly {
		wg.Go(func() { docker, dockerErr = s.linux.Docker(ctx, host.ID) })
	}
	wg.Wait()

	switch {
	case updatesErr == errSkipped:
	case updatesErr != nil:
		add(Attention, Updates, "Couldn't check its updates. %s", problemText(updatesErr))
	default:
		total, security := len(updates.Updates), 0
		for _, update := range updates.Updates {
			if update.Security {
				security++
			}
		}
		server.Updates, server.Security = &total, &security
		server.RebootRequired = server.RebootRequired || updates.RebootRequired
		pending := count(total, "update is", "updates are") + " pending"
		switch {
		case security > 0:
			add(Attention, Updates, "%s, %s.", pending, count(security, "of them a security update", "of them security updates"))
		case total > 0:
			add(Info, Updates, "%s. None are security updates.", pending)
		}
	}
	if server.RebootRequired {
		add(Attention, Health, "It needs a reboot to finish earlier updates.")
		server.Issues[len(server.Issues)-1].Fix = "reboot"
	}

	switch {
	case servicesErr == errSkipped:
	case servicesErr != nil:
		add(Attention, Health, "Couldn't check its services. %s", problemText(servicesErr))
	default:
		var failed []string
		for _, service := range services {
			if service.Active == "failed" {
				failed = append(failed, service.Unit)
			}
		}
		number := len(failed)
		server.FailedServices = &number
		if number > 0 {
			add(Attention, Health, "%s failed: %s.", count(number, "service has", "services have"), named(failed))
		}
	}

	switch {
	case dockerErr == errSkipped:
	case dockerErr != nil:
		add(Attention, Docker, "Couldn't check Docker. %s", problemText(dockerErr))
	case !docker.Facts.Installed:
	case !docker.Facts.Running:
		add(Attention, Docker, "Docker is installed but isn't responding.")
	default:
		var troubled []string
		for _, container := range docker.Containers {
			switch {
			case container.Health == "unhealthy":
				troubled = append(troubled, container.Name+" (unhealthy)")
			case container.State == "restarting" || container.State == "dead":
				troubled = append(troubled, container.Name+" ("+container.State+")")
			}
		}
		all, bad := len(docker.Containers), len(troubled)
		server.Containers, server.Troubled = &all, &bad
		if bad > 0 {
			add(Attention, Docker, "%s unhealthy or restarting: %s.", count(bad, "container is", "containers are"), named(troubled))
		}
	}
	server.Level = worst(server.Issues)
	return server
}

// errSkipped marks a question that was not asked, because the server does
// not allow it.
var errSkipped = errors.New("not asked")

func (s *Service) readProxmox(ctx context.Context) ([]ProxmoxServer, error) {
	connections, err := s.servers.List(ctx)
	if err != nil {
		return nil, err
	}
	servers := make([]ProxmoxServer, len(connections))
	var wg sync.WaitGroup
	for i, connection := range connections {
		wg.Go(func() { servers[i] = s.readConnection(ctx, connection) })
	}
	wg.Wait()
	return servers, nil
}

func guestName(guest proxmox.Guest) string {
	if guest.Name != "" {
		return fmt.Sprintf("%s (%d)", guest.Name, guest.ID)
	}
	return fmt.Sprint(guest.ID)
}

// failedBackupNews is how long a failed backup stays on Home as the latest
// word about a guest or a node.
const failedBackupNews = 3 * 24 * time.Hour

func (s *Service) readConnection(ctx context.Context, connection proxmox.Connection) ProxmoxServer {
	server := ProxmoxServer{ID: connection.ID, Name: strings.TrimPrefix(connection.Address, "https://"), Version: connection.Version, UpdateNotes: []string{}, Issues: []Issue{}}
	add := func(level, area, format string, args ...any) {
		server.Issues = append(server.Issues, Issue{Level: level, Area: area, Text: fmt.Sprintf(format, args...)})
	}
	if connection.Problem != "" {
		add(Attention, Health, "%s", connection.Problem)
		server.Level = Attention
		return server
	}
	var (
		wg       sync.WaitGroup
		tasks    []proxmox.BackupTask
		tasksErr error
		nodes    []proxmox.NodeUpdates
		nodesErr error
	)
	wg.Go(func() { tasks, tasksErr = s.servers.BackupTasks(ctx, connection.ID) })
	wg.Go(func() { nodes, nodesErr = s.servers.NodeUpdates(ctx, connection.ID) })
	inventory, err := s.servers.Inventory(ctx, connection.ID)
	wg.Wait()
	if err != nil {
		add(Attention, Health, "Couldn't read it. %s", problemText(err))
		server.Level = Attention
		return server
	}
	server.Reachable = true

	server.Nodes = len(inventory.Nodes)
	for _, node := range inventory.Nodes {
		if node.Online {
			server.NodesOnline++
		} else {
			add(Attention, Health, "Node %s is offline.", node.Name)
		}
	}
	for _, place := range inventory.Storage {
		where := ""
		if place.Node != "" {
			where = " on " + place.Node
		}
		if !place.Active {
			add(Attention, Health, "Storage %s%s is unavailable.", place.Name, where)
		} else if place.Total > 0 && float64(place.Used)/float64(place.Total) >= fullFrom {
			add(Attention, Health, "Storage %s%s is %d%% full.", place.Name, where, percent(float64(place.Used)/float64(place.Total)))
		}
	}

	// A template can be made again, so it is not counted.
	names := map[int]string{}
	var bare, off []string
	for _, guest := range inventory.Guests {
		names[guest.ID] = guestName(guest)
		if guest.Template {
			continue
		}
		server.Guests++
		if guest.Status == "running" {
			server.GuestsRunning++
		}
		switch {
		case guest.BackupOff:
			off = append(off, guestName(guest))
		case guest.NoBackup:
			bare = append(bare, guestName(guest))
		}
	}
	if inventory.BackupProblem != "" {
		add(Attention, Backups, "%s", inventory.BackupProblem)
	} else {
		server.BackupsKnown = true
		server.Unprotected = len(bare) + len(off)
		for _, job := range inventory.BackupJobs {
			if !job.Enabled {
				continue
			}
			server.BackupJobs++
			if job.NextRun > 0 && (server.NextBackup == 0 || job.NextRun < server.NextBackup) {
				server.NextBackup = job.NextRun
			}
		}
		if len(bare) > 0 {
			add(Attention, Backups, "No backup job covers %s: %s.", count(len(bare), "guest", "guests"), named(bare))
		}
		if len(off) > 0 {
			add(Attention, Backups, "%s", proxmox.BackupOffLine(len(off), named(off)))
		}
	}

	if tasksErr != nil {
		// Reading tasks takes a privilege that an older token may not have.
		add(Info, Backups, "Couldn't read its recent backups. %s", problemText(tasksErr))
	} else {
		// The list is oldest first, so a later backup of the same guest
		// that worked replaces one that failed.
		failed := map[string]proxmox.BackupTask{}
		for _, task := range tasks {
			key := "job on node " + task.Node
			if task.GuestID != 0 {
				key = fmt.Sprint(task.GuestID)
			}
			// The history goes back a week. A failure from days ago is old
			// news on this page, and a job for the whole node may have
			// backed that guest up since.
			if task.Failed && task.EndedAt >= s.now().Add(-failedBackupNews).Unix() {
				failed[key] = task
				continue
			}
			if task.Failed {
				continue
			}
			delete(failed, key)
			server.LastBackup = max(server.LastBackup, task.EndedAt)
		}
		server.FailedBackups = len(failed)
		// In the order of the list, so that the page does not jump about.
		for _, task := range tasks {
			key := "job on node " + task.Node
			if task.GuestID != 0 {
				key = fmt.Sprint(task.GuestID)
			}
			if latest, ok := failed[key]; !ok || latest.UPID != task.UPID {
				continue
			}
			if task.GuestID == 0 {
				add(Attention, Backups, "The latest backup job on node %s failed. Proxmox reported: %s", task.Node, task.Status)
				continue
			}
			name, known := names[task.GuestID]
			if !known {
				name = fmt.Sprint(task.GuestID)
			}
			add(Attention, Backups, "The latest backup of %s failed. Proxmox reported: %s", name, task.Status)
		}
	}

	// Updates of Proxmox itself. They are shown, and never installed from here.
	if nodesErr != nil {
		add(Attention, Updates, "Couldn't check the pending updates of its nodes. %s", problemText(nodesErr))
	}
	// Nodes that are hidden for the same reason share one line.
	var reasons []string
	hidden := map[string][]string{}
	for _, node := range nodes {
		switch node.State {
		case proxmox.UpdatesRead:
			if server.Updates == nil {
				server.Updates = new(int)
			}
			*server.Updates += node.Count
			if node.Count > 0 {
				add(Info, Updates, "%s pending on node %s. Install them from that node's Updates page in Proxmox.",
					count(node.Count, "update is", "updates are"), node.Node)
			}
		case proxmox.UpdatesStale:
			// Not counted: a number that can be too low must not read as the total.
			text := proxmox.StaleUpdatesLine(node)
			server.UpdateNotes = append(server.UpdateNotes, text)
			add(Attention, Updates, "%s", text)
		case proxmox.UpdatesHidden:
			if hidden[node.Problem] == nil {
				reasons = append(reasons, node.Problem)
			}
			hidden[node.Problem] = append(hidden[node.Problem], node.Node)
		default:
			add(Attention, Updates, "Couldn't check pending updates on node %s. %s", node.Node, node.Problem)
		}
	}
	for _, reason := range reasons {
		// Not knowing is said in so many words: it must never read as "none".
		where := "node " + hidden[reason][0]
		if len(hidden[reason]) > 1 {
			where = "nodes " + named(hidden[reason])
			reason = strings.Replace(reason, "on that node", "on those nodes", 1)
		}
		text := fmt.Sprintf("Can't see pending updates on %s. %s", where, reason)
		server.UpdateNotes = append(server.UpdateNotes, text)
		add(Info, Updates, "%s", text)
	}
	server.Level = worst(server.Issues)
	return server
}
