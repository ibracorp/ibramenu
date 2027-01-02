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
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/apps"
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
	// RunApart starts a program that must not be stopped halfway, such as
	// the package manager, apart from the agent's own service. Nil means Run.
	RunApart func(ctx context.Context, name string, args ...string) ([]byte, error)

	// DockerSocket is where the host's Docker service listens. Empty means
	// the usual place. RunDocker starts the docker program. Tests replace both.
	DockerSocket string
	RunDocker    func(ctx context.Context, args ...string) ([]byte, error)
	dockerOnce   sync.Once
	dockerHTTP   *http.Client

	// Apps looks after apps from the catalogue. Nil means the usual one.
	Apps     *apps.Manager
	appsOnce sync.Once

	// Settle is how long the containers of a project get after an update
	// of their images before they are looked at. Zero means 20 seconds.
	Settle time.Duration

	// Later runs f after a while. Nil means time.AfterFunc. Tests replace it.
	Later func(wait time.Duration, f func())

	// Update lets the agent replace itself. Nil means that it cannot.
	Update *Updater
	// Note returns how the last update went, if it went wrong. It may be nil.
	Note func() string
}

// RunCommand is the normal Run: a fixed search path, a plain environment,
// and no shell.
func RunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = commandEnv
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		// What the program said about its failure, for the person.
		if said := lastLines(exit.Stderr, 3); said != "" {
			return out, fmt.Errorf("%w: %s", err, said)
		}
	}
	return out, err
}

