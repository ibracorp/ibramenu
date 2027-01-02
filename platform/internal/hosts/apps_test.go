package hosts

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/apps"
	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec/dockertest"
	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

// appHost adds a connected server whose agent installs apps into a
// temporary folder, with a docker program that only notes what it is asked.
func appHost(t *testing.T, st *site, pol policy.Policy) (Host, *commands, string) {
	t.Helper()
	key := newKey(t)
	if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), "media", key); err != nil {
		t.Fatal(err)
	}
	fake, stop, err := dockertest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	ran := &commands{}
	ex := fakeHost(t, &pol)
	ex.DockerSocket = fake.Socket
	root := t.TempDir()
	ex.Apps = &apps.Manager{
		Root: root,
		Run: func(_ context.Context, out io.Writer, args ...string) error {
			// Asking for the version and looking at a network change nothing.
			if line := strings.Join(args, " "); !strings.Contains(line, "version --short") && !strings.Contains(line, "network inspect") {
				ran.add(line)
			}
			io.WriteString(out, " Container \x1b[32mStarted\x1b[0m\n")
			return nil
		},
		Containers: func(context.Context) ([]apps.Container, error) {
			return []apps.Container{{Name: "unpackerr", Project: "unpackerr", Running: true}}, nil
		},
		PortFree:    func(string, int) bool { return true },
		Addresses:   func() []string { return []string{"192.0.2.10"} },
		Answers:     func(context.Context, string) int { return 200 },
		HostAddress: func() string { return "192.0.2.10" },
		TimeZone:    func() string { return "UTC" },
		Pause:       func(context.Context, time.Duration) {},
	}
	st.run(key, ex)
	return st.wait(func(h Host) bool { return h.Connected && h.Limits != nil && h.Limits.Docker == pol.Docker }), ran, root
}

func TestCatalogue(t *testing.T) {
	list := Catalogue()
	if len(list) < 30 {
		t.Fatalf("%d apps", len(list))
	}
	for _, app := range list {
		if !ops.ValidApp(app.ID) || !ops.ValidFingerprint(app.Recipe) || app.Name == "" || len(app.Images) == 0 || app.Inputs == nil || app.Access == nil {
			t.Errorf("%s: %+v", app.ID, app)
		}
		for _, in := range app.Inputs {
			if in.Type == "password" && (in.Default != "" || !in.Required) {
				t.Errorf("%s: %s is a password with a default", app.ID, in.Name)
			}
		}
	}
	dozzle, _ := catalogueApp("dozzle")
	if len(dozzle.Access) != 1 || dozzle.Access[0].Type != "docker-socket" || dozzle.Access[0].Reason == "" {
		t.Errorf("dozzle: %+v", dozzle.Access)
	}
	traefik, _ := catalogueApp("traefik")
	if !traefik.Untested || len(traefik.Accounts) != 2 || !slices.Contains(traefik.Conflicts, "Nginx Proxy Manager") || !slices.Contains(traefik.Conflicts, "SWAG") {
		t.Errorf("traefik: %+v", traefik)
	}
	for _, id := range neverStarted {
		if app, ok := catalogueApp(id); !ok || !app.Untested {
			t.Errorf("%s should be marked as not tested: %+v", id, app)
		}
	}
	if dozzle.Untested || len(dozzle.Accounts) > 0 {
		t.Errorf("dozzle: %+v", dozzle)
	}
	sonarr, _ := catalogueApp("sonarr")
	if !sonarr.Version2 || !sonarr.HasWeb || len(sonarr.Storage) != 1 || !sonarr.Storage[0].Backup {
		t.Errorf("sonarr: %+v", sonarr)
	}
}

