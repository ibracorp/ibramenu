package apps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ibracorp/ibramenu/platform/catalogue"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

const demoApp = `recipe: 1
id: demo
name: Demo
summary: An app for the tests.
category: other
website: https://example.org
maintainers: [Sycotix]
architectures: [amd64, arm64]
inputs:
  WEB_PORT:
    type: port
    label: Web interface port
    default: 8080
  MEDIA_PATH:
    type: path
    label: Media folder
    default: /mnt/media
secrets:
  DB_PASSWORD:
    label: Database password
    length: 32
    characters: hex
storage:
  CONFIG_DIR:
    label: Settings
    folder: ./config
    backup: true
files:
  - storage: CONFIG_DIR
    path: settings.yml
    content: |
      first: true
web: { port: WEB_PORT, path: / }
health: { port: WEB_PORT, path: /ping, start_seconds: 30 }
first_run: { start: open }
upgrade: { backup_first: true }
legacy:
  folder: /opt/appdata/Demo
  storage:
    CONFIG_DIR: .
  values:
    WEB_PORT: { env: PORTE }
    DB_PASSWORD: { compose_env: DB_PASS }
`

const demoCompose = `name: demo

services:
  demo:
    image: example/demo:1.0
    container_name: demo
    environment:
      DB_PASSWORD: ${DB_PASSWORD}
      TZ: ${TZ}
    volumes:
      - "${CONFIG_DIR}:/config"
      - "${MEDIA_PATH}:/media"
    ports:
      - "${BIND_ADDRESS}:${WEB_PORT}:80"
    networks:
      - shared
    restart: unless-stopped

networks:
  shared:
    name: "${SHARED_NETWORK}"
    external: true
`

const socketApp = `recipe: 1
id: socket
name: Socket
summary: An app that controls Docker.
category: other
website: https://example.org
maintainers: [Sycotix]
architectures: [amd64]
inputs:
  WEB_PORT:
    type: port
    label: Web interface port
    default: 9000
storage:
  DATA_DIR:
    label: Data
    folder: ./data
    backup: true
web: { port: WEB_PORT, path: / }
health: { port: WEB_PORT, path: /, start_seconds: 30 }
access:
  - type: docker-socket
    reason: It manages the containers of this server.
first_run: { start: open }
upgrade: { backup_first: false }
`

const socketCompose = `name: socket

services:
  socket:
    image: example/socket:2.1
    container_name: socket
    volumes:
      - "${DATA_DIR}:/data"
      - /var/run/docker.sock:/var/run/docker.sock
    ports:
      - "${BIND_ADDRESS}:${WEB_PORT}:9000"
    restart: unless-stopped
`

// rival cannot be on a host together with demo, and has a settings file
// that holds one of its settings.
const rivalApp = `recipe: 1
id: rival
name: Rival
summary: An app that wants the place of demo.
category: other
website: https://example.org
maintainers: [Sycotix]
architectures: [amd64]
conflicts: [demo]
inputs:
  WEB_PORT:
    type: port
    label: Web interface port
    default: 9100
  API_KEY:
    type: password
    label: A key from elsewhere
storage:
  DATA_DIR:
    label: Data
    folder: ./data
    backup: true
files:
  - storage: DATA_DIR
    path: rival.ini
    content: |
      port = ${WEB_PORT}
      key = ${API_KEY}
      price = $${WEB_PORT}
web: { port: WEB_PORT, path: / }
health: { port: WEB_PORT, path: /, start_seconds: 30 }
first_run: { start: open }
upgrade: { backup_first: false }
`

const rivalCompose = `name: rival

services:
  rival:
    image: example/rival:1.0
    container_name: rival
    volumes:
      - "${DATA_DIR}:/data"
    ports:
      - "${BIND_ADDRESS}:${WEB_PORT}:9100"
    restart: unless-stopped
`

// host is a stand-in for a host: folders in a temporary place and a docker
// program that only notes what it was asked.
type host struct {
	t     *testing.T
	m     *Manager
	root  string
	calls []string
	// fail makes the docker command that contains this text fail.
	fail       string
	answer     int
	containers []Container
	used       map[int]bool
	files      fstest.MapFS
	// onRun is called for every docker command, before it answers.
	onRun func(line string)
}

