package hostexec

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ibracorp/ibramenu/platform/catalogue"
	"github.com/ibracorp/ibramenu/platform/internal/agent/apps"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// The versions of Vaultwarden that the live test moves between. The newer
// one is whatever the catalogue has.
const olderVaultwarden = "vaultwarden/server:1.32.7"

// TestUpdateAndUndoWithRealDocker installs an older Vaultwarden with the real
// Docker of this machine, updates it as a newer agent would, undoes the
// update, and undoes the undo. Nothing stands in for Docker, the app, its
// health address or the file system.
//
// It runs only on a machine that may be changed: it needs root and Docker,
// and uses /opt/appdata/vaultwarden and port 47431. GitHub runs it. By hand:
//
//	sudo IBRAMENU_THROWAWAY_MACHINE=yes go test ./internal/agent/hostexec -run RealDocker -v
func TestUpdateAndUndoWithRealDocker(t *testing.T) {
	if os.Getenv("IBRAMENU_THROWAWAY_MACHINE") != "yes" {
		t.Skip("it changes this machine: set IBRAMENU_THROWAWAY_MACHINE=yes on one that may be changed")
	}
	if os.Geteuid() != 0 {
		t.Fatal("it needs root, as the agent's root half has")
	}
	const id, data = "vaultwarden", "/opt/appdata/vaultwarden/data"
	for _, dir := range []string{filepath.Join(apps.AppsDir, id), filepath.Join(apps.StateDir, id)} {
		if _, err := os.Lstat(dir); err == nil {
			t.Fatalf("%s exists: this machine has a Vaultwarden, and the test would change it", dir)
		}
	}
	docker := func(args ...string) string {
		out, _ := exec.Command("docker", args...).CombinedOutput()
		return strings.TrimSpace(string(out))
	}
	if docker("ps", "--all", "--quiet", "--filter", "name=^vaultwarden$") != "" {
		t.Fatal("a container named vaultwarden exists on this machine")
	}
	t.Cleanup(func() {
		docker("rm", "--force", "vaultwarden")
		os.RemoveAll(filepath.Join(apps.AppsDir, id))
		os.RemoveAll(filepath.Join(apps.StateDir, id))
	})

	// The catalogue of an older agent, and the one that is built in now.
	var newer, older = fstest.MapFS{}, fstest.MapFS{}
	var newImage string
	for _, name := range []string{"app.yaml", "compose.yaml"} {
		raw, err := fs.ReadFile(catalogue.Apps(), id+"/"+name)
		if err != nil {
			t.Fatal(err)
		}
		newer[id+"/"+name] = &fstest.MapFile{Data: raw}
		for _, line := range strings.Split(string(raw), "\n") {
			if image, ok := strings.CutPrefix(strings.TrimSpace(line), "image: "); ok && name == "compose.yaml" {
				newImage = image
			}
		}
		if name == "compose.yaml" {
			raw = []byte(strings.Replace(string(raw), newImage, olderVaultwarden, 1))
		}
		older[id+"/"+name] = &fstest.MapFile{Data: raw}
	}
	if newImage == "" || newImage == olderVaultwarden {
		t.Fatalf("the catalogue's Vaultwarden is %q: choose an older version for this test", newImage)
	}

	policyFile := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(policyFile, []byte(`{"docker":"manage"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &Executor{Version: "test", PolicyPath: policyFile, Apps: &apps.Manager{Recipes: older}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	// do asks the agent's root half, as IBRAMENU does, and reads the answer.
	do := func(op string, params, answer any) {
		t.Helper()
		req := ops.Request{Op: op}
		if params != nil {
			raw, err := json.Marshal(params)
			if err != nil {
				t.Fatal(err)
			}
			req.Params = raw
		}
		result := e.Do(ctx, req)
		if !result.OK {
			t.Fatalf("%s: %s %s\n%s", op, result.Code, result.Error, result.Data)
		}
		if answer != nil {
			if err := json.Unmarshal(result.Data, answer); err != nil {
				t.Fatalf("%s: %v", op, err)
			}
		}
	}
	// app is what the agent says about Vaultwarden, and the recipe it has now.
	app := func() (ops.App, string) {
		t.Helper()
		var list ops.AppList
		do(ops.AppsList, nil, &list)
		for _, a := range list.Apps {
			if a.ID == id {
				return a, list.Catalogue[id]
			}
		}
		t.Fatal("the agent doesn't list Vaultwarden")
		return ops.App{}, ""
	}
	running := func(image string) {
		t.Helper()
		if got := docker("inspect", "--format", "{{.Config.Image}} {{.State.Running}}", "vaultwarden"); got != image+" true" {
			t.Fatalf("the container is %q, want %s running", got, image)
		}
	}
	there := func(name string, want bool) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(data, name)); (err == nil) != want {
			t.Fatalf("%s in the app's data: there=%v, want %v", name, err == nil, want)
		}
	}
	request := func(mode string, recipes fs.FS) ops.AppRequest {
		print, err := catalogue.Fingerprint(recipes, id)
		if err != nil {
			t.Fatal(err)
		}
		return ops.AppRequest{App: id, Recipe: print, Mode: mode, Values: map[string]string{"WEB_PORT": "47431"}}
	}

	// 1. Install the older version.
	var plan ops.AppPlan
	do(ops.AppsPlan, request(ops.AppInstall, older), &plan)
	if !plan.OK {
		t.Fatalf("the install was refused: %+v", plan.Checks)
	}
	do(ops.AppsApply, request(ops.AppInstall, older), nil)
	running(olderVaultwarden)
	there("db.sqlite3", true)
	if err := os.WriteFile(filepath.Join(data, "made-before-the-update.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if now, has := app(); now.State != ops.AppInstalled || now.Recipe != has || len(now.Points) != 0 {
		t.Fatalf("after the install: %+v", now)
	}

	// 2. A newer agent has a newer recipe: this is what "update available" is read from.
	e.Apps.Recipes = newer
	now, has := app()
	if now.State != ops.AppInstalled || now.Recipe == has || !ops.ValidFingerprint(now.Recipe) {
		t.Fatalf("the agent doesn't say that an update is ready: installed from %s, has %s", now.Recipe, has)
	}

	// 3. Update. A restore point with the data is saved first.
	do(ops.AppsPlan, request(ops.AppUpdate, newer), &plan)
	if !plan.OK {
		t.Fatalf("the update was refused: %+v", plan.Checks)
	}
	do(ops.AppsApply, request(ops.AppUpdate, newer), nil)
	running(newImage)
	now, has = app()
	if now.Recipe != has || len(now.Points) != 1 || !now.Points[0].Data || now.Points[0].Bytes == 0 || now.Points[0].Reason != ops.PointUpdate {
		t.Fatalf("after the update: %+v", now)
	}
	first := now.Points[0].ID
	if err := os.WriteFile(filepath.Join(data, "made-after-the-update.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 4. Undo. The older version runs again with the data it had, and answers.
	do(ops.AppsUndo, ops.AppUndoRequest{App: id, Point: first}, nil)
	running(olderVaultwarden)
	there("db.sqlite3", true)
	there("made-before-the-update.txt", true)
	there("made-after-the-update.txt", false)
	now, has = app()
	if now.State != ops.AppInstalled || now.Recipe == has || len(now.Points) != 2 {
		t.Fatalf("after the undo: %+v", now)
	}

	// 5. Undo the undo: the newer version and what it had are back.
	var undone string
	for _, point := range now.Points {
		if point.Reason == ops.PointUndo {
			undone = point.ID
		}
	}
	if undone == "" {
		t.Fatalf("no restore point was saved before the undo: %+v", now.Points)
	}
	do(ops.AppsUndo, ops.AppUndoRequest{App: id, Point: undone}, nil)
	running(newImage)
	there("made-after-the-update.txt", true)
	if now, has = app(); now.Recipe != has {
		t.Fatalf("after undoing the undo: %+v", now)
	}

	// 6. Remove it with its data, so that the machine is as it was.
	do(ops.AppsRemove, ops.AppRemoveRequest{App: id, DeleteData: true}, nil)
	if got := docker("ps", "--all", "--quiet", "--filter", "name=^vaultwarden$"); got != "" {
		t.Errorf("the container is still there: %s", got)
	}
}
