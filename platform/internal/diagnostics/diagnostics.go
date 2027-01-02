// Package diagnostics makes the file that people attach to a report of a
// problem. Such a file ends up in public, on GitHub or in Discord, so it is
// built from an allowed list and not by taking secrets out of something
// larger:
//
//   - A Report has no field of the type string. Text is either a Word, which
//     is one of a fixed list of words that IBRAMENU itself uses, or a
//     Version, which has to look like a version number. A test checks this
//     for every field, so that a new field cannot carry free text.
//   - Servers have no names. They are "server 1", "server 2".
//   - Nothing that a person typed and nothing that a machine said in its own
//     words is in it: no name, address, hostname, domain, token, password,
//     error text, log line or output of a program.
//
// What is left is versions, counts, switches and states, which is what a
// report of a problem most often lacks.
package diagnostics

import (
	"context"
	"database/sql"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
)

// Word is one of the words in the list below. Anything else becomes "other".
type Word string

// Version is text that looks like a version number. Anything else becomes
// "unknown".
type Version string

// words is every word a report may hold. They are IBRAMENU's own names for
// actions, states and kinds, and the names of common systems. Add a word
// here when IBRAMENU gets a new action or state: until then it shows as "other".
var words = set(
	// How things ended, and where they are.
	"ok", "failed", "unknown", "running", "queued", "starting", "attention", "missed", "skipped",
	"stopped", "stopping", "partly", "waiting", "installing", "checking", "removing", "removed", "sent", "pending",
	// What an agent allows.
	"off", "read-only", "manage",
	// Actions on Proxmox guests.
	"start", "shutdown", "reboot", "stop", "snapshot", "rollback", "delete-snapshot", "backup", "restore",
	// Actions on Linux servers.
	hosts.InstallUpdates, hosts.RefreshLists, hosts.FinishInstall, hosts.RestartService, hosts.UpdateAgent, hosts.Reboot, hosts.ShutDown,
	hosts.AppInstall, hosts.AppUpdate, hosts.AppAdopt, hosts.AppRemove, hosts.AppRemoveData, hosts.AppUndo, hosts.AppPointGone, hosts.AppSetInstall,
	hosts.DockerStart, hosts.DockerStop, hosts.DockerRestart,
	hosts.DockerProjectStart, hosts.DockerProjectStop, hosts.DockerProjectRestart, hosts.DockerProjectUpdate, hosts.DockerImagesRemove,
	// Maintenance and alerts.
	"check", "patch", "workflow", "discord", "email", "ntfy", "telegram", "webhook",
	// Guests and the steps that create one.
	"vm", "container", "create", "clone", "configure", "resize", "keyctl", "key", "delete", "address", "agent", "docker", "apps",
	// Systems.
	"debian", "ubuntu", "raspbian", "linuxmint", "pop", "kali", "devuan", "zorin", "elementary", "neon",
	"amd64", "arm64", "x86_64", "aarch64", "arm", "armv7l", "armv6l", "386", "i686", "riscv64",
	"none", "kvm", "qemu", "lxc", "lxc-libvirt", "openvz", "podman", "vmware", "microsoft", "oracle", "xen",
	"bochs", "uml", "parallels", "bhyve", "zvm", "systemd-nspawn", "wsl", "amazon", "google", "apple", "qnx", "acrn", "powervm",
	// Proxmox storage.
	"dir", "lvm", "lvmthin", "zfspool", "zfs", "nfs", "cifs", "pbs", "cephfs", "rbd", "btrfs", "iscsi", "iscsidirect", "glusterfs", "esxi",
	// Why a server does not answer, and how its certificate is trusted.
	"unreachable", "certificate-changed", "token-rejected", "no-privileges", "confirmed-by-hand", "trusted-by-system",
	// Settings.
	"on", "own-certificate", "made-by-ibramenu", "this-computer-only", "the-network", "linux", "darwin", "windows", "freebsd",
)