func newHost(t *testing.T) *host {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &host{t: t, root: root, answer: 200, used: map[int]bool{}, files: fstest.MapFS{
		"demo/app.yaml":       {Data: []byte(demoApp)},
		"demo/compose.yaml":   {Data: []byte(demoCompose)},
		"socket/app.yaml":     {Data: []byte(socketApp)},
		"socket/compose.yaml": {Data: []byte(socketCompose)},
		"rival/app.yaml":      {Data: []byte(rivalApp)},
		"rival/compose.yaml":  {Data: []byte(rivalCompose)},
	}}
	if _, problems := catalogue.LoadAll(h.files); len(problems) > 0 {
		t.Fatalf("the recipes of the test do not pass the checks: %v", problems)
	}
	for _, dir := range []string{"/mnt", "/etc", AppsDir} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.m = &Manager{
		Recipes: h.files, Root: root, Arch: "amd64",
		Containers: func(context.Context) ([]Container, error) { return h.containers, nil },
		Run: func(_ context.Context, out io.Writer, args ...string) error {
			line := strings.Join(args, " ")
			h.calls = append(h.calls, line)
			if h.onRun != nil {
				h.onRun(line)
			}
			if h.fail != "" && strings.Contains(line, h.fail) {
				fmt.Fprintln(out, "the stand-in was told to fail")
				return errors.New("exit status 1")
			}
			if strings.Contains(line, "version --short") {
				fmt.Fprintln(out, "2.40.0")
			}
			return nil
		},
		PortFree:    func(_ string, port int) bool { return !h.used[port] },
		Addresses:   func() []string { return []string{"192.0.2.10", "100.64.0.7"} },
		Answers:     func(context.Context, string) int { return h.answer },
		HostAddress: func() string { return "192.0.2.10" },
		TimeZone:    func() string { return "Australia/Sydney" },
		MemoryMB:    func() int { return 4096 },
		Pause:       func(context.Context, time.Duration) {},
		Now:         func() time.Time { return time.Unix(1_800_000_000, 0) },
	}
	return h
}

func (h *host) request(app, mode string, values map[string]string) ops.AppRequest {
	print, err := catalogue.Fingerprint(h.files, app)
	if err != nil {
		h.t.Fatal(err)
	}
	return ops.AppRequest{App: app, Recipe: print, Mode: mode, Values: values}
}

func (h *host) read(path string) string {
	raw, err := os.ReadFile(filepath.Join(h.root, path))
	if err != nil {
		h.t.Fatalf("%s: %v", path, err)
	}
	return string(raw)
}

func (h *host) write(path, text string) {
	full := filepath.Join(h.root, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *host) called(text string) int {
	count := 0
	for _, call := range h.calls {
		if strings.Contains(call, text) {
			count++
		}
	}
	return count
}

func (h *host) state(app string) string {
	list, err := h.m.List(context.Background(), policy.Policy{})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, a := range list.Apps {
		if a.ID == app {
			return a.State
		}
	}
	return ""
}

func secret(env string) string {
	for _, line := range strings.Split(env, "\n") {
		if value, ok := strings.CutPrefix(line, "DB_PASSWORD="); ok {
			return value
		}
	}
	return ""
}

var manage = policy.Policy{Docker: "manage"}

func TestInstall(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	progress, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, map[string]string{"WEB_PORT": "8181"}), manage)
	if err != nil {
		t.Fatalf("%v\n%+v", err, progress)
	}
	if progress.Running || len(progress.Steps) != 5 || progress.Steps[4].State != ops.StepOK {
		t.Errorf("steps: %+v", progress.Steps)
	}
	env := h.read("/opt/appdata/demo/.env")
	for _, want := range []string{"WEB_PORT=8181", "MEDIA_PATH=/mnt/media", "TZ=Australia/Sydney", "HOST_ADDRESS=192.0.2.10", "CONFIG_DIR=./config", "SHARED_NETWORK=ibranet"} {
		if !strings.Contains(env, want+"\n") {
			t.Errorf(".env lacks %s:\n%s", want, env)
		}
	}
	if len(secret(env)) != 32 {
		t.Errorf("the password was not created: %q", secret(env))
	}
	if h.read("/opt/appdata/demo/compose.yaml") != demoCompose || h.read(StateDir+"/demo/compose.yaml") != demoCompose {
		t.Error("compose.yaml is not the recipe's")
	}
	if h.read("/opt/appdata/demo/config/settings.yml") != "first: true\n" {
		t.Error("the settings file was not written")
	}
	if info, err := os.Stat(filepath.Join(h.root, "/mnt/media")); err != nil || !info.IsDir() {
		t.Error("the media folder was not created")
	}
	for path, mode := range map[string]os.FileMode{StateDir: 0o700, StateDir + "/demo/.env": 0o600, "/opt/appdata/demo/.env": 0o600} {
		if info, err := os.Stat(filepath.Join(h.root, path)); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s should have mode %o: %v", path, mode, info.Mode())
		}
	}
	// Compose is only ever given the files that only root can reach.
	for _, call := range h.calls {
		if strings.HasPrefix(call, "compose") && strings.Contains(call, "--file") &&
			!strings.Contains(call, "--file "+filepath.Join(h.root, StateDir, "demo", "compose.yaml")+" --env-file "+filepath.Join(h.root, StateDir, "demo", ".env")) {
			t.Errorf("Compose was given other files: %s", call)
		}
	}
	if h.called(" pull") != 1 || h.called(" up --detach") != 1 || h.called("network create ibranet") != 0 {
		t.Errorf("calls: %q", h.calls)
	}
	if h.state("demo") != ops.AppInstalled {
		t.Errorf("state %q", h.state("demo"))
	}
	list, _ := h.m.List(ctx, manage)
	if app := list.Apps[0]; app.WebPort != 8181 || app.Values["WEB_PORT"] != "8181" || app.Values["DB_PASSWORD"] != "" {
		t.Errorf("the list shows %+v", app)
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err == nil {
		t.Error("an installed app was installed again")
	}
}

