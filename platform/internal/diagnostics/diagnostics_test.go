package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// A report may hold numbers, switches, Words and Versions, and nothing else.
// Free text is how a name or an address would get into a file that people
// post in public, so a field of the type string fails this test.
func TestReportHasNoFreeText(t *testing.T) {
	var look func(path string, typ reflect.Type)
	look = func(path string, typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Bool, reflect.Int, reflect.Int64:
		case reflect.String:
			if typ != reflect.TypeFor[Word]() && typ != reflect.TypeFor[Version]() {
				t.Errorf("%s is free text (%s): use Word or Version", path, typ)
			}
		case reflect.Struct:
			for i := range typ.NumField() {
				look(path+"."+typ.Field(i).Name, typ.Field(i).Type)
			}
		case reflect.Slice:
			look(path+"[]", typ.Elem())
		case reflect.Map:
			look(path+" (key)", typ.Key())
			look(path+" (value)", typ.Elem())
		default:
			t.Errorf("%s has the type %s, which this test does not know: it could carry anything", path, typ)
		}
	}
	look("Report", reflect.TypeFor[Report]())
}

func TestWordsAndVersions(t *testing.T) {
	for text, want := range map[string]Word{
		"ok": "ok", "install-updates": "install-updates", "": "none", "pve1": "other", "OK": "other",
		"ok; hunter2": "other", "media.example.net": "other",
	} {
		if got := word(text); got != want {
			t.Errorf("word(%q) = %q, want %q", text, got, want)
		}
	}
	for text, want := range map[string]Version{
		"9.1.4": "9.1.4", "6.8.12-4-pve": "6.8.12-4-pve", "3.0.0-preview.2": "3.0.0-preview.2", "24.04": "24.04",
		"6.6.31+rpt-rpi-v8": "6.6.31+rpt-rpi-v8", "12": "12",
		"": "unknown", "192.168.1.20": "unknown", "pve1.example.net": "unknown", "9.1 on pve1": "unknown",
		"root@pam!ibramenu": "unknown", "1/etc/passwd": "unknown", "2001:db8::1": "unknown",
		"7" + strings.Repeat("a", 40): "unknown", "9.1\n10.0.0.1": "unknown",
	} {
		if got := version(text); got != want {
			t.Errorf("version(%q) = %q, want %q", text, got, want)
		}
	}
}

// What must never be in a report. Every piece of text that the test puts
// into IBRAMENU contains one of these.
var private = []string{"PRIVATE", "10.20.30.40", "example.net", "hunter2", "fd00:", "de:ad:be:ef"}

// secret returns text that would be private in a real installation.
var secrets = 0

func secret() string {
	secrets++
	kinds := []string{
		"PRIVATE-name-%d", "10.20.30.40", "host%d.example.net", "hunter2-%d", "https://10.20.30.40:8006/%d",
		"root@pam!PRIVATE%d", "fd00::%d", "Couldn't reach https://host%d.example.net:8006. Check the address.",
		"de:ad:be:ef:00:%02d", "Bearer PRIVATE%d", "/home/PRIVATE/%d",
	}
	kind := kinds[secrets%len(kinds)]
	if strings.Contains(kind, "%") {
		return fmt.Sprintf(kind, secrets)
	}
	return kind
}

// fill puts private text into every string that a value holds.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		fill(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				fill(v.Field(i))
			}
		}
	case reflect.String:
		v.SetString(secret())
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.String {
			v.Set(reflect.ValueOf([]string{secret(), secret()}))
		}
	}
}

type fakeProxmox struct {
	list      []proxmox.Connection
	inventory proxmox.Inventory
}

func (f fakeProxmox) List(context.Context) ([]proxmox.Connection, error) { return f.list, nil }
func (f fakeProxmox) Inventory(context.Context, int64) (proxmox.Inventory, error) {
	return f.inventory, nil
}

type fakeBackups []pbs.Connection

func (f fakeBackups) List(context.Context) ([]pbs.Connection, error) { return f, nil }

type fakeLinux []hosts.Host

