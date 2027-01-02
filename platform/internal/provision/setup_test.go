package provision_test

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

// fakeShell stands in for the new server.
type fakeShell struct {
	mu sync.Mutex
	// calls are "user@address: first line of the script".
	calls   []string
	scripts []string
	// unreachable is how many times the server does not answer yet.
	unreachable int
	// fail makes scripts that contain this text end with an error.
	fail string
	key  string
}

func (f *fakeShell) Run(_ context.Context, target provision.Target, script string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unreachable > 0 {
		f.unreachable--
		return "", "", provision.ErrUnreachable
	}
	if target.HostKey != "" && target.HostKey != f.key {
		return "", f.key, provision.ErrHostKey
	}
	first, _, _ := strings.Cut(script, "\n")
	f.calls = append(f.calls, target.User+"@"+target.Address+": "+first)
	f.scripts = append(f.scripts, script)
	if f.fail != "" && strings.Contains(script, f.fail) {
		return "Reading package lists...\nE: Unable to locate package docker-ce\n", f.key, errors.New("exit status 100")
	}
	return "Docker Compose version v2.40.0\n", f.key, nil
}

// fakeHosts hands out codes like the list of Linux servers does.
type fakeHosts struct {
	architectures []string
	apps          *fakeApps
}

// fakeApps stands in for the new server's agent installing apps.
type fakeApps struct {
	mu     sync.Mutex
	online bool
	asked  []string
	set    hosts.AppSet
}

func (f fakeHosts) HostByCode(context.Context, string) (int64, error) { return 7, nil }
func (f fakeHosts) Online(context.Context, int64) (bool, error) {
	f.apps.mu.Lock()
	defer f.apps.mu.Unlock()
	return f.apps.online, nil
}
func (f fakeHosts) StartAppSet(_ context.Context, id int64, user string, apps []hosts.SetApp) (hosts.AppSet, error) {
	f.apps.mu.Lock()
	defer f.apps.mu.Unlock()
	f.apps.set = hosts.AppSet{ID: 3, HostID: id, User: user, State: "running"}
	for _, app := range apps {
		f.apps.asked = append(f.apps.asked, app.ID)
		f.apps.set.Items = append(f.apps.set.Items, hosts.AppSetItem{App: app.ID, Name: app.ID, State: "waiting"})
	}
	return f.apps.set, nil
}
func (f fakeHosts) AppSetByID(context.Context, int64) (hosts.AppSet, error) {
	f.apps.mu.Lock()
	defer f.apps.mu.Unlock()
	return f.apps.set, nil
}

func (f fakeHosts) NewCode(context.Context, string) (string, time.Time, error) {
	return "ABCDEFGHIJKLMNOPQRSTUVWXYZ", time.Now().Add(15 * time.Minute), nil
}
func (f fakeHosts) Port(port string) hosts.AgentPort {
	return hosts.AgentPort{Port: port, Pin: "sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", Architectures: f.architectures}
}

