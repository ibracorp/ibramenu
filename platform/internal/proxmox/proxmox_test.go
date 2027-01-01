package proxmox_test

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

func TestCleanAddress(t *testing.T) {
	for typed, want := range map[string]string{
		"pve.example.net":            "https://pve.example.net:8006",
		" PVE.example.net:443 ":      "https://pve.example.net:443",
		"https://192.0.2.10:8006/":   "https://192.0.2.10:8006",
		"[2001:db8::1]":              "https://[2001:db8::1]:8006",
		"http://pve.example.net":     "",
		"https://user:pw@pve":        "",
		"https://pve/api2/json":      "",
		"https://pve?x=1":            "",
		"":                           "",
		"pve example":                "",
		"file:///etc/passwd":         "",
		"https://pve.example.net:0x": "",
	} {
		got, err := proxmox.CleanAddress(typed)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%q gave %q, %v; want %q", typed, got, err, want)
		}
	}
}

type fixture struct {
	fake    *proxmoxtest.Server
	service *proxmox.Service
	db      *sql.DB
	dir     string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	fake := proxmoxtest.New()
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	db, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return fixture{fake, proxmox.NewService(db, box), db, dir}
}

func (f fixture) request() proxmox.Request {
	return proxmox.Request{Address: f.fake.Address(), TokenID: proxmoxtest.TokenID, Secret: proxmoxtest.Secret, Fingerprint: f.fake.Fingerprint()}
}

