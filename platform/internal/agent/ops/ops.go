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
	AgentInfo    = "agent.info"
	SystemInfo   = "system.info"
	ServicesList = "services.list"
	ServiceLogs  = "service.logs"
)

// Catalogue is the fixed list. A request for anything else is refused.
var Catalogue = map[string]Spec{
	// What the agent is and what the host allows. It reveals nothing about
	// the host itself, so that a host can be listed with every area off.
	AgentInfo:  {},
	SystemInfo: {Area: System, Min: ReadOnly},
	// Logs can hold what a service printed by mistake, such as a password.
	// A host that minds turns its services area off.
	ServicesList: {Area: Services, Min: ReadOnly},
	ServiceLogs:  {Area: Services, Min: ReadOnly},
}

// AgentFacts is the answer to agent.info.
type AgentFacts struct {
	Version string `json:"version"`
	Limits  Limits `json:"limits"`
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
}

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
		return Request{}, fmt.Errorf("the request is not valid")
	}
	if dec.More() {
		return Request{}, fmt.Errorf("the request is not valid")
	}
	return req, nil
}
