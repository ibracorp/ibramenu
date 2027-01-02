package apps

import (
	"archive/tar"
	"compress/gzip"
	"context"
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

const database = "/opt/appdata/demo/config/app.db"

// installed returns a host with the demo app installed and data in it.
func installed(t *testing.T) *host {
	t.Helper()
	h := newHost(t)
	if _, err := h.m.Apply(context.Background(), h.request("demo", ops.AppInstall, nil), manage); err != nil {
		t.Fatal(err)
	}
	h.write(database, "made by version 1")
	return h
}

// newer gives the host a newer recipe of the demo app, as a newer agent
// would. Starting it changes the data, as a newer version does.
func (h *host) newer(version string) {
	compose := strings.Replace(demoCompose, "demo:1.0", "demo:"+version, 1)
	h.files["demo/compose.yaml"] = &fstest.MapFile{Data: []byte(compose)}
	h.onRun = func(line string) {
		if strings.HasSuffix(line, "up --detach") && strings.Contains(h.read(StateDir+"/demo/compose.yaml"), "demo:"+version) {
			h.write(database, "changed by version "+version)
		}
	}
}

func (h *host) points(app string) []ops.AppPoint {
	h.t.Helper()
	list, err := h.m.List(context.Background(), policy.Policy{})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, a := range list.Apps {
		if a.ID == app {
			return a.Points
		}
	}
	return nil
}

func TestUndoAnUpdate(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	before, _ := catalogue.Fingerprint(h.files, "demo")
	env := h.read(StateDir + "/demo/.env")
	// What a restore point must bring back exactly.
	if err := os.Chmod(filepath.Join(h.root, database), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("app.db", filepath.Join(h.root, "/opt/appdata/demo/config/current")); err != nil {
		t.Fatal(err)
	}
	h.write("/opt/appdata/demo/config/empty/.keep", "")

	h.newer("2.0")
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err != nil || !plan.OK || !strings.Contains(plan.Checks[len(plan.Checks)-1].Text, "A restore point will be saved before the update") {
		t.Fatalf("%v %+v", err, plan)
	}
	h.calls = nil
	progress, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err != nil {
		t.Fatalf("%v %+v", err, progress)
	}
	// The app is stopped for the copy, and only once the new image is there.
	var order []string
	for _, call := range h.calls {
		for _, word := range []string{"pull", "stop", "up --detach"} {
			if strings.HasSuffix(call, word) {
				order = append(order, word)
			}
		}
	}
	if strings.Join(order, ",") != "pull,stop,up --detach" {
		t.Errorf("order of the docker commands: %q", h.calls)
	}
	if h.read(database) != "changed by version 2.0" {
		t.Fatal("the newer version did not run")
	}
	points := h.points("demo")
	if len(points) != 1 || points[0].Reason != ops.PointUpdate || !points[0].Data || points[0].Bytes == 0 ||
		len(points[0].Images) != 1 || points[0].Images[0] != "example/demo:1.0" {
		t.Fatalf("restore points after the update: %+v", points)
	}
	// Only root reaches the copy.
	dir := filepath.Join(h.root, StateDir, "demo", "points", points[0].ID)
	for _, name := range []string{"", "point.json", "compose.yaml", ".env", "CONFIG_DIR.tar.gz"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: %v %v", name, err, info)
		}
	}

	// Something is added after the update, then the update is undone.
	h.write("/opt/appdata/demo/config/added-later", "x")
	h.calls = nil
	progress, err = h.m.Undo(ctx, ops.AppUndoRequest{App: "demo", Point: points[0].ID})
	if err != nil {
		t.Fatalf("%v %+v", err, progress)
	}
	if h.read(database) != "made by version 1" {
		t.Errorf("the data after the undo: %q", h.read(database))
	}
	if _, err := os.Stat(filepath.Join(h.root, "/opt/appdata/demo/config/added-later")); err == nil {
		t.Error("a file of the newer version is still there")
	}
	if info, err := os.Stat(filepath.Join(h.root, database)); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("the mode of a restored file: %v %v", info, err)
	}
	if target, err := os.Readlink(filepath.Join(h.root, "/opt/appdata/demo/config/current")); err != nil || target != "app.db" {
		t.Errorf("a restored link: %q %v", target, err)
	}
	if h.read("/opt/appdata/demo/config/empty/.keep") != "" || h.read("/opt/appdata/demo/config/settings.yml") != "first: true\n" {
		t.Error("not everything came back")
	}
	if h.read(StateDir+"/demo/compose.yaml") != demoCompose || h.read("/opt/appdata/demo/compose.yaml") != demoCompose {
		t.Error("the earlier compose.yaml was not put back")
	}
	if h.read(StateDir+"/demo/.env") != env {
		t.Error("the settings and passwords are not the earlier ones")
	}
	if h.called(" stop") != 1 || h.called(" up --detach") != 1 || h.called("pull") != 0 {
		t.Errorf("docker commands of the undo: %q", h.calls)
	}
	list, _ := h.m.List(ctx, policy.Policy{})
	if app := list.Apps[0]; app.State != ops.AppInstalled || app.Recipe != before {
		t.Errorf("after the undo: %+v", app)
	}

	// What it had before the undo was saved too, so the undo can be undone.
	points = h.points("demo")
	if len(points) != 2 || points[0].Reason != ops.PointUndo || points[0].Images[0] != "example/demo:2.0" {
		t.Fatalf("restore points after the undo: %+v", points)
	}
	h.onRun = nil
	if _, err := h.m.Undo(ctx, ops.AppUndoRequest{App: "demo", Point: points[0].ID}); err != nil {
		t.Fatal(err)
	}
	if h.read(database) != "changed by version 2.0" || h.read("/opt/appdata/demo/config/added-later") != "x" ||
		!strings.Contains(h.read(StateDir+"/demo/compose.yaml"), "demo:2.0") {
		t.Error("undoing the undo did not bring the newer version back")
	}
	// Never more than the newest two.
	if points = h.points("demo"); len(points) != keepPoints {
		t.Errorf("restore points kept: %+v", points)
	}
}

