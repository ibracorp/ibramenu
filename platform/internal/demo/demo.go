// Package demo runs IBRAMENU with made-up servers, to look around or to
// show it without anything real on screen.
//
// A demo never mixes with a real installation:
//
//   - It keeps its database and key in a new throwaway folder, and never
//     opens the data folder of an installation.
//   - Its Proxmox server, its backup server and its Linux servers are
//     stand-ins inside this program. They hold their state in memory and start no programs.
//   - Nothing real can be added: connecting a Proxmox server, adding a Linux
//     server and setting up a new guest over SSH are refused, and the port
//     for agents only listens on this computer.
//   - It sends nothing out: alert channels can't be added.
//
// Everything else is the real IBRAMENU, so a demo shows what an
// installation does.
package demo

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/config"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/pbs/pbstest"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
	"github.com/ibracorp/ibramenu/platform/internal/usage"
)

// The account of a demo. Everyone who opens the demo is told both.
const (
	Name     = "demo"
	Password = "ibramenu-demo"
)

// endsHeader is how a public demo tells a demo when it ends
// (demosite.EndsHeader).
const endsHeader = "X-Ibramenu-Demo-Ends"

// shownAddress is put in place of the stand-in Proxmox server's real
// address, which is a port on this computer.
const shownAddress = "pve.example.com:8006"

// Prepare changes the settings so that a demo keeps everything in a new
// throwaway folder. The returned function deletes that folder.
func Prepare(cfg *config.Config) (cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "ibramenu-demo-")
	if err != nil {
		return nil, fmt.Errorf("the demo needs a folder for temporary files: %w", err)
	}
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.KeyFile = filepath.Join(cfg.DataDir, "secret.key")
	// An empty folder: a demo has no agent programs to hand out.
	cfg.AgentDir = filepath.Join(dir, "agents")
	// Only the stand-in servers inside this program call the agent port.
	cfg.AgentListen = "127.0.0.1:0"
	for _, folder := range []string{cfg.DataDir, cfg.AgentDir, filepath.Join(dir, "servers")} {
		if err := os.Mkdir(folder, 0o700); err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
	}
	return func() { os.RemoveAll(dir) }, nil
}

// Parts is what a demo fills with made-up servers.
type Parts struct {
	Version string
	Auth    *auth.Service
	Proxmox *proxmox.Service
	// Backups keeps the Proxmox Backup Servers.
	Backups   *pbs.Service
	Hosts     *hosts.Service
	Schedules *schedule.Service
	// Usage gets a made-up week, so that the graphs have something to show.
	Usage *usage.Service
	// DataDir is the folder that Prepare chose.
	DataDir string
	// AgentAddress is where the agent port listens, such as 127.0.0.1:41234.
	AgentAddress string
}

// Demo is a running demo.
type Demo struct {
	fake *proxmoxtest.Server
	// backups is the stand-in Proxmox Backup Server.
	backups *pbstest.Server
	// Public is set for a demo that a public demo started for one visitor.
	// Only that site calls it, and says with each request when it ends.
	Public bool
}