func TestInstallAnApp(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran, root := appHost(t, st, policy.Policy{System: "read-only", Services: "off", Docker: "manage"})

	view, err := st.s.Apps(ctx, host.ID)
	if err != nil || len(view.Apps) != 0 || len(view.Outdated) != 0 || len(view.Folders) != 3 || len(view.Access) != 0 {
		t.Fatalf("%v %+v", err, view)
	}

	// An app that controls Docker is not installed on a host that does not allow that.
	plan, err := st.s.AppPlan(ctx, host.ID, "dozzle", ops.AppInstall, nil, false)
	if err != nil || plan.OK || !strings.Contains(plan.Checks[len(plan.Checks)-1].Text, "app_access") {
		t.Fatalf("%v %+v", err, plan)
	}
	dozzle, _ := catalogueApp("dozzle")
	if _, err := st.s.AppApply(ctx, host.ID, "ada", "dozzle", ops.AppInstall, dozzle.Recipe, nil, false); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "failed" || !strings.Contains(done.Output, "1. Check: FAILED") || len(ran.changes()) != 0 {
		t.Errorf("an install that the host does not allow: %+v", done)
	}

	// An app with keys that the person types.
	unpackerr, _ := catalogueApp("unpackerr")
	values := map[string]string{"SONARR_API_KEY": "sonarr-key-typed", "RADARR_API_KEY": "radarr-key-typed", "MEDIA_PATH": "/mnt/downloads"}
	plan, err = st.s.AppPlan(ctx, host.ID, "unpackerr", ops.AppInstall, values, false)
	if err != nil || !plan.OK || plan.Folder != "/opt/appdata/unpackerr" {
		t.Fatalf("%v %+v", err, plan)
	}
	for _, value := range plan.Values {
		if strings.Contains(value.Value, "key-typed") {
			t.Errorf("the plan shows a key: %+v", value)
		}
	}
	job, err := st.s.AppApply(ctx, host.ID, "ada", "unpackerr", ops.AppInstall, unpackerr.Recipe, values, false)
	if err != nil || job.Action != AppInstall || job.Subject != "Unpackerr" {
		t.Fatalf("%+v %v", job, err)
	}
	// While it waits for the agent, the saved request cannot be read.
	var saved string
	if err := st.s.db.QueryRowContext(ctx, "SELECT request FROM linux_jobs WHERE id = ?", job.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saved, "key-typed") || (saved != "" && !strings.HasPrefix(saved, sealedPrefix)) {
		t.Errorf("the request is saved as %q", saved)
	}
	done := st.finished(host.ID)
	if done.State != "ok" || !strings.Contains(done.Output, "5. Wait for it to come up: done") || strings.Contains(done.Output, "\x1b") || strings.Contains(done.Output, "key-typed") {
		t.Fatalf("installed: %+v", done)
	}
	if err := st.s.db.QueryRowContext(ctx, "SELECT request FROM linux_jobs WHERE id = ?", job.ID).Scan(&saved); err != nil || saved != "" {
		t.Errorf("after it was handed out, the request is still saved: %q %v", saved, err)
	}
	env, err := os.ReadFile(filepath.Join(root, "/opt/appdata/unpackerr/.env"))
	if err != nil || !strings.Contains(string(env), "SONARR_API_KEY=sonarr-key-typed\n") {
		t.Errorf(".env: %v\n%s", err, env)
	}
	if changes := ran.changes(); len(changes) != 2 || !strings.HasSuffix(changes[0], " pull") || !strings.HasSuffix(changes[1], " up --detach") {
		t.Errorf("it ran %q", changes)
	}

	view, err = st.s.Apps(ctx, host.ID)
	if err != nil || len(view.Apps) != 1 {
		t.Fatalf("%v %+v", err, view)
	}
	if app := view.Apps[0]; app.ID != "unpackerr" || app.Name != "Unpackerr" || app.State != ops.AppInstalled || app.UpdateReady ||
		app.Values["MEDIA_PATH"] != "/mnt/downloads" || app.Values["SONARR_API_KEY"] != "" {
		t.Errorf("app: %+v", app)
	}
	progress, err := st.s.AppProgress(ctx, host.ID)
	if err != nil || progress.Running || progress.App != "unpackerr" || len(progress.Steps) != 5 || progress.Steps[4].State != ops.StepOK {
		t.Errorf("%v %+v", err, progress)
	}

	// Removed with its data.
	job, err = st.s.AppRemove(ctx, host.ID, "ada", "unpackerr", true)
	if err != nil || job.Action != AppRemoveData {
		t.Fatalf("%+v %v", job, err)
	}
	if done := st.finished(host.ID); done.State != "ok" || !strings.Contains(done.Output, "Deleted /opt/appdata/unpackerr") {
		t.Errorf("removed: %+v", done)
	}
	if _, err := os.Stat(filepath.Join(root, "/opt/appdata/unpackerr")); err == nil {
		t.Error("the folder is still there")
	}

	for _, test := range []struct {
		name string
		err  error
		do   func() (Job, error)
	}{
		{"an app that is not in the catalogue", errApp, func() (Job, error) {
			return st.s.AppApply(ctx, host.ID, "ada", "evil", ops.AppInstall, unpackerr.Recipe, nil, false)
		}},
		{"a recipe that is not the one shown", errRecipe, func() (Job, error) {
			return st.s.AppApply(ctx, host.ID, "ada", "unpackerr", ops.AppInstall, dozzle.Recipe, nil, false)
		}},
		{"a change that is not offered", errMode, func() (Job, error) {
			return st.s.AppApply(ctx, host.ID, "ada", "unpackerr", "run", unpackerr.Recipe, nil, false)
		}},
		{"a value over two lines", errValues, func() (Job, error) {
			return st.s.AppApply(ctx, host.ID, "ada", "unpackerr", ops.AppInstall, unpackerr.Recipe, map[string]string{"SONARR_URL": "http://a\nb"}, false)
		}},
		{"removing what is not in the catalogue", errApp, func() (Job, error) { return st.s.AppRemove(ctx, host.ID, "ada", "../etc", true) }},
	} {
		if _, err := test.do(); !errors.Is(err, test.err) || !ForPerson(err) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
	got := strings.Join(st.auditLines(), "\n")
	for _, line := range []string{
		"ada | install app | media: Unpackerr | asked", "ada | install app | media: Unpackerr | ok",
		"ada | install app | media: Dozzle | failed", "ada | remove app and delete its data | media: Unpackerr | ok",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("the audit log lacks %q:\n%s", line, got)
		}
	}
	if strings.Contains(got, "key-typed") {
		t.Error("the audit log holds a key")
	}
}

