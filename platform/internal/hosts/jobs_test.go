package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec"
	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

const aptSimulation = `Inst libssl3 [3.0.11-1] (3.0.15-1 Debian-Security:12/stable-security [amd64])
Inst nginx [1.22.1-9] (1.22.1-10 Debian:12.8/stable [amd64])
Inst bad;name [1] (2 Debian:12.8/stable [amd64])
`

// commands is what a fake host was asked to run.
type commands struct {
	mu   sync.Mutex
	list []string
}

func (c *commands) add(line string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list = append(c.list, line)
}

func (c *commands) changes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, line := range c.list {
		if !strings.Contains(line, "--simulate") && !strings.Contains(line, "detect-virt") {
			out = append(out, line)
		}
	}
	return out
}

// withPackages makes a fake host answer apt-get and systemctl. hold, when
// it is not nil, keeps an install going until it is closed.
func withPackages(ex *hostexec.Executor, ran *commands, hold chan struct{}) {
	ex.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		ran.add(line)
		switch {
		case strings.HasPrefix(line, "apt-get --simulate"):
			return []byte(aptSimulation), nil
		case strings.HasPrefix(line, "apt-get install"):
			if hold != nil {
				<-hold
			}
			return []byte("Setting up nginx (1.22.1-10) ...\n\x1b[31mdone\x1b[0m\n"), nil
		case strings.HasPrefix(line, "apt-get update"):
			return []byte("Err:1 http://deb.debian.org bookworm InRelease\n"), os.ErrInvalid
		case strings.HasPrefix(line, "systemctl is-active"):
			return []byte("active\n"), nil
		}
		return []byte("kvm\n"), nil
	}
}

var managed = &policy.Policy{System: "manage", Services: "manage", Docker: "off"}

// managedHost adds a connected server whose limits allow changes.
func managedHost(t *testing.T, st *site, pol *policy.Policy, hold chan struct{}) (Host, *commands) {
	t.Helper()
	key := newKey(t)
	if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), "media", key); err != nil {
		t.Fatal(err)
	}
	ran := &commands{}
	ex := fakeHost(t, pol)
	withPackages(ex, ran, hold)
	st.run(key, ex)
	want := "read-only"
	if pol != nil {
		want = pol.System
	}
	return st.wait(func(h Host) bool { return h.Connected && h.Limits.System == want }), ran
}