func TestLookSaysHowEachInstalledAppIsDoing(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	if look, err := h.m.Look(ctx); err != nil || len(look.Apps) != 0 {
		t.Fatalf("before anything is installed: %+v, %v", look, err)
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, map[string]string{"WEB_PORT": "8181"}), manage); err != nil {
		t.Fatal(err)
	}
	var asked []string
	h.m.Answers = func(_ context.Context, address string) int {
		asked = append(asked, address)
		return h.answer
	}
	look := func() ops.AppHealth {
		t.Helper()
		got, err := h.m.Look(ctx)
		if err != nil || len(got.Apps) != 1 || got.Apps[0].ID != "demo" {
			t.Fatalf("got %+v, %v", got, err)
		}
		return got.Apps[0]
	}
	h.containers = []Container{{Project: "demo", Running: true}, {Project: "demo", Running: true}, {Project: "other", Running: false}}
	if app := look(); !app.Well() || app.Address != "http://127.0.0.1:8181/ping" || app.Code != 200 {
		t.Errorf("working: %+v", app)
	}
	h.answer = 502
	if app := look(); app.Well() || app.Code != 502 {
		t.Errorf("a broken page: %+v", app)
	}
	h.answer = 0
	if app := look(); app.Well() || app.Code != 0 || app.Address == "" {
		t.Errorf("no answer: %+v", app)
	}
	// With a container down, the address isn't asked: the answer is known.
	asked, h.answer = nil, 200
	h.containers[1].Running = false
	if app := look(); app.Well() || app.Running != 1 || app.Containers != 2 || len(asked) != 0 {
		t.Errorf("one container down: %+v, asked %v", app, asked)
	}
	h.containers = nil
	if app := look(); app.Well() || app.Containers != 0 {
		t.Errorf("no containers: %+v", app)
	}
}

func TestWhatARequestCannotDo(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	refused := func(name string, req ops.AppRequest, pol policy.Policy) {
		t.Helper()
		before := len(h.calls)
		if _, err := h.m.Apply(ctx, req, pol); err == nil {
			t.Errorf("%s: was not refused", name)
		}
		for _, call := range h.calls[before:] {
			if strings.Contains(call, " up ") || strings.Contains(call, " pull") {
				t.Errorf("%s: Docker was asked to %s", name, call)
			}
		}
	}
	refused("a password from outside", h.request("demo", ops.AppInstall, map[string]string{"DB_PASSWORD": "known"}), manage)
	refused("storage from outside", h.request("demo", ops.AppInstall, map[string]string{"CONFIG_DIR": "/etc"}), manage)
	refused("a setting the recipe lacks", h.request("demo", ops.AppInstall, map[string]string{"IMAGE": "evil/image"}), manage)
	refused("a bad built-in", h.request("demo", ops.AppInstall, map[string]string{"PUID": "0; rm"}), manage)
	refused("a bad port", h.request("demo", ops.AppInstall, map[string]string{"WEB_PORT": "80:80"}), manage)
	refused("a system folder", h.request("demo", ops.AppInstall, map[string]string{"MEDIA_PATH": "/etc"}), manage)
	refused("the root folder", h.request("demo", ops.AppInstall, map[string]string{"MEDIA_PATH": "/"}), manage)
	refused("a way out of an allowed folder", h.request("demo", ops.AppInstall, map[string]string{"MEDIA_PATH": "/mnt/../etc"}), manage)
	other := h.request("demo", ops.AppInstall, nil)
	other.Recipe = strings.Repeat("0", 64)
	refused("another recipe than agreed", other, manage)
	refused("an app that is not in the catalogue", ops.AppRequest{App: "evil", Recipe: strings.Repeat("0", 64), Mode: ops.AppInstall}, manage)
	refused("access that the host does not allow", h.request("socket", ops.AppInstall, nil), manage)

	// A link inside an allowed folder that leads to the system.
	if err := os.Symlink(filepath.Join(h.root, "etc"), filepath.Join(h.root, "mnt/way-out")); err != nil {
		t.Fatal(err)
	}
	refused("a link to a system folder", h.request("demo", ops.AppInstall, map[string]string{"MEDIA_PATH": "/mnt/way-out"}), manage)
	refused("a new folder behind such a link", h.request("demo", ops.AppInstall, map[string]string{"MEDIA_PATH": "/mnt/way-out/new"}), manage)
	if _, err := os.Stat(filepath.Join(h.root, "etc/new")); err == nil {
		t.Error("a folder was created in the system folder")
	}

	h.used[8080] = true
	refused("a port that is in use", h.request("demo", ops.AppInstall, nil), manage)
	h.used[8080] = false

	h.write("/opt/appdata/demo/notes.txt", "someone's own file")
	refused("a folder with someone's files", h.request("demo", ops.AppInstall, nil), manage)
	if h.read("/opt/appdata/demo/notes.txt") != "someone's own file" {
		t.Error("the file was changed")
	}
	os.RemoveAll(filepath.Join(h.root, "/opt/appdata/demo"))

	h.containers = []Container{{Name: "demo", Project: "something-else", Running: true}}
	refused("a container of that name", h.request("demo", ops.AppInstall, nil), manage)
	h.containers = nil

	if _, err := os.Stat(filepath.Join(h.root, StateDir, "demo")); err == nil {
		t.Error("something was saved about an app that was never installed")
	}

	// The host's own policy opens what it chooses to.
	open := policy.Policy{Docker: "manage", AppAccess: []string{"docker-socket"}, AppFolders: []string{"/etc"}}
	if _, err := h.m.Apply(ctx, h.request("socket", ops.AppInstall, nil), open); err != nil {
		t.Errorf("the host allows the access, and yet: %v", err)
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, map[string]string{"MEDIA_PATH": "/etc"}), open); err != nil {
		t.Errorf("the host allows the folder, and yet: %v", err)
	}
}