func TestAddAsksToConfirmTheCertificate(t *testing.T) {
	f := newFixture(t)
	in := f.request()
	in.Fingerprint = ""
	var untrusted proxmox.Untrusted
	if _, err := f.service.Add(t.Context(), in); !errors.As(err, &untrusted) || untrusted.Fingerprint != f.fake.Fingerprint() {
		t.Fatalf("got %v, want the fingerprint %s", err, f.fake.Fingerprint())
	}
	if f.fake.Requests.Load() != 0 {
		t.Error("the token was sent to a server that is not confirmed")
	}

	in.Fingerprint = strings.Replace(f.fake.Fingerprint(), f.fake.Fingerprint()[:2], "00", 1)
	if in.Fingerprint == f.fake.Fingerprint() {
		in.Fingerprint = "FF" + in.Fingerprint[2:]
	}
	if _, err := f.service.Add(t.Context(), in); !errors.Is(err, proxmox.ErrCertChanged) {
		t.Errorf("another certificate gave %v", err)
	}
	if f.fake.Requests.Load() != 0 {
		t.Error("the token was sent to a server with another certificate")
	}

	in.Fingerprint = strings.ToLower(f.fake.Fingerprint())
	c, err := f.service.Add(t.Context(), in)
	if err != nil || c.Version != "8.4.1" || c.Fingerprint != f.fake.Fingerprint() || c.Address != "https://"+f.fake.Address() {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestAddRefuses(t *testing.T) {
	f := newFixture(t)
	change := func(change func(*proxmox.Request)) proxmox.Request {
		in := f.request()
		change(&in)
		return in
	}
	for _, tt := range []struct {
		name string
		in   proxmox.Request
		want error
	}{
		{"no address", change(func(r *proxmox.Request) { r.Address = "" }), proxmox.ErrAddress},
		{"token ID without a name", change(func(r *proxmox.Request) { r.TokenID = "root@pam" }), proxmox.ErrTokenID},
		{"token ID with a line break", change(func(r *proxmox.Request) { r.TokenID = "a@pve!b\nX-Other: 1" }), proxmox.ErrTokenID},
		{"no secret", change(func(r *proxmox.Request) { r.Secret = " " }), proxmox.ErrSecret},
		{"secret with a line break", change(func(r *proxmox.Request) { r.Secret = "a\r\nb" }), proxmox.ErrSecret},
		{"half a fingerprint", change(func(r *proxmox.Request) { r.Fingerprint = "AB:CD" }), proxmox.ErrFingerprint},
		{"wrong secret", change(func(r *proxmox.Request) { r.Secret = "wrong" }), proxmox.ErrRefused},
	} {
		if _, err := f.service.Add(t.Context(), tt.in); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}

	// Some versions answer with an empty list, others with an empty object.
	for _, none := range []any{[]string{}, map[string]any{}} {
		f.fake.Rights = none
		if _, err := f.service.Add(t.Context(), f.request()); !errors.Is(err, proxmox.ErrNoRights) {
			t.Errorf("a token without rights gave %v", err)
		}
	}

	if list, err := f.service.List(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("something was saved: %v, %v", list, err)
	}
}

func TestAddWarnsAboutATokenThatCanChangeThings(t *testing.T) {
	f := newFixture(t)
	// 0 means that the right is not passed on to paths below. It is still a right.
	f.fake.Rights = map[string]map[string]int{
		"/":        {"Sys.Audit": 1, "VM.PowerMgmt": 1},
		"/vms/100": {"VM.Allocate": 0, "VM.PowerMgmt": 1, "VM.Audit": 1},
	}
	var canChange proxmox.CanChange
	_, err := f.service.Add(t.Context(), f.request())
	if !errors.As(err, &canChange) || strings.Join(canChange.Rights, " ") != "VM.Allocate VM.PowerMgmt" {
		t.Fatalf("got %v", err)
	}
	in := f.request()
	in.AllowChanges = true
	if _, err := f.service.Add(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Add(t.Context(), in); !errors.Is(err, proxmox.ErrExists) {
		t.Errorf("the same server twice gave %v", err)
	}
}

func TestListAndRemove(t *testing.T) {
	f := newFixture(t)
	added, err := f.service.Add(t.Context(), f.request())
	if err != nil {
		t.Fatal(err)
	}

	var saved []byte
	if err := f.db.QueryRow("SELECT secret FROM proxmox_connections").Scan(&saved); err != nil || strings.Contains(string(saved), proxmoxtest.Secret) {
		t.Errorf("the secret is readable in the database (error %v)", err)
	}

	list, err := f.service.List(t.Context())
	if err != nil || len(list) != 1 || list[0] != added {
		t.Fatalf("got %+v, %v; want %+v", list, err, added)
	}

	// With another key file, the token cannot be read.
	other, err := secrets.Load(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	list, _ = proxmox.NewService(f.db, other).List(t.Context())
	if list[0].Problem != proxmox.ErrUnsealed.Error() || list[0].Version != "" {
		t.Errorf("with another key: %+v", list[0])
	}

	// A secret that someone moves to another address in the database is not sent there.
	spy := proxmoxtest.New()
	defer spy.Close()
	if _, err := f.db.Exec("UPDATE proxmox_connections SET address = ?, fingerprint = ?", spy.URL, spy.Fingerprint()); err != nil {
		t.Fatal(err)
	}
	list, _ = f.service.List(t.Context())
	if list[0].Problem != proxmox.ErrUnsealed.Error() || spy.Requests.Load() != 0 {
		t.Errorf("the token went to another server: %+v", list[0])
	}
	if _, err := f.db.Exec("UPDATE proxmox_connections SET address = ?, fingerprint = ?", added.Address, added.Fingerprint); err != nil {
		t.Fatal(err)
	}

	f.fake.Close()
	list, _ = f.service.List(t.Context())
	if !strings.HasPrefix(list[0].Problem, "Couldn't reach") {
		t.Errorf("a server that is off: %+v", list[0])
	}

	if address, err := f.service.Remove(t.Context(), added.ID); err != nil || address != added.Address {
		t.Errorf("remove gave %q, %v", address, err)
	}
	if _, err := f.service.Remove(t.Context(), added.ID); !errors.Is(err, proxmox.ErrNotFound) {
		t.Errorf("removing twice gave %v", err)
	}
}

func TestClientDoesNotFollowTheServerElsewhere(t *testing.T) {
	var leaked bool
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer other.Close()
	redirecting := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer redirecting.Close()

	fake := proxmoxtest.New()
	defer fake.Close()
	fingerprint := func(s *httptest.Server) string {
		var u proxmox.Untrusted
		_, err := proxmox.NewClient(s.URL, "a@pve!b", "c", "").Version(context.Background())
		if !errors.As(err, &u) {
			t.Fatalf("got %v", err)
		}
		return u.Fingerprint
	}
	_, err := proxmox.NewClient(redirecting.URL, "a@pve!b", "c", fingerprint(redirecting)).Version(t.Context())
	if !errors.Is(err, proxmox.ErrNotProxmox) || leaked {
		t.Errorf("a redirect gave %v, followed: %v", err, leaked)
	}

	// A web server that is not Proxmox, and a port where nothing listens.
	if _, err := proxmox.NewClient(other.URL, "a@pve!b", "c", fingerprint(other)).Version(t.Context()); !errors.Is(err, proxmox.ErrNotProxmox) {
		t.Errorf("another web server gave %v", err)
	}
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := "https://" + listener.Addr().String()
	listener.Close()
	_, err = proxmox.NewClient(closed, "a@pve!b", "secret-value", "").Version(t.Context())
	if !errors.As(err, new(proxmox.Unreachable)) || strings.Contains(err.Error(), "secret-value") {
		t.Errorf("a closed port gave %v", err)
	}
}

func TestInventory(t *testing.T) {
	f := newFixture(t)
	added, err := f.service.Add(t.Context(), f.request())
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.service.Inventory(t.Context(), added.ID)
	if err != nil {
		t.Fatal(err)
	}
	const gib = 1 << 30
	want := proxmox.Inventory{
		Nodes: []proxmox.Node{
			{Name: "pve1", Online: true, CPU: 0.07, CPUs: 8, Memory: 12 * gib, MaxMemory: 32 * gib, Uptime: 86400*40 + 7200},
			{Name: "pve2"},
		},
		Guests: []proxmox.Guest{
			{ID: 100, Name: "docker", Kind: "vm", Node: "pve1", Status: "running", CPU: 0.125, CPUs: 4, Memory: 5 * gib, MaxMemory: 8 * gib, Uptime: 3600 * 30, Tags: []string{"apps", "prod"}},
			{ID: 101, Name: "windows-test", Kind: "vm", Node: "pve1", Status: "stopped", CPUs: 2, MaxMemory: 4 * gib, NoBackup: true, BackupOff: true},
			{ID: 201, Name: "pihole", Kind: "container", Node: "pve1", Status: "running", CPU: 0.004, CPUs: 1, Memory: 96 << 20, MaxMemory: 512 << 20, Uptime: 86400 * 12, Tags: []string{"network"}},
			{ID: 202, Kind: "container", Node: "pve2", Status: "unknown", NoBackup: true},
			{ID: 9000, Name: "debian-13-template", Kind: "vm", Node: "pve1", Status: "stopped", Template: true, CPUs: 2, MaxMemory: 2 * gib},
		},
		Storage: []proxmox.Storage{
			{Name: "backups", Kind: "nfs", Active: true, Backups: true, Used: 700 * gib, Total: 2000 * gib},
			{Name: "local", Node: "pve1", Kind: "dir", Active: true, Used: 9 * gib, Total: 94 * gib},
			{Name: "local", Node: "pve2", Kind: "dir"},
		},
		BackupJobs: []proxmox.BackupJob{
			{ID: "backup-0a1f3c2d-77e4", Enabled: true, Schedule: "02:30", Storage: "backups", Covers: "All guests except 101, 202", NextRun: 1798511400},
			{ID: "backup-2b5e1c7a-91d0", Schedule: "sun 04:00", Storage: "backups", Covers: "Guests 101, 9000"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	// Numbers as text, missing or impossible values, and an empty cluster.
	f.fake.Resources = []map[string]any{{"type": "qemu", "vmid": "105", "node": "pve1", "status": "running", "cpu": "NaN", "maxmem": "-5", "mem": nil, "template": "1",
		"tags": "media;prod,media  lab;\u0007;" + strings.Repeat("x", 61)}}
	got, err = f.service.Inventory(t.Context(), added.ID)
	if want := (proxmox.Guest{ID: 105, Kind: "vm", Node: "pve1", Status: "running", Template: true,
		Tags: []string{"lab", "media", "prod"}}); err != nil || len(got.Guests) != 1 || !reflect.DeepEqual(got.Guests[0], want) {
		t.Errorf("odd numbers gave %+v, %v", got.Guests, err)
	}
	// Jobs for a pool, for everything and for nothing, and a guest that is gone.
	f.fake.BackupJobs = []map[string]any{{"id": "a", "pool": "prod", "enabled": "1"}, {"id": "b", "all": 1}, {"id": "c"}}
	f.fake.NotBackedUp = []map[string]any{{"vmid": 999}}
	got, err = f.service.Inventory(t.Context(), added.ID)
	f.fake.NotBackedUp = nil
	wantJobs := []proxmox.BackupJob{{ID: "a", Enabled: true, Covers: "Pool prod"}, {ID: "b", Enabled: true, Covers: "All guests"}, {ID: "c", Enabled: true, Covers: "Nothing"}}
	if err != nil || !reflect.DeepEqual(got.BackupJobs, wantJobs) || got.Guests[0].NoBackup {
		t.Errorf("other jobs gave %+v, %+v, %v", got.BackupJobs, got.Guests, err)
	}

	// A token that may not read the backup jobs still shows the rest.
	f.fake.NoBackupRights = true
	got, err = f.service.Inventory(t.Context(), added.ID)
	if err != nil || len(got.Guests) != 1 || len(got.BackupJobs) != 0 || got.BackupProblem != "Couldn't read the backup jobs. "+proxmox.ErrForbidden.Error() {
		t.Errorf("without the right to read backups: %+v, %v", got, err)
	}
	f.fake.NoBackupRights = false

	f.fake.Resources, f.fake.BackupJobs, f.fake.NotBackedUp = []any{}, []any{}, []any{}
	got, err = f.service.Inventory(t.Context(), added.ID)
	if err != nil || got.Nodes == nil || got.Guests == nil || got.Storage == nil || got.BackupJobs == nil || got.BackupProblem != "" ||
		len(got.Nodes)+len(got.Guests)+len(got.Storage)+len(got.BackupJobs) != 0 {
		t.Errorf("an empty cluster gave %+v, %v", got, err)
	}

	if _, err := f.service.Inventory(t.Context(), added.ID+1); !errors.Is(err, proxmox.ErrNotFound) {
		t.Errorf("an unknown connection gave %v", err)
	}
	f.fake.Close()
	if _, err := f.service.Inventory(t.Context(), added.ID); !errors.As(err, new(proxmox.Unreachable)) {
		t.Errorf("a server that is off gave %v", err)
	}
}

// A guest counts as backed up only if a job that is turned on includes it.
// The fake server answers like Proxmox, which also counts jobs that are off.
func TestBackupCover(t *testing.T) {
	f := newFixture(t)
	added, err := f.service.Add(t.Context(), f.request())
	if err != nil {
		t.Fatal(err)
	}
	guest := func(id int, node, pool string) map[string]any {
		return map[string]any{"type": "qemu", "vmid": id, "node": node, "status": "running", "pool": pool}
	}
	f.fake.Resources = []map[string]any{
		guest(100, "pve1", ""), guest(101, "pve1", "prod"), guest(102, "pve2", "prod"), guest(103, "pve2", "lab"),
		{"type": "pool", "id": "/pool/prod", "pool": "prod"}, {"type": "pool", "id": "/pool/lab", "pool": "lab"},
	}
	// cover is one letter for each guest: "y" backed up, "n" in no job, "o" only in a job that is off.
	cover := func() string {
		t.Helper()
		inventory, err := f.service.Inventory(t.Context(), added.ID)
		if err != nil || inventory.BackupProblem != "" {
			t.Fatal(err, inventory.BackupProblem)
		}
		text := ""
		for _, guest := range inventory.Guests {
			switch {
			case guest.BackupOff && guest.NoBackup:
				text += "o"
			case guest.NoBackup:
				text += "n"
			case guest.BackupOff:
				text += "?"
			default:
				text += "y"
			}
		}
		return text
	}
	for _, c := range []struct {
		name string
		jobs []map[string]any
		want string
	}{
		{"no jobs", []map[string]any{}, "nnnn"},
		{"all, on", []map[string]any{{"id": "a", "all": 1}}, "yyyy"},
		{"all, off", []map[string]any{{"id": "a", "all": 1, "enabled": 0}}, "oooo"},
		{"all except one, off", []map[string]any{{"id": "a", "all": 1, "exclude": "101, 103", "enabled": 0}}, "onon"},
		{"all off, a list on", []map[string]any{{"id": "a", "all": 1, "enabled": 0}, {"id": "b", "vmid": "100,103"}}, "yooy"},
		{"all on except one, that one in a job that is off", []map[string]any{{"id": "a", "all": 1, "exclude": "102"}, {"id": "b", "vmid": "102", "enabled": "0"}}, "yyoy"},
		{"in a job that is on and in one that is off", []map[string]any{{"id": "a", "vmid": "100"}, {"id": "b", "vmid": "100,101", "enabled": 0}}, "yonn"},
		{"a pool, on", []map[string]any{{"id": "a", "pool": "prod"}}, "nyyn"},
		{"a pool off, another pool on", []map[string]any{{"id": "a", "pool": "prod", "enabled": 0}, {"id": "b", "pool": "lab"}}, "nooy"},
		{"a pool wins over a list and over all", []map[string]any{{"id": "a", "pool": "lab", "vmid": "100", "all": 1}, {"id": "b", "all": 1, "enabled": 0}}, "oooy"},
		{"one node, on", []map[string]any{{"id": "a", "all": 1, "node": "pve2"}}, "nnyy"},
		{"all off, one node on", []map[string]any{{"id": "a", "all": 1, "enabled": 0}, {"id": "b", "all": 1, "node": "pve1"}}, "yyoo"},
		{"a list on another node", []map[string]any{{"id": "a", "vmid": "100,102", "node": "pve2"}, {"id": "b", "vmid": "100", "enabled": 0}}, "onyn"},
		{"a job for nothing", []map[string]any{{"id": "a"}, {"id": "b", "vmid": "103", "enabled": 0}}, "nnno"},
	} {
		f.fake.BackupJobs = c.jobs
		if got := cover(); got != c.want {
			t.Errorf("%s: cover is %s, want %s", c.name, got, c.want)
		}
	}

	// A token that may not see a pool is not told which guests are in it.
	// A job that is on and goes by that pool may cover any of them, so
	// Proxmox's own answer stands instead of a false alarm.
	f.fake.Resources = []map[string]any{guest(100, "pve1", ""), guest(101, "pve1", "")}
	f.fake.BackupJobs = []map[string]any{{"id": "a", "pool": "prod"}, {"id": "b", "vmid": "100", "enabled": 0}}
	f.fake.NotBackedUp = []map[string]any{{"vmid": 101}}
	if got := cover(); got != "yn" {
		t.Errorf("a hidden pool: cover is %s, want yn", got)
	}
}
