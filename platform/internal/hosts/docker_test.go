package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec/dockertest"
	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

// dockerHost adds a connected server with a Docker service on it.
func dockerHost(t *testing.T, st *site, level string) (Host, *dockertest.Fake, *commands) {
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
	ex := fakeHost(t, &policy.Policy{System: "read-only", Services: "off", Docker: level})
	ex.DockerSocket = fake.Socket
	ex.RunDocker = func(_ context.Context, args ...string) ([]byte, error) {
		ran.add(strings.Join(args, " "))
		return []byte(" Container demo-web-1 \x1b[32mStarted\x1b[0m\n"), nil
	}
	st.run(key, ex)
	return st.wait(func(h Host) bool { return h.Connected && h.Limits != nil && h.Limits.Docker == level }), fake, ran
}

func TestDockerView(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, _, _ := dockerHost(t, st, "read-only")

	view, err := st.s.Docker(ctx, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Facts.Installed || !view.Facts.Running || view.Facts.Version != "27.3.1" || len(view.Containers) != 3 {
		t.Fatalf("view: %+v", view)
	}
	// The project's containers by name, then the one without a project.
	if names := []string{view.Containers[0].Name, view.Containers[1].Name, view.Containers[2].Name}; !slices.Equal(names, []string{"demo-db-1", "demo-web-1", "alone"}) {
		t.Errorf("order: %v", names)
	}
	if web := view.Containers[1]; web.Project != "demo" || web.Health != "unhealthy" || web.State != "running" || len(web.Ports) != 2 {
		t.Errorf("web: %+v", web)
	}

	detail, err := st.s.DockerContainer(ctx, host.ID, dockertest.IDWeb[:12])
	if err != nil || detail.ID != dockertest.IDWeb || detail.Name != "demo-web-1" || !detail.DockerSocket || detail.HealthOutput != "connection refused" {
		t.Errorf("detail: %+v, %v", detail, err)
	}
	log, err := st.s.DockerLog(ctx, host.ID, dockertest.IDWeb, 100)
	if err != nil || !strings.Contains(log.Text, "out line\n") || !strings.Contains(log.Text, "error line\n") {
		t.Errorf("log: %+v, %v", log, err)
	}
	images, err := st.s.DockerImages(ctx, host.ID)
	if err != nil || len(images.Images) != 2 || images.Images[0].Size != 2000 {
		t.Errorf("images, largest first: %+v, %v", images, err)
	}
	if networks, err := st.s.DockerNetworks(ctx, host.ID); err != nil || len(networks.Networks) != 1 {
		t.Errorf("networks: %+v, %v", networks, err)
	}
	if volumes, err := st.s.DockerVolumes(ctx, host.ID); err != nil || len(volumes.Volumes) != 1 {
		t.Errorf("volumes: %+v, %v", volumes, err)
	}
	check, err := st.s.DockerImageCheck(ctx, host.ID)
	if err != nil || len(check.Images) != 3 || check.Images[0].Image != "nginx:1.27" || check.Images[0].State != "update" ||
		check.Images[0].Digest != dockertest.DigestNew || check.Images[1].State != "unknown" || check.Images[2].State != "current" {
		t.Errorf("image check, updates first: %+v, %v", check, err)
	}

	// What is not an ID never reaches the server.
	for _, id := range []string{"demo-web-1", "../info", ""} {
		if _, err := st.s.DockerContainer(ctx, host.ID, id); !errors.Is(err, errContainer) || !ForPerson(err) {
			t.Errorf("container %q: %v", id, err)
		}
		if _, err := st.s.DockerLog(ctx, host.ID, id, 10); !errors.Is(err, errContainer) {
			t.Errorf("log of %q: %v", id, err)
		}
	}
}

func TestDockerIsNotInstalled(t *testing.T) {
	st := newSite(t)
	host, fake, _ := dockerHost(t, st, "read-only")
	// The socket goes away, as on a server without Docker.
	if err := removeSocket(fake); err != nil {
		t.Fatal(err)
	}
	view, err := st.s.Docker(t.Context(), host.ID)
	if err != nil || view.Facts.Installed || view.Containers == nil || len(view.Containers) != 0 {
		t.Errorf("view: %+v, %v", view, err)
	}
}

func TestAReadOnlyServerKeepsItsContainers(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, fake, ran := dockerHost(t, st, "read-only")
	var no NotAllowed
	if _, err := st.s.DockerContainerAct(ctx, host.ID, "ada", dockertest.IDWeb, "stop"); !errors.As(err, &no) || no.Area != ops.Docker {
		t.Errorf("stop: %v", err)
	}
	if _, err := st.s.DockerProjectAct(ctx, host.ID, "ada", "demo", "stop"); !errors.As(err, &no) {
		t.Errorf("stop the project: %v", err)
	}
	if _, err := st.s.DockerProjectUpdate(ctx, host.ID, "ada", "demo", []ops.ApprovedImage{{Image: "nginx:1.27", Digest: dockertest.DigestNew}}); !errors.As(err, &no) {
		t.Errorf("update: %v", err)
	}
	if !strings.Contains(no.Error(), "ibramenu-agent allow docker=manage") {
		t.Errorf("for the person: %q", no.Error())
	}
	if jobs, _ := st.s.Jobs(ctx, host.ID); len(jobs) != 0 || fake.StateOf(dockertest.IDWeb) != "running" || len(ran.changes()) != 0 {
		t.Errorf("jobs %+v", jobs)
	}
	if got := strings.Join(st.auditLines(), "\n"); !strings.Contains(got, "ada | stop container | media: demo-web-1 | refused") ||
		!strings.Contains(got, "ada | stop Compose project | media: demo | refused") {
		t.Errorf("audit log:\n%s", got)
	}
}

func TestDockerChanges(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, fake, ran := dockerHost(t, st, "manage")

	// A shortened ID is made whole, and the record names the container.
	job, err := st.s.DockerContainerAct(ctx, host.ID, "ada", dockertest.IDWeb[:12], "stop")
	if err != nil || job.Action != DockerStop || job.Subject != "demo-web-1" {
		t.Fatalf("stop: %+v, %v", job, err)
	}
	if done := st.finished(host.ID); done.State != "ok" || !strings.Contains(done.Output, "demo-web-1 was stopped") || fake.StateOf(dockertest.IDWeb) != "exited" {
		t.Errorf("stopped: %+v", done)
	}
	if !slices.Contains(fake.Calls(), "POST /containers/"+dockertest.IDWeb+"/stop") {
		t.Errorf("Docker was asked %v", fake.Calls())
	}

	// What Docker refuses is a failed job, in Docker's words.
	if _, err := st.s.DockerContainerAct(ctx, host.ID, "ada", dockertest.IDDB, "stop"); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "failed" || !strings.Contains(done.Detail, "cannot stop container") {
		t.Errorf("a stop that Docker refuses: %+v", done)
	}

	if _, err := st.s.DockerProjectAct(ctx, host.ID, "ada", "demo", "start"); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "ok" || done.Action != DockerProjectStart || fake.StateOf(dockertest.IDWeb) != "running" ||
		fake.StateOf(dockertest.IDOne) != "exited" {
		t.Errorf("start the project: %+v", done)
	}

	// An update whose container is not well afterwards has failed.
	if _, err = st.s.DockerProjectUpdate(ctx, host.ID, "ada", "demo", []ops.ApprovedImage{{Image: "nginx:1.27", Digest: dockertest.DigestNew}}); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "failed" || !strings.Contains(done.Detail, "demo-web-1 fails its health check") {
		t.Errorf("an update that leaves an unhealthy container: %+v", done)
	}
	ran.mu.Lock()
	ran.list = nil
	ran.mu.Unlock()
	fake.SetState(dockertest.IDWeb, "running", "Up 20 seconds")
	job, err = st.s.DockerProjectUpdate(ctx, host.ID, "ada", "demo", []ops.ApprovedImage{{Image: "nginx:1.27", Digest: dockertest.DigestNew}})
	if err != nil || job.Subject != "demo: nginx:1.27" {
		t.Fatalf("update: %+v, %v", job, err)
	}
	// What a terminal would act on is taken out of the output.
	if done := st.finished(host.ID); done.State != "ok" || !strings.Contains(done.Output, "demo-web-1 [32mStarted[0m") {
		t.Errorf("updated: %+v", done)
	}
	if changes := ran.changes(); len(changes) != 2 || !strings.HasSuffix(changes[0], " pull -- web") || !strings.HasSuffix(changes[1], " up --detach -- web") {
		t.Errorf("it ran %q", changes)
	}
	// An approval that the registry no longer matches changes nothing.
	if _, err := st.s.DockerProjectUpdate(ctx, host.ID, "ada", "demo", []ops.ApprovedImage{{Image: "nginx:1.27", Digest: dockertest.DigestOld}}); err != nil {
		t.Fatal(err)
	}
	if done := st.finished(host.ID); done.State != "failed" || !strings.Contains(done.Detail, "The server refused") || len(ran.changes()) != 2 {
		t.Errorf("a stale approval: %+v", done)
	}

	for _, test := range []struct {
		name string
		err  error
		do   func() (Job, error)
	}{
		{"a name for an ID", errContainer, func() (Job, error) { return st.s.DockerContainerAct(ctx, host.ID, "ada", "demo-web-1", "stop") }},
		{"an action that is not offered", errAction, func() (Job, error) { return st.s.DockerContainerAct(ctx, host.ID, "ada", dockertest.IDWeb, "kill") }},
		{"a project name that is none", errProject, func() (Job, error) { return st.s.DockerProjectAct(ctx, host.ID, "ada", "--all", "stop") }},
		{"no images", errImages, func() (Job, error) { return st.s.DockerProjectUpdate(ctx, host.ID, "ada", "demo", nil) }},
		{"an image by its tag only", errImages, func() (Job, error) {
			return st.s.DockerProjectUpdate(ctx, host.ID, "ada", "demo", []ops.ApprovedImage{{Image: "nginx:1.27", Digest: "latest"}})
		}},
	} {
		if _, err := test.do(); !errors.Is(err, test.err) || !ForPerson(err) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
	got := strings.Join(st.auditLines(), "\n")
	for _, line := range []string{
		"ada | stop container | media: demo-web-1 | asked", "ada | stop container | media: demo-web-1 | ok",
		"ada | start Compose project | media: demo | ok", "ada | update images of Compose project | media: demo: nginx:1.27 | ok",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("the audit log lacks %q:\n%s", line, got)
		}
	}
}

func removeSocket(fake *dockertest.Fake) error { return os.Remove(fake.Socket) }

// The web interface reads these lists without checking that they are there.
func TestDockerListsAreNeverMissing(t *testing.T) {
	st := newSite(t)
	host, _, _ := dockerHost(t, st, "read-only")
	check, err := st.s.DockerImageCheck(t.Context(), host.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(check)
	if strings.Contains(string(raw), "null") || !strings.Contains(string(raw), `"projects":[]`) {
		t.Errorf("got %s", raw)
	}
}
