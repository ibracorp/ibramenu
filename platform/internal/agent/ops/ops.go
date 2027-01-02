// Package ops defines every operation that a managed Linux host can be
// asked to do.
//
// An operation is defined here once, apart from how the request reaches the
// host. The agent is the first carrier. A later SSH or Ansible carrier would
// send the same requests and get the same checks.
package ops

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Area is a part of a host that has a limit of its own.
type Area string

const (
	System   Area = "system"   // the operating system and its packages
	Services Area = "services" // systemd services and their logs
	Docker   Area = "docker"   // containers and Compose projects
)

// Areas lists every area, in the order they are shown.
var Areas = []Area{System, Services, Docker}

// Level is how much a host allows in one area. The host's own policy file
// sets it, and nothing that the server sends can change it.
type Level int

const (
	Off      Level = iota // IBRAMENU may not even look
	ReadOnly              // IBRAMENU may look and never change
	Manage                // IBRAMENU may make the changes a person approves
)

var levelNames = [...]string{"off", "read-only", "manage"}

func (l Level) String() string {
	if l < Off || l > Manage {
		return "off"
	}
	return levelNames[l]
}

// ParseLevel reads the name of a level.
func ParseLevel(s string) (Level, error) {
	for l, name := range levelNames {
		if name == s {
			return Level(l), nil
		}
	}
	return Off, fmt.Errorf("unknown level %q: use off, read-only or manage", s)
}

// Limits says what a host allows in each area, in words.
type Limits struct {
	System   string `json:"system"`
	Services string `json:"services"`
	Docker   string `json:"docker"`
}