func TestRequestCarriesNothingElse(t *testing.T) {
	for _, raw := range []string{
		`{"app":"demo","recipe":"` + strings.Repeat("a", 64) + `","mode":"install","compose":"services: {}"}`,
		`{"app":"demo","recipe":"` + strings.Repeat("a", 64) + `","mode":"install","image":"evil"}`,
		`{"app":"../demo","recipe":"` + strings.Repeat("a", 64) + `","mode":"install"}`,
		`{"app":"demo","recipe":"` + strings.Repeat("a", 64) + `","mode":"run"}`,
		`{"app":"demo","recipe":"` + strings.Repeat("a", 64) + `","mode":"install","values":{"web port":"1"}}`,
		`{"app":"demo","recipe":"` + strings.Repeat("a", 64) + `","mode":"install","values":{"WEB_PORT":"1\n2"}}`,
	} {
		var p ops.AppRequest
		if err := ops.Decode([]byte(raw), &p); err == nil {
			t.Errorf("accepted: %s", raw)
		}
	}
}

func TestFailedInstallKeepsEverything(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	h.fail = " pull"
	progress, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage)
	if err == nil || progress.Steps[2].State != ops.StepFailed || progress.Steps[3].State != ops.StepSkipped {
		t.Fatalf("%v %+v", err, progress.Steps)
	}
	if !strings.Contains(progress.Steps[2].Output, "told to fail") {
		t.Errorf("the step does not show what the program printed: %q", progress.Steps[2].Output)
	}
	if h.called(" up ") != 0 {
		t.Error("the app was started although its images were not downloaded")
	}
	if h.state("demo") != ops.AppFailed {
		t.Errorf("state %q", h.state("demo"))
	}
	first := secret(h.read("/opt/appdata/demo/.env"))

	// The app does not answer: its containers stay for a look at them.
	h.fail, h.answer = "", 502
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("%v", err)
	}
	if h.called(" down") != 0 {
		t.Error("a failed install removed something")
	}

	// Again, and now it works. The password is the first one.
	h.answer = 200
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err != nil {
		t.Fatal(err)
	}
	if again := secret(h.read("/opt/appdata/demo/.env")); again != first || first == "" {
		t.Errorf("the password changed from %q to %q", first, again)
	}
	if h.state("demo") != ops.AppInstalled {
		t.Errorf("state %q", h.state("demo"))
	}
}

