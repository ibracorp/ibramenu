// Package apps installs, updates and removes apps from the catalogue on the
// host it runs on. It is part of the agent's root half.
//
// Three rules keep it from becoming a way to run anything as root:
//
//   - The catalogue is built into the agent. A request names an app and
//     gives values for its settings. The Compose file is always written
//     here, from the agent's own copy of the recipe.
//   - Docker Compose only ever reads files in a folder that only root can
//     reach. The copies in the app's folder are for the person, and an app
//     that can write to its folder cannot change what Compose is given.
//   - Everything written inside an app's folder goes through os.Root, so a
//     link planted there cannot lead a write or a delete anywhere else.
package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/catalogue"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

const (
	// AppsDir is where apps live on a host, as in IBRAMENU 2.
	AppsDir = "/opt/appdata"
	// StateDir holds what the agent knows about each app, and the files
	// that Docker Compose is given. Only root can reach it.
	StateDir = "/var/lib/ibramenu-apps"
)

// Container is what the manager needs to know of a container.
type Container struct {
	Name    string
	Project string // the Compose project that made it
	Dir     string // that project's folder
	Running bool
}

// Manager makes changes to the apps of one host.
type Manager struct {
	// Recipes is the catalogue. Nil means the one that is built in.
	Recipes fs.FS
	// Root is put in front of every path on the host. Empty except in tests.
	Root string

	// Containers lists the containers of the host's Docker service.
	Containers func(ctx context.Context) ([]Container, error)
	// Run starts the docker program and writes what it prints to out.
	Run func(ctx context.Context, out io.Writer, args ...string) error
	// PortFree reports whether nothing listens on a port of this host, on
	// one of its addresses or, with an empty address, on any of them.
	PortFree func(address string, port int) bool
	// Addresses lists the addresses this host has on its network cards.
	// Nil means the host's own answer.
	Addresses func() []string
	// Answers asks an address on this host and returns the status code.
	Answers func(ctx context.Context, address string) int
	// HostAddress returns the address people reach this host at, and
	// TimeZone its time zone.
	HostAddress func() string
	TimeZone    func() string
	// MemoryMB returns the host's memory, or 0 if it cannot be told.
	MemoryMB func() int
	Arch     string
	// Free returns the free space in the file system of a folder, or -1.
	// Nil means the host's own answer.
	Free func(dir string) int64
	// Pause waits. Tests replace it.
	Pause func(ctx context.Context, d time.Duration)
	Now   func() time.Time

	mu       sync.Mutex
	busy     bool
	progress ops.AppProgress
}

func (m *Manager) recipes() fs.FS {
	if m.Recipes != nil {
		return m.Recipes
	}
	return catalogue.Apps()
}