func set(list ...string) map[string]bool {
	all := map[string]bool{}
	for _, word := range list {
		all[word] = true
	}
	return all
}

// word lets text through only if it is in the list.
func word(text string) Word {
	if words[text] {
		return Word(text)
	}
	if text == "" {
		return "none"
	}
	return "other"
}

var (
	versionRE = regexp.MustCompile(`^[0-9][0-9A-Za-z.+~_-]{0,39}$`)
	// Four numbers with dots are a network address, not a version.
	addressRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$`)
)

// version lets text through only if it looks like a version number: it
// starts with a digit, is short, and has nothing in it that an address, a
// path, a token or a sentence would need.
func version(text string) Version {
	if text == "" || !versionRE.MatchString(text) || addressRE.MatchString(text) {
		return "unknown"
	}
	return Version(text)
}

// Setup is what the start-up settings say, without any of their values.
type Setup struct {
	// HTTPS is "off", "own-certificate" or "made-by-ibramenu".
	HTTPS       string
	HTTPSAlways bool
	// Open is true when the web interface listens beyond this computer.
	Open      bool
	AgentPort bool
	// TrustedProxies is true when IBRAMENU_TRUSTED_PROXIES names any.
	TrustedProxies bool
	UpdateCheck    bool
	// How long history and the audit log are kept, in days. 0: forever.
	KeepHistoryDays, KeepAuditDays int
	Demo                           bool
	// Started is when this IBRAMENU started.
	Started time.Time
	// Migrations is how many updates the database of this version has.
	Migrations int
}

// Sources is where a report reads from.
type Sources struct {
	DB      *sql.DB
	Proxmox interface {
		List(context.Context) ([]proxmox.Connection, error)
		Inventory(context.Context, int64) (proxmox.Inventory, error)
	}
	BackupServers interface {
		List(context.Context) ([]pbs.Connection, error)
	}
	Linux interface {
		List(context.Context) ([]hosts.Host, error)
	}
}

// Report is the diagnostics file. See the package comment before adding a field.
type Report struct {
	// Made is when the report was made, as a Unix time.
	Made          int64          `json:"made"`
	IBRAMENU      Program        `json:"ibramenu"`
	Settings      Settings       `json:"settings"`
	People        People         `json:"people"`
	Proxmox       []ProxmoxPart  `json:"proxmoxServers"`
	BackupServers []BackupServer `json:"backupServers"`
	Linux         []LinuxServer  `json:"linuxServers"`
	Maintenance   []Maintenance  `json:"maintenance"`
	Alerts        Alerts         `json:"alerts"`
	// Week counts what IBRAMENU did in the last seven days, by how it ended.
	Week Week `json:"lastSevenDays"`
	// Missing is true when a part could not be read, so the report is not whole.
	Missing bool `json:"incomplete,omitempty"`
}

// Program is this IBRAMENU.
type Program struct {
	Version      Version `json:"version"`
	Go           Version `json:"builtWithGo"`
	System       Word    `json:"system"`
	Architecture Word    `json:"architecture"`
	InContainer  bool    `json:"inContainer"`
	Demo         bool    `json:"demo"`
	RunningHours int64   `json:"runningForHours"`
	// Database is how many updates the database has had, and Expected how
	// many this version has.
	Database int `json:"databaseUpdates"`
	Expected int `json:"databaseUpdatesExpected"`
}

// Settings is the start-up settings, as switches.
type Settings struct {
	HTTPS           Word `json:"https"`
	HTTPSAlways     bool `json:"httpsAlways"`
	Listens         Word `json:"webInterfaceOpenTo"`
	AgentPort       bool `json:"agentPort"`
	TrustedProxies  bool `json:"trustedProxiesSet"`
	UpdateCheck     bool `json:"updateCheck"`
	KeepHistoryDays int  `json:"keepHistoryDays"`
	KeepAuditDays   int  `json:"keepAuditDays"`
}

// People counts the accounts.
type People struct {
	Administrators int `json:"administrators"`
	Operators      int `json:"operators"`
	Viewers        int `json:"viewers"`
	TwoFactor      int `json:"withTwoFactor"`
}

// ProxmoxPart is one connected Proxmox server or cluster.
type ProxmoxPart struct {
	Server      int     `json:"server"`
	Version     Version `json:"version"`
	Answers     bool    `json:"answers"`
	Problem     Word    `json:"problem"`
	Certificate Word    `json:"certificate"`
	// Which of the two further tokens are saved.
	ActionToken bool `json:"actionToken"`
	CreateToken bool `json:"createToken"`
	// What it holds. Left out when the server does not answer.
	Nodes       int          `json:"nodes,omitempty"`
	NodesOnline int          `json:"nodesOnline,omitempty"`
	VMs         int          `json:"virtualMachines,omitempty"`
	Containers  int          `json:"containers,omitempty"`
	Running     int          `json:"guestsRunning,omitempty"`
	Templates   int          `json:"templates,omitempty"`
	Storage     map[Word]int `json:"storageByKind,omitempty"`
	BackupJobs  int          `json:"backupJobs,omitempty"`
	// BackupJobsUnread is true when the backup jobs could not be read.
	BackupJobsUnread bool `json:"backupJobsUnread,omitempty"`
}

// BackupServer is one connected Proxmox Backup Server.
type BackupServer struct {
	Server      int     `json:"server"`
	Version     Version `json:"version"`
	Answers     bool    `json:"answers"`
	Certificate Word    `json:"certificate"`
}

// LinuxServer is one server with an agent.
type LinuxServer struct {
	Server    int  `json:"server"`
	Connected bool `json:"connected"`
	// LastSeenMinutes is how long ago its agent last called. -1: never.
	LastSeenMinutes int64   `json:"lastSeenMinutesAgo"`
	Agent           Version `json:"agentVersion"`
	// AgentNote is true when the agent said something about its last update.
	AgentNote bool `json:"agentHasNote"`
	// Policy is what the server allows in each area.
	System   Word `json:"allowsSystem"`
	Services Word `json:"allowsServices"`
	Docker   Word `json:"allowsDocker"`
	// FactsProblem is true when its facts could not be read the last time.
	FactsProblem   bool    `json:"factsProblem"`
	OS             Word    `json:"os,omitempty"`
	OSVersion      Version `json:"osVersion,omitempty"`
	Kernel         Version `json:"kernel,omitempty"`
	Architecture   Word    `json:"architecture,omitempty"`
	Virtualization Word    `json:"virtualization,omitempty"`
	CPUs           int     `json:"cpus,omitempty"`
	MemoryMB       int64   `json:"memoryMB,omitempty"`
	DiskPercent    int     `json:"diskPercentFull,omitempty"`
	RebootNeeded   bool    `json:"rebootNeeded,omitempty"`
}

// Maintenance is one scheduled check, patch window or workflow.
type Maintenance struct {
	Kind       Word `json:"kind"`
	Enabled    bool `json:"enabled"`
	AllServers bool `json:"allServers"`
	// LastRun is how its latest run ended. "none": it never ran.
	LastRun Word `json:"lastRun"`
}

// Alerts counts the places alerts go to, and how sending went.
type Alerts struct {
	Channels map[Word]int `json:"channelsByKind"`
	// TurnedOff is how many of them are switched off.
	TurnedOff int          `json:"channelsTurnedOff"`
	Week      map[Word]int `json:"lastSevenDays"`
}

// Count is how many times something ended one way.
type Count struct {
	Action Word `json:"action"`
	State  Word `json:"state"`
	Count  int  `json:"count"`
}

// Week is what IBRAMENU did in the last seven days.
type Week struct {
	ProxmoxActions []Count `json:"proxmoxActions"`
	LinuxActions   []Count `json:"linuxActions"`
	CreateSteps    []Count `json:"createSteps"`
	Maintenance    []Count `json:"maintenanceRuns"`
	PatchRuns      []Count `json:"patchRuns"`
}

// Collect makes a report. A part that cannot be read is left empty and the
// report says that it is incomplete: a diagnostics file is most wanted when
// something is broken.
func Collect(ctx context.Context, programVersion string, setup Setup, from Sources, now time.Time) Report {
	r := Report{
		Made: now.Unix(),
		IBRAMENU: Program{
			Version:      version(strings.TrimPrefix(programVersion, "v")),
			Go:           version(strings.TrimPrefix(runtime.Version(), "go")),
			System:       word(runtime.GOOS),
			Architecture: word(runtime.GOARCH),
			InContainer:  inContainer(),
			Demo:         setup.Demo,
			Expected:     setup.Migrations,
		},
		Settings: Settings{
			HTTPS: word(setup.HTTPS), HTTPSAlways: setup.HTTPSAlways, Listens: "this-computer-only",
			AgentPort: setup.AgentPort, TrustedProxies: setup.TrustedProxies, UpdateCheck: setup.UpdateCheck,
			KeepHistoryDays: setup.KeepHistoryDays, KeepAuditDays: setup.KeepAuditDays,
		},
		Proxmox: []ProxmoxPart{}, BackupServers: []BackupServer{}, Linux: []LinuxServer{}, Maintenance: []Maintenance{},
		Alerts: Alerts{Channels: map[Word]int{}, Week: map[Word]int{}},
	}
	if setup.Open {
		r.Settings.Listens = "the-network"
	}
	if !setup.Started.IsZero() {
		r.IBRAMENU.RunningHours = int64(now.Sub(setup.Started) / time.Hour)
	}
	miss := func(err error) {
		if err != nil {
			r.Missing = true
		}
	}

	// The servers are asked at the same time: each of them may take seconds.
	var wg sync.WaitGroup
	var servers []ProxmoxPart
	var serversErr error
	if from.Proxmox != nil {
		wg.Go(func() { servers, serversErr = proxmoxParts(ctx, from) })
	}
	var backupServers []BackupServer
	var backupErr error
	if from.BackupServers != nil {
		wg.Go(func() { backupServers, backupErr = backupParts(ctx, from) })
	}

	if from.DB != nil {
		miss(from.DB.QueryRowContext(ctx, "SELECT count(*) FROM schema_updates").Scan(&r.IBRAMENU.Database))
		miss(people(ctx, from.DB, &r.People))
		miss(maintenance(ctx, from.DB, &r.Maintenance))
		miss(alerts(ctx, from.DB, now, &r.Alerts))
		since := now.Add(-7 * 24 * time.Hour).Unix()
		for _, part := range []struct {
			into  *[]Count
			query string
		}{
			{&r.Week.ProxmoxActions, "SELECT action, state, count(*) FROM jobs WHERE started_at >= ? GROUP BY action, state"},
			{&r.Week.LinuxActions, "SELECT action, state, count(*) FROM linux_jobs WHERE started_at >= ? GROUP BY action, state"},
			{&r.Week.CreateSteps, `SELECT s.name, s.state, count(*) FROM create_steps s JOIN create_runs r ON r.id = s.run_id
				WHERE r.started_at >= ? AND s.state NOT IN ('waiting', 'skipped') GROUP BY s.name, s.state`},
			{&r.Week.Maintenance, "SELECT kind, state, count(*) FROM schedule_runs WHERE started_at >= ? GROUP BY kind, state"},
			{&r.Week.PatchRuns, "SELECT 'patch', state, count(*) FROM linux_patch_runs WHERE started_at >= ? GROUP BY state"},
		} {
			var err error
			*part.into, err = counts(ctx, from.DB, part.query, since)
			miss(err)
		}
	}
	if from.Linux != nil {
		list, err := from.Linux.List(ctx)
		miss(err)
		for i, host := range list {
			r.Linux = append(r.Linux, linuxServer(i+1, host, now))
		}
	}

	wg.Wait()
	miss(serversErr)
	miss(backupErr)
	if servers != nil {
		r.Proxmox = servers
	}
	if backupServers != nil {
		r.BackupServers = backupServers
	}
	return r
}

// inContainer reports whether IBRAMENU runs in a Docker or Podman container.
func inContainer() bool {
	for _, mark := range []string{"/.dockerenv", "/run/.containerenv"} {
		if exists(mark) {
			return true
		}
	}
	return false
}

func people(ctx context.Context, db *sql.DB, into *People) error {
	rows, err := db.QueryContext(ctx, "SELECT role, count(*), count(totp_secret) FROM users GROUP BY role")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var role string
		var all, twoFactor int
		if err := rows.Scan(&role, &all, &twoFactor); err != nil {
			return err
		}
		switch role {
		case "admin":
			into.Administrators = all
		case "operator":
			into.Operators = all
		case "viewer":
			into.Viewers = all
		}
		into.TwoFactor += twoFactor
	}
	return rows.Err()
}

func maintenance(ctx context.Context, db *sql.DB, into *[]Maintenance) error {
	rows, err := db.QueryContext(ctx, `SELECT s.kind, s.enabled, s.all_servers,
		coalesce((SELECT r.state FROM schedule_runs r WHERE r.schedule_id = s.id ORDER BY r.id DESC LIMIT 1), '')
		FROM schedules s ORDER BY s.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, last string
		var m Maintenance
		if err := rows.Scan(&kind, &m.Enabled, &m.AllServers, &last); err != nil {
			return err
		}
		m.Kind, m.LastRun = word(kind), word(last)
		*into = append(*into, m)
	}
	return rows.Err()
}

