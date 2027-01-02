package demo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/apps"
	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

// machine stands in for one Linux server and its agent. It answers the same
// operations as a real agent, from data that is kept in memory. No program
// is started, and nothing outside its own throwaway folder is read or written.
type machine struct {
	name    string
	version string
	policy  policy.Policy
	facts   ops.SystemFacts
	booted  time.Time

	mu       sync.Mutex
	services []ops.Service
	updates  []ops.Update
	listsAt  time.Time
	reboot   bool

	// docker is nil on a server without Docker.
	docker *docker
	// apps carries out the operations on apps from the catalogue: the real
	// app manager, working in the throwaway folder with the made-up Docker.
	apps *hostexec.Executor
	// quick skips the pauses while the demo is being prepared.
	quick atomic.Bool
}

func (m *machine) wait(length time.Duration) {
	if !m.quick.Load() {
		time.Sleep(length)
	}
}

func done(data any) ops.Result {
	raw, err := json.Marshal(data)
	if err != nil {
		return failed(err)
	}
	return ops.Result{OK: true, Data: raw}
}

func refused(format string, a ...any) ops.Result {
	return ops.Result{Code: ops.CodeRefused, Error: fmt.Sprintf(format, a...)}
}

func invalid(err error) ops.Result { return ops.Result{Code: ops.CodeInvalid, Error: err.Error()} }

func failed(err error) ops.Result { return ops.Result{Code: ops.CodeFailed, Error: err.Error()} }

// rebooted is what a reboot of the server's Proxmox guest leaves: it has
// just started, and no update waits for a reboot any more.
func (m *machine) rebooted() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.booted, m.reboot = time.Now(), false
}

// followReboots makes a restart of a guest on the stand-in Proxmox server
// show on the Linux server that the guest is, until ctx ends.
func followReboots(ctx context.Context, fake *proxmoxtest.Server, servers []*machine) {
	seen := 0
	for tick := time.NewTicker(time.Second); ; {
		select {
		case <-ctx.Done():
			tick.Stop()
			return
		case <-tick.C:
		}
		tasks := fake.Tasks()
		for ; seen < len(tasks) && tasks[seen].Exit != ""; seen++ {
			if task := tasks[seen]; task.Exit == "OK" && (task.Action == "reboot" || task.Action == "start") {
				for _, server := range servers {
					if slices.Contains(server.facts.MACs, mac(task.GuestID)) {
						server.rebooted()
					}
				}
			}
		}
	}
}

// newMachine prepares a server. root is its own empty folder.
func newMachine(root, version string, facts ops.SystemFacts, pol policy.Policy, uptime time.Duration, address string) (*machine, error) {
	m := &machine{name: facts.Hostname, version: version, policy: pol, facts: facts, booted: time.Now().Add(-uptime),
		listsAt: time.Now().Add(-5 * time.Hour)}
	m.quick.Store(true)
	if pol.Level(ops.Docker) == ops.Off {
		return m, nil
	}
	for _, folder := range []string{apps.AppsDir, "/mnt/media", "/srv"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0o755); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(pol)
	if err != nil {
		return nil, err
	}
	policyFile := filepath.Join(root, "policy.json")
	if err := os.WriteFile(policyFile, raw, 0o600); err != nil {
		return nil, err
	}
	m.docker = newDocker(root, m.wait)
	m.apps = &hostexec.Executor{Version: version, PolicyPath: policyFile, Apps: &apps.Manager{
		Root:        root,
		Containers:  m.docker.appContainers,
		Run:         m.docker.run,
		PortFree:    m.docker.portFree,
		Answers:     m.docker.answers,
		HostAddress: func() string { return address },
		Addresses:   func() []string { return []string{address} },
		TimeZone:    func() string { return "Etc/UTC" },
		MemoryMB:    func() int { return int(facts.MemoryTotal >> 20) },
		Arch:        "amd64",
		// What is prepared before the demo opens looks some days old.
		Now: func() time.Time {
			if m.quick.Load() {
				return time.Now().Add(-5 * 24 * time.Hour)
			}
			return time.Now()
		},
		// A tenth of the real waits is enough to see the steps go by.
		Pause: func(_ context.Context, length time.Duration) { m.wait(length / 10) },
	}}
	return m, nil
}