func TestFailedUpdatePutsTheDataBack(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	h.newer("2.0")
	h.answer = 0 // it changes the data and then does not come up
	progress, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err == nil || !strings.Contains(err.Error(), "running again as it was before") {
		t.Fatalf("%v", err)
	}
	if last := progress.Steps[len(progress.Steps)-1]; last.Name != "Restore the previous version and data" || last.State != ops.StepOK {
		t.Errorf("steps: %+v", progress.Steps)
	}
	if h.read(database) != "made by version 1" {
		t.Errorf("the data after a failed update: %q", h.read(database))
	}
	if h.read(StateDir+"/demo/compose.yaml") != demoCompose || h.state("demo") != ops.AppInstalled {
		t.Error("the app is not as it was")
	}
	// The app is as it was, so nothing is left to undo.
	if points := h.points("demo"); len(points) != 0 {
		t.Errorf("restore points after a failed update: %+v", points)
	}
}

func TestNoRoomForTheCopy(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	h.newer("2.0")
	h.m.Free = func(string) int64 { return 1 << 20 }
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err != nil || plan.OK || !strings.Contains(plan.Checks[len(plan.Checks)-1].Text, "isn't enough free space") {
		t.Fatalf("%v %+v", err, plan)
	}
	h.calls = nil
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage); err == nil {
		t.Fatal("an update without room for the copy was made")
	}
	if h.called("pull") != 0 || h.called("stop") != 0 || h.read(StateDir+"/demo/compose.yaml") != demoCompose {
		t.Errorf("something was changed: %q", h.calls)
	}

	// The person may update without the copy. The app is not stopped for it.
	request := h.request("demo", ops.AppUpdate, nil)
	request.SkipData = true
	plan, err = h.m.Plan(ctx, request, manage)
	if err != nil || !plan.OK || !strings.Contains(plan.Checks[len(plan.Checks)-1].Text, "won't be copied") {
		t.Fatalf("%v %+v", err, plan)
	}
	if _, err := h.m.Apply(ctx, request, manage); err != nil {
		t.Fatal(err)
	}
	points := h.points("demo")
	if h.called(" stop") != 0 || len(points) != 1 || points[0].Data {
		t.Fatalf("calls %q, restore points %+v", h.calls, points)
	}
	// Undoing brings the version back and leaves the data as it is.
	if _, err := h.m.Undo(ctx, ops.AppUndoRequest{App: "demo", Point: points[0].ID}); err != nil {
		t.Fatal(err)
	}
	if h.read(StateDir+"/demo/compose.yaml") != demoCompose || h.read(database) != "changed by version 2.0" {
		t.Error("an undo without a copy of the data")
	}
}