func alerts(ctx context.Context, db *sql.DB, now time.Time, into *Alerts) error {
	rows, err := db.QueryContext(ctx, "SELECT kind, enabled FROM alert_channels")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var enabled bool
		if err := rows.Scan(&kind, &enabled); err != nil {
			return err
		}
		into.Channels[word(kind)]++
		if !enabled {
			into.TurnedOff++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	sent, err := db.QueryContext(ctx, `SELECT d.state, count(*) FROM alert_deliveries d JOIN alerts a ON a.id = d.alert_id
		WHERE a.at >= ? GROUP BY d.state`, now.Add(-7*24*time.Hour).Unix())
	if err != nil {
		return err
	}
	defer sent.Close()
	for sent.Next() {
		var state string
		var count int
		if err := sent.Scan(&state, &count); err != nil {
			return err
		}
		into.Week[word(state)] += count
	}
	return sent.Err()
}

// counts reads rows of a name, a state and a number.
func counts(ctx context.Context, db *sql.DB, query string, since int64) ([]Count, error) {
	list := []Count{}
	rows, err := db.QueryContext(ctx, query, since)
	if err != nil {
		return list, err
	}
	defer rows.Close()
	// Two names that are not in the list both become "other": add them up.
	total := map[[2]Word]int{}
	for rows.Next() {
		var action, state string
		var count int
		if err := rows.Scan(&action, &state, &count); err != nil {
			return list, err
		}
		total[[2]Word{word(action), word(state)}] += count
	}
	for key, count := range total {
		list = append(list, Count{key[0], key[1], count})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Action != list[j].Action {
			return list[i].Action < list[j].Action
		}
		return list[i].State < list[j].State
	})
	return list, rows.Err()
}

