package hostexec

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/apps"
	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec/dockertest"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// withDocker returns an executor whose host has a Docker service.
func withDocker(t *testing.T, level string) (*Executor, *dockertest.Fake, *[]string) {
	t.Helper()
	e, _ := executor(t, `{"docker":"`+level+`"}`)
	fake, stop, err := dockertest.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	e.DockerSocket = fake.Socket
	ran := &[]string{}
	e.RunDocker = func(_ context.Context, args ...string) ([]byte, error) {
		*ran = append(*ran, strings.Join(args, " "))
		word := "up"
		if slices.Contains(args, "pull") {
			word = "pull"
		}
		return []byte("ran " + word + "\n"), nil
	}
	e.Run = func(_ context.Context, name string, args ...string) ([]byte, error) { return []byte("2.29.7\n"), nil }
	return e, fake, ran
}

func ask(t *testing.T, e *Executor, op, params string, into any) ops.Result {
	t.Helper()
	req := ops.Request{Op: op}
	if params != "" {
		req.Params = json.RawMessage(params)
	}
	res := e.Do(t.Context(), req)
	if into != nil {
		if !res.OK {
			t.Fatalf("%s: %+v", op, res)
		}
		if err := json.Unmarshal(res.Data, into); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
	}
	return res
}

func TestDockerNeedsTheHostsLeave(t *testing.T) {
	e, fake, ran := withDocker(t, "off")
	for _, op := range []string{ops.DockerInfo, ops.DockerContainers, ops.DockerImages, ops.DockerImageCheck} {
		if res := ask(t, e, op, "", nil); res.OK || res.Code != ops.CodeRefused {
			t.Errorf("%s with Docker off: %+v", op, res)
		}
	}
	e, fake2, ran2 := withDocker(t, "read-only")
	for op, params := range map[string]string{
		ops.DockerContainerAct:  `{"id":"` + dockertest.IDWeb + `","action":"stop"}`,
		ops.DockerProjectAct:    `{"project":"demo","action":"stop"}`,
		ops.DockerProjectUpdate: `{"project":"demo","images":[{"image":"nginx:1.27","digest":"` + dockertest.DigestNew + `"}]}`,
	} {
		if res := ask(t, e, op, params, nil); res.OK || res.Code != ops.CodeRefused || !strings.Contains(res.Error, `needs "manage"`) {
			t.Errorf("%s on a read-only host: %+v", op, res)
		}
	}
	if len(fake.Calls())+len(fake2.Calls())+len(*ran)+len(*ran2) != 0 {
		t.Errorf("Docker was asked: %v %v", fake.Calls(), fake2.Calls())
	}
}

func TestDockerRefusesWhatIsNotAnID(t *testing.T) {
	e, fake, _ := withDocker(t, "manage")
	for _, test := range []struct{ op, params string }{
		{ops.DockerContainer, `{"id":"demo-web-1"}`},
		{ops.DockerContainer, `{"id":"../images/json"}`},
		{ops.DockerContainer, `{"id":"` + dockertest.IDWeb + `","extra":1}`},
		{ops.DockerContainer, ``},
		{ops.DockerLogs, `{"id":"` + dockertest.IDWeb + `/../../info","lines":10}`},
		{ops.DockerLogs, `{"id":"` + dockertest.IDWeb + `","lines":100000}`},
		{ops.DockerContainerAct, `{"id":"` + dockertest.IDWeb + `","action":"kill"}`},
		{ops.DockerContainerAct, `{"id":"` + dockertest.IDWeb + `?force=1","action":"stop"}`},
		{ops.DockerContainerAct, `{"id":"` + dockertest.IDWeb + `","action":"../json"}`},
		{ops.DockerProjectAct, `{"project":"demo,other","action":"stop"}`},
		{ops.DockerProjectAct, `{"project":"-rf","action":"stop"}`},
		{ops.DockerProjectUpdate, `{"project":"demo","images":[]}`},
		{ops.DockerProjectUpdate, `{"project":"demo","images":[{"image":"--privileged","digest":"` + dockertest.DigestNew + `"}]}`},
		{ops.DockerProjectUpdate, `{"project":"demo","images":[{"image":"nginx:1.27","digest":"latest"}]}`},
		{ops.DockerProjectUpdate, `{"project":"demo","images":[{"image":"nginx@` + dockertest.DigestNew + `","digest":"` + dockertest.DigestNew + `"}]}`},
		{ops.DockerContainers, `{"all":true}`},
	} {
		if res := ask(t, e, test.op, test.params, nil); res.OK || res.Code != ops.CodeInvalid {
			t.Errorf("%s %s: %+v", test.op, test.params, res)
		}
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("Docker was asked: %v", calls)
	}
}