func TestAReadOnlyServerInstallsNothing(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran, _ := appHost(t, st, policy.Policy{System: "read-only", Services: "off", Docker: "read-only"})
	// It still says what it has and what a change would do.
	if _, err := st.s.Apps(ctx, host.ID); err != nil {
		t.Fatal(err)
	}
	if plan, err := st.s.AppPlan(ctx, host.ID, "vaultwarden", ops.AppInstall, nil, false); err != nil || !plan.OK {
		t.Fatalf("%v %+v", err, plan)
	}
	vault, _ := catalogueApp("vaultwarden")
	var no NotAllowed
	if _, err := st.s.AppApply(ctx, host.ID, "ada", "vaultwarden", ops.AppInstall, vault.Recipe, nil, false); !errors.As(err, &no) {
		t.Errorf("install: %v", err)
	}
	if _, err := st.s.AppRemove(ctx, host.ID, "ada", "vaultwarden", false); !errors.As(err, &no) {
		t.Errorf("remove: %v", err)
	}
	if len(ran.changes()) != 0 {
		t.Errorf("it ran %q", ran.changes())
	}
}

func TestUndoAnAppUpdate(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran, root := appHost(t, st, policy.Policy{System: "read-only", Services: "off", Docker: "manage"})
	vault, _ := catalogueApp("vaultwarden")
	if _, err := st.s.AppApply(ctx, host.ID, "ada", "vaultwarden", ops.AppInstall, vault.Recipe, nil, false); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "ok" {
		t.Fatalf("installed: %+v", done)
	}
	// The app was installed from an older recipe, and has data.
	record := filepath.Join(root, "/var/lib/ibramenu-apps/vaultwarden/app.json")
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Repeat("0", 64)
	staged := strings.Replace(strings.Replace(string(raw), vault.Recipe, older, 1), vault.Runs, strings.Repeat("1", 64), 1)
	if err := os.WriteFile(record, []byte(staged), 0o600); err != nil {
		t.Fatal(err)
	}
	// A recipe that is only worded differently is no update: the older one ran another version.
	if view, err := st.s.Apps(ctx, host.ID); err != nil || len(view.Apps) != 1 || !view.Apps[0].UpdateReady {
		t.Fatalf("%v %+v", err, view)
	}
	reworded := strings.Replace(string(raw), vault.Recipe, older, 1)
	if err := os.WriteFile(record, []byte(reworded), 0o600); err != nil {
		t.Fatal(err)
	}
	if view, err := st.s.Apps(ctx, host.ID); err != nil || len(view.Apps) != 1 || view.Apps[0].UpdateReady || view.Apps[0].UpdateWaits {
		t.Fatalf("a reworded recipe counts as an update: %v %+v", err, view)
	}
	if err := os.WriteFile(record, []byte(staged), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "/var/lib/ibramenu-apps/vaultwarden/compose.yaml")
	compose, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	image := regexp.MustCompile(`(image: \S+):\S+`)
	if err := os.WriteFile(file, image.ReplaceAll(compose, []byte("$1:1.0.0")), 0o600); err != nil {
		t.Fatal(err)
	}
	vaults := filepath.Join(root, "/opt/appdata/vaultwarden/data/db.sqlite3")
	if err := os.WriteFile(vaults, []byte("before the update"), 0o600); err != nil {
		t.Fatal(err)
	}
	view, err := st.s.Apps(ctx, host.ID)
	if err != nil || len(view.Apps) != 1 || !view.Apps[0].UpdateReady || len(view.Apps[0].Points) != 0 {
		t.Fatalf("%v %+v", err, view)
	}

	plan, err := st.s.AppPlan(ctx, host.ID, "vaultwarden", ops.AppUpdate, nil, false)
	if err != nil || !plan.OK || !strings.Contains(plan.Checks[len(plan.Checks)-1].Text, "A restore point will be saved") {
		t.Fatalf("%v %+v", err, plan)
	}
	if _, err := st.s.AppApply(ctx, host.ID, "ada", "vaultwarden", ops.AppUpdate, vault.Recipe, nil, false); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "ok" || !strings.Contains(done.Output, "6. Save a restore point: done") {
		t.Fatalf("updated: %+v", done)
	}
	if err := os.WriteFile(vaults, []byte("changed by the update"), 0o600); err != nil {
		t.Fatal(err)
	}
	view, err = st.s.Apps(ctx, host.ID)
	if err != nil || len(view.Apps) != 1 || len(view.Apps[0].Points) != 1 {
		t.Fatalf("%v %+v", err, view)
	}
	point := view.Apps[0].Points[0]
	if point.Reason != ops.PointUpdate || !point.Data || point.Bytes == 0 || len(point.Images) != 1 || view.Apps[0].UpdateReady {
		t.Errorf("restore point: %+v", point)
	}

	// Only a restore point of an app in the catalogue is asked for.
	var no Refused
	if _, err := st.s.AppUndo(ctx, host.ID, "ada", "vaultwarden", "../previous"); !errors.As(err, &no) {
		t.Errorf("a path was taken for a restore point: %v", err)
	}
	if _, err := st.s.AppUndo(ctx, host.ID, "ada", "evil", point.ID); !errors.As(err, &no) {
		t.Errorf("an app outside the catalogue: %v", err)
	}

	ran.mu.Lock()
	ran.list = nil
	ran.mu.Unlock()
	job, err := st.s.AppUndo(ctx, host.ID, "ada", "vaultwarden", point.ID)
	if err != nil || job.Action != AppUndo || job.Subject != "Vaultwarden" {
		t.Fatalf("%+v %v", job, err)
	}
	if done := st.finished(host.ID); done.State != "ok" || !strings.Contains(done.Output, "4. Restore the earlier data: done") {
		t.Fatalf("undone: %+v", done)
	}
	if data, _ := os.ReadFile(vaults); string(data) != "before the update" {
		t.Errorf("the data after the undo: %q", data)
	}
	if changes := ran.changes(); len(changes) != 2 || !strings.HasSuffix(changes[0], " stop") || !strings.HasSuffix(changes[1], " up --detach") {
		t.Errorf("it ran %q", changes)
	}
	view, err = st.s.Apps(ctx, host.ID)
	if err != nil || len(view.Apps[0].Points) != 2 || !view.Apps[0].UpdateReady || view.Apps[0].Recipe != older {
		t.Fatalf("%v %+v", err, view)
	}

	job, err = st.s.AppPointRemove(ctx, host.ID, "ada", "vaultwarden", point.ID)
	if err != nil || job.Action != AppPointGone {
		t.Fatalf("%+v %v", job, err)
	}
	if done := st.finished(host.ID); done.State != "ok" {
		t.Fatalf("deleted: %+v", done)
	}
	if view, err = st.s.Apps(ctx, host.ID); err != nil || len(view.Apps[0].Points) != 1 || view.Apps[0].Points[0].Reason != ops.PointUndo {
		t.Errorf("%v %+v", err, view)
	}
}

