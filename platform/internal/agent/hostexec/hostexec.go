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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

// Executor runs operations within the host's policy.
type Executor struct {
	Version      string
	PolicyPath   string
	StrictPolicy bool // refuse a policy file that others than root can change

	// Root is put in front of the files that are read, such as /proc/uptime.
	// It is empty except in tests.
	Root string
	// Run starts a program and returns its output. Tests replace it.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

// RunCommand is the normal Run: a fixed search path, a plain environment,
// and no shell.
func RunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive",
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd.Output()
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
	pol, err := policy.Load(e.PolicyPath, e.StrictPolicy)
	if err != nil {
		// A policy that cannot be trusted allows nothing.
		return refused("this host's policy cannot be used: %v", err)
	}
	if spec.Area != "" {
		if level := pol.Level(spec.Area); level < spec.Min {
			return refused("this host allows %q for its %s, and %s needs %q", level, spec.Area, req.Op, spec.Min)
		}
	}

	switch req.Op {
	case ops.AgentInfo:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return done(ops.AgentFacts{Version: e.Version, Limits: pol.Limits()})
	case ops.SystemInfo:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return done(e.systemInfo(ctx))
	case ops.ServicesList:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return e.servicesList(ctx)
	case ops.ServiceLogs:
		var p ops.LogRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.serviceLogs(ctx, p)
	}
	return refused("%s is planned and not built yet", req.Op)
}

func (e *Executor) read(path string) string {
	raw, err := os.ReadFile(filepath.Join(e.Root, path))
	if err != nil {
		return ""
	}
	return string(raw)
}

// systemInfo gathers a chosen set of facts. A fact that cannot be read is
// left empty: one missing file must not hide the rest.
func (e *Executor) systemInfo(ctx context.Context) ops.SystemFacts {
	facts := ops.SystemFacts{Arch: runtime.GOARCH, CPUs: runtime.NumCPU()}
	facts.Hostname = strings.TrimSpace(e.read("/proc/sys/kernel/hostname"))
	facts.Kernel = strings.TrimSpace(e.read("/proc/sys/kernel/osrelease"))

	for _, line := range strings.Split(e.read("/etc/os-release"), "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch name {
		case "PRETTY_NAME":
			facts.OS = value
		case "ID":
			facts.OSID = value
		case "VERSION_ID":
			facts.OSVersion = value
		}
	}

	if fields := strings.Fields(e.read("/proc/uptime")); len(fields) > 0 {
		seconds, _ := strconv.ParseFloat(fields[0], 64)
		facts.UptimeSeconds = int64(seconds)
	}
	if fields := strings.Fields(e.read("/proc/loadavg")); len(fields) > 0 {
		facts.Load1, _ = strconv.ParseFloat(fields[0], 64)
	}

	memory := map[string]int64{}
	for _, line := range strings.Split(e.read("/proc/meminfo"), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if fields := strings.Fields(rest); ok && len(fields) > 0 {
			kib, _ := strconv.ParseInt(fields[0], 10, 64)
			memory[name] = kib << 10
		}
	}
	facts.MemoryTotal = memory["MemTotal"]
	if available, ok := memory["MemAvailable"]; ok && available <= facts.MemoryTotal {
		facts.MemoryUsed = facts.MemoryTotal - available
	}

	var disk syscall.Statfs_t
	if err := syscall.Statfs(filepath.Join(e.Root, "/"), &disk); err == nil {
		size := int64(disk.Bsize)
		facts.DiskTotal = int64(disk.Blocks) * size
		facts.DiskUsed = int64(disk.Blocks-disk.Bfree) * size
	}

	// Debian and Ubuntu make this file when an update needs a restart.
	_, err := os.Stat(filepath.Join(e.Root, "/run/reboot-required"))
	facts.RebootRequired = err == nil

	// It ends with an error and the word "none" on a physical machine.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, _ := e.Run(ctx, "systemd-detect-virt")
	if virt := strings.TrimSpace(string(out)); virt != "none" && len(virt) <= 40 && !strings.ContainsAny(virt, " \n") {
		facts.Virtualization = virt
	}
	return facts
}

// maxServices is the most services that are listed.
const maxServices = 2000

// ParseServices reads the lines of "systemctl list-units --plain --no-legend":
// unit, load, active, sub, and the description to the end of the line.
func ParseServices(out []byte) []ops.Service {
	list := []ops.Service{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || !ops.ValidUnit(fields[0]) || len(list) == maxServices {
			continue
		}
		list = append(list, ops.Service{
			Unit: fields[0], Load: fields[1], Active: fields[2], Sub: fields[3],
			Description: strings.Join(fields[4:], " "),
		})
	}
	return list
}

func (e *Executor) servicesList(ctx context.Context) ops.Result {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := e.Run(ctx, "systemctl", "list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager", "--full")
	if err != nil {
		return failed(fmt.Errorf("systemd did not list its services: %w", err))
	}
	return done(ops.ServiceList{Services: ParseServices(out)})
}

// maxLog is the most log text that is sent, in bytes.
const maxLog = 200 << 10

func (e *Executor) serviceLogs(ctx context.Context, p ops.LogRequest) ops.Result {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// The name is one argument of its own and has passed ValidUnit, so it
	// can neither be an option nor reach a shell.
	out, err := e.Run(ctx, "journalctl", "--unit="+p.Unit, "--lines="+strconv.Itoa(p.Lines),
		"--no-pager", "--quiet", "--output=short-iso")
	if err != nil {
		return failed(fmt.Errorf("the log of %s could not be read: %w", p.Unit, err))
	}
	log := ops.ServiceLog{Unit: p.Unit}
	if len(out) > maxLog {
		// Keep the newest part, from the start of a line.
		out = out[len(out)-maxLog:]
		if i := strings.IndexByte(string(out), '\n'); i >= 0 {
			out = out[i+1:]
		}
		log.Cut = true
	}
	log.Text = strings.ToValidUTF8(string(out), "\uFFFD")
	return done(log)
}