// finished waits until the newest job of a host has ended.
func (st *site) finished(host int64) Job {
	st.t.Helper()
	for range 600 {
		jobs, err := st.s.Jobs(st.t.Context(), host)
		if err != nil {
			st.t.Fatal(err)
		}
		if len(jobs) > 0 && jobs[0].State != "queued" && jobs[0].State != "running" {
			st.audited(jobs[0].State)
			return jobs[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	st.t.Fatal("the job never ended")
	return Job{}
}

// audited waits a moment for the audit line of a change that has just ended:
// it is written right after the change is marked as ended.
func (st *site) audited(state string) {
	for range 400 {
		var lines, jobs int
		err := st.s.db.QueryRowContext(st.t.Context(), `SELECT
			(SELECT count(*) FROM audit_log WHERE action != 'add Linux server' AND (result = ?1 OR result LIKE ?1 || ':%')),
			(SELECT count(*) FROM linux_jobs WHERE state = ?1)`, state).Scan(&lines, &jobs)
		if err != nil || lines >= jobs {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (st *site) auditLines() []string {
	st.t.Helper()
	rows, err := st.s.db.QueryContext(st.t.Context(), "SELECT user || ' | ' || action || ' | ' || target || ' | ' || result FROM audit_log ORDER BY id")
	if err != nil {
		st.t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		rows.Scan(&line)
		lines = append(lines, line)
	}
	return lines
}

func TestApproveAndInstallUpdates(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran := managedHost(t, st, managed, nil)

	list, err := st.s.Updates(ctx, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A name that could not be sent back for installing is not listed.
	if len(list.Updates) != 2 || list.Updates[0] != (ops.Update{Name: "libssl3", Current: "3.0.11-1", New: "3.0.15-1", Security: true}) ||
		list.Updates[1].Name != "nginx" || !list.RebootRequired {
		t.Fatalf("updates: %+v", list)
	}

	job, err := st.s.InstallUpdates(ctx, host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-10"}})
	if err != nil {
		t.Fatal(err)
	}
	if job.State != "queued" || job.HostName != "media" || job.Subject != "nginx 1.22.1-10" {
		t.Errorf("job: %+v", job)
	}
	done := st.finished(host.ID)
	// What a terminal would act on is taken out of the output.
	if done.ID != job.ID || done.State != "ok" || done.Output != "Setting up nginx (1.22.1-10) ...\n[31mdone[0m\n" ||
		!done.RebootRequired || done.FinishedAt == 0 {
		t.Errorf("finished: %+v", done)
	}
	changes := ran.changes()
	if len(changes) != 1 || !strings.HasSuffix(changes[0], "DPkg::Lock::Timeout=120 -- nginx=1.22.1-10") {
		t.Errorf("it ran %q", changes)
	}

	// A version that the server no longer offers: nothing is installed.
	if _, err := st.s.InstallUpdates(ctx, host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-9"}, {Name: "libssl3", Version: "3.0.15-1"}}); err != nil {
		t.Fatal(err)
	}
	refused := st.finished(host.ID)
	if refused.State != "failed" || !strings.HasPrefix(refused.Detail, "The server refused: nginx is no longer offered at the approved version 1.22.1-9") || refused.Subject != "2 packages" {
		t.Errorf("refused: %+v", refused)
	}
	if len(ran.changes()) != 1 {
		t.Errorf("it ran %q", ran.changes())
	}

	// A failure keeps what the program printed.
	if _, err := st.s.FetchLists(ctx, host.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	failed := st.finished(host.ID)
	if failed.State != "failed" || !strings.Contains(failed.Detail, "couldn't refresh the package lists") || !strings.Contains(failed.Output, "Err:1") {
		t.Errorf("failed: %+v", failed)
	}

	if _, err := st.s.RestartService(ctx, host.ID, "ada", "nginx.service"); err != nil {
		t.Fatal(err)
	}
	if restarted := st.finished(host.ID); restarted.State != "ok" || restarted.Subject != "nginx.service" {
		t.Errorf("restarted: %+v", restarted)
	}

	// What never reaches the server.
	for _, packages := range [][]ops.Package{nil, {{Name: "--reinstall", Version: "1"}}, {{Name: "nginx", Version: "1 2"}}, {{Name: "nginx"}}} {
		if _, err := st.s.InstallUpdates(ctx, host.ID, "ada", packages); err != ErrPackages {
			t.Errorf("%v: %v", packages, err)
		}
	}
	// An agent reads 64 KiB of a request and drops a longer one without an
	// answer, which would leave the server "busy" with nothing happening.
	var many []ops.Package
	for i := range 1200 {
		many = append(many, ops.Package{Name: fmt.Sprintf("linux-modules-extra-6.8.0-%04d-generic", i), Version: "6.8.0-1001.1~24.04.1+esm1"})
	}
	var before, after int
	st.s.db.QueryRow("SELECT count(*) FROM linux_jobs").Scan(&before)
	if _, err := st.s.InstallUpdates(ctx, host.ID, "ada", many); err != ErrTooManyPkgs || !ForPerson(err) {
		t.Errorf("1,200 packages: %v", err)
	}
	if st.s.db.QueryRow("SELECT count(*) FROM linux_jobs").Scan(&after); after != before {
		t.Errorf("a request that is too long was saved: %d jobs, then %d", before, after)
	}
	if job, err := st.s.InstallUpdates(ctx, host.ID, "ada", many[:500]); err != nil {
		t.Errorf("500 packages: %v", err)
	} else if raw, _ := json.Marshal(many[:500]); len(raw) > maxRequest {
		t.Errorf("500 packages take %d bytes", len(raw))
	} else if done := st.finished(host.ID); done.ID != job.ID {
		t.Errorf("the install of 500 packages ended as %+v", done)
	}
	for _, unit := range []string{"nginx", "--now.service", "a b.service", ""} {
		if _, err := st.s.RestartService(ctx, host.ID, "ada", unit); err != ErrUnit {
			t.Errorf("%q: %v", unit, err)
		}
	}
	if _, err := st.s.FetchLists(ctx, host.ID+1, "ada"); err != ErrNotFound {
		t.Errorf("a server that is not there: %v", err)
	}

	got := strings.Join(st.auditLines(), "\n")
	for _, want := range []string{
		"ada | install updates | media: nginx 1.22.1-10 | asked",
		"ada | install updates | media: nginx 1.22.1-10 | ok",
		"ada | install updates | media: 2 packages | failed: The server refused: nginx is no longer offered",
		"ada | fetch package lists | media | failed: couldn't refresh the package lists",
		"ada | restart service | media: nginx.service | ok",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the audit log lacks %q:\n%s", want, got)
		}
	}
}

func TestAReadOnlyServerIsNotAsked(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran := managedHost(t, st, nil, nil)

	// Reading the updates is allowed.
	if list, err := st.s.Updates(ctx, host.ID); err != nil || len(list.Updates) != 2 {
		t.Fatalf("updates: %+v, %v", list, err)
	}
	var no NotAllowed
	if _, err := st.s.InstallUpdates(ctx, host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-10"}}); !errors.As(err, &no) || no.Area != ops.System {
		t.Errorf("install: %v", err)
	}
	if _, err := st.s.RestartService(ctx, host.ID, "ada", "nginx.service"); !errors.As(err, &no) || no.Area != ops.Services {
		t.Errorf("restart: %v", err)
	}
	if !ForPerson(no) || !strings.Contains(no.Error(), "ibramenu-agent allow services=manage") {
		t.Errorf("for the person: %q", no.Error())
	}
	if _, err := st.s.Power(ctx, host.ID, "ada", "reboot"); !errors.As(err, new(NotAllowed)) {
		t.Errorf("reboot: %v", err)
	}
	if jobs, _ := st.s.Jobs(ctx, host.ID); len(jobs) != 0 || len(ran.changes()) != 0 {
		t.Errorf("jobs %+v, ran %q", jobs, ran.changes())
	}
	if got := strings.Join(st.auditLines(), "\n"); !strings.Contains(got, "ada | restart service | media: nginx.service | refused") {
		t.Errorf("audit log:\n%s", got)
	}
}

// A reboot is a saved job like any other change. The test's server has no
// systemd, so its agent refuses, which shows the whole way there and back.
func TestRebootAndShutDownAreAskedOfTheAgent(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran := managedHost(t, st, managed, nil)
	for _, action := range []string{"halt", "reboot --force", ""} {
		if _, err := st.s.Power(ctx, host.ID, "ada", action); err != errPower {
			t.Errorf("%q: %v", action, err)
		}
	}
	job, err := st.s.Power(ctx, host.ID, "ada", "reboot")
	if err != nil || job.Action != Reboot {
		t.Fatalf("got %+v, %v", job, err)
	}
	if got := st.finished(host.ID); got.State != "failed" || !strings.Contains(got.Detail, "The server refused: this host doesn't run systemd") {
		t.Errorf("reboot: %+v", got)
	}
	if job, err := st.s.Power(ctx, host.ID, "ada", "shutdown"); err != nil || job.Action != ShutDown {
		t.Fatalf("got %+v, %v", job, err)
	}
	st.finished(host.ID)
	if len(ran.changes()) != 0 {
		t.Errorf("it ran %q", ran.changes())
	}
	got := strings.Join(st.auditLines(), "\n")
	for _, want := range []string{"ada | reboot Linux server | media | asked", "ada | shut down Linux server | media | failed: The server refused"} {
		if !strings.Contains(got, want) {
			t.Errorf("the audit log lacks %q:\n%s", want, got)
		}
	}
}

// The limit that counts is the one on the server, whatever IBRAMENU believes.
func TestTheServerDecidesInTheEnd(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	host, ran := managedHost(t, st, nil, nil)
	if _, err := st.s.db.ExecContext(ctx, `UPDATE linux_hosts SET limits = '{"system":"manage","services":"manage","docker":"off"}'`); err != nil {
		t.Fatal(err)
	}
	// The agent reports its limits with each call, so this may be put right
	// before the request is saved. Either way nothing may be installed.
	_, err := st.s.InstallUpdates(ctx, host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-10"}})
	if err == nil {
		if job := st.finished(host.ID); job.State != "failed" || !strings.HasPrefix(job.Detail, "The server refused") {
			t.Errorf("job: %+v", job)
		}
	} else if !errors.As(err, new(NotAllowed)) {
		t.Fatal(err)
	}
	if len(ran.changes()) != 0 {
		t.Errorf("it ran %q", ran.changes())
	}
}

func TestOneChangeAtATimeAndTheServerStaysInView(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	hold := make(chan struct{})
	host, _ := managedHost(t, st, managed, hold)
	if _, err := st.s.InstallUpdates(ctx, host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-10"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.s.RestartService(ctx, host.ID, "ada", "nginx.service"); err != ErrBusy {
		t.Errorf("a second change: %v", err)
	}
	// While the install runs, the agent still answers questions.
	for range 200 {
		if jobs, _ := st.s.Jobs(ctx, host.ID); jobs[0].State == "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := st.s.Updates(ctx, host.ID); err != nil {
		t.Errorf("a question during the install: %v", err)
	}
	if jobs, _ := st.s.Jobs(ctx, host.ID); len(jobs) != 1 || jobs[0].State != "running" {
		t.Errorf("jobs: %+v", jobs)
	}
	close(hold)
	if job := st.finished(host.ID); job.State != "ok" {
		t.Errorf("job: %+v", job)
	}
	if _, err := st.s.RestartService(ctx, host.ID, "ada", "nginx.service"); err != nil {
		t.Errorf("afterwards: %v", err)
	}
	st.finished(host.ID)
}

// An IBRAMENU that restarts while a server installs updates still learns
// how it ended, and never sends the change a second time.
func TestARestartInMidJobLosesNothing(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	key := newKey(t)
	if err := link.Enrol(ctx, st.url, st.s.pin, st.code(), "media", key); err != nil {
		t.Fatal(err)
	}
	poll := func(s *site) (int, string) {
		code, body := s.callBody(key, "poll", `{"version":"3.1.4","limits":{"system":"manage","services":"manage","docker":"off"}}`)
		return code, body
	}
	// The first call brings the question about the facts.
	if code, _ := poll(st); code != http.StatusOK {
		t.Fatalf("first call got %d", code)
	}
	host := st.wait(func(h Host) bool { return h.Connected && h.Limits.System == "manage" })
	job, err := st.s.InstallUpdates(ctx, host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-10"}})
	if err != nil {
		t.Fatal(err)
	}
	var token string
	for range 5 {
		code, body := poll(st)
		if code == http.StatusOK && strings.Contains(body, ops.UpdatesInstall) {
			token = between(body, `"id":"`, `"`)
			if !strings.Contains(body, `"packages":[{"name":"nginx","version":"1.22.1-10"}]`) {
				t.Errorf("the agent got %s", body)
			}
			break
		}
	}
	if token == "" {
		t.Fatal("the agent never got the change")
	}

	// IBRAMENU restarts: a new service on the same database.
	box, err := secrets.Load(st.dir + "/secret.key")
	if err != nil {
		t.Fatal(err)
	}
	again, err := NewService(ctx, st.s.db, box, st.dir+"/agents")
	if err != nil {
		t.Fatal(err)
	}
	again.pollWait = 20 * time.Millisecond
	srv := httptest.NewUnstartedServer(again.AgentHandler())
	if srv.TLS, err = again.TLSConfig(); err != nil {
		t.Fatal(err)
	}
	srv.StartTLS()
	defer srv.Close()
	st = &site{t, again, srv.URL, st.dir, nil}
	again.Sweep(ctx)
	if jobs, _ := again.Jobs(ctx, host.ID); len(jobs) != 1 || jobs[0].State != "running" {
		t.Fatalf("after the restart: %+v", jobs)
	}
	// The change is not handed out again.
	for range 3 {
		if _, body := poll(st); strings.Contains(body, ops.UpdatesInstall) {
			t.Fatalf("the change was sent twice: %s", body)
		}
	}
	// Another server's agent cannot answer for it.
	other := newKey(t)
	if err := link.Enrol(ctx, st.url, again.pin, st.code(), "other", other); err != nil {
		t.Fatal(err)
	}
	answer := `{"id":"` + token + `","result":{"ok":true,"data":{"output":"Setting up nginx\n","rebootRequired":true}}}`
	st.call(other, "result", answer)
	if jobs, _ := again.Jobs(ctx, host.ID); jobs[0].State != "running" {
		t.Fatalf("another agent ended the job: %+v", jobs[0])
	}
	if code := st.call(key, "result", answer); code != http.StatusNoContent && code != http.StatusOK {
		t.Fatalf("the answer got %d", code)
	}
	done := st.finished(host.ID)
	if done.ID != job.ID || done.State != "ok" || done.Output != "Setting up nginx\n" || !done.RebootRequired {
		t.Errorf("finished: %+v", done)
	}
	// A second answer changes nothing.
	st.call(key, "result", `{"id":"`+token+`","result":{"ok":false,"error":"no"}}`)
	if jobs, _ := again.Jobs(ctx, host.ID); jobs[0].State != "ok" {
		t.Errorf("after a second answer: %+v", jobs[0])
	}
}

func between(text, from, to string) string {
	_, rest, ok := strings.Cut(text, from)
	if !ok {
		return ""
	}
	out, _, _ := strings.Cut(rest, to)
	return out
}

func TestChangesThatAreNeverFetchedOrAnswered(t *testing.T) {
	st := newSite(t)
	// IBRAMENU has been running for a while: right after a start it waits
	// longer, see restart_test.go.
	st.s.started = time.Now().Add(-time.Hour)
	ctx := t.Context()
	hold := make(chan struct{})
	defer close(hold)
	host, ran := managedHost(t, st, managed, hold)

	// Running, and never answered.
	if _, err := st.s.InstallUpdates(ctx, host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-10"}}); err != nil {
		t.Fatal(err)
	}
	for range 400 {
		if len(ran.changes()) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	st.s.Sweep(ctx)
	if jobs, _ := st.s.Jobs(ctx, host.ID); jobs[0].State != "running" {
		t.Fatalf("too early: %+v", jobs[0])
	}
	if _, err := st.s.db.ExecContext(ctx, "UPDATE linux_jobs SET started_at = started_at - 4201"); err != nil {
		t.Fatal(err)
	}
	st.s.Sweep(ctx)
	if job := st.finished(host.ID); job.State != "unknown" || !strings.Contains(job.Detail, "never reported how this went") {
		t.Errorf("unanswered: %+v", job)
	}

	// Saved, and never fetched: it must not happen later.
	if _, err := st.s.db.ExecContext(ctx, `INSERT INTO linux_jobs (host_id, host_name, user, action, subject, request, token, state, started_at)
		VALUES (?, 'media', 'ada', 'restart-service', 'nginx.service', '{"op":"service.restart","params":{"unit":"nginx.service"}}', 'tok', 'queued', ?)`,
		host.ID, time.Now().Add(-3*time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	st.s.wakeAgent(host.ID)
	time.Sleep(100 * time.Millisecond)
	st.s.Sweep(ctx)
	if job := st.finished(host.ID); job.State != "failed" || !strings.Contains(job.Detail, "didn't pick this up in time") {
		t.Errorf("unfetched: %+v", job)
	}
	if len(ran.changes()) != 1 {
		t.Errorf("it ran %q", ran.changes())
	}
}
