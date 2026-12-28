// Package hostexec carries out operations on the host it runs on.
//
// It is the only code that needs root, and it trusts nothing it is sent.
// Every request is checked against the fixed list, the host's policy file
// and the rules for each value before anything runs. Programs are started
// with separate arguments and never through a shell.
package hostexec

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/agent-poc/internal/ops"
	"github.com/ibracorp/ibramenu/agent-poc/internal/policy"
)

// Executor runs operations within the host's policy.
type Executor struct {
	Version      string
	PolicyPath   string
	StrictPolicy bool   // refuse a policy file that others than root can change
	DockerSocket string // normally /var/run/docker.sock

	// Run starts a program and returns its output. Tests replace it.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Update installs a checked release. Only the long-running agent sets it.
	Update func(ctx context.Context, p ops.AgentUpdate) (string, error)
}

// RunCommand is the normal Run: a fixed search path, a plain environment,
// and no shell.
func RunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s: %w: %s", name, err, lastLine(out))
	}
	return out, nil
}

func refused(format string, a ...any) ops.Result {
	return ops.Result{Code: ops.CodeRefused, Error: fmt.Sprintf(format, a...)}
}

func invalid(err error) ops.Result {
	return ops.Result{Code: ops.CodeInvalid, Error: err.Error()}
}

func failed(err error) ops.Result {
	return ops.Result{Code: ops.CodeFailed, Error: err.Error()}
}

func done(data any) ops.Result {
	raw, err := json.Marshal(data)
	if err != nil {
		return failed(err)
	}
	return ops.Result{OK: true, Data: raw}
}

// Do checks one request and carries it out.
func (e *Executor) Do(ctx context.Context, req ops.Request) ops.Result {
	spec, known := ops.Catalogue[req.Op]
	if !known {
		return refused("%q is not on the list of operations", req.Op)
	}
	pol, level, err := policy.Load(e.PolicyPath, e.StrictPolicy)
	if err != nil {
		// A policy that cannot be trusted allows nothing.
		return refused("this host's policy cannot be used: %v", err)
	}
	if level < spec.Min {
		return refused("this host allows %s, and %s needs %s", level, req.Op, spec.Min)
	}
	if spec.Docker && !pol.Docker {
		return refused("Docker management is switched off on this host")
	}

	switch req.Op {
	case "system.info":
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return e.systemInfo(pol)
	case "updates.list":
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return e.updatesList(ctx)
	case "updates.install":
		var p ops.UpdatesInstall
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.updatesInstall(ctx, p)
	case "service.restart":
		var p ops.ServiceRestart
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		if !slices.Contains(pol.Services, p.Unit) {
			return refused("%s is not on this host's list of services", p.Unit)
		}
		if _, err := e.Run(ctx, "systemctl", "restart", "--", p.Unit); err != nil {
			return failed(err)
		}
		return done(map[string]string{"restarted": p.Unit})
	case "docker.containers.list":
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		list, err := e.containers(ctx)
		if err != nil {
			return failed(err)
		}
		return done(list)
	case "docker.container.restart":
		var p ops.ContainerRestart
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.containerRestart(ctx, p)
	case "agent.update":
		var p ops.AgentUpdate
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		if !pol.SelfUpdate {
			return refused("updates of the agent are switched off on this host")
		}
		if e.Update == nil {
			return refused("the agent can only update itself while it runs as a service")
		}
		version, err := e.Update(ctx, p)
		if err != nil {
			return failed(err)
		}
		return done(map[string]string{"installed": version})
	}
	return refused("%s is planned and not built yet", req.Op)
}

func (e *Executor) systemInfo(pol policy.Policy) ops.Result {
	info := map[string]any{
		"agent_version": e.Version,
		"level":         pol.Level,
		"docker":        pol.Docker,
		"services":      pol.Services,
	}
	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
				info["os"] = strings.Trim(v, `"`)
			}
		}
	}
	if raw, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		info["kernel"] = strings.TrimSpace(string(raw))
	}
	return done(info)
}

// Update is one package that apt would upgrade.
type Update struct {
	Name     string `json:"name"`
	Current  string `json:"current,omitempty"`
	New      string `json:"new"`
	Security bool   `json:"security"`
}