func TestChangingSettingsSavesNoRestorePoint(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	h.calls = nil
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, map[string]string{"WEB_PORT": "8282"}), manage); err != nil {
		t.Fatal(err)
	}
	if h.called(" stop") != 0 || len(h.points("demo")) != 0 {
		t.Errorf("calls %q, restore points %+v", h.calls, h.points("demo"))
	}
}

func TestRestorePointsAreKeptAndDeleted(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	at := time.Unix(1_800_000_000, 0)
	h.m.Now = func() time.Time { at = at.Add(time.Hour); return at }
	for _, version := range []string{"2.0", "3.0", "4.0"} {
		h.newer(version)
		if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage); err != nil {
			t.Fatal(err)
		}
	}
	points := h.points("demo")
	if len(points) != 2 || points[0].Images[0] != "example/demo:3.0" || points[1].Images[0] != "example/demo:2.0" {
		t.Fatalf("restore points after three updates: %+v", points)
	}
	if _, err := h.m.RemovePoint(ctx, ops.AppPointRemoveRequest{App: "demo", Point: points[0].ID}); err != nil {
		t.Fatal(err)
	}
	if left := h.points("demo"); len(left) != 1 || left[0].ID != points[1].ID {
		t.Errorf("after deleting one: %+v", left)
	}
	for _, request := range []ops.AppUndoRequest{
		{App: "demo", Point: points[0].ID},     // deleted
		{App: "demo", Point: "../../previous"}, // not a restore point
		{App: "socket", Point: points[1].ID},   // another app
		{App: "demo", Point: "20270101-000000"},
	} {
		if _, err := h.m.Undo(ctx, request); err == nil {
			t.Errorf("%+v was undone", request)
		}
		if _, err := h.m.RemovePoint(ctx, ops.AppPointRemoveRequest(request)); err == nil {
			t.Errorf("%+v was deleted", request)
		}
	}
	if h.read(database) != "changed by version 4.0" {
		t.Error("a refused undo changed the data")
	}

	// Removing the app with its data removes its restore points.
	if _, err := h.m.Remove(ctx, ops.AppRemoveRequest{App: "demo", DeleteData: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(h.root, StateDir, "demo")); err == nil {
		t.Error("restore points are left of an app that was deleted")
	}
}

// A restore point is made of what the app wrote, so nothing in it may lead
// out of the app's folder, neither when it is saved nor when it is put back.
func TestRestorePointsStayInTheAppsFolder(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	h.write("/etc/secret", "not the app's")
	if err := os.Symlink(filepath.Join(h.root, "/etc"), filepath.Join(h.root, "/opt/appdata/demo/config/outside")); err != nil {
		t.Fatal(err)
	}
	h.newer("2.0")
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage); err != nil {
		t.Fatal(err)
	}
	point := h.points("demo")[0]
	file := filepath.Join(h.root, StateDir, "demo", "points", point.ID, "CONFIG_DIR.tar.gz")
	names := tarNames(t, file)
	if strings.Contains(names, "secret") || !strings.Contains(names, "outside") {
		t.Errorf("the copy followed a link out of the folder: %s", names)
	}

	// A copy that someone tampered with can't write outside either.
	out, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	zip := gzip.NewWriter(out)
	tw := tar.NewWriter(zip)
	for _, name := range []string{"fine", "../../../../etc/planted"} {
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: 1})
		tw.Write([]byte("x"))
	}
	tw.Close()
	zip.Close()
	out.Close()
	if _, err := h.m.Undo(ctx, ops.AppUndoRequest{App: "demo", Point: point.ID}); err == nil || !strings.Contains(err.Error(), "running again as it was before the undo") {
		t.Fatalf("%v", err)
	}
	if _, err := os.Stat(filepath.Join(h.root, "/etc/planted")); err == nil {
		t.Error("a file was written outside the app's folder")
	}
	// The undo failed half way, and what was there before it is back.
	if h.read(database) != "changed by version 2.0" || !strings.Contains(h.read(StateDir+"/demo/compose.yaml"), "demo:2.0") || h.state("demo") != ops.AppInstalled {
		t.Error("a failed undo did not put back what was there")
	}
}