func TestUpdateAndGoingBack(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err != nil {
		t.Fatal(err)
	}
	first := secret(h.read("/opt/appdata/demo/.env"))
	old := h.request("demo", ops.AppUpdate, nil)

	// A newer agent brings a newer recipe.
	newer := strings.Replace(demoCompose, "demo:1.0", "demo:2.0", 1)
	h.files["demo/compose.yaml"] = &fstest.MapFile{Data: []byte(newer)}
	if _, err := h.m.Apply(ctx, old, manage); err == nil {
		t.Error("an update to another recipe than agreed was made")
	}
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err != nil || !plan.OK || len(plan.Images) != 1 || plan.Images[0] != "example/demo:1.0 -> example/demo:2.0" {
		t.Fatalf("%v %+v", err, plan)
	}

	// It does not come up: the previous files are put back and started.
	h.answer, h.calls = 0, nil
	progress, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err == nil || !strings.Contains(err.Error(), "running again as it was before") {
		t.Fatalf("%v", err)
	}
	if last := progress.Steps[len(progress.Steps)-1]; last.Name != "Restore the previous version and data" || last.State != ops.StepOK {
		t.Errorf("steps: %+v", progress.Steps)
	}
	if h.read("/opt/appdata/demo/compose.yaml") != demoCompose || h.read(StateDir+"/demo/compose.yaml") != demoCompose {
		t.Error("the previous compose.yaml was not put back")
	}
	if h.called(" up --detach") != 2 || h.state("demo") != ops.AppInstalled {
		t.Errorf("calls %q, state %q", h.calls, h.state("demo"))
	}

	// Now it works, with a changed port and the same password.
	h.answer = 200
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, map[string]string{"WEB_PORT": "8282"}), manage); err != nil {
		t.Fatal(err)
	}
	env := h.read("/opt/appdata/demo/.env")
	if h.read("/opt/appdata/demo/compose.yaml") != newer || !strings.Contains(env, "WEB_PORT=8282\n") || secret(env) != first {
		t.Errorf("after the update:\n%s", env)
	}
	if h.read("/opt/appdata/demo/config/settings.yml") != "first: true\n" {
		t.Error("the settings file was touched")
	}
}

func TestRemove(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err != nil {
		t.Fatal(err)
	}
	first := secret(h.read("/opt/appdata/demo/.env"))
	h.write("/mnt/media/film.mkv", "a film")
	h.write("/opt/appdata/demo/config/database", "the app's data")

	// Without the explicit choice, nothing is deleted.
	progress, err := h.m.Remove(ctx, ops.AppRemoveRequest{App: "demo"})
	if err != nil || len(progress.Steps) != 1 {
		t.Fatalf("%v %+v", err, progress)
	}
	if h.called(" down") != 1 || h.called("--volumes") != 0 {
		t.Errorf("calls: %q", h.calls)
	}
	if h.read("/opt/appdata/demo/config/database") != "the app's data" || h.state("demo") != ops.AppRemoved {
		t.Errorf("state %q", h.state("demo"))
	}
	// Installed again, it has its data and its password.
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err != nil {
		t.Fatal(err)
	}
	if secret(h.read("/opt/appdata/demo/.env")) != first || h.read("/opt/appdata/demo/config/database") != "the app's data" {
		t.Error("installing again lost the password or the data")
	}

	// With the choice, the app's folder goes, and nothing outside it.
	if _, err := h.m.Remove(ctx, ops.AppRemoveRequest{App: "demo", DeleteData: true}); err != nil {
		t.Fatal(err)
	}
	if h.called("down --volumes") != 1 {
		t.Errorf("calls: %q", h.calls)
	}
	if _, err := os.Stat(filepath.Join(h.root, "/opt/appdata/demo")); err == nil {
		t.Error("the app's folder is still there")
	}
	if _, err := os.Stat(filepath.Join(h.root, StateDir, "demo")); err == nil {
		t.Error("the agent still remembers the app")
	}
	if h.read("/mnt/media/film.mkv") != "a film" {
		t.Error("the media folder was touched")
	}
	if h.state("demo") != "" {
		t.Errorf("state %q", h.state("demo"))
	}
	if _, err := h.m.Remove(ctx, ops.AppRemoveRequest{App: "demo"}); err == nil {
		t.Error("an app that is not installed was removed")
	}
}

func TestLinksInTheAppsFolderLeadNowhere(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err != nil {
		t.Fatal(err)
	}
	h.write("/etc/important", "do not touch")
	h.write("/etc/dir/file", "do not touch")
	folder := filepath.Join(h.root, "/opt/appdata/demo")
	// The app, which can write to its folder, plants links.
	os.Remove(filepath.Join(folder, "compose.yaml"))
	os.Symlink(filepath.Join(h.root, "etc/important"), filepath.Join(folder, "compose.yaml"))
	os.Symlink(filepath.Join(h.root, "etc/important"), filepath.Join(folder, "compose.yaml.ibramenu-new"))
	os.RemoveAll(filepath.Join(folder, "config"))
	os.Symlink(filepath.Join(h.root, "etc/dir"), filepath.Join(folder, "config"))

	h.m.Apply(ctx, h.request("demo", ops.AppUpdate, map[string]string{"WEB_PORT": "8383"}), manage)
	if h.read("/etc/important") != "do not touch" {
		t.Error("a write followed a link out of the app's folder")
	}
	if _, err := os.Stat(filepath.Join(h.root, "etc/dir/settings.yml")); err == nil {
		t.Error("a settings file was written through a link")
	}
	if _, err := h.m.Remove(ctx, ops.AppRemoveRequest{App: "demo", DeleteData: true}); err != nil {
		t.Fatal(err)
	}
	if h.read("/etc/dir/file") != "do not touch" || h.read("/etc/important") != "do not touch" {
		t.Error("deleting the app's folder followed a link out of it")
	}
}