func TestAnUpdateThatWaitsForTheAgentIsNotHidden(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, c := range []struct {
		state, installed, known string
		behind, ready, waits    bool
	}{
		{ops.AppInstalled, a, a, false, false, false}, // up to date
		{ops.AppInstalled, a, b, false, true, false},  // the agent has the newer recipe too
		{ops.AppInstalled, a, b, true, false, true},   // only this IBRAMENU has it: the agent must be updated first
		{ops.AppInstalled, a, a, true, false, false},  // the agent is the one that is newer
		{ops.AppFailed, a, b, false, false, false},
		{ops.AppRemoved, a, b, true, false, false},
	} {
		if ready, waits := updateState(c.state, c.installed, c.known, c.behind); ready != c.ready || waits != c.waits {
			t.Errorf("%+v: ready %v, waits %v", c, ready, waits)
		}
	}
}

// An app that listens on one address is opened there, and an app that only
// listens on the server itself has no link to open.
func TestAppOnOneAddress(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, _, _ := appHost(t, st, policy.Policy{System: "read-only", Services: "off", Docker: "manage"})
	vault, _ := catalogueApp("vaultwarden")

	plan, err := st.s.AppPlan(ctx, host.ID, "vaultwarden", ops.AppInstall, nil, false)
	if err != nil || !plan.OK || len(plan.Addresses) != 1 || plan.Addresses[0] != "192.0.2.10" {
		t.Fatalf("%v %+v", err, plan)
	}
	local := map[string]string{"BIND_ADDRESS": "127.0.0.1"}
	if _, err := st.s.AppApply(ctx, host.ID, "ada", "vaultwarden", ops.AppInstall, vault.Recipe, local, false); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "ok" {
		t.Fatalf("installed: %+v", done)
	}
	view, err := st.s.Apps(ctx, host.ID)
	if err != nil || len(view.Apps) != 1 || !view.Apps[0].Local || view.Apps[0].Bind != "127.0.0.1" || view.Apps[0].Address != "" || view.Apps[0].WebPort == 0 {
		t.Fatalf("%v %+v", err, view)
	}

	one := map[string]string{"BIND_ADDRESS": "192.0.2.10"}
	if _, err := st.s.AppApply(ctx, host.ID, "ada", "vaultwarden", ops.AppUpdate, vault.Recipe, one, false); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "ok" {
		t.Fatalf("changed: %+v", done)
	}
	view, err = st.s.Apps(ctx, host.ID)
	if err != nil || view.Apps[0].Local || view.Apps[0].Bind != "192.0.2.10" || !strings.HasPrefix(view.Apps[0].Address, "http://192.0.2.10:") {
		t.Fatalf("%v %+v", err, view)
	}
}
