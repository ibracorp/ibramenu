package provision_test

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHVJrDv5uXDnzSmrOoPzI1Fq6fb0Hk0u1cLXwYJm0b3e ada@laptop"

type fixture struct {
	fake    *proxmoxtest.Server
	proxmox *proxmox.Service
	service *provision.Service
	db      *sql.DB
	id      int64
}

// newFixture connects the fake server, with its create token.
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
	service := proxmox.NewService(db, box)
	connection, err := service.Add(t.Context(), proxmox.Request{Address: fake.Address(), TokenID: proxmoxtest.TokenID,
		Secret: proxmoxtest.Secret, Fingerprint: fake.Fingerprint()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetCreateToken(t.Context(), connection.ID, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		t.Fatal(err)
	}
	runs := provision.NewService(db, service)
	runs.Protect(box)
	return fixture{fake, service, runs, db, connection.ID}
}

func container() proxmox.Spec {
	return proxmox.Spec{Kind: "container", Node: "pve1", ID: 120, Name: "media", Template: "local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst",
		Storage: "local", DiskGB: 16, Cores: 2, MemoryMB: 2048, Bridge: "vmbr0", Address: "dhcp", SSHKey: key}
}

func machine() proxmox.Spec {
	return proxmox.Spec{Kind: "vm", Node: "pve1", ID: 121, Name: "docker-2", Template: "9000", Storage: "local", DiskGB: 40, Cores: 4,
		MemoryMB: 4096, Bridge: "vmbr1", Address: "192.0.2.50/24", Gateway: "192.0.2.1", DNS: "192.0.2.1", Login: "ada", SSHKey: key}
}

// run returns the newest run as "state: step=state step=state".
func (f fixture) run(t *testing.T) (provision.Run, string) {
	t.Helper()
	runs, err := f.service.Runs(t.Context())
	if err != nil || len(runs) == 0 {
		t.Fatalf("no run: %v", err)
	}
	text := runs[0].State + ":"
	for _, step := range runs[0].Steps {
		text += " " + step.Name + "=" + step.State
	}
	return runs[0], text
}

// expect takes one step and compares the run with want.
func (f fixture) expect(t *testing.T, want string) provision.Run {
	t.Helper()
	f.service.Advance(t.Context())
	run, got := f.run(t)
	if got != want {
		t.Fatalf("the run is\n  %s\nwant\n  %s\nsteps: %+v", got, want, run.Steps)
	}
	return run
}

func (f fixture) guest(id int) map[string]any {
	for _, resource := range f.fake.Resources.([]map[string]any) {
		if resource["vmid"] == id {
			return resource
		}
	}
	return nil
}

func (f fixture) auditLog(t *testing.T) []string {
	t.Helper()
	rows, err := f.db.Query("SELECT user || ' | ' || action || ' | ' || target || ' | ' || result FROM audit_log ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var log []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		log = append(log, strings.ReplaceAll(line, "https://"+f.fake.Address(), "pve"))
	}
	return log
}

func TestCreateContainer(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	if _, got := f.run(t); got != "running: create=waiting start=waiting backup=waiting" {
		t.Fatalf("a new run is %s", got)
	}
	f.expect(t, "running: create=running start=waiting backup=waiting")
	// Nothing goes on while Proxmox works.
	f.expect(t, "running: create=running start=waiting backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: create=ok start=waiting backup=waiting")
	f.expect(t, "running: create=ok start=running backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: create=ok start=ok backup=waiting")
	f.expect(t, "running: create=ok start=ok backup=ok")
	run := f.expect(t, "ok: create=ok start=ok backup=ok")
	if run.FinishedAt == 0 || run.Name != "media" || run.GuestID != 120 {
		t.Errorf("the finished run is %+v", run)
	}

	tasks := f.fake.Tasks()
	if len(tasks) != 2 || tasks[0].Action != "create" || tasks[1].Action != "start" {
		t.Fatalf("Proxmox was asked for %+v", tasks)
	}
	p := tasks[0].Parameters
	for name, want := range map[string]string{"vmid": "120", "hostname": "media", "rootfs": "local:16", "cores": "2", "memory": "2048",
		"net0": "name=eth0,bridge=vmbr0,ip=dhcp", "unprivileged": "1", "features": "nesting=1", "ssh-public-keys": key[:strings.LastIndex(key, " ")],
		"ostemplate": "local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst"} {
		if p[name] != want {
			t.Errorf("create was asked with %s=%q, want %q", name, p[name], want)
		}
	}
	if !strings.HasPrefix(p["description"], "Created by IBRAMENU (run ") {
		t.Errorf("the notes of the new guest are %q", p["description"])
	}
	if guest := f.guest(120); guest == nil || guest["status"] != "running" {
		t.Errorf("the new guest is %v", guest)
	}
	want := []string{"Ada | create container | pve container 120 (media) | requested", "Ada | create container | pve container 120 (media) | ok"}
	if log := f.auditLog(t); !slices.Equal(log, want) {
		t.Errorf("the audit log is\n%s", strings.Join(log, "\n"))
	}
}

func TestAConsolePasswordIsKeptOnlyUntilProxmoxHasIt(t *testing.T) {
	f := newFixture(t)
	const password = "correct-horse-battery"
	saved := func() (sealed []byte, row string) {
		t.Helper()
		if err := f.db.QueryRow("SELECT console_password, spec || setup FROM create_runs").Scan(&sealed, &row); err != nil {
			t.Fatal(err)
		}
		return sealed, row
	}
	for _, wrong := range []string{"short", strings.Repeat("x", 65), "two\nlines-of-password"} {
		spec := machine()
		spec.Password = wrong
		if _, err := f.service.Start(t.Context(), f.id, spec, nil, "Ada"); !errors.Is(err, proxmox.ErrPassword) {
			t.Errorf("password %q: got %v", wrong, err)
		}
	}
	box, on := container(), true
	box.GuestAgent = &on
	if _, err := f.service.Start(t.Context(), f.id, box, nil, "Ada"); !errors.Is(err, proxmox.ErrAgentKind) {
		t.Errorf("a container with a QEMU guest agent: got %v", err)
	}

	spec := machine()
	spec.Password = password
	started, err := f.service.Start(t.Context(), f.id, spec, nil, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if !started.ConsolePassword {
		t.Error("the run does not say that a password was set")
	}
	sealed, row := saved()
	if len(sealed) == 0 || strings.Contains(string(sealed), password) || strings.Contains(row, password) {
		t.Errorf("saved: %q, %s", sealed, row)
	}
	// The step fails once: the password is still there for the next try.
	f.expect(t, "running: clone=running configure=waiting resize=waiting start=waiting backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: clone=ok configure=waiting resize=waiting start=waiting backup=waiting")
	f.expect(t, "running: clone=ok configure=running resize=waiting start=waiting backup=waiting")
	f.fake.Finish("storage is busy")
	f.expect(t, "failed: clone=ok configure=failed resize=waiting start=waiting backup=waiting")
	run, _ := f.run(t)
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: clone=ok configure=running resize=waiting start=waiting backup=waiting")
	tasks := f.fake.Tasks()
	if got := tasks[len(tasks)-1].Parameters["cipassword"]; got != password {
		t.Errorf("the machine was configured with the password %q", got)
	}
	f.fake.Finish("OK")
	f.expect(t, "running: clone=ok configure=ok resize=waiting start=waiting backup=waiting")
	f.expect(t, "running: clone=ok configure=ok resize=running start=waiting backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: clone=ok configure=ok resize=ok start=waiting backup=waiting")
	if sealed, _ := saved(); len(sealed) == 0 {
		t.Error("the password was destroyed before the machine was started")
	}
	f.expect(t, "running: clone=ok configure=ok resize=ok start=running backup=waiting")
	if sealed, _ := saved(); sealed != nil {
		t.Errorf("the password is still saved: %q", sealed)
	}
	if log := strings.Join(f.auditLog(t), "\n"); strings.Contains(log, password) {
		t.Errorf("the audit log has the password:\n%s", log)
	}
}

func TestCreateVirtualMachine(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Start(t.Context(), f.id, machine(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"running: clone=running configure=waiting resize=waiting start=waiting backup=waiting",
		"running: clone=ok configure=waiting resize=waiting start=waiting backup=waiting",
		"running: clone=ok configure=running resize=waiting start=waiting backup=waiting",
		"running: clone=ok configure=ok resize=waiting start=waiting backup=waiting",
		"running: clone=ok configure=ok resize=running start=waiting backup=waiting",
		"running: clone=ok configure=ok resize=ok start=waiting backup=waiting",
		"running: clone=ok configure=ok resize=ok start=running backup=waiting",
		"running: clone=ok configure=ok resize=ok start=ok backup=waiting",
	} {
		f.expect(t, want)
		if strings.Contains(want, "=running") {
			f.fake.Finish("OK")
		}
	}
	f.expect(t, "running: clone=ok configure=ok resize=ok start=ok backup=ok")
	f.expect(t, "ok: clone=ok configure=ok resize=ok start=ok backup=ok")

	tasks := f.fake.Tasks()
	if len(tasks) != 4 {
		t.Fatalf("Proxmox was asked for %+v", tasks)
	}
	for name, want := range map[string]string{"newid": "121", "name": "docker-2", "full": "1", "storage": "local"} {
		if got := tasks[0].Parameters[name]; got != want {
			t.Errorf("clone was asked with %s=%q, want %q", name, got, want)
		}
	}
	if tasks[0].GuestID != 121 || tasks[0].Action != "clone" {
		t.Errorf("the first task is %+v", tasks[0])
	}
	for name, want := range map[string]string{"cores": "4", "memory": "4096", "net0": "virtio=BC:24:11:00:00:79,bridge=vmbr1", "ipconfig0": "ip=192.0.2.50/24,gw=192.0.2.1",
		"nameserver": "192.0.2.1", "ciuser": "ada", "onboot": "0",
		"sshkeys": "ssh-ed25519%20AAAAC3NzaC1lZDI1NTE5AAAAIHVJrDv5uXDnzSmrOoPzI1Fq6fb0Hk0u1cLXwYJm0b3e"} {
		if got := tasks[1].Parameters[name]; got != want {
			t.Errorf("configure was asked with %s=%q, want %q", name, got, want)
		}
	}
	if p := tasks[2].Parameters; p["disk"] != "scsi0" || p["size"] != "40G" {
		t.Errorf("resize was asked with %v", p)
	}
}

func TestAFailedStepKeepsWhatThereIs(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: create=running start=waiting backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: create=ok start=waiting backup=waiting")
	f.expect(t, "running: create=ok start=running backup=waiting")
	f.fake.Finish("startup for container '120' failed")
	run := f.expect(t, "failed: create=ok start=failed backup=waiting")
	if got := run.Steps[1].Detail; got != "Proxmox said: startup for container '120' failed. Proxmox doesn't say why. To see the reason, run this in the node's shell: pct start 120 --debug" {
		t.Errorf("the failed step says %q", got)
	}
	// Nothing is taken back by itself.
	f.expect(t, "failed: create=ok start=failed backup=waiting")
	if f.guest(120) == nil || len(f.fake.Tasks()) != 2 {
		t.Fatal("the new guest was touched after the failure")
	}

	// Trying again only repeats the step that failed.
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: create=ok start=running backup=waiting")
	f.fake.Finish("startup for container '120' failed")
	f.expect(t, "failed: create=ok start=failed backup=waiting")

	// Removing needs the name, and then deletes the guest of this run.
	if _, err := f.service.Remove(t.Context(), run.ID, "pihole", "Ada"); !errors.Is(err, provision.ErrConfirm) {
		t.Errorf("a wrong name: got %v", err)
	}
	if _, err := f.service.Remove(t.Context(), run.ID, "media", "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "removing: create=ok start=failed backup=waiting stop=skipped delete=waiting")
	f.expect(t, "removing: create=ok start=failed backup=waiting stop=skipped delete=running")
	f.fake.Finish("OK")
	f.expect(t, "removing: create=ok start=failed backup=waiting stop=skipped delete=ok")
	f.expect(t, "removed: create=ok start=failed backup=waiting stop=skipped delete=ok")
	if f.guest(120) != nil {
		t.Error("the guest is still there")
	}
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); !errors.Is(err, provision.ErrNotFailed) {
		t.Errorf("trying a removed run again: got %v", err)
	}
	log := f.auditLog(t)
	if last := log[len(log)-1]; last != "Ada | remove created guest | pve container 120 (media) | removed" {
		t.Errorf("the audit log ends with %q\n%s", last, strings.Join(log, "\n"))
	}
}

func TestRemoveStopsARunningGuestFirst(t *testing.T) {
	f := newFixture(t)
	spec := machine()
	if _, err := f.service.Start(t.Context(), f.id, spec, nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: clone=running configure=waiting resize=waiting start=waiting backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: clone=ok configure=waiting resize=waiting start=waiting backup=waiting")
	f.expect(t, "running: clone=ok configure=running resize=waiting start=waiting backup=waiting")
	f.fake.Finish("can't lock file")
	run := f.expect(t, "failed: clone=ok configure=failed resize=waiting start=waiting backup=waiting")
	// The person starts it by hand in Proxmox, and then removes it after all.
	f.guest(121)["status"] = "running"
	if _, err := f.service.Remove(t.Context(), run.ID, "docker-2", "Ada"); err != nil {
		t.Fatal(err)
	}
	const before = "removing: clone=ok configure=failed resize=waiting start=waiting backup=waiting"
	f.expect(t, before+" stop=running delete=waiting")
	f.fake.Finish("OK")
	f.expect(t, before+" stop=ok delete=waiting")
	f.expect(t, before+" stop=ok delete=running")
	f.fake.Finish("OK")
	f.expect(t, before+" stop=ok delete=ok")
	f.expect(t, "removed: clone=ok configure=failed resize=waiting start=waiting backup=waiting stop=ok delete=ok")
	if f.guest(121) != nil {
		t.Error("the guest is still there")
	}
}

// A run must never delete a guest that it did not create, even one that
// has the same ID.
func TestRemoveLeavesOtherGuestsAlone(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	// Someone else creates a guest with this ID before the run gets to it.
	f.fake.Resources = append(f.fake.Resources.([]map[string]any), map[string]any{"type": "lxc", "vmid": 120, "node": "pve1",
		"name": "media", "status": "stopped", "template": 0})
	f.fake.Configs[120] = map[string]any{"hostname": "media", "description": "Created by IBRAMENU (run someoneelse)"}
	run := f.expect(t, "failed: create=failed start=waiting backup=waiting")
	if got := run.Steps[0].Detail; got != string(proxmox.ErrIDTaken) {
		t.Errorf("the failed step says %q", got)
	}
	if _, err := f.service.Remove(t.Context(), run.ID, "media", "Ada"); err != nil {
		t.Fatal(err)
	}
	run = f.expect(t, "failed: create=failed start=waiting backup=waiting stop=failed delete=waiting")
	if got := run.Steps[3].Detail; got != string(proxmox.ErrNotOurs) {
		t.Errorf("the failed step says %q", got)
	}
	if f.guest(120) == nil || len(f.fake.Tasks()) != 0 {
		t.Errorf("the other guest was touched: %+v", f.fake.Tasks())
	}

	// With the other guest gone, there is nothing to remove.
	f.fake.Resources = slices.DeleteFunc(f.fake.Resources.([]map[string]any), func(r map[string]any) bool { return r["vmid"] == 120 })
	delete(f.fake.Configs, 120)
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "removing: create=failed start=waiting backup=waiting stop=skipped delete=waiting")
	f.expect(t, "removing: create=failed start=waiting backup=waiting stop=skipped delete=skipped")
	f.expect(t, "removed: create=failed start=waiting backup=waiting stop=skipped delete=skipped")
	if len(f.fake.Tasks()) != 0 {
		t.Errorf("Proxmox was asked for %+v", f.fake.Tasks())
	}
}

func TestAMissingRightIsNamed(t *testing.T) {
	f := newFixture(t)
	rights := proxmoxtest.Creator()
	delete(rights, "/sdn/zones")
	f.fake.CreateRights = rights
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	run := f.expect(t, "failed: create=failed start=waiting backup=waiting")
	want := "Proxmox won't let the create token do this. It said: Permission check failed (/sdn/zones/localnetwork/vmbr0, SDN.Use). " +
		"Give the token's role the privilege it names, on that path or one above it."
	if got := run.Steps[0].Detail; got != want {
		t.Errorf("the failed step says\n%q, want\n%q", got, want)
	}
	if f.guest(120) != nil {
		t.Error("a guest was made")
	}
	// With the right added, trying again goes through.
	f.fake.CreateRights = proxmoxtest.Creator()
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: create=running start=waiting backup=waiting")
}

// A restart between asking Proxmox and its answer leaves a step that
// nobody can follow. Trying it again looks first, and makes nothing twice.
func TestARestartInTheMiddleLosesNothing(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: create=running start=waiting backup=waiting")
	// A restart while Proxmox works: the task is simply followed again.
	again := provision.NewService(f.db, f.proxmox)
	if err := again.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.service = again
	f.expect(t, "running: create=running start=waiting backup=waiting")

	// A restart before the answer was saved.
	if _, err := f.db.Exec("UPDATE create_steps SET state = 'starting', upid = '' WHERE name = 'create'"); err != nil {
		t.Fatal(err)
	}
	if err := again.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	run, got := f.run(t)
	if got != "failed: create=unknown start=waiting backup=waiting" {
		t.Fatalf("after the restart the run is %s", got)
	}
	// Proxmox is still at it: not yet.
	if _, err := again.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	run = f.expect(t, "failed: create=failed start=waiting backup=waiting")
	if run.Steps[0].Detail != string(proxmox.ErrStillCreated) {
		t.Errorf("the step says %q", run.Steps[0].Detail)
	}
	f.fake.Finish("OK")
	if _, err := again.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	run = f.expect(t, "running: create=ok start=waiting backup=waiting")
	if run.Steps[0].Detail != "Proxmox had already created it." {
		t.Errorf("the step says %q", run.Steps[0].Detail)
	}
	if tasks := f.fake.Tasks(); len(tasks) != 1 {
		t.Errorf("Proxmox was asked to create %d times", len(tasks))
	}
}

func TestStartRefuses(t *testing.T) {
	f := newFixture(t)
	change := func(with func(*proxmox.Spec)) proxmox.Spec {
		spec := container()
		with(&spec)
		return spec
	}
	vm := func(with func(*proxmox.Spec)) proxmox.Spec {
		spec := machine()
		with(&spec)
		return spec
	}
	for name, test := range map[string]struct {
		spec proxmox.Spec
		want error
	}{
		"kind":              {change(func(s *proxmox.Spec) { s.Kind = "jail" }), proxmox.ErrKind},
		"node that is off":  {change(func(s *proxmox.Spec) { s.Node = "pve2" }), proxmox.ErrNode},
		"ID in use":         {change(func(s *proxmox.Spec) { s.ID = 100 }), proxmox.ErrIDTaken},
		"ID on a node off":  {change(func(s *proxmox.Spec) { s.ID = 202 }), proxmox.ErrIDTaken},
		"low ID":            {change(func(s *proxmox.Spec) { s.ID = 99 }), proxmox.ErrGuestID},
		"name":              {change(func(s *proxmox.Spec) { s.Name = "media,onboot=1" }), proxmox.ErrGuestName},
		"capital letters":   {change(func(s *proxmox.Spec) { s.Name = "Media" }), proxmox.ErrGuestName},
		"template":          {change(func(s *proxmox.Spec) { s.Template = "local:vztmpl/other.tar.zst" }), proxmox.ErrNoTemplate},
		"template path":     {change(func(s *proxmox.Spec) { s.Template = "local:backup/vzdump-lxc-201.tar.zst" }), proxmox.ErrNoTemplate},
		"storage":           {change(func(s *proxmox.Spec) { s.Storage = "backups" }), proxmox.ErrDiskStorage},
		"bridge":            {change(func(s *proxmox.Spec) { s.Bridge = "vmbr0,firewall=0" }), proxmox.ErrBridge},
		"too many cores":    {change(func(s *proxmox.Spec) { s.Cores = 9 }), proxmox.ErrCores},
		"too much memory":   {change(func(s *proxmox.Spec) { s.MemoryMB = 64 << 10 }), proxmox.ErrMemory},
		"small disk":        {change(func(s *proxmox.Spec) { s.DiskGB = 1 }), proxmox.ErrDisk},
		"address":           {change(func(s *proxmox.Spec) { s.Address = "192.0.2.50" }), proxmox.ErrAddressForm},
		"address with more": {change(func(s *proxmox.Spec) { s.Address = "192.0.2.50/24,gw=192.0.2.9" }), proxmox.ErrAddressForm},
		"no gateway":        {change(func(s *proxmox.Spec) { s.Address = "192.0.2.50/24" }), proxmox.ErrGateway},
		"gateway elsewhere": {change(func(s *proxmox.Spec) { s.Address, s.Gateway = "192.0.2.50/24", "198.51.100.1" }), proxmox.ErrGateway},
		"DNS":               {change(func(s *proxmox.Spec) { s.DNS = "dns.example" }), proxmox.ErrDNS},
		"key":               {change(func(s *proxmox.Spec) { s.SSHKey = "ssh-ed25519 AAAA" }), proxmox.ErrSSHKey},
		"two keys":          {change(func(s *proxmox.Spec) { s.SSHKey = key + "\n" + key }), proxmox.ErrSSHKey},
		"VM without key":    {vm(func(s *proxmox.Spec) { s.SSHKey = "" }), proxmox.ErrKeyNeeded},
		"VM as root":        {vm(func(s *proxmox.Spec) { s.Login = "root" }), proxmox.ErrLoginName},
		"VM template":       {vm(func(s *proxmox.Spec) { s.Template = "100" }), proxmox.ErrNoTemplate},
		"VM smaller disk":   {vm(func(s *proxmox.Spec) { s.DiskGB = 4 }), proxmox.ErrDiskSmaller},
	} {
		if _, err := f.service.Start(t.Context(), f.id, test.spec, nil, "Ada"); !errors.Is(err, test.want) {
			t.Errorf("%s: got %v, want %v", name, err, test.want)
		}
	}
	// A template without a Cloud-Init drive cannot be given a name or a key.
	delete(f.fake.Configs[9000], "ide2")
	if _, err := f.service.Start(t.Context(), f.id, machine(), nil, "Ada"); !errors.Is(err, proxmox.ErrNoCloudInit) {
		t.Errorf("no Cloud-Init drive: got %v", err)
	}
	if runs, _ := f.service.Runs(t.Context()); len(runs) != 0 {
		t.Errorf("%d runs were saved", len(runs))
	}

	// One run at a time for an ID, and none without a create token.
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); !errors.Is(err, provision.ErrBusy) {
		t.Errorf("a second run for the same ID: got %v", err)
	}
	if _, err := f.proxmox.RemoveCreateToken(t.Context(), f.id); err != nil {
		t.Fatal(err)
	}
	spec := container()
	spec.ID = 130
	if _, err := f.service.Start(t.Context(), f.id, spec, nil, "Ada"); !errors.Is(err, proxmox.ErrCreateOff) {
		t.Errorf("without a create token: got %v", err)
	}
}

func TestCreateToken(t *testing.T) {
	f := newFixture(t)
	set := func(tokenID, secret string, allowMore bool) error {
		_, err := f.proxmox.SetCreateToken(t.Context(), f.id, tokenID, secret, allowMore)
		return err
	}
	// A token that cannot create a guest is of no use here.
	if err := set(proxmoxtest.ActionTokenID, proxmoxtest.ActionSecret, true); !errors.Is(err, proxmox.ErrNoCreate) {
		t.Errorf("the action token: got %v, want ErrNoCreate", err)
	}
	rights := proxmoxtest.Creator()
	rights["/"] = map[string]int{"Sys.Modify": 1, "Sys.Audit": 1}
	f.fake.CreateRights = rights
	var more proxmox.MoreThanNeeded
	if err := set(proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); !errors.As(err, &more) || !slices.Equal(more.Rights, []string{"Sys.Modify"}) {
		t.Errorf("a token with more rights: got %v, want a warning about Sys.Modify", err)
	}
	if err := set(proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, true); err != nil {
		t.Errorf("a token with more rights, confirmed: %v", err)
	}
	connections, err := f.proxmox.List(t.Context())
	if err != nil || len(connections) != 1 || connections[0].CreateTokenID != proxmoxtest.CreateTokenID {
		t.Errorf("the connection is %+v, %v", connections, err)
	}
}

func TestCreateOptions(t *testing.T) {
	f := newFixture(t)
	options, err := f.proxmox.CreateOptions(t.Context(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	if options.NextID != 102 || len(options.Nodes) != 1 {
		t.Fatalf("the options are %+v", options)
	}
	node := options.Nodes[0]
	if node.Name != "pve1" || node.CPUs != 8 || node.MaxMemoryMB != 32<<10 || !slices.Equal(node.Bridges, []string{"vmbr0", "vmbr1"}) ||
		len(node.ContainerStorage) != 1 || node.ContainerStorage[0].Name != "local" || node.ContainerStorage[0].Free != 85<<30 ||
		len(node.VMStorage) != 1 || len(node.ContainerTemplates) != 2 || node.ContainerTemplates[0].Name != "debian-13-standard_13.1-2_amd64.tar.zst" {
		t.Errorf("the node is %+v", node)
	}
	if len(node.VMTemplates) != 1 {
		t.Fatalf("the templates are %+v", node.VMTemplates)
	}
	if template := node.VMTemplates[0]; template.ID != 9000 || template.Name != "debian-13-template" || !template.CloudInit ||
		template.DiskGB != 8 || template.Cores != 2 || template.MemoryMB != 2048 {
		t.Errorf("the template is %+v", template)
	}
}

// A run that IBRAMENU can't work on without crashing used to be tried for
// good, and every other run waited behind it.
func TestARunThatKeepsCrashingIsStoppedAndCanBeRetried(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.service.CrashNext(guard.Limit)
	for try := 1; try < guard.Limit; try++ {
		f.service.Advance(t.Context())
		if run, _ := f.run(t); run.State != "running" {
			t.Fatalf("after %d crashes the run is %s", try, run.State)
		}
	}
	f.service.Advance(t.Context())
	run, got := f.run(t)
	if run.State != "failed" || run.FinishedAt == 0 {
		t.Fatalf("after %d crashes: %s", guard.Limit, got)
	}
	var stopped []string
	for _, step := range run.Steps {
		if step.State == "failed" && step.Detail == guard.GaveUp {
			stopped = append(stopped, step.Name)
		}
	}
	if len(stopped) != 1 {
		t.Fatalf("the steps it stopped at are %v: %s", stopped, got)
	}
	// Nothing is taken back, and the step can be tried again.
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if run, got := f.run(t); run.State != "running" {
		t.Errorf("after the retry: %s", got)
	}
}

func TestAContainerCanHaveAConsolePassword(t *testing.T) {
	f := newFixture(t)
	const password = "correct-horse-battery"
	spec := container()
	spec.Password = password
	started, err := f.service.Start(t.Context(), f.id, spec, nil, "Ada")
	if err != nil || !started.ConsolePassword {
		t.Fatalf("got %+v, %v", started, err)
	}
	var sealed []byte
	var row string
	saved := func() {
		t.Helper()
		if err := f.db.QueryRow("SELECT console_password, spec || setup FROM create_runs").Scan(&sealed, &row); err != nil {
			t.Fatal(err)
		}
	}
	if saved(); len(sealed) == 0 || strings.Contains(string(sealed), password) || strings.Contains(row, password) {
		t.Errorf("saved: %q, %s", sealed, row)
	}
	f.expect(t, "running: create=running start=waiting backup=waiting")
	if got := f.fake.Tasks()[0].Parameters["password"]; got != password {
		t.Errorf("the container was created with the password %q", got)
	}
	f.fake.Finish("OK")
	f.expect(t, "running: create=ok start=waiting backup=waiting")
	f.expect(t, "running: create=ok start=running backup=waiting")
	if saved(); sealed != nil {
		t.Errorf("the password is still saved: %q", sealed)
	}
	if log := strings.Join(f.auditLog(t), "\n"); strings.Contains(log, password) {
		t.Errorf("the audit log has the password:\n%s", log)
	}
}

func TestTheGuestAgentSettingIsOnlySentWhenItChangesSomething(t *testing.T) {
	on, off := true, false
	for _, tt := range []struct {
		template any
		asked    *bool
		want     string
		sent     bool
	}{
		{nil, nil, "", false},                       // left alone
		{nil, &on, "1", true},                       // turned on
		{nil, &off, "", false},                      // already off
		{"1,fstrim_cloned_disks=1", &on, "", false}, // already on: its options stay
		{"enabled=1", &off, "0", true},              // turned off
	} {
		f := newFixture(t)
		if tt.template != nil {
			f.fake.Configs[9000]["agent"] = tt.template
		}
		spec := machine()
		spec.GuestAgent = tt.asked
		if _, err := f.service.Start(t.Context(), f.id, spec, nil, "Ada"); err != nil {
			t.Fatal(err)
		}
		f.service.Advance(t.Context())
		f.fake.Finish("OK")
		f.service.Advance(t.Context())
		f.service.Advance(t.Context())
		tasks := f.fake.Tasks()
		got, sent := tasks[len(tasks)-1].Parameters["agent"]
		if tasks[len(tasks)-1].Action != "config" || got != tt.want || sent != tt.sent {
			t.Errorf("template %v, asked %v: configure sent agent=%q (%v), want %q (%v)", tt.template, tt.asked, got, sent, tt.want, tt.sent)
		}
	}
}

func TestStopARunWhileProxmoxWorks(t *testing.T) {
	f := newFixture(t)
	started, err := f.service.Start(t.Context(), f.id, machine(), nil, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: clone=running configure=waiting resize=waiting start=waiting backup=waiting")
	run, err := f.service.Stop(t.Context(), started.ID, "Grace")
	if err != nil {
		t.Fatal(err)
	}
	if run.State != "failed" || run.Steps[0].State != "stopped" ||
		run.Steps[0].Detail != "Stopped by Grace. Proxmox was told to stop what it was doing for this step, and clears away what it had half made." {
		t.Errorf("the run is %s, its first step %+v", run.State, run.Steps[0])
	}
	// Proxmox ended the clone and took the half-made machine away.
	if tasks := f.fake.Tasks(); tasks[0].Exit != "interrupted by signal" || f.guest(121) != nil {
		t.Errorf("the task ended with %q and the guest is %v", tasks[0].Exit, f.guest(121))
	}
	// Nothing goes on by itself, and a second Stop has nothing to stop.
	f.expect(t, "failed: clone=stopped configure=waiting resize=waiting start=waiting backup=waiting")
	if _, err := f.service.Stop(t.Context(), started.ID, "Grace"); !errors.Is(err, provision.ErrNotUnderWay) {
		t.Errorf("a second stop: got %v", err)
	}
	if _, err := f.service.Keep(t.Context(), started.ID, "Grace"); !errors.Is(err, provision.ErrNothingMade) {
		t.Errorf("keeping a run that made nothing: got %v", err)
	}
	if log := f.auditLog(t); !slices.Contains(log, "Ada | create virtual machine | pve vm 121 (docker-2) | stopped at step clone: "+run.Steps[0].Detail) ||
		!slices.Contains(log, "Grace | stop a create run | pve vm 121 (docker-2) | ok: at step clone") {
		t.Errorf("the audit log is\n%s", strings.Join(log, "\n"))
	}
	// The person tries again, and the machine is made after all.
	if _, err := f.service.Retry(t.Context(), started.ID, "Grace"); err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: clone=running configure=waiting resize=waiting start=waiting backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: clone=ok configure=waiting resize=waiting start=waiting backup=waiting")
}

func TestStopARunBetweenSteps(t *testing.T) {
	f := newFixture(t)
	started, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: create=running start=waiting backup=waiting")
	f.fake.Finish("OK")
	f.expect(t, "running: create=ok start=waiting backup=waiting")
	run, err := f.service.Stop(t.Context(), started.ID, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if run.State != "failed" || run.Steps[1].State != "stopped" || run.Steps[1].Detail != "Stopped by Ada, before this step began." {
		t.Errorf("the run is %s, its second step %+v", run.State, run.Steps[1])
	}
	if len(f.fake.Tasks()) != 1 || f.guest(120) == nil {
		t.Error("stopping between two steps touched the guest")
	}
	// What was made can be kept as it is.
	if kept, err := f.service.Keep(t.Context(), started.ID, "Ada"); err != nil || kept.State != "kept" {
		t.Errorf("got %+v, %v", kept, err)
	}
}

func TestStopARunThatProxmoxCannotBeAskedAbout(t *testing.T) {
	f := newFixture(t)
	started, err := f.service.Start(t.Context(), f.id, container(), nil, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	f.expect(t, "running: create=running start=waiting backup=waiting")
	if _, err := f.proxmox.RemoveCreateToken(t.Context(), f.id); err != nil {
		t.Fatal(err)
	}
	// The run stays as it is: nobody stopped the task in Proxmox.
	if _, err := f.service.Stop(t.Context(), started.ID, "Ada"); !errors.Is(err, proxmox.ErrCreateOff) {
		t.Errorf("got %v", err)
	}
	if _, got := f.run(t); got != "running: create=running start=waiting backup=waiting" {
		t.Errorf("the run is %s", got)
	}
}