// As the installers of IBRAMENU 2 wrote it.
const oldCompose = `services:
  service-name:
    image: ${IMAGE:?err}
    container_name: ${APP_NAME:?err}
    env_file:
      - /opt/appdata/.id.env
    volumes:
      - /opt/appdata/${APP_NAME:?err}:/config
      - /mnt/films:/media
    ports:
      - ${PORTE:?err}:${PORTI:?err}
    networks:
      - proxy
    restart: unless-stopped

    environment:
      - MODE=fast  # a note
      - DB_PASS=old+secret/==

networks:
  proxy:
    driver: bridge
    external: true
`

func legacyHost(t *testing.T) *host {
	h := newHost(t)
	h.write("/opt/appdata/Demo/compose.yaml", oldCompose)
	h.write("/opt/appdata/Demo/.env", "APP_NAME=Demo\nIMAGE=example/demo:0.9\nPORTE=7070\nPORTI=80\n")
	h.write("/opt/appdata/Demo/database", "years of data")
	h.write("/opt/appdata/.id.env", "PUID=1001\nPGID=1002\n")
	h.write("/opt/appdata/.timezone.env", "TZ=Europe/Berlin\n")
	h.write("/mnt/films/film.mkv", "a film")
	h.containers = []Container{{Name: "demo", Project: "demo-old", Dir: "/opt/appdata/Demo", Running: true}}
	h.used[7070] = true // held by the old container
	return h
}

func TestTakeOverVersion2(t *testing.T) {
	h := legacyHost(t)
	ctx := context.Background()
	if h.state("demo") != ops.AppVersion2 {
		t.Fatalf("state %q", h.state("demo"))
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err == nil || !strings.Contains(err.Error(), "Take it over") {
		t.Errorf("a new install over version 2: %v", err)
	}
	if _, err := h.m.Remove(ctx, ops.AppRemoveRequest{App: "demo", DeleteData: true}); err == nil {
		t.Error("an app of version 2 was removed")
	}

	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppAdopt, map[string]string{"MEDIA_PATH": "/mnt/films"}), manage)
	if err != nil || !plan.OK {
		t.Fatalf("%v %+v", err, plan)
	}
	shown := map[string]ops.AppValue{}
	for _, v := range plan.Values {
		shown[v.Name] = v
	}
	if shown["WEB_PORT"].Value != "7070" || shown["WEB_PORT"].From != "version-2" || shown["CONFIG_DIR"].Value != "." ||
		shown["PUID"].Value != "1001" || shown["TZ"].Value != "Europe/Berlin" {
		t.Errorf("values: %+v", plan.Values)
	}
	if v := shown["DB_PASSWORD"]; v.Value != "" || !v.Secret || v.From != "version-2" {
		t.Errorf("the plan shows the password: %+v", v)
	}
	if len(plan.Images) != 1 || plan.Images[0] != "example/demo:0.9 -> example/demo:1.0" || len(plan.Mounts) != 2 || plan.Mounts[0] != "/opt/appdata/Demo:/config" {
		t.Errorf("images %q, mounts %q", plan.Images, plan.Mounts)
	}
	if len(h.calls) != 1 {
		t.Errorf("a plan changed something: %q", h.calls)
	}

	progress, err := h.m.Apply(ctx, h.request("demo", ops.AppAdopt, map[string]string{"MEDIA_PATH": "/mnt/films"}), manage)
	if err != nil {
		t.Fatalf("%v %+v", err, progress.Steps)
	}
	env := h.read("/opt/appdata/Demo/.env")
	for _, want := range []string{"WEB_PORT=7070", "CONFIG_DIR=.", "MEDIA_PATH=/mnt/films", "PUID=1001", "PGID=1002", "DB_PASSWORD=old+secret/==", "SHARED_NETWORK=proxy"} {
		if !strings.Contains(env, want+"\n") {
			t.Errorf(".env lacks %s:\n%s", want, env)
		}
	}
	if h.read("/opt/appdata/Demo/compose.yaml") != demoCompose {
		t.Error("the new compose.yaml is not in the old folder")
	}
	if h.read("/opt/appdata/Demo/database") != "years of data" || h.read("/mnt/films/film.mkv") != "a film" {
		t.Error("data was touched")
	}
	if h.read(StateDir+"/demo/version-2/compose.yaml") != oldCompose || !strings.Contains(h.read(StateDir+"/demo/version-2/.env"), "PORTE=7070") {
		t.Error("the files of version 2 were not kept")
	}
	// The old containers go by their project's name, and without their volumes.
	if h.called("--project-name demo-old down") != 1 || h.called("--volumes") != 0 {
		t.Errorf("calls: %q", h.calls)
	}
	if _, err := os.Stat(filepath.Join(h.root, "/opt/appdata/demo")); err == nil {
		t.Error("a second folder was made")
	}
	if h.state("demo") != ops.AppInstalled {
		t.Errorf("state %q", h.state("demo"))
	}
}