func TestDockerInfo(t *testing.T) {
	e, _, _ := withDocker(t, "read-only")
	var facts ops.DockerFacts
	ask(t, e, ops.DockerInfo, "", &facts)
	if facts != (ops.DockerFacts{Installed: true, Running: true, Version: "27.3.1", StorageDriver: "overlay2", RootDir: "/var/lib/docker",
		Compose: "2.29.7", Containers: 3, ContainersRunning: 2, Images: 4}) {
		t.Errorf("got %+v", facts)
	}

	// A socket that nothing answers on.
	os.Remove(e.DockerSocket)
	os.WriteFile(e.DockerSocket, nil, 0o600)
	e2, _ := executor(t, `{"docker":"read-only"}`)
	e2.DockerSocket = e.DockerSocket
	facts = ops.DockerFacts{}
	ask(t, e2, ops.DockerInfo, "", &facts)
	if facts != (ops.DockerFacts{Installed: true}) {
		t.Errorf("a dead socket: %+v", facts)
	}
	// No socket at all.
	e2.DockerSocket = filepath.Join(t.TempDir(), "none.sock")
	facts = ops.DockerFacts{Installed: true}
	ask(t, e2, ops.DockerInfo, "", &facts)
	if facts != (ops.DockerFacts{}) {
		t.Errorf("no socket: %+v", facts)
	}
	if res := ask(t, e2, ops.DockerContainers, "", nil); res.OK || res.Code != ops.CodeFailed || !strings.Contains(res.Error, "isn't installed") {
		t.Errorf("containers without Docker: %+v", res)
	}
}

func TestDockerContainers(t *testing.T) {
	e, _, _ := withDocker(t, "read-only")
	var list ops.ContainerList
	ask(t, e, ops.DockerContainers, "", &list)
	if len(list.Containers) != 3 || list.Cut {
		t.Fatalf("got %+v", list)
	}
	web, db, one := list.Containers[0], list.Containers[1], list.Containers[2]
	if web.Name != "demo-web-1" || web.Health != "unhealthy" || web.Project != "demo" || web.Service != "web" ||
		!strings.HasSuffix(web.ProjectFiles, "compose.yaml") || len(web.Ports) != 2 || web.Ports[0] != (ops.Port{HostIP: "0.0.0.0", Public: 8080, Private: 80, Type: "tcp"}) ||
		len(web.Networks) != 1 || web.Networks[0] != "demo_default" {
		t.Errorf("web: %+v", web)
	}
	if db.Health != "healthy" || one.Health != "" || one.Project != "" || one.State != "exited" {
		t.Errorf("db %+v, alone %+v", db, one)
	}
}

func TestDockerContainerLeavesOutSecrets(t *testing.T) {
	e, _, _ := withDocker(t, "read-only")
	var d ops.ContainerDetail
	res := ask(t, e, ops.DockerContainer, `{"id":"`+dockertest.IDWeb+`"}`, &d)
	if strings.Contains(string(res.Data), "hunter2") || strings.Contains(string(res.Data), "secret-command") {
		t.Errorf("the environment or the command got out: %s", res.Data)
	}
	if d.Name != "demo-web-1" || d.Image != "nginx:1.27" || d.ExitCode != 137 || !d.OOMKilled || d.Restarts != 7 || d.RestartPolicy != "unless-stopped" ||
		d.Health != "unhealthy" || d.FailingChecks != 4 || d.HealthOutput != "connection refused" || !d.Privileged || !d.DockerSocket ||
		d.FinishedAt != "" || d.StartedAt == "" || d.Created != 1767323045 || len(d.Mounts) != 2 || len(d.Ports) != 2 {
		t.Errorf("got %+v", d)
	}
	if d.Mounts[1] != (ops.Mount{Type: "volume", Source: "demo_data", Destination: "/data", ReadOnly: true}) ||
		d.Ports[0] != (ops.Port{HostIP: "0.0.0.0", Public: 8080, Private: 80, Type: "tcp"}) || d.Ports[1] != (ops.Port{Private: 443, Type: "tcp"}) {
		t.Errorf("mounts %+v, ports %+v", d.Mounts, d.Ports)
	}
	if res := ask(t, e, ops.DockerContainer, `{"id":"dddddddddddd"}`, nil); res.OK || res.Code != ops.CodeFailed || !strings.Contains(res.Error, "No such container") {
		t.Errorf("a container that is gone: %+v", res)
	}
}