func (m *Manager) path(p string) string { return filepath.Join(m.Root, p) }

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) pause(ctx context.Context, d time.Duration) {
	if m.Pause != nil {
		m.Pause(ctx, d)
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// RunDocker is the normal Run: the docker program without a shell, with a
// plain environment. HOME is set so that it finds root's saved sign-ins to
// private registries.
func RunDocker(ctx context.Context, out io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}

// PortFree is the normal check of a port: free if this program can listen on it.
func PortFree(address string, port int) bool {
	ln, err := net.Listen("tcp", net.JoinHostPort(address, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

// Answers is the normal health check: one request to this host itself. It
// is the only time the root half opens a connection, and it never leaves
// the host.
func Answers(ctx context.Context, address string) int {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return 0
	}
	client := &http.Client{
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		// Where the app sends a visitor next is not followed.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

// HostAddress returns the address that this host uses to reach other
// machines. Nothing is sent to find it out.
func HostAddress() string {
	conn, err := net.Dial("udp", "192.0.2.1:9")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && !addr.IP.IsUnspecified() {
		return addr.IP.String()
	}
	return "127.0.0.1"
}

// Addresses lists the addresses of this host's network cards that an app
// could listen on, IPv4 first. The host's own loopback address, addresses
// that only work on one cable (link-local) and Docker's own networks are
// left out.
func Addresses() []string {
	cards, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var four, six []string
	for _, card := range cards {
		if card.Flags&net.FlagUp == 0 || card.Flags&net.FlagLoopback != 0 ||
			strings.HasPrefix(card.Name, "docker") || strings.HasPrefix(card.Name, "br-") || strings.HasPrefix(card.Name, "veth") {
			continue
		}
		addrs, err := card.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			network, ok := addr.(*net.IPNet)
			if !ok || network.IP.IsLoopback() || network.IP.IsLinkLocalUnicast() || network.IP.IsUnspecified() || network.IP.IsMulticast() {
				continue
			}
			if network.IP.To4() != nil {
				four = append(four, network.IP.String())
			} else {
				six = append(six, network.IP.String())
			}
		}
	}
	return append(four, six...)
}

func (m *Manager) addresses() []string {
	if m.Addresses != nil {
		return m.Addresses()
	}
	return Addresses()
}

// TimeZone reads the host's time zone, such as "Australia/Sydney".
func TimeZone() string {
	if raw, err := os.ReadFile("/etc/timezone"); err == nil {
		if zone := strings.TrimSpace(string(raw)); tzRE.MatchString(zone) {
			return zone
		}
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok && tzRE.MatchString(zone) {
			return zone
		}
	}
	return "UTC"
}

// ---- what the agent remembers about an app ----

// record is what the agent keeps about one app, in StateDir.
type record struct {
	ID     string `json:"id"`
	Recipe string `json:"recipe"`
	// Runs names what that recipe runs (catalogue.RunFingerprint). Empty in
	// a record that an agent wrote before there was such a thing.
	Runs   string `json:"runs,omitempty"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	Folder string `json:"folder"`
	// CreatedFolder is true if the agent made the app's folder itself.
	CreatedFolder bool `json:"createdFolder,omitempty"`
	// OldProject is the Compose project of IBRAMENU 2 that was taken over.
	OldProject string `json:"oldProject,omitempty"`
	ChangedAt  int64  `json:"changedAt"`
}

func (m *Manager) stateDir(id string) string { return m.path(filepath.Join(StateDir, id)) }

func (m *Manager) load(id string) (*record, error) {
	raw, err := os.ReadFile(filepath.Join(m.stateDir(id), "app.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec record
	if err := json.Unmarshal(raw, &rec); err != nil || rec.ID != id || !filepath.IsAbs(rec.Folder) {
		return nil, fmt.Errorf("what the agent saved about %s cannot be read", id)
	}
	return &rec, nil
}

func (m *Manager) save(rec *record) error {
	rec.ChangedAt = m.now().Unix()
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	dir := m.stateDir(rec.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Whatever it was before, only root reaches what is kept here.
	if err := os.Chmod(m.path(StateDir), 0o700); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "app.json"), raw, 0o600)
}

// writeFile replaces a file in one step, so that it is never half written.
func writeFile(name string, data []byte, mode os.FileMode) error {
	tmp := name + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

// recipe loads one recipe of the catalogue with its fingerprint and its
// Compose file. A recipe that fails the catalogue's checks is not used.
func (m *Manager) recipe(id string) (*catalogue.Recipe, string, []byte, error) {
	if !ops.ValidApp(id) || !slices.Contains(catalogue.IDs(m.recipes()), id) {
		return nil, "", nil, fmt.Errorf("this agent's catalogue has no app named %s. A newer agent may have it", id)
	}
	rec, problems := catalogue.Load(m.recipes(), id)
	if rec == nil || len(problems) > 0 {
		return nil, "", nil, fmt.Errorf("the recipe of %s in this agent does not pass the catalogue's checks", id)
	}
	print, err := catalogue.Fingerprint(m.recipes(), id)
	if err != nil {
		return nil, "", nil, err
	}
	compose, err := catalogue.Compose(m.recipes(), id)
	if err != nil {
		return nil, "", nil, err
	}
	return rec, print, compose, nil
}

// runs names what the agent's recipe of an app runs.
func (m *Manager) runs(id string) string {
	print, err := catalogue.RunFingerprint(m.recipes(), id)
	if err != nil {
		return ""
	}
	return print
}

// ranFrom names what the recipe an app was installed from runs. A record
// from before that was written down says it only if the app is on the
// recipe of today.
func (m *Manager) ranFrom(rec *record, print string) string {
	if rec.Runs == "" && rec.Recipe == print {
		return m.runs(rec.ID)
	}
	return rec.Runs
}

// isLegacy reports whether IBRAMENU 2 installed the recipe's app on this
// host: its folder is there with a Compose file in it.
func (m *Manager) isLegacy(r *catalogue.Recipe) bool {
	if r.Legacy == nil || !filepath.IsAbs(r.Legacy.Folder) {
		return false
	}
	info, err := os.Lstat(m.path(filepath.Join(r.Legacy.Folder, "compose.yaml")))
	return err == nil && info.Mode().IsRegular()
}

// List says which apps are on this host.
func (m *Manager) List(ctx context.Context, pol policy.Policy) (ops.AppList, error) {
	list := ops.AppList{Apps: []ops.App{}, Catalogue: map[string]string{},
		Access: append([]string{}, pol.AppAccess...), Folders: append([]string{}, pol.Folders()...)}
	// Without Docker there are still folders to report.
	containers, _ := m.Containers(ctx)
	count := func(app *ops.App, match func(Container) bool) {
		for _, c := range containers {
			if match(c) {
				app.Containers++
				if c.Running {
					app.Running++
				}
			}
		}
	}
	for _, id := range catalogue.IDs(m.recipes()) {
		r, print, _, err := m.recipe(id)
		if err != nil {
			continue
		}
		list.Catalogue[id] = print
		rec, err := m.load(id)
		if err != nil {
			list.Apps = append(list.Apps, ops.App{ID: id, State: ops.AppFailed, Detail: err.Error()})
			continue
		}
		if rec == nil {
			if m.isLegacy(r) {
				app := ops.App{ID: id, State: ops.AppVersion2, Folder: r.Legacy.Folder}
				count(&app, func(c Container) bool { return c.Dir == r.Legacy.Folder })
				list.Apps = append(list.Apps, app)
			}
			continue
		}
		app := ops.App{ID: id, State: rec.State, Folder: rec.Folder, Recipe: rec.Recipe, Runs: m.ranFrom(rec, print), Detail: rec.Detail, ChangedAt: rec.ChangedAt, Values: map[string]string{}}
		count(&app, func(c Container) bool { return c.Project == id })
		kept := readEnv(filepath.Join(m.stateDir(id), ".env"))
		secret := map[string]bool{}
		for _, s := range r.Secrets {
			secret[s.Name] = true
		}
		for _, in := range r.Inputs {
			if in.Type == "password" {
				secret[in.Name] = true
			}
		}
		for name, value := range kept {
			if !secret[name] {
				app.Values[name] = value
			}
		}
		if r.Web != nil {
			app.WebPort, _ = strconv.Atoi(portValue(r.Web.Port, kept))
		}
		for _, p := range m.points(id) {
			app.Points = append(app.Points, m.listed(p))
		}
		list.Apps = append(list.Apps, app)
	}
	sort.Slice(list.Apps, func(i, j int) bool { return list.Apps[i].ID < list.Apps[j].ID })
	return list, nil
}

// Look says how each installed app is doing right now. An app that is
// being changed at this moment is left out: its change reports on it.
func (m *Manager) Look(ctx context.Context) (ops.AppLook, error) {
	look := ops.AppLook{Apps: []ops.AppHealth{}}
	containers, err := m.Containers(ctx)
	if err != nil {
		return look, err
	}
	changing := ""
	if progress := m.Progress(); progress.Running {
		changing = progress.App
	}
	var wait sync.WaitGroup
	for _, id := range catalogue.IDs(m.recipes()) {
		r, _, _, err := m.recipe(id)
		if err != nil || id == changing {
			continue
		}
		rec, err := m.load(id)
		if err != nil || rec == nil || rec.State != ops.AppInstalled {
			continue
		}
		health := ops.AppHealth{ID: id}
		for _, c := range containers {
			if c.Project == id {
				health.Containers++
				if c.Running {
					health.Running++
				}
			}
		}
		if h := r.Health; h != nil && !h.Running && health.Containers > 0 && health.Running == health.Containers {
			health.Address = "http://127.0.0.1:" + portValue(h.Port, readEnv(filepath.Join(m.stateDir(id), ".env"))) + h.Path
		}
		look.Apps = append(look.Apps, health)
	}
	// Each question waits up to five seconds, so they are asked together.
	for i := range look.Apps {
		if look.Apps[i].Address != "" {
			wait.Add(1)
			go func(app *ops.AppHealth) {
				defer wait.Done()
				app.Code = m.Answers(ctx, app.Address)
			}(&look.Apps[i])
		}
	}
	wait.Wait()
	return look, nil
}

// portValue returns the port that a recipe's web or health part names.
func portValue(port string, values map[string]string) string {
	if v, ok := values[port]; ok {
		return v
	}
	return port
}

// Progress says how far the change that is under way has come.
func (m *Manager) Progress() ops.AppProgress {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.progress
	p.Steps = slices.Clone(p.Steps)
	if p.Steps == nil {
		p.Steps = []ops.AppStep{}
	}
	return p
}

// readEnv reads a .env file as plain values. Nothing in it is run.
func readEnv(name string) map[string]string {
	values := map[string]string{}
	raw, err := os.ReadFile(name)
	if err != nil || len(raw) > 1<<20 {
		return values
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	return values
}