func (f fakeLinux) List(context.Context) ([]hosts.Host, error) { return f, nil }

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func run(t *testing.T, db *sql.DB, query string, values ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, values...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// Every name, address, token and message in IBRAMENU is private text here,
// in the database and in what the servers answer. None of it may come out.
func TestNothingPrivateGetsThrough(t *testing.T) {
	db := open(t)
	now := time.Now()
	at := now.Unix() - 60
	s := secret
	run(t, db, "INSERT INTO users (name, password_hash, created_at, totp_secret, role) VALUES (?, ?, ?, ?, 'admin')", s(), s(), at, []byte(s()))
	run(t, db, "INSERT INTO users (name, password_hash, created_at, role) VALUES (?, ?, ?, 'viewer')", s(), s(), at)
	run(t, db, `INSERT INTO proxmox_connections (address, token_id, secret, fingerprint, created_at, action_token_id, action_secret)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, s(), s(), []byte(s()), s(), at, s(), []byte(s()))
	run(t, db, "INSERT INTO pbs_connections (address, token_id, secret, fingerprint, created_at) VALUES (?, ?, ?, ?, ?)", s(), s(), []byte(s()), s(), at)
	run(t, db, "INSERT INTO audit_log (at, user, action, target, result) VALUES (?, ?, ?, ?, ?)", at, s(), s(), s(), s())
	for _, action := range []string{"snapshot", s(), s()} {
		for _, state := range []string{"failed", s()} {
			run(t, db, `INSERT INTO jobs (connection_id, address, user, action, guest_id, guest_name, guest_kind, node, upid, state, detail, started_at, subject)
				VALUES (1, ?, ?, ?, 101, ?, ?, ?, ?, ?, ?, ?, ?)`, s(), s(), action, s(), s(), s(), s(), state, s(), at, s())
			run(t, db, `INSERT INTO linux_jobs (host_id, host_name, user, action, subject, request, token, state, detail, output, started_at)
				VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, s(), s(), action, s(), s(), s(), state, s(), s(), at)
			run(t, db, "INSERT INTO schedule_runs (schedule_id, schedule_name, kind, started_by, due_at, started_at, state, detail, report, progress) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
				s(), action, s(), at, at, state, s(), s(), s())
		}
	}
	run(t, db, `INSERT INTO linux_hosts (name, key_pin, enrolled_at, enrolled_by, last_seen, agent_version, limits, facts, facts_at, facts_problem, agent_note)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, s(), s(), at, s(), at, s(), s(), s(), at, s(), s())
	run(t, db, "INSERT INTO linux_patch_runs (user, state, detail, started_at) VALUES (?, ?, ?, ?)", s(), s(), s(), at)
	run(t, db, `INSERT INTO create_runs (connection_id, address, user, kind, node, guest_id, name, mark, spec, state, started_at, setup, host_address, host_key)
		VALUES (1, ?, ?, ?, ?, 120, ?, ?, ?, ?, ?, ?, ?, ?)`, s(), s(), s(), s(), s(), s(), s(), s(), at, s(), s(), s())
	run(t, db, "INSERT INTO create_steps (run_id, position, name, state, upid, detail) VALUES (1, 0, ?, ?, ?, ?)", s(), s(), s(), s())
	run(t, db, "INSERT INTO create_steps (run_id, position, name, state, upid, detail) VALUES (1, 1, 'clone', 'failed', ?, ?)", s(), s())
	run(t, db, `INSERT INTO schedules (name, kind, enabled, days, minute, zone, checks, servers, created_by, created_at, steps, protect, backup_storage)
		VALUES (?, ?, 1, 1, 1, ?, ?, ?, ?, ?, ?, ?, ?)`, s(), s(), s(), s(), s(), s(), at, s(), s(), s())
	run(t, db, "INSERT INTO alert_channels (name, kind, events, settings, secret, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)", s(), s(), s(), s(), []byte(s()), s(), at)
	run(t, db, "INSERT INTO alerts (at, kind, level, title, lines) VALUES (?, ?, ?, ?, ?)", at, s(), s(), s(), s())
	run(t, db, "INSERT INTO alert_deliveries (alert_id, channel_id, channel_name, state, detail) VALUES (1, 1, ?, ?, ?)", s(), s(), s())
	run(t, db, "INSERT INTO settings (name, value) VALUES (?, ?)", s(), s())

	var servers fakeProxmox
	servers.list = make([]proxmox.Connection, 3)
	for i := range servers.list {
		fill(reflect.ValueOf(&servers.list[i]))
	}
	servers.list[1].Problem = "" // this one answers, so its guests are read
	servers.list[2].Problem = proxmox.Unreachable{Address: s()}.Error()
	servers.inventory = proxmox.Inventory{Nodes: make([]proxmox.Node, 2), Guests: make([]proxmox.Guest, 3),
		Storage: make([]proxmox.Storage, 2), BackupJobs: make([]proxmox.BackupJob, 2)}
	fill(reflect.ValueOf(&servers.inventory))
	for _, list := range []reflect.Value{reflect.ValueOf(servers.inventory.Nodes), reflect.ValueOf(servers.inventory.Guests),
		reflect.ValueOf(servers.inventory.Storage), reflect.ValueOf(servers.inventory.BackupJobs)} {
		for i := range list.Len() {
			fill(list.Index(i).Addr())
		}
	}
	backups := make(fakeBackups, 2)
	linux := make(fakeLinux, 3)
	for i := range backups {
		fill(reflect.ValueOf(&backups[i]))
	}
	for i := range linux {
		fill(reflect.ValueOf(&linux[i]))
		linux[i].Guest = &hosts.GuestRef{}
		fill(reflect.ValueOf(linux[i].Guest))
		linux[i].LastSeen = at
	}

	report := Collect(t.Context(), s(), Setup{HTTPS: s(), Started: now.Add(-time.Hour)},
		Sources{DB: db, Proxmox: servers, BackupServers: backups, Linux: linux}, now)
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if report.Missing {
		t.Errorf("the report is incomplete, so this test did not read everything:\n%s", text)
	}
	if len(report.Proxmox) != 3 || len(report.BackupServers) != 2 || len(report.Linux) != 3 || len(report.Maintenance) != 1 ||
		len(report.Week.ProxmoxActions) == 0 || len(report.Week.LinuxActions) == 0 || len(report.Week.CreateSteps) == 0 ||
		len(report.Week.Maintenance) == 0 || len(report.Week.PatchRuns) == 0 || len(report.Alerts.Channels) == 0 || len(report.Alerts.Week) == 0 {
		t.Errorf("a part of the report is empty, so this test did not read everything:\n%s", text)
	}
	if secrets < 150 {
		t.Errorf("only %d pieces of private text were put in", secrets)
	}
	for _, mark := range private {
		if i := strings.Index(text, mark); i >= 0 {
			t.Errorf("the report holds private text (%q): …%s…", mark, text[max(0, i-60):min(len(text), i+60)])
		}
	}
	// And the other way round: every piece of text in the file is a word
	// from the list, or looks like a version.
	var walk func(any)
	walk = func(value any) {
		switch v := value.(type) {
		case string:
			if !words[v] && v != "other" && version(v) == "unknown" && v != "unknown" {
				t.Errorf("%q is in the report, and is neither a word from the list nor a version", v)
			}
		case []any:
			for _, item := range v {
				walk(item)
			}
		case map[string]any:
			for key, item := range v {
				if strings.ContainsAny(key, "0123456789.:/@ ") {
					t.Errorf("the report has the key %q", key)
				}
				walk(item)
			}
		}
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	walk(parsed)
}

// What a report of a problem needs is there: versions, counts and how things ended.
func TestWhatAReportSays(t *testing.T) {
	db := open(t)
	now := time.Now()
	at := now.Unix() - 3600
	run(t, db, "INSERT INTO users (name, password_hash, created_at, totp_secret, role) VALUES ('ada', 'x', 1, x'01', 'admin')")
	run(t, db, "INSERT INTO users (name, password_hash, created_at, role) VALUES ('ben', 'x', 1, 'operator')")
	for _, state := range []string{"ok", "ok", "failed"} {
		run(t, db, `INSERT INTO jobs (connection_id, address, user, action, guest_id, guest_name, guest_kind, node, state, started_at)
			VALUES (1, 'a', 'ada', 'snapshot', 101, 'web', 'vm', 'pve1', ?, ?)`, state, at)
	}
	run(t, db, `INSERT INTO jobs (connection_id, address, user, action, guest_id, guest_name, guest_kind, node, state, started_at)
		VALUES (1, 'a', 'ada', 'backup', 101, 'web', 'vm', 'pve1', 'failed', ?)`, now.Unix()-8*24*3600) // too long ago
	run(t, db, `INSERT INTO schedules (name, kind, enabled, days, minute, zone, created_by, created_at) VALUES ('nightly', 'check', 1, 127, 120, 'UTC', 'ada', 1)`)
	run(t, db, `INSERT INTO schedule_runs (schedule_id, schedule_name, kind, started_by, due_at, started_at, state) VALUES (1, 'nightly', 'check', 'schedule', ?, ?, 'attention')`, at, at)
	run(t, db, "INSERT INTO alert_channels (name, kind, enabled, events, created_by, created_at) VALUES ('me', 'discord', 0, 'check', 'ada', 1)")

	servers := fakeProxmox{
		list: []proxmox.Connection{
			{ID: 1, Address: "https://pve1.example.net:8006", Version: "9.1.4", Fingerprint: "AB:CD", ActionTokenID: "ibramenu@pve!actions"},
			{ID: 2, Address: "https://pve2.example.net:8006", Problem: proxmox.ErrRefused.Error()},
		},
		inventory: proxmox.Inventory{
			Nodes: []proxmox.Node{{Name: "pve1", Online: true}, {Name: "pve2"}},
			Guests: []proxmox.Guest{{Kind: "vm", Status: "running"}, {Kind: "container", Status: "stopped"},
				{Kind: "container", Status: "running"}, {Kind: "vm", Template: true}},
			Storage:    []proxmox.Storage{{Kind: "lvmthin"}, {Kind: "dir"}, {Kind: "dir"}, {Kind: "my-own-plugin"}},
			BackupJobs: []proxmox.BackupJob{{ID: "backup-1"}},
		},
	}
	linux := fakeLinux{{ID: 7, Name: "media", Connected: true, LastSeen: now.Unix() - 120, AgentVersion: "v3.0.0-preview.2",
		Limits: &ops.Limits{System: "manage", Services: "read-only", Docker: "off"},
		Facts: &ops.SystemFacts{Hostname: "media", OS: "Debian GNU/Linux 13 (trixie)", OSID: "debian", OSVersion: "13", Kernel: "6.12.9-pve",
			Arch: "amd64", Virtualization: "lxc", CPUs: 4, MemoryTotal: 8 << 30, DiskTotal: 100, DiskUsed: 93, RebootRequired: true}}}

	got := Collect(t.Context(), "v3.0.0-preview.2", Setup{HTTPS: "made-by-ibramenu", Open: true, AgentPort: true, KeepHistoryDays: 90,
		Started: now.Add(-50 * time.Hour), Migrations: store.Migrations()},
		Sources{DB: db, Proxmox: servers, BackupServers: fakeBackups{{ID: 1, Version: "4.1.2"}}, Linux: linux}, now)
	got.IBRAMENU.Go, got.IBRAMENU.System, got.IBRAMENU.Architecture, got.IBRAMENU.InContainer = "", "", "", false
	want := Report{
		Made:     now.Unix(),
		IBRAMENU: Program{Version: "3.0.0-preview.2", RunningHours: 50, Database: store.Migrations(), Expected: store.Migrations()},
		Settings: Settings{HTTPS: "made-by-ibramenu", Listens: "the-network", AgentPort: true, KeepHistoryDays: 90},
		People:   People{Administrators: 1, Operators: 1, TwoFactor: 1},
		Proxmox: []ProxmoxPart{
			{Server: 1, Version: "9.1.4", Answers: true, Problem: "none", Certificate: "confirmed-by-hand", ActionToken: true,
				Nodes: 2, NodesOnline: 1, VMs: 1, Containers: 2, Running: 2, Templates: 1,
				Storage: map[Word]int{"lvmthin": 1, "dir": 2, "other": 1}, BackupJobs: 1},
			{Server: 2, Version: "unknown", Problem: "token-rejected", Certificate: "trusted-by-system"},
		},
		BackupServers: []BackupServer{{Server: 1, Version: "4.1.2", Answers: true, Certificate: "trusted-by-system"}},
		Linux: []LinuxServer{{Server: 1, Connected: true, LastSeenMinutes: 2, Agent: "3.0.0-preview.2", System: "manage", Services: "read-only",
			Docker: "off", OS: "debian", OSVersion: "13", Kernel: "6.12.9-pve", Architecture: "amd64", Virtualization: "lxc", CPUs: 4,
			MemoryMB: 8192, DiskPercent: 93, RebootNeeded: true}},
		Maintenance: []Maintenance{{Kind: "check", Enabled: true, AllServers: true, LastRun: "attention"}},
		Alerts:      Alerts{Channels: map[Word]int{"discord": 1}, TurnedOff: 1, Week: map[Word]int{}},
		Week: Week{
			ProxmoxActions: []Count{{"snapshot", "failed", 1}, {"snapshot", "ok", 2}},
			LinuxActions:   []Count{}, CreateSteps: []Count{}, PatchRuns: []Count{},
			Maintenance: []Count{{"check", "attention", 1}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		a, _ := json.MarshalIndent(got, "", "  ")
		b, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("got:\n%s\nwant:\n%s", a, b)
	}
}

// A broken part does not stop the rest: the file is most wanted then.
func TestAReportWithoutADatabase(t *testing.T) {
	db := open(t)
	db.Close()
	got := Collect(t.Context(), "3.0.0", Setup{}, Sources{DB: db, Linux: fakeLinux{{ID: 1}}}, time.Now())
	if !got.Missing || got.IBRAMENU.Version != "3.0.0" || len(got.Linux) != 1 {
		t.Errorf("got %+v", got)
	}
}
