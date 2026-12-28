// Package ops defines every operation a managed host can be asked to do.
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

// Level is how much a host allows. The host's own policy file sets it.
type Level int

const (
	ReadOnly Level = iota
	Maintenance
	Full
)

func (l Level) String() string {
	return [...]string{"read-only", "maintenance", "full"}[l]
}

// ParseLevel reads a level name.
func ParseLevel(s string) (Level, error) {
	for l := ReadOnly; l <= Full; l++ {
		if l.String() == s {
			return l, nil
		}
	}
	return ReadOnly, fmt.Errorf("unknown level %q: use read-only, maintenance or full", s)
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
	Min    Level // the lowest level that allows it
	Docker bool  // needs Docker management switched on in the policy
}

// Catalogue is the fixed list. A request for anything else is refused.
var Catalogue = map[string]Spec{
	"system.info":              {Min: ReadOnly},
	"updates.list":             {Min: ReadOnly},
	"updates.install":          {Min: Maintenance},
	"service.restart":          {Min: Maintenance},
	"docker.containers.list":   {Min: ReadOnly, Docker: true},
	"docker.container.restart": {Min: Maintenance, Docker: true},
	// Deploying any Compose file equals root on the host, so it needs the
	// top level. The proof of concept defines it and does not build it.
	"compose.deploy": {Min: Full, Docker: true},
	// Updating the agent is checked against the project's release key, not
	// against anything the server says.
	"agent.update": {Min: ReadOnly},
}

// ServiceRestart names one systemd service.
type ServiceRestart struct {
	Unit string `json:"unit"`
}

var unitRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@_.:-]{0,200}\.service$`)

func (p ServiceRestart) Validate() error {
	if !unitRE.MatchString(p.Unit) {
		return fmt.Errorf("%q is not a service name", p.Unit)
	}
	return nil
}

// Package is one approved package version.
type Package struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// UpdatesInstall lists the exact versions a person approved.
type UpdatesInstall struct {
	Packages []Package `json:"packages"`
}

var (
	pkgNameRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{1,100}(:[a-z0-9]{1,20})?$`)
	pkgVersionRE = regexp.MustCompile(`^[0-9][A-Za-z0-9.+:~-]{0,100}$`)
)

func (p UpdatesInstall) Validate() error {
	if len(p.Packages) == 0 || len(p.Packages) > 2000 {
		return fmt.Errorf("the list needs 1 to 2000 packages")
	}
	for _, pkg := range p.Packages {
		if !pkgNameRE.MatchString(pkg.Name) {
			return fmt.Errorf("%q is not a package name", pkg.Name)
		}
		if !pkgVersionRE.MatchString(pkg.Version) {
			return fmt.Errorf("%q is not a package version", pkg.Version)
		}
	}
	return nil
}

// ContainerRestart names one container by its ID.
type ContainerRestart struct {
	ID string `json:"id"`
}

var containerIDRE = regexp.MustCompile(`^[a-f0-9]{12,64}$`)

func (p ContainerRestart) Validate() error {
	if !containerIDRE.MatchString(p.ID) {
		return fmt.Errorf("%q is not a container ID", p.ID)
	}
	return nil
}

// AgentUpdate points at a downloaded release. Manifest and Signature come
// from the project's release, and File is where the agent's network half
// saved the download.
type AgentUpdate struct {
	Manifest  string `json:"manifest"`
	Signature string `json:"signature"`
	File      string `json:"file"`
}

func (p AgentUpdate) Validate() error {
	if p.Manifest == "" || p.Signature == "" || p.File == "" {
		return fmt.Errorf("manifest, signature and file are all needed")
	}
	return nil
}

// Decode reads params into a typed value. Unknown fields and trailing data
// are errors, so a request can carry nothing beyond what the operation takes.
func Decode(raw json.RawMessage, into interface{ Validate() error }) error {
	if len(raw) == 0 {
		return fmt.Errorf("this operation needs parameters")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("parameters: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("parameters: unexpected data after the value")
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