// certificate says how a saved connection trusts its server.
func certificate(fingerprint string) Word {
	if fingerprint != "" {
		return "confirmed-by-hand"
	}
	return "trusted-by-system"
}

// problem puts what a Proxmox server's connection says into one of a few
// words. The sentence itself can name the server, so it is never copied.
func problem(text string) Word {
	switch {
	case text == "":
		return "none"
	case text == proxmox.ErrRefused.Error():
		return "token-rejected"
	case text == proxmox.ErrCertChanged.Error():
		return "certificate-changed"
	case text == proxmox.ErrNoRights.Error() || text == proxmox.ErrForbidden.Error():
		return "no-privileges"
	case text == (proxmox.Unreachable{}).Error() || strings.HasPrefix(text, "Couldn't reach "):
		return "unreachable"
	}
	return "other"
}

func proxmoxParts(ctx context.Context, from Sources) ([]ProxmoxPart, error) {
	connections, err := from.Proxmox.List(ctx)
	if err != nil {
		return nil, err
	}
	parts := make([]ProxmoxPart, len(connections))
	var wg sync.WaitGroup
	for i, c := range connections {
		parts[i] = ProxmoxPart{
			Server: i + 1, Version: version(c.Version), Answers: c.Problem == "", Problem: problem(c.Problem),
			Certificate: certificate(c.Fingerprint), ActionToken: c.ActionTokenID != "", CreateToken: c.CreateTokenID != "",
		}
		if c.Problem != "" {
			continue
		}
		wg.Go(func() {
			part := &parts[i]
			inventory, err := from.Proxmox.Inventory(ctx, c.ID)
			if err != nil {
				part.Answers, part.Problem = false, "other"
				return
			}
			part.Nodes = len(inventory.Nodes)
			for _, node := range inventory.Nodes {
				if node.Online {
					part.NodesOnline++
				}
			}
			for _, guest := range inventory.Guests {
				switch {
				case guest.Template:
					part.Templates++
					continue
				case guest.Kind == "vm":
					part.VMs++
				default:
					part.Containers++
				}
				if guest.Status == "running" {
					part.Running++
				}
			}
			part.Storage = map[Word]int{}
			for _, storage := range inventory.Storage {
				part.Storage[word(storage.Kind)]++
			}
			part.BackupJobs, part.BackupJobsUnread = len(inventory.BackupJobs), inventory.BackupProblem != ""
		})
	}
	wg.Wait()
	return parts, nil
}