// withSetup lets the runs of a fixture set up their servers through shell.
func (f fixture) withSetup(t *testing.T) *fakeShell {
	t.Helper()
	box, err := secrets.Load(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	shell := &fakeShell{key: "SHA256:first"}
	f.service.EnableSetup(box, fakeHosts{[]string{"amd64"}, &fakeApps{}}, "8443")
	f.service.SetShell(shell, 0)
	return shell
}

// withApps is withSetup, and gives the stand-in for the server's apps too.
func (f fixture) withApps(t *testing.T) *fakeApps {
	t.Helper()
	f.withSetup(t)
	apps := &fakeApps{}
	box, err := secrets.Load(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	f.service.EnableSetup(box, fakeHosts{[]string{"amd64"}, apps}, "8443")
	return apps
}

func TestSetUpAVirtualMachineWithApps(t *testing.T) {
	f := newFixture(t)
	apps := f.withApps(t)
	setup := manage(true)
	setup.Apps = []string{"sonarr", "radarr", "jellyfin"}
	if _, err := f.service.Start(t.Context(), f.id, machine(), setup, "Ada"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		f.service.Advance(t.Context())
		f.fake.Finish("OK")
		f.service.Advance(t.Context())
	}
	const made = "clone=ok configure=ok resize=ok start=ok address=ok agent=ok docker=ok key=ok"
	for range 4 {
		f.service.Advance(t.Context())
		f.service.Settle()
	}
	// The agent of the new server has not connected yet.
	run := f.settle(t, "running: "+made+" apps=waiting backup=waiting")
	if run.HostID != 7 || run.Steps[8].Detail != "Waiting for the new server's agent to connect." {
		t.Errorf("the run is on server %d and says %q", run.HostID, run.Steps[8].Detail)
	}
	apps.mu.Lock()
	apps.online = true
	apps.mu.Unlock()
	run = f.settle(t, "running: "+made+" apps=waiting backup=waiting")
	if run.Steps[8].Detail != "Installing apps: 0 of 3 done." || strings.Join(apps.asked, " ") != "sonarr radarr jellyfin" {
		t.Errorf("the step says %q after asking for %v", run.Steps[8].Detail, apps.asked)
	}
	apps.mu.Lock()
	apps.set.Items[0].State = "ok"
	apps.mu.Unlock()
	run = f.settle(t, "running: "+made+" apps=waiting backup=waiting")
	if run.Steps[8].Detail != "Installing apps: 1 of 3 done." || run.AppSet == nil || len(run.AppSet.Items) != 3 {
		t.Errorf("the step says %q, with the set %+v", run.Steps[8].Detail, run.AppSet)
	}
	// One app fails: the others stay, and the run still ends well.
	apps.mu.Lock()
	apps.set.State, apps.set.Detail = "partly", "Installed 2 of 3 apps. Not installed: jellyfin. Each one below says why."
	apps.mu.Unlock()
	run = f.settle(t, "running: "+made+" apps=attention backup=waiting")
	if want := "Installed 2 of 3 apps. Not installed: jellyfin. Each one below says why. The server itself is ready: once you've sorted that out, install the missing apps from the Apps page."; run.Steps[8].Detail != want {
		t.Errorf("the step says %q", run.Steps[8].Detail)
	}
	f.settle(t, "running: "+made+" apps=attention backup=ok")
	f.settle(t, "ok: "+made+" apps=attention backup=ok")
}

func TestSetupRefusesApps(t *testing.T) {
	f := newFixture(t)
	f.withApps(t)
	for _, tt := range []struct {
		docker bool
		apps   []string
		want   string
	}{
		{false, []string{"sonarr"}, string(provision.ErrAppsDocker)},
		{true, []string{"sonarr", "nothing"}, "That app isn't in the catalogue."},
		{true, []string{"sonarr", "sonarr"}, "Choose between 1 and 20 apps, each only once."},
		{true, []string{"sonarr", "unpackerr"}, "Unpackerr needs settings that only you can enter, so it can't be installed together with others. Install it on its own."},
		{true, []string{"portainer"}, "Portainer needs extra access, which a new server doesn't allow yet. Leave it out here, and install it from the Apps page once the server is ready."},
	} {
		setup := manage(tt.docker)
		setup.Apps = tt.apps
		_, err := f.service.Start(t.Context(), f.id, machine(), setup, "Ada")
		if err == nil || err.Error() != tt.want || !provision.ForPerson(err) {
			t.Errorf("apps %v, Docker %v: got %v, want %q", tt.apps, tt.docker, err, tt.want)
		}
	}
}

func manage(docker bool) *provision.Setup {
	return &provision.Setup{Level: "manage", Docker: docker, Server: "https://192.0.2.20:8443"}
}

// settle takes one step, waits for work on the server, and compares.
func (f fixture) settle(t *testing.T, want string) provision.Run {
	t.Helper()
	f.service.Advance(t.Context())
	f.service.Settle()
	run, got := f.run(t)
	if got != want {
		t.Fatalf("the run is\n  %s\nwant\n  %s\nsteps: %+v", got, want, run.Steps)
	}
	return run
}

func TestSetUpAVirtualMachineWithDocker(t *testing.T) {
	f := newFixture(t)
	shell := f.withSetup(t)
	shell.unreachable = 2 // still starting
	// The template's network card has the firewall on and a VLAN tag, and
	// the person asks for the QEMU guest agent.
	f.fake.Configs[9000]["net0"] = "virtio,bridge=vmbr0,firewall=1,tag=20"
	spec, on := machine(), true
	spec.GuestAgent = &on
	if _, err := f.service.Start(t.Context(), f.id, spec, manage(true), "Ada"); err != nil {
		t.Fatal(err)
	}
	const made = "clone=ok configure=ok resize=ok start=ok"
	for range 4 {
		f.service.Advance(t.Context())
		f.fake.Finish("OK")
		f.service.Advance(t.Context())
	}
	startedWith, _ := f.fake.Configs[121]["net0"].(string)
	run, got := f.run(t)
	if got != "running: "+made+" address=waiting agent=waiting docker=waiting key=waiting backup=waiting" {
		t.Fatalf("after the guest was made the run is %s", got)
	}
	run = f.settle(t, "running: "+made+" address=ok agent=waiting docker=waiting key=waiting backup=waiting")
	if run.HostAddress != "192.0.2.50" || run.Steps[4].Detail != "It is at 192.0.2.50." {
		t.Errorf("the address is %q, %q", run.HostAddress, run.Steps[4].Detail)
	}
	run = f.settle(t, "running: "+made+" address=ok agent=ok docker=waiting key=waiting backup=waiting")
	if want := `The agent is installed, with access set to "manage". The server's key is SHA256:first. The QEMU guest agent is installed too.`; run.Steps[5].Detail != want {
		t.Errorf("the agent step says %q", run.Steps[5].Detail)
	}
	run = f.settle(t, "running: "+made+" address=ok agent=ok docker=ok key=waiting backup=waiting")
	if run.Steps[6].Detail != "Docker Compose version v2.40.0" {
		t.Errorf("the Docker step says %q", run.Steps[6].Detail)
	}
	f.settle(t, "running: "+made+" address=ok agent=ok docker=ok key=ok backup=waiting")
	f.settle(t, "running: "+made+" address=ok agent=ok docker=ok key=ok backup=ok")
	f.settle(t, "ok: "+made+" address=ok agent=ok docker=ok key=ok backup=ok")

	// The machine was given the person's key and a temporary one, and is
	// left with the person's key alone.
	tasks := f.fake.Tasks()
	first, last := tasks[1].Parameters["sshkeys"], tasks[len(tasks)-1].Parameters["sshkeys"]
	name := regexp.MustCompile(`ibramenu-setup-[a-z0-9]+$`).FindString(first)
	if !strings.Contains(first, "%0Assh-ed25519%20") || name == "" {
		t.Errorf("the machine was configured with the keys %q", first)
	}
	// Nothing but the keys is sent to the running machine, and its network
	// card keeps the hardware address it started with.
	if len(tasks[len(tasks)-1].Parameters) != 1 {
		t.Errorf("the running machine was sent %v", tasks[len(tasks)-1].Parameters)
	}
	if card, _ := f.fake.Configs[121]["net0"].(string); card != startedWith || card != "virtio=BC:24:11:00:00:79,bridge=vmbr1,firewall=1,tag=20" {
		t.Errorf("the network card was %q when the machine started and is %q now", startedWith, card)
	}
	if tasks[len(tasks)-1].Action != "config" || strings.Contains(last, "ibramenu-setup") || !strings.HasPrefix(last, "ssh-ed25519%20AAAAC3NzaC1lZDI1NTE5AAAAIHVJ") {
		t.Errorf("at the end the machine has the keys %q", last)
	}
	want := []string{
		"ada@192.0.2.50: SERVER='https://192.0.2.20:8443' PIN='sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=' CODE='ABCDEFGHIJKLMNOPQRSTUVWXYZ' LEVEL='manage' QGA='1'",
		"ada@192.0.2.50: set -eu",
		"ada@192.0.2.50: KEYNAME='" + name + "' FILE='/home/ada/.ssh/authorized_keys'",
	}
	if strings.Join(shell.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("the server was asked:\n%s", strings.Join(shell.calls, "\n"))
	}
	if f.fake.Configs[121]["agent"] != "1" || !strings.Contains(shell.scripts[0], "apt-get install -y -qq qemu-guest-agent") {
		t.Errorf("the QEMU guest agent is set to %v in Proxmox", f.fake.Configs[121]["agent"])
	}
	if !strings.Contains(shell.scripts[1], "docker-compose-plugin") {
		t.Errorf("the second script does not install Docker:\n%s", shell.scripts[1])
	}
	// The private half of the temporary key is gone, and was never readable.
	var key []byte
	var setup string
	if err := f.db.QueryRow("SELECT setup_key, setup FROM create_runs").Scan(&key, &setup); err != nil || key != nil || strings.Contains(setup, "PRIVATE") {
		t.Errorf("the saved key is %q, the setup %s, %v", key, setup, err)
	}
	log := strings.Join(f.auditLog(t), "\n")
	if !strings.Contains(log, "Ada | install the agent on a new guest | pve vm 121 (docker-2) | ok") || strings.Contains(log, "ABCDEFGHIJ") {
		t.Errorf("the audit log is\n%s", log)
	}
}

func TestSetUpAContainerPausesForDocker(t *testing.T) {
	f := newFixture(t)
	shell := f.withSetup(t)
	if _, err := f.service.Start(t.Context(), f.id, container(), manage(true), "Ada"); err != nil {
		t.Fatal(err)
	}
	const rest = " start=waiting address=waiting agent=waiting docker=waiting key=waiting backup=waiting"
	f.settle(t, "running: create=running keyctl=waiting"+rest)
	f.fake.Finish("OK")
	f.settle(t, "running: create=ok keyctl=waiting"+rest)
	// Only root on the node can turn the setting on, so the run waits.
	run := f.settle(t, "paused: create=ok keyctl=asking"+rest)
	if run.Steps[1].Detail != "pct set 120 --features nesting=1,keyctl=1" {
		t.Errorf("the step asks for %q", run.Steps[1].Detail)
	}
	f.settle(t, "paused: create=ok keyctl=asking"+rest)
	// Going on before it is done asks again.
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.settle(t, "paused: create=ok keyctl=asking"+rest)
	f.fake.Configs[120]["features"] = "nesting=1,keyctl=1"
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.settle(t, "running: create=ok keyctl=ok"+rest)
	f.settle(t, "running: create=ok keyctl=ok start=running address=waiting agent=waiting docker=waiting key=waiting backup=waiting")
	f.fake.Finish("OK")
	const made = "create=ok keyctl=ok start=ok"
	f.settle(t, "running: "+made+" address=waiting agent=waiting docker=waiting key=waiting backup=waiting")
	// The network has not given it an address yet.
	run = f.settle(t, "running: "+made+" address=waiting agent=waiting docker=waiting key=waiting backup=waiting")
	if run.Steps[3].Detail != "Waiting for the container to get an address from DHCP." {
		t.Errorf("the address step says %q", run.Steps[3].Detail)
	}
	f.fake.Addresses = map[int]string{120: "192.0.2.77"}
	f.settle(t, "running: "+made+" address=ok agent=waiting docker=waiting key=waiting backup=waiting")
	f.settle(t, "running: "+made+" address=ok agent=ok docker=waiting key=waiting backup=waiting")

	// Docker cannot be installed: the run stops, and trying again goes on from there.
	shell.fail = "docker-ce"
	run = f.settle(t, "failed: "+made+" address=ok agent=ok docker=failed key=waiting backup=waiting")
	if want := "The step failed on the server. Last output: Reading package lists... E: Unable to locate package docker-ce"; run.Steps[5].Detail != want {
		t.Errorf("the Docker step says %q", run.Steps[5].Detail)
	}
	if shell.calls[0] != "root@192.0.2.77: SERVER='https://192.0.2.20:8443' PIN='sha256//AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=' CODE='ABCDEFGHIJKLMNOPQRSTUVWXYZ' LEVEL='manage' QGA='0'" {
		t.Errorf("the server was asked: %q", shell.calls[0])
	}

	// Keeping the guest as it is destroys the temporary key.
	run, err := f.service.Keep(t.Context(), run.ID, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, got := f.run(t); got != "kept: "+made+" address=ok agent=ok docker=skipped key=skipped backup=skipped" {
		t.Errorf("the kept run is %s", got)
	}
	if !strings.Contains(run.Steps[6].Detail, "You can delete the line that ends in ibramenu-setup-") {
		t.Errorf("the key step says %q", run.Steps[6].Detail)
	}
	var key []byte
	if err := f.db.QueryRow("SELECT setup_key FROM create_runs").Scan(&key); err != nil || key != nil {
		t.Errorf("the saved key is %q, %v", key, err)
	}
	if f.guest(120) == nil {
		t.Error("the guest is gone")
	}
	if _, err := f.service.Keep(t.Context(), run.ID, "Ada"); !errors.Is(err, provision.ErrNotFailed) {
		t.Errorf("keeping twice: got %v", err)
	}
}

func TestSetUpStopsForAServerThatDoesNotAnswerOrChanged(t *testing.T) {
	f := newFixture(t)
	shell := f.withSetup(t)
	spec := container()
	spec.Address, spec.Gateway = "192.0.2.60/24", "192.0.2.1"
	if _, err := f.service.Start(t.Context(), f.id, spec, &provision.Setup{Level: "read-only", Server: "https://ibramenu.lan:8443"}, "Ada"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f.service.Advance(t.Context())
		f.fake.Finish("OK")
		f.service.Advance(t.Context())
	}
	const made = "create=ok start=ok"
	f.settle(t, "running: "+made+" address=ok agent=waiting key=waiting backup=waiting")
	shell.unreachable = 1 << 20
	run := f.settle(t, "failed: "+made+" address=ok agent=failed key=waiting backup=waiting")
	if !strings.HasPrefix(run.Steps[3].Detail, "IBRAMENU couldn't sign in to the new server at 192.0.2.60 on port 22.") {
		t.Errorf("the agent step says %q", run.Steps[3].Detail)
	}
	shell.unreachable = 0
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.settle(t, "running: "+made+" address=ok agent=ok key=waiting backup=waiting")
	if !strings.HasSuffix(shell.calls[0], "LEVEL='read-only' QGA='0'") {
		t.Errorf("the server was asked: %q", shell.calls[0])
	}
	// Another machine answers at that address now.
	shell.key = "SHA256:second"
	run = f.settle(t, "failed: "+made+" address=ok agent=ok key=failed backup=waiting")
	if !strings.HasPrefix(run.Steps[4].Detail, "The last sign-in to the server didn't work, so the temporary key's line is still in authorized_keys. Its private half has been destroyed") ||
		!strings.Contains(run.Steps[4].Detail, "is showing a different key than a moment ago") {
		t.Errorf("the key step says %q", run.Steps[4].Detail)
	}
	if len(shell.calls) != 1 {
		t.Errorf("the other machine was given a script: %q", shell.calls)
	}

	// A restart while a server is being set up leaves a step nobody follows.
	if _, err := f.db.Exec("UPDATE create_steps SET state = 'running', upid = '' WHERE name = 'backup'"); err != nil {
		t.Fatal(err)
	}
	again := provision.NewService(f.db, f.proxmox)
	if err := again.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, got := f.run(t); got != "failed: "+made+" address=ok agent=ok key=failed backup=unknown" {
		t.Errorf("after a restart the run is %s", got)
	}
}

func TestSetupRefuses(t *testing.T) {
	f := newFixture(t)
	if _, err := f.service.Start(t.Context(), f.id, container(), manage(false), "Ada"); !errors.Is(err, provision.ErrSetupOff) {
		t.Errorf("with the agent port off: got %v", err)
	}
	f.withSetup(t)
	// A container from another system than Debian or Ubuntu can be created, but not set up.
	f.fake.Templates = append(f.fake.Templates, "alpine-3.23-default_20260116_amd64.tar.xz")
	alpine := container()
	alpine.Template = "local:vztmpl/alpine-3.23-default_20260116_amd64.tar.xz"
	alpine.ID = 130
	if _, err := f.service.Start(t.Context(), f.id, alpine, nil, "Ada"); err != nil {
		t.Errorf("an Alpine container without setup: %v", err)
	}
	alpine.ID = 131
	for name, test := range map[string]struct {
		spec  proxmox.Spec
		setup provision.Setup
		want  error
	}{
		"level":          {container(), provision.Setup{Level: "root", Server: "https://192.0.2.20:8443"}, provision.ErrLevel},
		"Docker to look": {container(), provision.Setup{Level: "read-only", Docker: true, Server: "https://192.0.2.20:8443"}, provision.ErrDockerLevel},
		"no server":      {container(), provision.Setup{Level: "manage"}, provision.ErrServer},
		"server words":   {container(), provision.Setup{Level: "manage", Server: "https://192.0.2.20:8443'; reboot; '"}, provision.ErrServer},
		"no port":        {container(), provision.Setup{Level: "manage", Server: "https://192.0.2.20"}, provision.ErrServer},
		"Alpine":         {alpine, provision.Setup{Level: "manage", Server: "https://192.0.2.20:8443"}, provision.ErrSetupSystem},
	} {
		if _, err := f.service.Start(t.Context(), f.id, test.spec, &test.setup, "Ada"); !errors.Is(err, test.want) {
			t.Errorf("%s: got %v, want %v", name, err, test.want)
		}
	}
	f.service.EnableSetup(nil, fakeHosts{}, "8443")
	if _, err := f.service.Start(t.Context(), f.id, container(), manage(false), "Ada"); !errors.Is(err, provision.ErrSetupOff) {
		t.Errorf("without a key file: got %v", err)
	}
	// Without setup, nothing of this is needed.
	if _, err := f.service.Start(t.Context(), f.id, container(), &provision.Setup{}, "Ada"); err != nil {
		t.Errorf("no setup: %v", err)
	}
}

func TestSetUpAVirtualMachineWithDHCPAsksForItsAddress(t *testing.T) {
	f := newFixture(t)
	shell := f.withSetup(t)
	spec := machine()
	spec.Address, spec.Gateway = "dhcp", ""
	if _, err := f.service.Start(t.Context(), f.id, spec, manage(false), "Ada"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		f.service.Advance(t.Context())
		f.fake.Finish("OK")
		f.service.Advance(t.Context())
	}
	const made = "clone=ok configure=ok resize=ok start=ok"
	// The template has no guest agent, so only the person knows the address.
	run := f.settle(t, "paused: "+made+" address=asking agent=waiting key=waiting backup=waiting")
	if !run.AsksAddress || !strings.HasPrefix(run.Steps[4].Detail, "The machine gets its address from DHCP") {
		t.Errorf("the run asks %v, %q", run.AsksAddress, run.Steps[4].Detail)
	}
	// Going on without an address asks again.
	if _, err := f.service.Retry(t.Context(), run.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.settle(t, "paused: "+made+" address=asking agent=waiting key=waiting backup=waiting")
	for _, wrong := range []string{"", "media", "127.0.0.1", "192.0.2.300", "fe80::1", "192.0.2.9; reboot", "0.0.0.0"} {
		if _, err := f.service.SetAddress(t.Context(), run.ID, wrong, "Ada"); !errors.Is(err, provision.ErrAddress) {
			t.Errorf("address %q: got %v", wrong, err)
		}
	}
	if _, err := f.service.SetAddress(t.Context(), run.ID, " 192.0.2.88 ", "Ada"); err != nil {
		t.Fatal(err)
	}
	run = f.settle(t, "running: "+made+" address=ok agent=waiting key=waiting backup=waiting")
	if run.HostAddress != "192.0.2.88" {
		t.Errorf("the address is %q", run.HostAddress)
	}
	// It was the wrong one: nothing answers there. The person corrects it.
	shell.unreachable = 1 << 20
	run = f.settle(t, "failed: "+made+" address=ok agent=failed key=waiting backup=waiting")
	shell.unreachable = 0
	if _, err := f.service.SetAddress(t.Context(), run.ID, "192.0.2.89", "Ada"); err != nil {
		t.Fatal(err)
	}
	f.settle(t, "running: "+made+" address=ok agent=ok key=waiting backup=waiting")
	if shell.calls[0][:15] != "ada@192.0.2.89:" {
		t.Errorf("the server was asked: %q", shell.calls[0])
	}
	// Once IBRAMENU has been on the server, the address stays.
	if _, err := f.service.SetAddress(t.Context(), run.ID, "192.0.2.90", "Ada"); !errors.Is(err, provision.ErrNoQuestion) {
		t.Errorf("a late change: got %v", err)
	}
}

func TestSetUpAVirtualMachineWithDHCPAndAGuestAgent(t *testing.T) {
	f := newFixture(t)
	f.withSetup(t)
	spec := machine()
	spec.Address, spec.Gateway = "dhcp", ""
	if _, err := f.service.Start(t.Context(), f.id, spec, manage(false), "Ada"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		f.service.Advance(t.Context())
		f.fake.Finish("OK")
		f.service.Advance(t.Context())
	}
	const made = "clone=ok configure=ok resize=ok start=ok"
	f.fake.Configs[121]["agent"] = "1"
	// The agent in the machine has not started yet.
	run := f.settle(t, "running: "+made+" address=waiting agent=waiting key=waiting backup=waiting")
	if run.Steps[4].Detail != "Waiting for the machine to report its address through the QEMU guest agent." {
		t.Errorf("the address step says %q", run.Steps[4].Detail)
	}
	f.fake.Addresses = map[int]string{121: "192.0.2.91"}
	run = f.settle(t, "running: "+made+" address=ok agent=waiting key=waiting backup=waiting")
	if run.HostAddress != "192.0.2.91" {
		t.Errorf("the address is %q", run.HostAddress)
	}
}

// The real shell, against an SSH server in this test.
func TestShellOverSSH(t *testing.T) {
	_, hostPrivate, _ := ed25519Key(t)
	client, clientSigner, _ := ed25519Key(t)
	config := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if string(key.Marshal()) != string(client.Marshal()) {
			return nil, errors.New("unknown key")
		}
		return nil, nil
	}}
	config.AddHostKey(hostPrivate)
	listener, err := net.Listen("tcp", "127.0.0.1:22")
	if err != nil {
		t.Skipf("port 22 is not free here: %v", err)
	}
	defer listener.Close()
	got := make(chan string, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveSSH(conn, config, got)
		}
	}()

	shell := provision.RealShell()
	target := provision.Target{Address: "127.0.0.1", User: "ada", Signer: clientSigner}
	output, seen, err := shell.Run(t.Context(), target, "echo hello\n")
	if err != nil || output != "it worked\n" || seen != ssh.FingerprintSHA256(hostPrivate.PublicKey()) {
		t.Fatalf("got %q, %q, %v", output, seen, err)
	}
	if command := <-got; command != "sudo -n sh -s|echo hello\n" {
		t.Errorf("the server was asked %q", command)
	}
	target.User = "root"
	if _, _, err := shell.Run(t.Context(), target, "exit 3\n"); err == nil {
		t.Error("a script that fails gave no error")
	}
	if command := <-got; command != "sh -s|exit 3\n" {
		t.Errorf("the server was asked %q", command)
	}
	// A server with another key than before is refused before anything is sent.
	target.HostKey = "SHA256:other"
	if _, _, err := shell.Run(t.Context(), target, "echo secret\n"); !errors.Is(err, provision.ErrHostKey) {
		t.Errorf("another host key: got %v", err)
	}
	// A key that the server does not know.
	_, stranger, _ := ed25519Key(t)
	target.HostKey, target.Signer = "", stranger
	if _, _, err := shell.Run(t.Context(), target, "echo secret\n"); !errors.Is(err, provision.ErrUnreachable) {
		t.Errorf("an unknown key: got %v", err)
	}
	select {
	case command := <-got:
		t.Errorf("the server was asked %q", command)
	default:
	}
}

func ed25519Key(t *testing.T) (ssh.PublicKey, ssh.Signer, error) {
	t.Helper()
	signer, err := provision.NewTestSigner()
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey(), signer, nil
}

// serveSSH answers one connection: it notes the command and what it was
// given, and ends it well unless the script says "exit".
func serveSSH(conn net.Conn, config *ssh.ServerConfig, got chan<- string) {
	provision.ServeTestSSH(conn, config, got)
}

// slowShell is a server on which a script runs until it is told to end.
type slowShell struct {
	began chan struct{}
	once  sync.Once
}

func (s *slowShell) Run(ctx context.Context, _ provision.Target, _ string) (string, string, error) {
	s.once.Do(func() { close(s.began) })
	<-ctx.Done()
	return "", "SHA256:first", errors.New("signal: killed")
}

func TestStopARunWhileItWorksOnTheNewServer(t *testing.T) {
	f := newFixture(t)
	f.withSetup(t)
	shell := &slowShell{began: make(chan struct{})}
	f.service.SetShell(shell, 0)
	started, err := f.service.Start(t.Context(), f.id, machine(), manage(false), "Ada")
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		f.service.Advance(t.Context())
		f.fake.Finish("OK")
		f.service.Advance(t.Context())
	}
	const made = "clone=ok configure=ok resize=ok start=ok address=ok"
	f.expect(t, "running: "+made+" agent=waiting key=waiting backup=waiting")
	f.expect(t, "running: "+made+" agent=running key=waiting backup=waiting")
	<-shell.began
	run, err := f.service.Stop(t.Context(), started.ID, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	f.service.Settle() // the sign-in has ended, and did not write over the stop
	run, got := f.run(t)
	if got != "failed: "+made+" agent=stopped key=waiting backup=waiting" ||
		run.Steps[5].Detail != "Stopped by Ada, in the middle of this step on the new server. What it had begun there may be half done." {
		t.Errorf("the run is %s, and the step says %q", got, run.Steps[5].Detail)
	}
	// Trying again signs in anew.
	good := &fakeShell{key: "SHA256:first"}
	f.service.SetShell(good, 0)
	if _, err := f.service.Retry(t.Context(), started.ID, "Ada"); err != nil {
		t.Fatal(err)
	}
	f.settle(t, "running: "+made+" agent=ok key=waiting backup=waiting")
}