func tarNames(t *testing.T, file string) string {
	t.Helper()
	in, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	zip, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	tr := tar.NewReader(zip)
	for {
		header, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, header.Name)
	}
	return strings.Join(names, " ")
}

// A recipe that was only reworded is no update: nothing is stopped, copied
// or saved, and the app is not said to be on an older recipe.
func TestRewordedRecipeIsNoUpdate(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	before, _ := h.m.List(ctx, policy.Policy{})
	h.files["demo/app.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(demoApp, "label: Media folder", "label: Folder with your media", 1))}
	if _, problems := catalogue.LoadAll(h.files); len(problems) > 0 {
		t.Fatal(problems)
	}
	after, _ := h.m.List(ctx, policy.Policy{})
	if before.Catalogue["demo"] == after.Catalogue["demo"] {
		t.Fatal("the recipe's own fingerprint didn't change")
	}
	runs, _ := catalogue.RunFingerprint(h.files, "demo")
	if got := after.Apps[0].Runs; got == "" || got != runs || got != before.Apps[0].Runs {
		t.Fatalf("what the app runs: %q, and the recipe of today: %q", got, runs)
	}
	h.calls = nil
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err != nil || !plan.OK {
		t.Fatalf("%v %+v", err, plan)
	}
	for _, check := range plan.Checks {
		if strings.Contains(check.Text, "restore point") {
			t.Errorf("a reworded recipe saves a restore point: %s", check.Text)
		}
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage); err != nil {
		t.Fatal(err)
	}
	if h.called(" stop") != 0 || len(h.points("demo")) != 0 {
		t.Errorf("calls %q, restore points %+v", h.calls, h.points("demo"))
	}
}

// A record from an agent that didn't write down what a recipe runs: on
// today's recipe it is up to date, on another one it has an update.
func TestRecordsFromAnOlderAgent(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	record := StateDir + "/demo/app.json"
	runs, _ := catalogue.RunFingerprint(h.files, "demo")
	old := strings.Replace(h.read(record), `"runs": "`+runs+`",`, "", 1)
	if strings.Contains(old, runs) {
		t.Fatalf("the record still says what it runs: %s", old)
	}
	h.write(record, old)
	if list, _ := h.m.List(ctx, policy.Policy{}); list.Apps[0].Runs != runs {
		t.Errorf("on today's recipe, it runs %q", list.Apps[0].Runs)
	}
	h.newer("2.0")
	if list, _ := h.m.List(ctx, policy.Policy{}); list.Apps[0].Runs != "" {
		t.Errorf("on an older recipe, nobody knows what it ran: %q", list.Apps[0].Runs)
	}
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err != nil || !plan.OK || !strings.Contains(plan.Checks[len(plan.Checks)-1].Text, "A restore point will be saved before the update") {
		t.Fatalf("%v %+v", err, plan)
	}
}

// A recipe that changes what is written, with the same images, can't turn
// the data into something the current version doesn't read. The app is not
// stopped for a copy.
func TestSameImagesNeedNoCopy(t *testing.T) {
	h := installed(t)
	ctx := context.Background()
	h.files["demo/app.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(demoApp, "start_seconds: 30", "start_seconds: 60", 1))}
	h.calls = nil
	plan, err := h.m.Plan(ctx, h.request("demo", ops.AppUpdate, nil), manage)
	if err != nil || !plan.OK || !strings.Contains(plan.Checks[len(plan.Checks)-1].Text, "keeps the version it has") {
		t.Fatalf("%v %+v", err, plan)
	}
	if _, err := h.m.Apply(ctx, h.request("demo", ops.AppUpdate, nil), manage); err != nil {
		t.Fatal(err)
	}
	points := h.points("demo")
	if h.called(" stop") != 0 || len(points) != 1 || points[0].Data {
		t.Errorf("calls %q, restore points %+v", h.calls, points)
	}
	if h.read(database) != "made by version 1" {
		t.Error("the data was touched")
	}
}