// Request asks for one operation.
type Request struct {
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Result codes.
const (
	CodeRefused = "refused" // the host's policy or the fixed list forbids it
	CodeInvalid = "invalid" // a value in the request is not acceptable
	CodeFailed  = "failed"  // it was allowed and tried, and it failed
)

// Result is the answer to a Request.
type Result struct {
	OK    bool            `json:"ok"`
	Code  string          `json:"code,omitempty"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Spec describes one operation of the fixed list.
type Spec struct {
	Area Area  // the area whose limit applies. Empty: always allowed.
	Min  Level // the lowest level of that area that allows it
}

// Names of the operations.
const (
	AgentInfo = "agent.info"
	// AgentUpdate replaces the agent with a newer release that the project
	// signed. The network half has fetched it beforehand.
	AgentUpdate  = "agent.update"
	SystemInfo   = "system.info"
	ServicesList = "services.list"
	ServiceLogs  = "service.logs"

	UpdatesList    = "updates.list"
	UpdatesRefresh = "updates.refresh"
	UpdatesInstall = "updates.install"
	// UpdatesRepair finishes a package install that was interrupted.
	UpdatesRepair  = "updates.repair"
	ServiceRestart = "service.restart"
	// SystemPower reboots the host or shuts it down.
	SystemPower = "system.power"
)

// Changes reports whether an operation changes the host. IBRAMENU saves such
// a request before it is sent, and sends it once.
func Changes(op string) bool {
	return Catalogue[op].Min >= Manage
}

// Catalogue is the fixed list. A request for anything else is refused.
var Catalogue = map[string]Spec{
	// What the agent is and what the host allows. It reveals nothing about
	// the host itself, so that a host can be listed with every area off.
	AgentInfo:   {},
	AgentUpdate: {Area: System, Min: Manage},
	SystemInfo:  {Area: System, Min: ReadOnly},
	// Logs can hold what a service printed by mistake, such as a password.
	// A host that minds turns its services area off.
	ServicesList: {Area: Services, Min: ReadOnly},
	ServiceLogs:  {Area: Services, Min: ReadOnly},

	UpdatesList: {Area: System, Min: ReadOnly},
	// Fetching the package lists writes to the host and uses its network.
	UpdatesRefresh: {Area: System, Min: Manage},
	UpdatesInstall: {Area: System, Min: Manage},
	UpdatesRepair:  {Area: System, Min: Manage},
	ServiceRestart: {Area: Services, Min: Manage},
	SystemPower:    {Area: System, Min: Manage},
}

// AgentFacts is the answer to agent.info.
type AgentFacts struct {
	Version string `json:"version"`
	Limits  Limits `json:"limits"`
	// Note says how the agent's last update of itself went, if it went wrong.
	Note string `json:"note,omitempty"`
	// PolicyProblem says why the host's policy file can't be used. The
	// limits are then all "off".
	PolicyProblem string `json:"policyProblem,omitempty"`
}

// SystemFacts is the answer to system.info: a chosen set of facts, not
// everything that is readable on the host.
type SystemFacts struct {
	Hostname string `json:"hostname"`
	// OS is the name for people, such as "Debian GNU/Linux 12 (bookworm)".
	OS        string `json:"os"`
	OSID      string `json:"osId"`      // "debian", "ubuntu"
	OSVersion string `json:"osVersion"` // "12", "24.04"
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	// Virtualization is what systemd detects, such as "kvm" or "lxc".
	// Empty on a physical machine or when it cannot be told.
	Virtualization string  `json:"virtualization"`
	UptimeSeconds  int64   `json:"uptimeSeconds"`
	CPUs           int     `json:"cpus"`
	Load1          float64 `json:"load1"`
	MemoryTotal    int64   `json:"memoryTotal"` // bytes
	MemoryUsed     int64   `json:"memoryUsed"`
	DiskTotal      int64   `json:"diskTotal"` // bytes, of the root file system
	DiskUsed       int64   `json:"diskUsed"`
	RebootRequired bool    `json:"rebootRequired"`
	// MACs are the hardware addresses of the host's network interfaces, in
	// small letters. IBRAMENU finds the Proxmox guest that the host is by them.
	MACs []string `json:"macs,omitempty"`
	// Disks are the host's own file systems, the root file system first.
	// Agents before 3.0.0-preview.3 report none.
	Disks []Disk `json:"disks,omitempty"`
}

// Disk is one file system on a disk of the host itself. Network shares and
// the file systems that the kernel makes up are left out.
type Disk struct {
	Mount string `json:"mount"` // where it is, such as "/" or "/var"
	Type  string `json:"type"`  // "ext4", "xfs", "zfs"
	Total int64  `json:"total"` // bytes
	Used  int64  `json:"used"`
	// Files is how many files it has room for in all, and FilesUsed how
	// many of those exist. Both are 0 where the file system has no such limit.
	Files     int64 `json:"files,omitempty"`
	FilesUsed int64 `json:"filesUsed,omitempty"`
}

// MaxDisks is the most file systems that a host reports.
const MaxDisks = 16

// DiskFor returns the reported file system that holds path, and false for
// a host that reported none.
func (f SystemFacts) DiskFor(path string) (Disk, bool) {
	var best Disk
	found := false
	for _, d := range f.Disks {
		inside := d.Mount == "/" || path == d.Mount || strings.HasPrefix(path, d.Mount+"/")
		if inside && (!found || len(d.Mount) > len(best.Mount)) {
			best, found = d, true
		}
	}
	return best, found
}

var macRE = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

// ValidMAC reports whether text is a hardware address in small letters.
func ValidMAC(text string) bool { return macRE.MatchString(text) && text != "00:00:00:00:00:00" }

// MaxMACs is the most hardware addresses that a host reports.
const MaxMACs = 32

// Service is one systemd service, as "systemctl list-units" describes it.
type Service struct {
	Unit        string `json:"unit"` // such as "nginx.service"
	Description string `json:"description"`
	// Load is "loaded", "not-found", "masked" and so on.
	Load string `json:"load"`
	// Active is "active", "inactive", "failed", "activating" and so on.
	Active string `json:"active"`
	// Sub is the detail, such as "running", "exited" or "dead".
	Sub string `json:"sub"`
}

// ServiceList is the answer to services.list.
type ServiceList struct {
	Services []Service `json:"services"`
}

// LogRequest names one service and how many of its latest log lines to read.
type LogRequest struct {
	Unit  string `json:"unit"`
	Lines int    `json:"lines"`
}

// MaxLogLines is the most log lines that one request may ask for.
const MaxLogLines = 1000

var unitRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@_.:\\-]{0,200}\.service$`)

// ValidUnit reports whether text is the name of a systemd service.
func ValidUnit(text string) bool { return unitRE.MatchString(text) }

func (p LogRequest) Validate() error {
	if !ValidUnit(p.Unit) {
		return fmt.Errorf("%q is not the name of a service", p.Unit)
	}
	if p.Lines < 1 || p.Lines > MaxLogLines {
		return fmt.Errorf("the number of lines must be 1 to %d", MaxLogLines)
	}
	return nil
}

// ServiceLog is the answer to service.logs.
type ServiceLog struct {
	Unit string `json:"unit"`
	// Text is the latest lines, oldest first.
	Text string `json:"text"`
	// Cut is true if the start was left out because the text was too long.
	Cut bool `json:"cut"`
}

// Update is one package that the host's package manager would upgrade.
type Update struct {
	Name string `json:"name"`
	// Current is empty for a package that an upgrade would newly install.
	Current  string `json:"current,omitempty"`
	New      string `json:"new"`
	Security bool   `json:"security"`
}

// UpdateList is the answer to updates.list.
type UpdateList struct {
	Updates        []Update `json:"updates"`
	RebootRequired bool     `json:"rebootRequired"`
	// ListsAt is when the host last fetched its package lists, as Unix time.
	// 0 if that cannot be told.
	ListsAt int64 `json:"listsAt"`
	// Busy is true while another program on the host uses the package
	// manager, so that updates cannot be installed right now.
	Busy bool `json:"busy,omitempty"`
	// Interrupted is true if an earlier install was stopped halfway. The
	// package manager then refuses every install until that one is finished.
	Interrupted bool `json:"interrupted,omitempty"`
}

// Package is one package at one exact version.
type Package struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// InstallRequest lists the exact versions that a person approved.
type InstallRequest struct {
	Packages []Package `json:"packages"`
}

// MaxPackages is the most packages that one request may install.
const MaxPackages = 2000

var (
	pkgNameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,100}(:[a-z0-9-]{1,20})?$`)
	pkgVersionRE = regexp.MustCompile(`^[0-9][A-Za-z0-9.+:~-]{0,100}$`)
)

func (p InstallRequest) Validate() error {
	if len(p.Packages) == 0 || len(p.Packages) > MaxPackages {
		return fmt.Errorf("the list needs 1 to %d packages", MaxPackages)
	}
	seen := map[string]bool{}
	for _, pkg := range p.Packages {
		if !pkgNameRE.MatchString(pkg.Name) {
			return fmt.Errorf("%q is not the name of a package", pkg.Name)
		}
		if !pkgVersionRE.MatchString(pkg.Version) {
			return fmt.Errorf("%q is not the version of a package", pkg.Version)
		}
		if seen[pkg.Name] {
			return fmt.Errorf("%s is in the list twice", pkg.Name)
		}
		seen[pkg.Name] = true
	}
	return nil
}

// RestartRequest names one service to restart.
type RestartRequest struct {
	Unit string `json:"unit"`
}

func (p RestartRequest) Validate() error {
	if !ValidUnit(p.Unit) {
		return fmt.Errorf("%q is not the name of a service", p.Unit)
	}
	return nil
}

// What system.power can do to a host.
const (
	PowerReboot   = "reboot"
	PowerShutdown = "shutdown"
)

// PowerRequest says whether to reboot the host or to shut it down.
type PowerRequest struct {
	Action string `json:"action"`
}

func (p PowerRequest) Validate() error {
	if p.Action != PowerReboot && p.Action != PowerShutdown {
		return fmt.Errorf("%q is neither %q nor %q", p.Action, PowerReboot, PowerShutdown)
	}
	return nil
}

// Outcome is the answer to an operation that changed the host: what the
// programs printed, for the person to read.
type Outcome struct {
	Output string `json:"output"`
	// RebootRequired says whether the host now needs a restart.
	RebootRequired bool `json:"rebootRequired"`
}

// Decode reads params into a typed value. Unknown fields and trailing data
// are errors, so a request can carry nothing beyond what the operation takes.
func Decode(raw json.RawMessage, into interface{ Validate() error }) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf("this operation needs parameters")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("the parameters are not valid")
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("the parameters are not valid")
	}
	return into.Validate()
}

// NoParams checks that an operation without parameters got none.
func NoParams(raw json.RawMessage) error {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" || string(t) == "{}" {
		return nil
	}
	return fmt.Errorf("this operation takes no parameters")
}

// DecodeRequest reads one request. Unknown fields and trailing data are
// errors, so a request can carry nothing beyond what is defined here.
func DecodeRequest(raw []byte) (Request, error) {
	var req Request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return Request{}, fmt.Errorf("the request isn't valid")
	}
	if dec.More() {
		return Request{}, fmt.Errorf("the request isn't valid")
	}
	return req, nil
}