// lastLines returns the last lines of a program's output, as one line.
func lastLines(out []byte, count int) string {
	lines := strings.Split(strings.TrimSpace(strings.ToValidUTF8(string(out), "\uFFFD")), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	text := strings.Join(lines, " / ")
	if len(text) > 600 {
		text = text[len(text)-600:]
	}
	return text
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

// failedWith is a failure that still has something to show, such as what
// the package manager printed before it stopped.
func failedWith(err error, data any) ops.Result {
	res := failed(err)
	res.Data, _ = json.Marshal(data)
	return res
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
		// A policy that cannot be trusted allows nothing. The agent still
		// says so, or IBRAMENU would show every area as off with no reason.
		if req.Op == ops.AgentInfo && ops.NoParams(req.Params) == nil {
			facts := ops.AgentFacts{Version: e.Version, Limits: policy.Policy{}.Limits(), PolicyProblem: err.Error()}
			if e.Note != nil {
				facts.Note = e.Note()
			}
			return done(facts)
		}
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
		facts := ops.AgentFacts{Version: e.Version, Limits: pol.Limits()}
		if e.Note != nil {
			facts.Note = e.Note()
		}
		return done(facts)
	case ops.AgentUpdate:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return e.agentUpdate()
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
	case ops.UpdatesList:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return e.updatesList(ctx)
	case ops.UpdatesRefresh:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return e.updatesRefresh(ctx)
	case ops.UpdatesInstall:
		var p ops.InstallRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.updatesInstall(ctx, p)
	case ops.UpdatesRepair:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return e.updatesRepair(ctx)
	case ops.ServiceRestart:
		var p ops.RestartRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.serviceRestart(ctx, p)
	case ops.SystemPower:
		var p ops.PowerRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.systemPower(p)
	}
	if strings.HasPrefix(req.Op, "apps.") {
		return e.appOps(ctx, req, pol)
	}
	if spec.Area == ops.Docker {
		return e.docker(ctx, req)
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

	facts.Disks = e.disks()

	// Debian and Ubuntu make this file when an update needs a restart.
	_, err := os.Stat(filepath.Join(e.Root, "/run/reboot-required"))
	facts.RebootRequired = err == nil

	facts.MACs = e.macs()

	// It ends with an error and the word "none" on a physical machine.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, _ := e.Run(ctx, "systemd-detect-virt")
	if virt := strings.TrimSpace(string(out)); virt != "none" && len(virt) <= 40 && !strings.ContainsAny(virt, " \n") {
		facts.Virtualization = virt
	}
	return facts
}

// Interfaces that Docker, a bridge or a firewall made on the host. Their
// addresses say nothing about which machine this is.
var madeUp = []string{"lo", "veth", "docker", "br-", "virbr", "tap", "fwbr", "fwpr", "fwln", "cni", "flannel", "tailscale", "wg", "tun"}

// onDisk are the file systems that sit on a disk of the host itself. A
// network share is left out on purpose: asking one that has gone away for
// its size never returns.
var onDisk = []string{"ext2", "ext3", "ext4", "xfs", "btrfs", "zfs", "f2fs", "jfs", "reiserfs", "bcachefs", "vfat", "exfat", "ntfs", "ntfs3", "fuseblk"}

// notOurs are the places whose file systems belong to containers, not to
// the host.
var notOurs = []string{"/proc", "/sys", "/dev", "/run", "/snap", "/var/lib/docker", "/var/lib/containers", "/var/lib/containerd", "/var/lib/kubelet", "/var/lib/lxc", "/var/lib/lxcfs"}

// unescape reads a path as /proc/mounts writes it, with a space as "\040".
func unescape(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+3 < len(text) {
			if n, err := strconv.ParseUint(text[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// disks returns the host's own file systems with their room, the root
// file system first. One that is mounted in several places is named once,
// by its first place.
func (e *Executor) disks() []ops.Disk {
	list := []ops.Disk{}
	seen := map[string]bool{}
	for _, line := range strings.Split(e.read("/proc/mounts"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || len(list) == ops.MaxDisks {
			continue
		}
		device, mount, kind := unescape(fields[0]), unescape(fields[1]), fields[2]
		if !slices.Contains(onDisk, kind) || seen[device] || len(mount) > 200 || !strings.HasPrefix(mount, "/") {
			continue
		}
		if slices.ContainsFunc(notOurs, func(dir string) bool { return mount == dir || strings.HasPrefix(mount, dir+"/") }) {
			continue
		}
		var fs syscall.Statfs_t
		if err := syscall.Statfs(filepath.Join(e.Root, mount), &fs); err != nil || fs.Blocks == 0 {
			continue
		}
		seen[device] = true
		size := int64(fs.Bsize)
		d := ops.Disk{Mount: mount, Type: kind, Total: int64(fs.Blocks) * size, Used: int64(fs.Blocks-fs.Bfree) * size}
		if fs.Files > 0 && fs.Ffree <= fs.Files {
			d.Files, d.FilesUsed = int64(fs.Files), int64(fs.Files-fs.Ffree)
		}
		if mount == "/" {
			list = append([]ops.Disk{d}, list...)
		} else {
			list = append(list, d)
		}
	}
	return list
}

// macs returns the hardware addresses of the host's own network interfaces.
func (e *Executor) macs() []string {
	entries, err := os.ReadDir(filepath.Join(e.Root, "/sys/class/net"))
	if err != nil {
		return nil
	}
	var list []string
	for _, entry := range entries {
		name := entry.Name()
		if slices.ContainsFunc(madeUp, func(prefix string) bool { return strings.HasPrefix(name, prefix) }) {
			continue
		}
		mac := strings.ToLower(strings.TrimSpace(e.read("/sys/class/net/" + name + "/address")))
		if ops.ValidMAC(mac) && !slices.Contains(list, mac) && len(list) < ops.MaxMACs {
			list = append(list, mac)
		}
	}
	slices.Sort(list)
	return list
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

// ---- updates ----

// "Inst libssl3 [3.0.11-1] (3.0.13-1 Debian-Security:12/stable-security [amd64])"
// The version in square brackets is missing for a package that is new.
var instRE = regexp.MustCompile(`^Inst (\S+) (?:\[(\S+)\] )?\((\S+) ([^)]*)\)`)

// ParseUpgrades reads the "Inst" lines of an apt-get simulation.
func ParseUpgrades(out []byte) []ops.Update {
	list := []ops.Update{}
	for _, line := range strings.Split(string(out), "\n") {
		m := instRE.FindStringSubmatch(line)
		if m == nil || len(list) == ops.MaxPackages {
			continue
		}
		list = append(list, ops.Update{
			Name: m[1], Current: m[2], New: m[3],
			Security: strings.Contains(strings.ToLower(m[4]), "security"),
		})
	}
	return list
}

// simulate asks apt what an upgrade would do, and changes nothing. Such an
// upgrade installs new packages where an update needs them, and never
// removes one.
func (e *Executor) simulate(ctx context.Context) ([]ops.Update, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := e.Run(ctx, "apt-get", "--simulate", "--quiet", "upgrade", "--with-new-pkgs")
	if err != nil {
		return nil, fmt.Errorf("the package manager could not work out the updates: %w", err)
	}
	return ParseUpgrades(out), nil
}

func (e *Executor) rebootRequired() bool {
	_, err := os.Stat(filepath.Join(e.Root, "/run/reboot-required"))
	return err == nil
}

// packagesBusy reports whether another program holds the package manager's
// lock. It only looks, and never takes the lock itself.
func (e *Executor) packagesBusy() bool {
	for _, name := range []string{"/var/lib/dpkg/lock-frontend", "/var/lib/dpkg/lock"} {
		f, err := os.OpenFile(filepath.Join(e.Root, name), os.O_RDWR, 0)
		if err != nil {
			continue
		}
		lock := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: 0}
		err = syscall.FcntlFlock(f.Fd(), syscall.F_GETLK, &lock)
		f.Close()
		if err == nil && lock.Type != syscall.F_UNLCK {
			return true
		}
	}
	return false
}

// dpkg writes what it is doing into numbered files in this folder and
// removes them when it is done. If one is left while nothing holds the
// lock, dpkg was stopped halfway, and apt refuses every install with "dpkg
// was interrupted, you must manually run 'dpkg --configure -a'".
var dpkgJournalRE = regexp.MustCompile(`^[0-9]+$`)

// installInterrupted reports whether an earlier install was stopped halfway.
func (e *Executor) installInterrupted() bool {
	entries, err := os.ReadDir(filepath.Join(e.Root, "/var/lib/dpkg/updates"))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if dpkgJournalRE.MatchString(entry.Name()) {
			return true
		}
	}
	return false
}

// apart runs a program that must not be stopped halfway.
func (e *Executor) apart(ctx context.Context, name string, args ...string) ([]byte, error) {
	if e.RunApart != nil {
		return e.RunApart(ctx, name, args...)
	}
	return e.Run(ctx, name, args...)
}

// Options for every apt-get call that installs: keep the settings files
// that are on the host without asking, and wait two minutes for another
// program that holds the package manager's lock for a moment.
var aptOptions = []string{
	"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold",
	"-o", "DPkg::Lock::Timeout=120",
}

// updatesRepair finishes an install that was stopped halfway, the way the
// package manager itself asks for: it sets up what was unpacked, then
// installs what is still missing for the packages that are there. It
// removes nothing and brings no newer version.
func (e *Executor) updatesRepair(ctx context.Context) ops.Result {
	if e.packagesBusy() {
		return refused("the package manager is in use on this host. Wait for it to finish, then try again")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	var all []byte
	out, err := e.apart(ctx, "dpkg", "--configure", "-a", "--force-confdef", "--force-confold")
	all = append(all, out...)
	if err != nil {
		return failedWith(fmt.Errorf("the interrupted install couldn't be finished: %w", err), e.outcome(all))
	}
	out, err = e.apart(ctx, "apt-get", append([]string{"install", "--fix-broken", "--yes", "--quiet", "--no-remove"}, aptOptions...)...)
	all = append(all, out...)
	if err != nil {
		return failedWith(fmt.Errorf("the interrupted install is finished, and some packages are still missing parts: %w", err), e.outcome(all))
	}
	if e.installInterrupted() {
		return failedWith(errors.New("the package manager still says that an install was interrupted"), e.outcome(all))
	}
	all = append(all, "The interrupted install is finished.\n"...)
	return done(e.outcome(all))
}

func (e *Executor) updatesList(ctx context.Context) ops.Result {
	updates, err := e.simulate(ctx)
	if err != nil {
		return failed(err)
	}
	list := ops.UpdateList{Updates: updates, RebootRequired: e.rebootRequired(), Busy: e.packagesBusy()}
	// While the package manager is at work, its journal is not a sign of trouble.
	list.Interrupted = !list.Busy && e.installInterrupted()
	// The newest file among the package lists says when they were fetched.
	dir := filepath.Join(e.Root, "/var/lib/apt/lists")
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && info.Name() != "lock" && info.ModTime().Unix() > list.ListsAt {
				list.ListsAt = info.ModTime().Unix()
			}
		}
	}
	return done(list)
}

// maxOutput is the most program output that is sent back, in bytes.
const maxOutput = 100 << 10

// outcome keeps the end of what a program printed.
func (e *Executor) outcome(out []byte) ops.Outcome {
	if len(out) > maxOutput {
		out = out[len(out)-maxOutput:]
		if i := strings.IndexByte(string(out), '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return ops.Outcome{Output: strings.ToValidUTF8(string(out), "\uFFFD"), RebootRequired: e.rebootRequired()}
}

func (e *Executor) updatesRefresh(ctx context.Context) ops.Result {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	out, err := e.Run(ctx, "apt-get", "update", "--quiet")
	if err != nil {
		return failedWith(fmt.Errorf("couldn't refresh the package lists: %w", err), e.outcome(out))
	}
	return done(e.outcome(out))
}

func (e *Executor) updatesInstall(ctx context.Context, p ops.InstallRequest) ops.Result {
	// Only what this host's own package manager wants to upgrade can be
	// installed, and only at the version that was approved. So this cannot
	// be used to install any other package, or an older or newer version.
	offered, err := e.simulate(ctx)
	if err != nil {
		return failed(err)
	}
	now := map[string]ops.Update{}
	for _, update := range offered {
		now[update.Name] = update
	}
	if !e.packagesBusy() && e.installInterrupted() {
		return refused("an earlier install on this host was interrupted, so nothing can be installed until it is finished. Use \"Finish the interrupted install\" first")
	}
	args := append(append([]string{"install", "--yes", "--quiet", "--only-upgrade", "--no-remove"}, aptOptions...), "--")
	upgrades := 0
	for _, pkg := range p.Packages {
		update, ok := now[pkg.Name]
		if !ok || update.New != pkg.Version {
			return refused("%s is no longer offered at the approved version %s, so nothing was installed", pkg.Name, pkg.Version)
		}
		// A package that is not installed yet comes along with the update
		// that needs it. Asking for it by name would mark it as chosen by hand.
		if update.Current != "" {
			args = append(args, pkg.Name+"="+pkg.Version)
			upgrades++
		}
	}
	if upgrades == 0 {
		return refused("none of these packages is installed on this host yet, so there is nothing to update")
	}
	// Long, because stopping the package manager halfway is worse than waiting.
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	out, err := e.apart(ctx, "apt-get", args...)
	if err != nil {
		return failedWith(fmt.Errorf("not all updates were installed: %w", err), e.outcome(out))
	}
	return done(e.outcome(out))
}

// ---- restarting a service ----

// ownUnit is the agent's service. Restarting it would cut off the answer.
const ownUnit = "ibramenu-agent.service"

// How long the host waits before it reboots or shuts down, so that the
// answer reaches IBRAMENU before the network goes away.
const powerWait = 3 * time.Second

// systemPower reboots the host or shuts it down, a few seconds from now.
// It asks systemd, which stops the services in order first.
func (e *Executor) systemPower(p ops.PowerRequest) ops.Result {
	if _, err := os.Stat(filepath.Join(e.Root, "/run/systemd/system")); err != nil {
		return refused("this host doesn't run systemd, so the agent can't %s it", p.Action)
	}
	// A package that is half installed can leave a host that doesn't start.
	if e.packagesBusy() {
		return refused("the package manager is in use on this host. Wait for it to finish, then try again")
	}
	verb, said := "reboot", "The server reboots in a few seconds.\n"
	if p.Action == ops.PowerShutdown {
		verb, said = "poweroff", "The server shuts down in a few seconds.\n"
	}
	later := e.Later
	if later == nil {
		later = func(wait time.Duration, f func()) { time.AfterFunc(wait, f) }
	}
	later(powerWait, func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		e.Run(ctx, "systemctl", verb)
	})
	return done(ops.Outcome{Output: said})
}

func (e *Executor) serviceRestart(ctx context.Context, p ops.RestartRequest) ops.Result {
	if p.Unit == ownUnit {
		return refused("the agent won't restart itself")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	// "--" ends the options, so the name cannot be taken for one.
	if out, err := e.Run(ctx, "systemctl", "restart", "--", p.Unit); err != nil {
		return failedWith(fmt.Errorf("%s wasn't restarted: %w", p.Unit, err), e.outcome(out))
	}
	out, _ := e.Run(ctx, "systemctl", "is-active", "--", p.Unit)
	state := strings.TrimSpace(string(out))
	// A service that does one thing and ends is "inactive" afterwards.
	if state != "active" && state != "inactive" && state != "activating" && state != "reloading" {
		return failedWith(fmt.Errorf("%s was restarted and is now %q", p.Unit, state), e.outcome(out))
	}
	return done(e.outcome([]byte(p.Unit + " was restarted and is now " + state + ".\n")))
}