func backupParts(ctx context.Context, from Sources) ([]BackupServer, error) {
	connections, err := from.BackupServers.List(ctx)
	if err != nil {
		return nil, err
	}
	parts := make([]BackupServer, len(connections))
	for i, c := range connections {
		parts[i] = BackupServer{Server: i + 1, Version: version(c.Version), Answers: c.Problem == "", Certificate: certificate(c.Fingerprint)}
	}
	return parts, nil
}

func linuxServer(number int, host hosts.Host, now time.Time) LinuxServer {
	s := LinuxServer{
		Server: number, Connected: host.Connected, LastSeenMinutes: -1,
		Agent: version(strings.TrimPrefix(host.AgentVersion, "v")), AgentNote: host.AgentNote != "",
		System: "unknown", Services: "unknown", Docker: "unknown", FactsProblem: host.Problem != "",
	}
	if host.LastSeen > 0 {
		s.LastSeenMinutes = int64(now.Sub(time.Unix(host.LastSeen, 0)) / time.Minute)
	}
	if host.Limits != nil {
		s.System, s.Services, s.Docker = word(host.Limits.System), word(host.Limits.Services), word(host.Limits.Docker)
	}
	if f := host.Facts; f != nil {
		s.OS, s.OSVersion, s.Kernel = word(f.OSID), version(f.OSVersion), version(f.Kernel)
		s.Architecture, s.Virtualization = word(f.Arch), word(f.Virtualization)
		s.CPUs, s.MemoryMB, s.RebootNeeded = f.CPUs, f.MemoryTotal>>20, f.RebootRequired
		if f.DiskTotal > 0 {
			s.DiskPercent = int(f.DiskUsed * 100 / f.DiskTotal)
		}
	}
	return s
}