// Start creates the demo account and connects the made-up servers. It
// returns when they are all there. They go away when ctx ends.
func Start(ctx context.Context, p Parts) (*Demo, error) {
	code := p.Auth.SetupCode()
	if code == "" {
		// Prepare gives every demo an empty database.
		return nil, errors.New("the demo found an account in its database, so it isn't a new demo")
	}
	if _, _, err := p.Auth.SetUp(ctx, "demo", code, Name, Password); err != nil {
		return nil, fmt.Errorf("create the demo account: %w", err)
	}

	fake := proxmoxtest.New()
	context.AfterFunc(ctx, fake.Close)
	cluster(fake)
	connection, err := p.Proxmox.Add(ctx, proxmox.Request{Address: fake.Address(), TokenID: proxmoxtest.TokenID,
		Secret: proxmoxtest.Secret, Fingerprint: fake.Fingerprint()})
	if err != nil {
		return nil, fmt.Errorf("connect the demo's Proxmox server: %w", err)
	}
	if _, err := p.Proxmox.SetActionToken(ctx, connection.ID, proxmoxtest.ActionTokenID, proxmoxtest.ActionSecret, false); err != nil {
		return nil, fmt.Errorf("connect the demo's Proxmox server: %w", err)
	}
	// The demo's create token may also download container templates, so that
	// the Create page shows the download and not the command that allows it.
	fake.WithTemplateDownload()
	if _, err := p.Proxmox.SetCreateToken(ctx, connection.ID, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		return nil, fmt.Errorf("connect the demo's Proxmox server: %w", err)
	}

	backups := pbstest.New()
	context.AfterFunc(ctx, backups.Close)
	backupServer(backups)
	if _, err := p.Backups.Add(ctx, pbs.Request{Address: backups.Address(), TokenID: pbstest.TokenID, Secret: pbstest.Secret,
		Fingerprint: backups.Fingerprint()}); err != nil {
		return nil, fmt.Errorf("connect the demo's backup server: %w", err)
	}

	servers, err := machines(filepath.Join(filepath.Dir(p.DataDir), "servers"), p.Version)
	if err != nil {
		return nil, fmt.Errorf("prepare the demo's Linux servers: %w", err)
	}
	_, port, err := net.SplitHostPort(p.AgentAddress)
	if err != nil {
		return nil, err
	}
	address, pin := "https://"+p.AgentAddress, p.Hosts.Port(port).Pin
	for _, server := range servers {
		code, _, err := p.Hosts.NewCode(ctx, Name)
		if err != nil {
			return nil, err
		}
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		if err := link.Enrol(ctx, address, pin, code, server.name, key); err != nil {
			return nil, fmt.Errorf("add the demo's server %s: %w", server.name, err)
		}
		agent := &link.Link{Server: address, ServerPin: pin, Key: key, Version: p.Version, Ask: server.Do}
		go agent.Run(ctx)
	}
	// Wait until IBRAMENU has heard from every server and knows which guest it is.
	deadline := time.Now().Add(30 * time.Second)
	for {
		list, err := p.Hosts.List(ctx)
		if err != nil {
			return nil, err
		}
		ready := 0
		for _, host := range list {
			if host.Connected && host.Facts != nil {
				ready++
			}
		}
		if ready == len(servers) {
			break
		}
		if time.Now().After(deadline) {
			return nil, errors.New("the demo's Linux servers didn't connect in time")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}

	check, err := p.Schedules.Save(ctx, Name, schedule.Schedule{Name: "Nightly check", Kind: schedule.Check, Enabled: true,
		Days: []int{0, 1, 2, 3, 4, 5, 6}, Time: "03:00", Zone: "UTC", Checks: []string{"health", "updates", "docker", "proxmox"}, AllServers: true})
	if err != nil {
		return nil, fmt.Errorf("prepare the demo's schedules: %w", err)
	}
	if _, err := p.Schedules.Save(ctx, Name, schedule.Schedule{Name: "Sunday security updates", Kind: schedule.Patch, Enabled: true,
		Days: []int{0}, Time: "04:00", Zone: "UTC", Servers: []int64{3, 1, 2}, WindowMinutes: 120, SecurityOnly: true}); err != nil {
		return nil, fmt.Errorf("prepare the demo's schedules: %w", err)
	}
	// A workflow to try with Run now. Like every workflow, it is saved off.
	// Its app updates find Radarr on media.
	if _, err := p.Schedules.Save(ctx, Name, schedule.Schedule{Name: "Safe update night", Kind: schedule.Workflow,
		Days: []int{6}, Time: "03:30", Zone: "UTC", AllServers: true, SecurityOnly: true, KeepSnapshots: 2,
		Protect: schedule.ProtectEither, BackupStorage: "backups",
		Steps: []string{schedule.StepSnapshot, schedule.StepPatch, schedule.StepApps, schedule.StepCheck}, Checks: []string{"health", "updates", "docker"}}); err != nil {
		return nil, fmt.Errorf("prepare the demo's schedules: %w", err)
	}
	// One finished check, so that the Maintenance page has a report to show.
	if run, err := p.Schedules.RunNow(ctx, check.ID, Name); err == nil {
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(100 * time.Millisecond) {
			if now, err := p.Schedules.Run(ctx, run.ID); err != nil || now.State != "running" {
				break
			}
		}
	} else {
		slog.Warn("the demo's first check didn't start", "error", err)
	}
	if p.Usage != nil {
		if err := pastWeek(ctx, p, time.Now()); err != nil {
			return nil, fmt.Errorf("prepare the demo's usage graphs: %w", err)
		}
	}
	// From here on, changes take as long as a person expects.
	for _, server := range servers {
		server.quick.Store(false)
	}
	go followReboots(ctx, fake, servers)
	return &Demo{fake: fake, backups: backups}, nil
}

// refusal is something a demo doesn't do, and what it says instead.
type refusal struct {
	method string
	path   *regexp.Regexp
	why    string
}

const (
	noProxmox = "The demo's Proxmox server is made up, so its connection can't be changed. Install IBRAMENU to connect your own."
	noServers = "The demo's Linux servers are made up, so you can't add, remove or update one here. Install IBRAMENU to add your own."
	noBackups = "The demo's backup server is made up, so its connection can't be changed. Install IBRAMENU to connect your own."
	noAccount = "The demo account can't be changed. Install IBRAMENU to set your own password and add people."
	noAlerts  = "The demo doesn't send alerts, because they would go to a real phone, chat or mailbox. Install IBRAMENU to set them up."
	noBackup  = "The demo keeps nothing, so there's nothing to back up or restore here."
	noSetup   = "The demo can create guests, but it can't set one up as a Linux server, because there's no real machine behind it. Turn off the server setup and try again."
)

var refusals = []refusal{
	{"POST", regexp.MustCompile(`^/api/v1/proxmox(/setup-command)?$`), noProxmox},
	{"", regexp.MustCompile(`^/api/v1/proxmox/[^/]+(/setup-code|/action-token|/create-token|/certificate)?$`), noProxmox},
	{"", regexp.MustCompile(`^/api/v1/backup-servers(/.*)?$`), noBackups},
	{"POST", regexp.MustCompile(`^/api/v1/hosts/codes$`), noServers},
	{"DELETE", regexp.MustCompile(`^/api/v1/hosts/[^/]+$`), noServers},
	{"POST", regexp.MustCompile(`^/api/v1/hosts/[^/]+/agent/update$`), noServers},
	{"POST", regexp.MustCompile(`^/api/v1/hosts/agent-updates(/stop)?$`), noServers},
	{"POST", regexp.MustCompile(`^/api/v1/account/`), noAccount},
	{"", regexp.MustCompile(`^/api/v1/people(/.*)?$`), noAccount},
	// Without a channel, nothing is ever sent.
	{"", regexp.MustCompile(`^/api/v1/alerts/.+$`), noAlerts},
	{"POST", regexp.MustCompile(`^/api/v1/setup(/restore)?$`), noAccount},
	// The demo's data is made up, and a real backup must never come into it.
	{"POST", regexp.MustCompile(`^/api/v1/(backup|restore)$`), noBackup},
	{"PUT", regexp.MustCompile(`^/api/v1/backup/schedule$`), noBackup},
	{"POST", regexp.MustCompile(`^/api/v1/backup/schedule/run$`), noBackup},
	{"POST", regexp.MustCompile(`^/api/v1/create-runs/[^/]+/address$`), noSetup},
}

func refuse(w http.ResponseWriter, why string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	json.NewEncoder(w).Encode(map[string]string{"error": why})
}

// answer keeps what the real IBRAMENU answered, so that it can be changed.
type answer struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.header }
func (a *answer) WriteHeader(code int)        { a.code = code }
func (a *answer) Write(p []byte) (int, error) { return a.body.Write(p) }