func TestDockerLogs(t *testing.T) {
	e, fake, _ := withDocker(t, "read-only")
	var log ops.ContainerLog
	ask(t, e, ops.DockerLogs, `{"id":"`+dockertest.IDWeb+`","lines":50}`, &log)
	if log.Text != "2026-01-02T03:04:05Z out line\n2026-01-02T03:04:06Z error line\n" || log.Cut {
		t.Errorf("got %+v", log)
	}
	if calls := fake.Calls(); !strings.Contains(calls[len(calls)-1], "tail=50") {
		t.Errorf("asked %v", calls)
	}
	fake.TTY = true
	ask(t, e, ops.DockerLogs, `{"id":"`+dockertest.IDWeb+`","lines":50}`, &log)
	if log.Text != "plain line\n" {
		t.Errorf("with a terminal: %+v", log)
	}
}

func TestTailKeepsTheEnd(t *testing.T) {
	kept := &tail{max: 20}
	for i := range 100 {
		fmt.Fprintf(kept, "line %d\n", i)
	}
	text, cut := kept.text()
	if !cut || !strings.HasSuffix(text, "line 98\nline 99\n") || !strings.HasPrefix(text, "line ") || len(text) > 20 {
		t.Errorf("got %q %v", text, cut)
	}
}

func TestDockerImagesNetworksVolumes(t *testing.T) {
	e, _, _ := withDocker(t, "read-only")
	var images ops.ImageList
	ask(t, e, ops.DockerImages, "", &images)
	if len(images.Images) != 2 || images.Images[0].Tags[0] != "nginx:1.27" || images.Images[0].UsedBy[0] != "demo-web-1" ||
		len(images.Images[1].Tags) != 0 || len(images.Images[1].UsedBy) != 0 {
		t.Errorf("images: %+v", images)
	}
	var networks ops.NetworkList
	ask(t, e, ops.DockerNetworks, "", &networks)
	if len(networks.Networks) != 1 || networks.Networks[0].Subnets[0] != "172.20.0.0/16" || strings.Join(networks.Networks[0].UsedBy, ",") != "demo-db-1,demo-web-1" {
		t.Errorf("networks: %+v", networks)
	}
	var volumes ops.VolumeList
	ask(t, e, ops.DockerVolumes, "", &volumes)
	if len(volumes.Volumes) != 1 || volumes.Volumes[0].Name != "demo_data" || volumes.Volumes[0].UsedBy[0] != "demo-web-1" {
		t.Errorf("volumes: %+v", volumes)
	}
}

func TestDockerImageCheck(t *testing.T) {
	e, _, _ := withDocker(t, "read-only")
	var check ops.ImageCheck
	ask(t, e, ops.DockerImageCheck, "", &check)
	got := map[string]ops.ImageState{}
	for _, image := range check.Images {
		got[image.Image] = image
	}
	if len(got) != 3 || got["nginx:1.27"].State != "update" || got["nginx:1.27"].Digest != dockertest.DigestNew || got["nginx:1.27"].Projects[0] != "demo" ||
		got["postgres:17"].State != "current" || got["local/built:1"].State != "unknown" || !strings.Contains(got["local/built:1"].Detail, "built on this server") {
		t.Errorf("got %+v", check)
	}
}

func TestDockerContainerAct(t *testing.T) {
	e, fake, _ := withDocker(t, "manage")
	var outcome ops.Outcome
	ask(t, e, ops.DockerContainerAct, `{"id":"`+dockertest.IDWeb+`","action":"stop"}`, &outcome)
	if outcome.Output != "demo-web-1 was stopped. demo-web-1 is now exited (exit code 137).\n" || fake.StateOf(dockertest.IDWeb) != "exited" {
		t.Errorf("got %q", outcome.Output)
	}
	ask(t, e, ops.DockerContainerAct, `{"id":"`+dockertest.IDWeb+`","action":"start"}`, &outcome)
	if fake.StateOf(dockertest.IDWeb) != "running" {
		t.Errorf("got %q", outcome.Output)
	}
	// Docker's refusal comes back in its own words.
	if res := ask(t, e, ops.DockerContainerAct, `{"id":"`+dockertest.IDDB+`","action":"stop"}`, nil); res.OK || res.Code != ops.CodeFailed ||
		!strings.Contains(res.Error, "demo-db-1 wasn't stopped: Docker said: cannot stop container") {
		t.Errorf("got %+v", res)
	}
}