var instRE = regexp.MustCompile(`^Inst (\S+) (?:\[(\S+)\] )?\((\S+) ([^)]*)\)`)

// ParseUpgrades reads the "Inst" lines of an apt-get simulation.
func ParseUpgrades(out []byte) []Update {
	list := []Update{}
	for _, line := range strings.Split(string(out), "\n") {
		m := instRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		list = append(list, Update{
			Name: m[1], Current: m[2], New: m[3],
			Security: strings.Contains(strings.ToLower(m[4]), "security"),
		})
	}
	return list
}

func (e *Executor) updatesList(ctx context.Context) ops.Result {
	// A simulation: apt works out what it would do and changes nothing.
	out, err := e.Run(ctx, "apt-get", "--simulate", "--quiet", "dist-upgrade")
	if err != nil {
		return failed(err)
	}
	_, statErr := os.Stat("/run/reboot-required")
	return done(map[string]any{
		"updates":         ParseUpgrades(out),
		"reboot_required": statErr == nil,
	})
}

var candidateRE = regexp.MustCompile(`(?m)^\s*Candidate:\s*(\S+)`)

func (e *Executor) updatesInstall(ctx context.Context, p ops.UpdatesInstall) ops.Result {
	args := []string{"install", "--yes", "--only-upgrade", "--no-install-recommends", "--"}
	for _, pkg := range p.Packages {
		// Stop if the version on offer is no longer the approved one.
		out, err := e.Run(ctx, "apt-cache", "policy", "--", pkg.Name)
		if err != nil {
			return failed(err)
		}
		m := candidateRE.FindSubmatch(out)
		if m == nil || string(m[1]) != pkg.Version {
			return refused("%s is no longer offered at the approved version %s, so nothing was installed", pkg.Name, pkg.Version)
		}
		args = append(args, pkg.Name+"="+pkg.Version)
	}
	if _, err := e.Run(ctx, "apt-get", args...); err != nil {
		return failed(err)
	}
	return done(map[string]int{"installed": len(p.Packages)})
}

// Container is the part of Docker's description that IBRAMENU shows. It
// leaves out environment variables, which often hold passwords.
type Container struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Project string `json:"project,omitempty"`
}

// docker sends one fixed request to the local Docker socket. Callers build
// the path from checked values only: no request from outside reaches it as is.
func (e *Executor) docker(ctx context.Context, method, path string) ([]byte, error) {
	client := &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", e.DockerSocket)
			},
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Docker did not answer: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Docker answered %s: %s", resp.Status, lastLine(body))
	}
	return body, nil
}

func (e *Executor) containers(ctx context.Context) ([]Container, error) {
	body, err := e.docker(ctx, http.MethodGet, "/containers/json?all=1")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		ID     string `json:"Id"`
		Names  []string
		Image  string
		State  string
		Status string
		Labels map[string]string
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	list := make([]Container, 0, len(raw))
	for _, c := range raw {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		list = append(list, Container{
			ID: c.ID, Name: name, Image: c.Image, State: c.State, Status: c.Status,
			Project: c.Labels["com.docker.compose.project"],
		})
	}
	return list, nil
}

func (e *Executor) containerRestart(ctx context.Context, p ops.ContainerRestart) ops.Result {
	list, err := e.containers(ctx)
	if err != nil {
		return failed(err)
	}
	// Use the full ID that Docker reported, never the text that was sent.
	var full string
	for _, c := range list {
		if strings.HasPrefix(c.ID, p.ID) {
			if full != "" {
				return invalid(fmt.Errorf("%s matches more than one container", p.ID))
			}
			full = c.ID
		}
	}
	if full == "" {
		return invalid(fmt.Errorf("no container has the ID %s", p.ID))
	}
	if _, err := e.docker(ctx, http.MethodPost, "/containers/"+full+"/restart?t=10"); err != nil {
		return failed(err)
	}
	return done(map[string]string{"restarted": full})
}

func lastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	last := lines[len(lines)-1]
	if len(last) > 300 {
		last = last[:300]
	}
	return last
}