func TestTakeOverGoesBack(t *testing.T) {
	h := legacyHost(t)
	ctx := context.Background()
	h.answer = 0 // the new version never answers
	progress, err := h.m.Apply(ctx, h.request("demo", ops.AppAdopt, map[string]string{"MEDIA_PATH": "/mnt/films"}), manage)
	if err == nil || !strings.Contains(err.Error(), "running again as IBRAMENU 2 installed it") {
		t.Fatalf("%v %+v", err, progress.Steps)
	}
	if h.read("/opt/appdata/Demo/compose.yaml") != oldCompose || !strings.Contains(h.read("/opt/appdata/Demo/.env"), "PORTE=7070") {
		t.Error("the files of version 2 were not put back")
	}
	// The old containers are made again from the copy that only root can reach.
	want := "--project-name demo-old --project-directory " + filepath.Join(h.root, "/opt/appdata/Demo") + " --file " + filepath.Join(h.root, StateDir, "demo/version-2/compose.yaml") + " up --detach"
	if h.called(want) != 1 {
		t.Errorf("calls: %q", h.calls)
	}
	if h.read("/opt/appdata/Demo/database") != "years of data" || h.state("demo") != ops.AppVersion2 {
		t.Errorf("state %q", h.state("demo"))
	}

	// A password that cannot be found stops the take-over before anything changes.
	h.calls = nil
	h.write("/opt/appdata/Demo/compose.yaml", strings.Replace(oldCompose, "      - DB_PASS=old+secret/==\n", "", 1))
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppAdopt, nil), manage); err == nil || !strings.Contains(err.Error(), "lock the app out") {
		t.Errorf("%v", err)
	}
	if h.called(" down") != 0 || !strings.Contains(h.read("/opt/appdata/Demo/compose.yaml"), "${IMAGE:?err}") {
		t.Errorf("calls: %q", h.calls)
	}
}

func TestOneChangeAtATime(t *testing.T) {
	h := newHost(t)
	started, release := make(chan struct{}), make(chan struct{})
	run := h.m.Run
	h.m.Run = func(ctx context.Context, out io.Writer, args ...string) error {
		if strings.Contains(strings.Join(args, " "), " pull") {
			close(started)
			<-release
		}
		return run(ctx, out, args...)
	}
	done := make(chan error)
	go func() {
		_, err := h.m.Apply(context.Background(), h.request("demo", ops.AppInstall, nil), manage)
		done <- err
	}()
	<-started
	if p := h.m.Progress(); !p.Running || p.Steps[2].State != ops.StepRunning || p.Steps[1].State != ops.StepOK {
		t.Errorf("progress while it runs: %+v", p)
	}
	if _, err := h.m.Remove(context.Background(), ops.AppRemoveRequest{App: "demo"}); !errors.Is(err, ErrBusy) {
		t.Errorf("a second change at the same time: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if p := h.m.Progress(); p.Running {
		t.Error("still running")
	}
}

func TestConflictsAndFilledFiles(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	values := map[string]string{"API_KEY": "key-from-elsewhere"}
	if _, err := h.m.Apply(ctx, h.request("rival", ops.AppInstall, values), manage); err != nil {
		t.Fatal(err)
	}
	// The settings file holds the values, and is for its owner only because
	// one of them is a key.
	if got := h.read("/opt/appdata/rival/data/rival.ini"); got != "port = 9100\nkey = key-from-elsewhere\nprice = ${WEB_PORT}\n" {
		t.Errorf("the settings file: %q", got)
	}
	if info, err := os.Stat(filepath.Join(h.root, "/opt/appdata/rival/data/rival.ini")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("a file with a key should be for its owner only: %v", info.Mode())
	}

	// Each of the two stops the other, whichever one names the conflict.
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppInstall, nil), manage)
	if err != nil || plan.OK || !strings.Contains(fmt.Sprint(plan.Checks), "can't run on the same host as Rival") {
		t.Errorf("demo beside rival: %v %+v", err, plan.Checks)
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, nil), manage); err == nil || h.called("demo up") > 0 {
		t.Errorf("demo was installed beside rival: %v", err)
	}
	// Once the other is removed, it can be installed.
	if _, err := h.m.Remove(ctx, ops.AppRemoveRequest{App: "rival"}); err != nil {
		t.Fatal(err)
	}
	if plan, err := h.m.Plan(ctx, h.request("demo", ops.AppInstall, nil), manage); err != nil || !plan.OK {
		t.Errorf("demo after rival was removed: %v %+v", err, plan.Checks)
	}
}