func TestDockerProjectAct(t *testing.T) {
	e, fake, _ := withDocker(t, "manage")
	var outcome ops.Outcome
	ask(t, e, ops.DockerProjectAct, `{"project":"demo","action":"restart"}`, &outcome)
	var acted []string
	for _, call := range fake.Calls() {
		if strings.HasPrefix(call, "POST ") {
			acted = append(acted, call)
		}
	}
	// The oldest first, and never the container that is not in the project.
	if strings.Join(acted, " ") != "POST /containers/"+dockertest.IDDB+"/restart POST /containers/"+dockertest.IDWeb+"/restart" {
		t.Errorf("acted on %v", acted)
	}
	// Stopping goes the other way round, and says which one did not stop.
	res := ask(t, e, ops.DockerProjectAct, `{"project":"demo","action":"stop"}`, nil)
	json.Unmarshal(res.Data, &outcome)
	if res.OK || !strings.Contains(res.Error, "1 of the 2 containers in demo couldn't be stopped") ||
		outcome.Output != "demo-web-1 is now exited (exit code 137)\ndemo-db-1 wasn't stopped: Docker said: cannot stop container\n" {
		t.Errorf("got %+v %q", res, outcome.Output)
	}
	if res := ask(t, e, ops.DockerProjectAct, `{"project":"other","action":"stop"}`, nil); res.OK || res.Code != ops.CodeRefused {
		t.Errorf("a project that is not there: %+v", res)
	}
}