// Guard goes in front of the web interface of a demo. It refuses what would
// bring something real into the demo, tells the web interface that this is a
// demo, and shows an example address for the stand-in Proxmox server.
func (d *Demo) Guard(next http.Handler) http.Handler {
	real := []byte(d.fake.Address())
	realBackups := []byte(strings.TrimPrefix(d.backups.Address(), "https://"))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			for _, refusal := range refusals {
				if (refusal.method == "" || refusal.method == r.Method) && refusal.path.MatchString(path) {
					refuse(w, refusal.why)
					return
				}
			}
		}
		if r.Method == http.MethodPost && path == "/api/v1/create-runs" {
			// Setting up a new guest would sign in over SSH to an address
			// that the person enters.
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			var in struct {
				Setup json.RawMessage `json:"setup"`
			}
			if err != nil || json.Unmarshal(raw, &in) != nil || len(in.Setup) > 0 && string(in.Setup) != "null" {
				refuse(w, noSetup)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
		}

		kept := &answer{header: http.Header{}, code: http.StatusOK}
		next.ServeHTTP(kept, r)
		body := bytes.ReplaceAll(kept.body.Bytes(), real, []byte(shownAddress))
		body = bytes.ReplaceAll(body, realBackups, []byte(shownBackupAddress))
		if path == "/api/v1/session" {
			var session map[string]json.RawMessage
			if json.Unmarshal(body, &session) == nil && session["state"] != nil {
				about := map[string]any{"name": Name, "password": Password}
				if d.Public {
					// When this visitor's demo ends, in milliseconds since 1970.
					if ends, err := strconv.ParseInt(r.Header.Get(endsHeader), 10, 64); err == nil {
						about["ends"] = ends
					}
				}
				session["demo"], _ = json.Marshal(about)
				body, _ = json.Marshal(session)
			}
		}
		for name, values := range kept.header {
			w.Header()[name] = values
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(kept.code)
		w.Write(body)
	})
}