// Do answers one request, within the limits of the server's policy.
func (m *machine) Do(req ops.Request) ops.Result {
	spec, known := ops.Catalogue[req.Op]
	if !known {
		return refused("%q is not on the list of operations", req.Op)
	}
	if spec.Area != "" {
		if level := m.policy.Level(spec.Area); level < spec.Min {
			return refused("this host allows %q for its %s, and %s needs %q", level, spec.Area, req.Op, spec.Min)
		}
	}
	switch {
	case req.Op == ops.AgentUpdate:
		return refused("the demo's servers have no agent to update")
	case strings.HasPrefix(req.Op, "apps."):
		return m.apps.Do(context.Background(), req)
	case spec.Area == ops.Docker:
		return m.docker.do(req)
	}

	switch req.Op {
	case ops.SystemPower:
		var p ops.PowerRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		if p.Action != ops.PowerReboot {
			return refused("the demo's servers are started and shut down through its Proxmox server")
		}
		m.rebooted()
		return done(ops.Outcome{Output: "The server reboots in a few seconds.\n"})
	case ops.UpdatesRefresh:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		m.wait(2 * time.Second)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.listsAt = time.Now()
		return done(ops.Outcome{Output: "Hit:1 http://deb.debian.org/debian trixie InRelease\nHit:2 http://deb.debian.org/debian trixie-updates InRelease\n" +
			"Hit:3 http://security.debian.org/debian-security trixie-security InRelease\nReading package lists...\n", RebootRequired: m.reboot})
	case ops.UpdatesRepair:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		m.wait(2 * time.Second)
		return done(ops.Outcome{Output: "No install was interrupted on this server, so there was nothing to finish.\n", RebootRequired: m.reboot})
	case ops.UpdatesInstall:
		var p ops.InstallRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return m.install(p)
	case ops.ServiceRestart:
		var p ops.RestartRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		if p.Unit == "ibramenu-agent.service" {
			return refused("the agent won't restart itself")
		}
		m.wait(1500 * time.Millisecond)
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, service := range m.services {
			if service.Unit == p.Unit {
				m.services[i].Active, m.services[i].Sub = "active", "running"
				return done(ops.Outcome{Output: p.Unit + " was restarted and is now active.\n", RebootRequired: m.reboot})
			}
		}
		return failed(fmt.Errorf("%s wasn't restarted: Unit %s not found", p.Unit, p.Unit))
	case ops.ServiceLogs:
		var p ops.LogRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return done(ops.ServiceLog{Unit: p.Unit, Text: m.serviceLog(p.Unit)})
	}

	if err := ops.NoParams(req.Params); err != nil {
		return invalid(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch req.Op {
	case ops.AgentInfo:
		return done(ops.AgentFacts{Version: m.version, Limits: m.policy.Limits()})
	case ops.SystemInfo:
		facts := m.facts
		now := time.Now()
		facts.UptimeSeconds = int64(now.Sub(m.booted).Seconds())
		// A little movement, so that the numbers look alive.
		wave := math.Sin(float64(now.Unix()%600) / 600 * 2 * math.Pi)
		facts.Load1 = math.Round((facts.Load1*(1+0.2*wave))*100) / 100
		facts.MemoryUsed += int64(float64(facts.MemoryTotal) * 0.01 * wave)
		facts.RebootRequired = m.reboot
		return done(facts)
	case ops.ServicesList:
		return done(ops.ServiceList{Services: slices.Clone(m.services)})
	case ops.UpdatesList:
		return done(ops.UpdateList{Updates: append([]ops.Update{}, m.updates...), RebootRequired: m.reboot, ListsAt: m.listsAt.Unix()})
	}
	return refused("%s is planned and not built yet", req.Op)
}

// install stands in for the package manager: the approved packages leave the list.
func (m *machine) install(p ops.InstallRequest) ops.Result {
	m.mu.Lock()
	offered := map[string]ops.Update{}
	for _, update := range m.updates {
		offered[update.Name] = update
	}
	m.mu.Unlock()
	for _, pkg := range p.Packages {
		if update, ok := offered[pkg.Name]; !ok || update.New != pkg.Version {
			return refused("%s is no longer offered at the approved version %s, so nothing was installed", pkg.Name, pkg.Version)
		}
	}
	var out strings.Builder
	out.WriteString("Reading package lists...\nBuilding dependency tree...\nReading state information...\n")
	fmt.Fprintf(&out, "%d upgraded, 0 newly installed, 0 to remove and %d not upgraded.\n", len(p.Packages), len(offered)-len(p.Packages))
	kernel := false
	for _, pkg := range p.Packages {
		m.wait(700 * time.Millisecond)
		fmt.Fprintf(&out, "Unpacking %s (%s) over (%s) ...\n", pkg.Name, pkg.Version, offered[pkg.Name].Current)
		kernel = kernel || strings.HasPrefix(pkg.Name, "linux-image") || pkg.Name == "libc6" || pkg.Name == "systemd"
	}
	for _, pkg := range p.Packages {
		fmt.Fprintf(&out, "Setting up %s (%s) ...\n", pkg.Name, pkg.Version)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updates = slices.DeleteFunc(m.updates, func(update ops.Update) bool {
		return slices.ContainsFunc(p.Packages, func(pkg ops.Package) bool { return pkg.Name == update.Name })
	})
	m.reboot = m.reboot || kernel
	return done(ops.Outcome{Output: out.String(), RebootRequired: m.reboot})
}

func (m *machine) serviceLog(unit string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	name := strings.TrimSuffix(unit, ".service")
	state := "active"
	for _, service := range m.services {
		if service.Unit == unit {
			state = service.Active
		}
	}
	at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format("Jan 02 15:04:05") }
	lines := []string{
		fmt.Sprintf("%s %s systemd[1]: Starting %s...", at(73*time.Hour), m.name, unit),
		fmt.Sprintf("%s %s systemd[1]: Started %s.", at(73*time.Hour-2*time.Second), m.name, unit),
		fmt.Sprintf("%s %s %s[812]: ready", at(73*time.Hour-3*time.Second), m.name, name),
	}
	if state == "failed" {
		lines = append(lines,
			fmt.Sprintf("%s %s %s[812]: could not open the share /srv/films: No such file or directory", at(3*time.Hour), m.name, name),
			fmt.Sprintf("%s %s systemd[1]: %s: Main process exited, code=exited, status=1/FAILURE", at(3*time.Hour-time.Second), m.name, unit),
			fmt.Sprintf("%s %s systemd[1]: %s: Failed with result 'exit-code'.", at(3*time.Hour-time.Second), m.name, unit))
	}
	return strings.Join(lines, "\n") + "\n"
}

// service is shorthand for a service that runs.
func service(unit, description string) ops.Service {
	return ops.Service{Unit: unit, Description: description, Load: "loaded", Active: "active", Sub: "running"}
}

// installApp puts an app from the catalogue on the server through the real
// app manager, as if a person had installed it some days ago.
func (m *machine) installApp(id string, values map[string]string) error {
	raw, _ := json.Marshal(struct{}{})
	var list ops.AppList
	if result := m.apps.Do(context.Background(), ops.Request{Op: ops.AppsList, Params: raw}); !result.OK {
		return errors.New(result.Error)
	} else if err := json.Unmarshal(result.Data, &list); err != nil {
		return err
	}
	params, _ := json.Marshal(ops.AppRequest{App: id, Recipe: list.Catalogue[id], Mode: ops.AppInstall, Values: values})
	if result := m.apps.Do(context.Background(), ops.Request{Op: ops.AppsApply, Params: params}); !result.OK {
		return fmt.Errorf("install %s on %s: %s", id, m.name, result.Error)
	}
	return nil
}

// older makes an installed app look as if it was installed from the recipe
// of an earlier IBRAMENU, so that the demo has an update to show. tag is
// the version it is said to run.
func older(root, id, tag string) error {
	state := filepath.Join(root, apps.StateDir, id)
	record, err := os.ReadFile(filepath.Join(state, "app.json"))
	if err != nil {
		return err
	}
	var saved struct {
		Recipe string `json:"recipe"`
		Runs   string `json:"runs"`
	}
	if err := json.Unmarshal(record, &saved); err != nil || saved.Recipe == "" {
		return fmt.Errorf("what the demo's agent saved about %s cannot be read", id)
	}
	record = []byte(strings.Replace(string(record), saved.Recipe, strings.Repeat("0", len(saved.Recipe)), 1))
	if saved.Runs != "" {
		// What that recipe ran was something else too, or it would be no update.
		record = []byte(strings.Replace(string(record), saved.Runs, strings.Repeat("1", len(saved.Runs)), 1))
	}
	if err := os.WriteFile(filepath.Join(state, "app.json"), record, 0o600); err != nil {
		return err
	}
	compose, err := os.ReadFile(filepath.Join(state, "compose.yaml"))
	if err != nil {
		return err
	}
	lines := strings.Split(string(compose), "\n")
	for i, line := range lines {
		if at := strings.LastIndex(line, ":"); strings.HasPrefix(strings.TrimSpace(line), "image: ") && at > strings.Index(line, "image: ")+6 {
			lines[i] = line[:at+1] + tag
			break
		}
	}
	return os.WriteFile(filepath.Join(state, "compose.yaml"), []byte(strings.Join(lines, "\n")), 0o600)
}

// age makes every container look as if it has run for some days.
func (m *machine) age(days int) {
	m.docker.mu.Lock()
	defer m.docker.mu.Unlock()
	for i, b := range m.docker.boxes {
		b.started = time.Now().Add(-time.Duration(days)*24*time.Hour - time.Duration(i)*37*time.Minute)
		b.Created = b.started.Unix()
	}
}