func TestRemoveUnusedImages(t *testing.T) {
	e, fake, _ := withDocker(t, "manage")
	e.Apps = &apps.Manager{Root: e.Root}
	id := func(letter string) string { return "sha256:" + strings.Repeat(letter, 64) }
	fake.Images = []map[string]any{
		{"Id": "sha256:web", "RepoTags": []string{"nginx:1.27"}, "Size": 1000},                             // a container uses it
		{"Id": id("a"), "RepoTags": []string{"nginx:1.25", "registry.example/nginx:old"}, "Size": 1 << 30}, // unused, two names
		{"Id": id("b"), "RepoTags": []string{"<none>:<none>"}, "Size": 1 << 29},                            // left over
		{"Id": id("c"), "RepoTags": []string{"louislam/uptime-kuma:1.23.16"}, "Size": 5000},                // a restore point goes back to it
		{"Id": id("d"), "RepoTags": []string{"busybox:1"}, "Size": 7},                                      // Docker refuses
	}
	fake.Stuck = map[string]string{"busybox:1": "conflict: image is being used by running container 123"}
	point := filepath.Join(e.Root, apps.StateDir, "uptime-kuma/points/20270101-120000")
	if err := os.MkdirAll(point, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(point, "point.json"),
		[]byte(`{"id":"20270101-120000","app":"uptime-kuma","images":["docker.io/louislam/uptime-kuma:1.23.16"],"complete":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var list ops.ImageList
	if res := ask(t, e, ops.DockerImages, "", &list); !res.OK {
		t.Fatalf("%+v", res)
	}
	var unused []string
	for _, image := range list.Images {
		if image.Unused() {
			unused = append(unused, image.ID[7:8])
		}
	}
	if got := strings.Join(unused, ""); got != "abd" || list.Images[3].KeptFor != "uptime-kuma" {
		t.Fatalf("unused %q, kept for %q", got, list.Images[3].KeptFor)
	}

	for _, bad := range []string{`{"ids":[]}`, `{"ids":["nginx:1.27"]}`, `{"ids":["` + id("a") + `","` + id("a") + `"]}`} {
		if res := ask(t, e, ops.DockerImagesRemove, bad, nil); res.OK || res.Code != ops.CodeInvalid {
			t.Errorf("%s: %+v", bad, res)
		}
	}
	// Everything is asked for, also what must stay and what no longer exists.
	var outcome ops.Outcome
	all := `{"ids":["` + strings.Join([]string{id("a"), id("b"), id("c"), id("d"), id("e")}, `","`) + `"]}`
	if res := ask(t, e, ops.DockerImagesRemove, all, &outcome); !res.OK {
		t.Fatalf("%+v", res)
	}
	if want := []string{"nginx:1.25", "registry.example/nginx:old", id("b")}; !slices.Equal(fake.Removed, want) {
		t.Errorf("removed %q, want %q", fake.Removed, want)
	}
	for _, line := range []string{"Removed nginx:1.25.", "Removed " + id("b")[:19] + ".", "Kept louislam/uptime-kuma:1.23.16: a restore point of uptime-kuma goes back to it.",
		"Kept busybox:1: Docker said: conflict: image is being used by running container 123.", "is gone already.", "2 removed, 2 kept. Images share parts, so up to 1.5 GB was freed."} {
		if !strings.Contains(outcome.Output, line) {
			t.Errorf("no %q in:\n%s", line, outcome.Output)
		}
	}
	e2, _, _ := withDocker(t, "read-only")
	if res := ask(t, e2, ops.DockerImagesRemove, `{"ids":["`+id("a")+`"]}`, nil); res.OK || res.Code != ops.CodeRefused {
		t.Errorf("with read-only: %+v", res)
	}
}

func TestDockerProjectUpdate(t *testing.T) {
	e, fake, ran := withDocker(t, "manage")
	update := func(image, digest string) ops.Result {
		return ask(t, e, ops.DockerProjectUpdate, `{"project":"demo","images":[{"image":"`+image+`","digest":"`+digest+`"}]}`, nil)
	}
	// Not what the registry has now, an image of another container, and an
	// image that no container has.
	for _, test := range []struct{ image, digest, text string }{
		{"nginx:1.27", dockertest.DigestOld, "has changed since it was approved"},
		{"local/built:1", dockertest.DigestNew, "no container of demo uses the image"},
		{"alpine:3", dockertest.DigestNew, "no container of demo uses the image"},
	} {
		if res := update(test.image, test.digest); res.OK || res.Code != ops.CodeRefused || !strings.Contains(res.Error, test.text) {
			t.Errorf("%s: %+v", test.image, res)
		}
	}
	if len(*ran) != 0 {
		t.Fatalf("it ran %v", *ran)
	}

	// Compose is content, and the container is not well afterwards: that
	// is not "updated".
	e.Settle = time.Millisecond
	file := filepath.Join(fake.Dir, "compose.yaml")
	start := "compose --ansi never --progress plain --project-name demo --project-directory " + fake.Dir + " --file " + file
	var outcome ops.Outcome
	for _, test := range []struct{ state, status, want string }{
		{"running", "", "demo-web-1 fails its health check"},
		{"restarting", "Restarting (1) 2 seconds ago", "demo-web-1 keeps restarting"},
		{"exited", "Exited (127) 5 seconds ago", "demo-web-1 stopped with an error: Exited (127)"},
	} {
		fake.SetState(dockertest.IDWeb, test.state, test.status)
		*ran = nil
		res := update("nginx:1.27", dockertest.DigestNew)
		json.Unmarshal(res.Data, &outcome)
		if res.OK || res.Code != ops.CodeFailed || !strings.Contains(res.Error, test.want) || len(*ran) != 2 || !strings.Contains(outcome.Output, "ran up\n\nAfter") {
			t.Errorf("status %q: %+v", test.status, res)
		}
	}
	// A container that did its work and ended is fine, and so is one that is up.
	fake.SetState(dockertest.IDWeb, "exited", "Exited (0) 5 seconds ago")
	if res := update("nginx:1.27", dockertest.DigestNew); !res.OK {
		t.Errorf("ended without an error: %+v", res)
	}
	fake.SetState(dockertest.IDWeb, "running", "Up 19 seconds (health: starting)")
	*ran = nil
	res := update("nginx:1.27", dockertest.DigestNew)
	json.Unmarshal(res.Data, &outcome)
	if !res.OK || len(*ran) != 2 || (*ran)[0] != start+" pull -- web" || (*ran)[1] != start+" up --detach -- web" || outcome.Output != "ran pull\nran up\n" {
		t.Errorf("got %+v, ran %q", res, *ran)
	}

	// The project's file is gone: Compose is not started.
	*ran = nil
	os.Remove(file)
	if res := update("nginx:1.27", dockertest.DigestNew); res.OK || res.Code != ops.CodeRefused || !strings.Contains(res.Error, "is no longer there") || len(*ran) != 0 {
		t.Errorf("without the file: %+v, ran %v", res, *ran)
	}
}