// The address an app's ports listen on: all of the host's by default, one
// of them, or the host itself. It is kept through later changes.
func TestBindAddress(t *testing.T) {
	h := newHost(t)
	ctx := context.Background()
	var asked []string
	h.m.Answers = func(_ context.Context, address string) int {
		asked = append(asked, address)
		return 200
	}
	var listened []string
	h.m.PortFree = func(address string, port int) bool {
		listened = append(listened, fmt.Sprintf("%s:%d", address, port))
		return true
	}
	texts := func(plan ops.AppPlan) string {
		var all []string
		for _, check := range plan.Checks {
			all = append(all, check.State+": "+check.Text)
		}
		return strings.Join(all, "\n")
	}

	// Nothing chosen: every address, and the host's addresses are offered.
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppInstall, nil), manage)
	if err != nil || !plan.OK || strings.Join(plan.Addresses, " ") != "192.0.2.10 100.64.0.7" || strings.Contains(texts(plan), "only answer") {
		t.Fatalf("%v %+v", err, plan)
	}
	for _, value := range plan.Values {
		if value.Name == "BIND_ADDRESS" && (value.Value != "" || value.From != "default") {
			t.Errorf("the usual address: %+v", value)
		}
	}

	// An address the host doesn't have, and things that aren't addresses.
	plan, err = h.m.Plan(ctx, h.request("demo", ops.AppInstall, map[string]string{"BIND_ADDRESS": "198.51.100.9"}), manage)
	if err != nil || plan.OK || !strings.Contains(texts(plan), "stop: This host has no address 198.51.100.9") {
		t.Errorf("an address of another machine: %v %s", err, texts(plan))
	}
	plan, err = h.m.Plan(ctx, h.request("demo", ops.AppInstall, map[string]string{"BIND_ADDRESS": "0.0.0.0"}), manage)
	if err != nil || plan.OK || !strings.Contains(texts(plan), "isn't an address an app can listen on") {
		t.Errorf("0.0.0.0: %v %s", err, texts(plan))
	}
	for _, bad := range []string{"example.org", "192.0.2.10:80", "192.0.2.10 -p 1:1", "${HOST_ADDRESS}"} {
		if _, err := h.m.Plan(ctx, h.request("demo", ops.AppInstall, map[string]string{"BIND_ADDRESS": bad}), manage); err == nil {
			t.Errorf("%q was taken as an address", bad)
		}
	}

	// One address of the host: the port is looked for there, and the app is asked there.
	listened = nil
	one := map[string]string{"BIND_ADDRESS": "100.64.0.7"}
	plan, err = h.m.Plan(ctx, h.request("demo", ops.AppInstall, one), manage)
	if err != nil || !plan.OK || !strings.Contains(texts(plan), "ok: Demo will only answer on 100.64.0.7") || strings.Join(listened, " ") != "100.64.0.7:8080" {
		t.Fatalf("%v %s, listened on %q", err, texts(plan), listened)
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppInstall, one), manage); err != nil {
		t.Fatal(err)
	}
	if env := h.read(StateDir + "/demo/.env"); !strings.Contains(env, "\nBIND_ADDRESS=100.64.0.7\n") {
		t.Errorf(".env: %s", env)
	}
	if len(asked) == 0 || asked[len(asked)-1] != "http://100.64.0.7:8080/ping" {
		t.Errorf("the app was asked at %q", asked)
	}
	list, _ := h.m.List(ctx, policy.Policy{})
	if list.Apps[0].Values["BIND_ADDRESS"] != "100.64.0.7" {
		t.Errorf("the list: %+v", list.Apps[0])
	}

	// A later change keeps it, and can move it to the host itself.
	plan, err = h.m.Plan(ctx, h.request("demo", ops.AppUpdate, map[string]string{"WEB_PORT": "8282"}), manage)
	if err != nil || !plan.OK || !strings.Contains(texts(plan), "only answer on 100.64.0.7") {
		t.Fatalf("%v %s", err, texts(plan))
	}
	local := map[string]string{"BIND_ADDRESS": "127.0.0.1"}
	plan, err = h.m.Plan(ctx, h.request("demo", ops.AppUpdate, local), manage)
	if err != nil || !plan.OK || !strings.Contains(texts(plan), "warning: Demo will only answer on this host itself (127.0.0.1)") {
		t.Fatalf("%v %s", err, texts(plan))
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, local), manage); err != nil {
		t.Fatal(err)
	}
	if env := h.read(StateDir + "/demo/.env"); !strings.Contains(env, "\nBIND_ADDRESS=127.0.0.1\n") || asked[len(asked)-1] != "http://127.0.0.1:8080/ping" {
		t.Errorf(".env: %s, asked at %q", env, asked[len(asked)-1])
	}
	// And back to every address, which is written as nothing.
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, map[string]string{"BIND_ADDRESS": ""}), manage); err != nil {
		t.Fatal(err)
	}
	if env := h.read(StateDir + "/demo/.env"); !strings.Contains(env, "\nBIND_ADDRESS=\n") {
		t.Errorf(".env: %s", env)
	}
}
