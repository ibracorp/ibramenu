package hosts

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec"
	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
	"github.com/ibracorp/ibramenu/platform/internal/agent/trust"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// answering counts the requests of agents that the site of a test is
// still answering. The tests of this package don't run side by side.
var answering atomic.Int64

type site struct {
	t   *testing.T
	s   *Service
	url string
	dir string
	// clock is the time that the service reads, when a test has set one.
	// Agents read the time while a test runs, so a test swaps it here and
	// never writes the service's own field once the port is open.
	clock *atomic.Pointer[func() time.Time]
}

// setNow gives the service another clock, also while agents are connected.
func (st *site) setNow(now func() time.Time) {
	st.t.Helper()
	if st.clock == nil {
		st.t.Fatal("this site has no clock to set")
	}
	st.clock.Store(&now)
}

// newSite starts a server with an agent port, the way the program does.
func newSite(t *testing.T) *site {
	t.Helper()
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
	s, err := NewService(t.Context(), db, box, filepath.Join(dir, "agents"))
	if err != nil {
		t.Fatal(err)
	}
	s.pollWait = 20 * time.Millisecond
	clock := new(atomic.Pointer[func() time.Time])
	s.now = func() time.Time {
		if now := clock.Load(); now != nil {
			return (*now)()
		}
		return time.Now()
	}
	agents := s.AgentHandler()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answering.Add(1)
		defer answering.Add(-1)
		agents.ServeHTTP(w, r)
	}))
	if srv.TLS, err = s.TLSConfig(); err != nil {
		t.Fatal(err)
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return &site{t, s, srv.URL, dir, clock}
}

func (st *site) code() string {
	st.t.Helper()
	code, _, err := st.s.NewCode(st.t.Context(), "ada")
	if err != nil {
		st.t.Fatal(err)
	}
	return code
}

// fakeHost is a Linux server that exists only as files in a folder.
func fakeHost(t *testing.T, pol *policy.Policy) *hostexec.Executor {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"/etc/os-release":            "PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\nVERSION_ID=\"12\"\n",
		"/proc/sys/kernel/hostname":  "media\n",
		"/proc/sys/kernel/osrelease": "6.8.12-4-pve\n",
		"/proc/uptime":               "93784.51 180000.00\n",
		"/proc/loadavg":              "0.42 0.30 0.25 1/123 4567\n",
		"/proc/meminfo":              "MemTotal:        2097152 kB\nMemFree:          100000 kB\nMemAvailable:    1048576 kB\n",
		"/run/reboot-required":       "",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ex := &hostexec.Executor{
		Version: "3.1.4", PolicyPath: filepath.Join(root, "policy.json"), Root: root, Settle: time.Millisecond,
		Run: func(context.Context, string, ...string) ([]byte, error) { return []byte("lxc\n"), nil },
	}
	if pol != nil {
		if err := policy.Save(ex.PolicyPath, *pol); err != nil {
			t.Fatal(err)
		}
	}
	return ex
}

// run starts an agent's network half for a fake host until the test ends.
func (st *site) run(key []byte, ex *hostexec.Executor) {
	st.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	l := link.Link{
		Server: st.url, ServerPin: st.s.pin, Key: key, Version: ex.Version,
		Ask:     func(req ops.Request) ops.Result { return ex.Do(ctx, req) },
		MinWait: 5 * time.Millisecond, MaxWait: 20 * time.Millisecond,
	}
	go func() { l.Run(ctx); close(done) }()
	st.t.Cleanup(func() { cancel(); <-done })
}

// wait returns the only host in the list once ready says so.
func (st *site) wait(ready func(Host) bool) Host {
	st.t.Helper()
	var last []Host
	for range 400 {
		list, err := st.s.List(st.t.Context())
		if err != nil {
			st.t.Fatal(err)
		}
		if len(list) == 1 && ready(list[0]) {
			return list[0]
		}
		last = list
		time.Sleep(5 * time.Millisecond)
	}
	st.t.Fatalf("the host never got ready: %+v", last)
	return Host{}
}

func newKey(t *testing.T) []byte {
	t.Helper()
	key, err := trust.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestAddAServerAndReadItsFacts(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	key := newKey(t)
	code := st.code()

	// A server with another key gets nothing, and the code stays usable.
	otherPin := "sha256//" + strings.Repeat("A", 43) + "="
	if err := link.Enrol(ctx, st.url, otherPin, code, "media", key); err == nil || !strings.Contains(err.Error(), "pinned fingerprint") {
		t.Fatalf("enrolled with a server that has another key: %v", err)
	}
	if err := link.Enrol(ctx, st.url, st.s.pin, "WRONG", "media", key); err == nil || !strings.Contains(err.Error(), "wrong, used or expired") {
		t.Fatalf("a wrong code: %v", err)
	}
	if err := link.Enrol(ctx, st.url, st.s.pin, code, " media\x1b[31m\n", key); err != nil {
		t.Fatal(err)
	}
	// The code works once, also for another key.
	if err := link.Enrol(ctx, st.url, st.s.pin, code, "other", newKey(t)); err == nil {
		t.Fatal("the code worked twice")
	}
	// A key is enrolled once.
	if err := link.Enrol(ctx, st.url, st.s.pin, st.code(), "media", key); err == nil || !strings.Contains(err.Error(), "already enrolled") {
		t.Fatalf("the same key again: %v", err)
	}

	host := st.wait(func(Host) bool { return true })
	if host.Name != "media[31m" || host.Connected || host.Facts != nil || host.LastSeen != 0 {
		t.Errorf("before the agent runs: %+v", host)
	}

	st.run(key, fakeHost(t, nil))
	host = st.wait(func(h Host) bool { return h.Facts != nil })
	if !host.Connected || host.AgentVersion != "3.1.4" || host.Problem != "" {
		t.Errorf("the host: %+v", host)
	}
	if host.Limits == nil || *host.Limits != (ops.Limits{System: "read-only", Services: "read-only", Docker: "read-only"}) {
		t.Errorf("limits: %+v", host.Limits)
	}
	f := host.Facts
	if f.Hostname != "media" || f.OS != "Debian GNU/Linux 12 (bookworm)" || f.OSID != "debian" || f.OSVersion != "12" ||
		f.Kernel != "6.8.12-4-pve" || f.Virtualization != "lxc" || f.UptimeSeconds != 93784 || f.Load1 != 0.42 ||
		f.MemoryTotal != 2<<30 || f.MemoryUsed != 1<<30 || !f.RebootRequired || f.DiskTotal == 0 || f.CPUs == 0 {
		t.Errorf("facts: %+v", f)
	}

	var user, action, target string
	if err := st.s.db.QueryRow("SELECT user, action, target FROM audit_log").Scan(&user, &action, &target); err != nil ||
		user != "ada" || action != "add Linux server" || target != "media[31m" {
		t.Errorf("audit log: %q %q %q %v", user, action, target, err)
	}

	// A removed server is no longer served.
	if name, err := st.s.Remove(ctx, host.ID); err != nil || name != host.Name {
		t.Fatalf("remove: %q %v", name, err)
	}
	if _, err := st.s.Remove(ctx, host.ID); err != ErrNotFound {
		t.Errorf("remove twice: %v", err)
	}
	if code := st.call(key, "poll", `{"version":"3.1.4"}`); code != http.StatusUnauthorized {
		t.Errorf("a removed agent's call got %d", code)
	}
}

// call makes one call to the agent port with a key, or with none.
func (st *site) call(key []byte, path, body string) int {
	st.t.Helper()
	code, _ := st.callBody(key, path, body)
	return code
}

// callBody is call, and returns what the server answered as well.
func (st *site) callBody(key []byte, path, body string) (int, string) {
	st.t.Helper()
	config := &tls.Config{InsecureSkipVerify: true} // the test checks the server's side
	if key != nil {
		cert, err := trust.Certificate(key, "test")
		if err != nil {
			st.t.Fatal(err)
		}
		config = trust.ClientConfig(cert, st.s.pin)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: config}}
	defer client.CloseIdleConnections()
	resp, err := client.Post(st.url+"/agent/v1/"+path, "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		st.t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(answer)
}

func TestStrangersGetNothing(t *testing.T) {
	st := newSite(t)
	for _, key := range [][]byte{nil, newKey(t)} {
		for _, path := range []string{"poll", "result"} {
			if code := st.call(key, path, `{}`); code != http.StatusUnauthorized {
				t.Errorf("%s with key %v got %d", path, key != nil, code)
			}
		}
	}
	if code := st.call(nil, "enrol", `{"code":"`+st.code()+`"}`); code != http.StatusUnauthorized {
		t.Errorf("enrol without a key got %d", code)
	}
	if list, _ := st.s.List(t.Context()); len(list) != 0 {
		t.Errorf("hosts: %+v", list)
	}
}

func TestAnAgentAnswersOnlyItsOwnRequests(t *testing.T) {
	st := newSite(t)
	a, b := newKey(t), newKey(t)
	for _, key := range [][]byte{a, b} {
		if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), "host", key); err != nil {
			t.Fatal(err)
		}
	}
	// The first call of host A is answered with a request for its facts.
	if code := st.call(a, "poll", `{}`); code != http.StatusOK {
		t.Fatalf("first call got %d", code)
	}
	st.s.mu.Lock()
	var id string
	for id = range st.s.requests {
	}
	st.s.mu.Unlock()
	lie := `{"id":"` + id + `","result":{"ok":true,"data":{"hostname":"owned"}}}`
	if code := st.call(b, "result", lie); code != http.StatusNotFound {
		t.Errorf("host B answered for host A: %d", code)
	}
	if code := st.call(a, "result", `{"id":"guess","result":{"ok":true}}`); code != http.StatusNotFound {
		t.Errorf("an answer to nothing got %d", code)
	}
	if code := st.call(a, "result", lie); code != http.StatusNoContent {
		t.Errorf("host A's own answer got %d", code)
	}
	if code := st.call(a, "result", lie); code != http.StatusNotFound {
		t.Errorf("the same answer twice got %d", code)
	}
	// Only host A, the one that called, has the facts.
	list, _ := st.s.List(t.Context())
	for _, h := range list {
		if (h.Facts != nil) != (h.LastSeen != 0) || h.Facts != nil && h.Facts.Hostname != "owned" {
			t.Errorf("facts on the wrong host: %+v", h)
		}
	}
}

func TestWrongCodesAreSlowedDown(t *testing.T) {
	st := newSite(t)
	key := newKey(t)
	for range 10 {
		if err := link.Enrol(t.Context(), st.url, st.s.pin, "guess", "x", key); err == nil || !strings.Contains(err.Error(), "wrong, used or expired") {
			t.Fatalf("a guess: %v", err)
		}
	}
	code := st.code()
	if err := link.Enrol(t.Context(), st.url, st.s.pin, code, "x", key); err == nil || !strings.Contains(err.Error(), "too many wrong codes") {
		t.Fatalf("after ten guesses: %v", err)
	}
	// A minute later the right code works: it was not used up.
	real := st.s.now
	st.s.now = func() time.Time { return real().Add(61 * time.Second) }
	if err := link.Enrol(t.Context(), st.url, st.s.pin, code, "x", key); err != nil {
		t.Fatal(err)
	}
}

func TestWrongCodesOfOneAddressDoNotHoldUpAnother(t *testing.T) {
	st := newSite(t)
	for range maxWrongCodes {
		if _, _, err := st.s.enrol(t.Context(), "192.0.2.66:4000", "sha256//stranger", "guess", "x"); !errors.Is(err, errCode) {
			t.Fatalf("a guess: %v", err)
		}
	}
	// The stranger has to wait, whatever port the next call comes from.
	if _, _, err := st.s.enrol(t.Context(), "192.0.2.66:4001", "sha256//stranger", "guess", "x"); !errors.Is(err, errTooMany) {
		t.Fatalf("after ten guesses: %v", err)
	}
	// The owner, at another address, adds a server meanwhile.
	if _, _, err := st.s.enrol(t.Context(), "192.0.2.10:4000", "sha256//owner", st.code(), "x"); err != nil {
		t.Fatalf("the owner was held up: %v", err)
	}
	// Every address of one IPv6 network counts as the same sender.
	for i := range maxWrongCodes {
		from := fmt.Sprintf("[2001:db8::%x]:4000", i+1)
		if _, _, err := st.s.enrol(t.Context(), from, "sha256//six", "guess", "x"); !errors.Is(err, errCode) {
			t.Fatalf("a guess from %s: %v", from, err)
		}
	}
	if _, _, err := st.s.enrol(t.Context(), "[2001:db8::ffff]:4000", "sha256//six", "guess", "x"); !errors.Is(err, errTooMany) {
		t.Fatalf("after ten guesses from one IPv6 network: %v", err)
	}
}

func TestACodeExpires(t *testing.T) {
	st := newSite(t)
	code := st.code()
	st.s.now = func() time.Time { return time.Now().Add(CodeLife + time.Second) }
	if err := link.Enrol(t.Context(), st.url, st.s.pin, code, "x", newKey(t)); err == nil {
		t.Fatal("an expired code worked")
	}
	// Expired codes are cleared away when a new one is made.
	st.code()
	var codes int
	if err := st.s.db.QueryRow("SELECT count(*) FROM linux_host_codes").Scan(&codes); err != nil || codes != 1 {
		t.Errorf("%d codes are saved, %v", codes, err)
	}
}

func TestAServerThatAllowsNothing(t *testing.T) {
	st := newSite(t)
	key := newKey(t)
	if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), "quiet", key); err != nil {
		t.Fatal(err)
	}
	st.run(key, fakeHost(t, &policy.Policy{System: "off", Services: "off", Docker: "off"}))
	host := st.wait(func(h Host) bool { return h.Limits != nil && h.FactsAt != 0 })
	time.Sleep(50 * time.Millisecond) // time for an answer that must not come
	host = st.wait(func(h Host) bool { return true })
	if !host.Connected || host.Facts != nil || host.Problem != "" || host.Limits.System != "off" {
		t.Errorf("the host: %+v", host)
	}
}

func TestTheKeyOfTheAgentPortIsKept(t *testing.T) {
	st := newSite(t)
	box, err := secrets.Load(filepath.Join(st.dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := NewService(t.Context(), st.s.db, box, "")
	if err != nil {
		t.Fatal(err)
	}
	if again.pin != st.s.pin || !trust.ValidPin(again.pin) {
		t.Errorf("the key changed: %s, then %s", st.s.pin, again.pin)
	}
	var saved string
	if err := st.s.db.QueryRow("SELECT value FROM settings WHERE name = 'agent_port_key'").Scan(&saved); err != nil ||
		strings.Contains(saved, "PRIVATE KEY") {
		t.Errorf("the key is saved as text: %v", err)
	}
}

func TestDownloads(t *testing.T) {
	st := newSite(t)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	defer client.CloseIdleConnections()
	get := func(path string) (int, string) {
		resp, err := client.Get(st.url + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body bytes.Buffer
		body.ReadFrom(resp.Body)
		return resp.StatusCode, body.String()
	}
	if code, body := get("/agent/v1/install.sh"); code != 200 || !strings.HasPrefix(body, "#!/bin/sh\n") || !strings.HasSuffix(body, "main \"$@\"\n") {
		t.Errorf("install.sh: %d", code)
	}
	if code, _ := get("/agent/v1/agent/amd64"); code != 404 {
		t.Errorf("an agent that is not there: %d", code)
	}
	if got := st.s.Port("8443"); len(got.Architectures) != 0 || got.Port != "8443" || got.Pin != st.s.pin {
		t.Errorf("port: %+v", got)
	}
	os.MkdirAll(filepath.Join(st.dir, "agents"), 0o755)
	os.WriteFile(filepath.Join(st.dir, "agents", "ibramenu-agent-linux-arm64"), []byte("program"), 0o755)
	if code, body := get("/agent/v1/agent/arm64"); code != 200 || body != "program" {
		t.Errorf("the agent: %d %q", code, body)
	}
	for _, path := range []string{"/agent/v1/agent/..%2f..%2fsecret.key", "/agent/v1/agent/mips", "/agent/v1/agent/"} {
		if code, body := get(path); code == 200 || strings.Contains(body, "=") && len(body) == 45 {
			t.Errorf("%s: %d %q", path, code, body)
		}
	}
	if got := st.s.Port("8443").Architectures; len(got) != 1 || got[0] != "arm64" {
		t.Errorf("architectures: %v", got)
	}
	data, _ := json.Marshal(st.s.Port("1"))
	if string(data) != `{"port":"1","pin":"`+st.s.pin+`","architectures":["arm64"]}` {
		t.Errorf("JSON: %s", data)
	}
}

const listUnits = `  cron.service              loaded    active   running Regular background program processing daemon
  nginx.service             loaded    failed   failed  A high performance web server
  apt-daily.service         loaded    inactive dead    Daily apt download activities
  dev-sda1.device           loaded    active   plugged not a service
  bad;name.service          loaded    active   running refused name
  systemd-fsck@dev-disk-by\x2duuid-1.service loaded active exited File System Check
`

// withServices makes a fake host answer systemctl and journalctl.
func withServices(ex *hostexec.Executor, ran *[]string) {
	ex.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		*ran = append(*ran, strings.Join(append([]string{name}, args...), " "))
		switch name {
		case "systemctl":
			return []byte(listUnits), nil
		case "journalctl":
			return []byte("2026-12-28T10:00:00+1100 media nginx[1]: started\n2026-12-28T10:00:01+1100 media nginx[1]: \x1b[31mfailed\x1b[0m\n"), nil
		}
		return []byte("kvm\n"), nil
	}
}

func TestServicesAndLogs(t *testing.T) {
	st := newSite(t)
	ctx := t.Context()
	key := newKey(t)
	if err := link.Enrol(ctx, st.url, st.s.pin, st.code(), "media", key); err != nil {
		t.Fatal(err)
	}
	host := st.wait(func(Host) bool { return true })
	if _, err := st.s.Services(ctx, host.ID); err != ErrNotConnected {
		t.Errorf("before the agent runs: %v", err)
	}
	if _, err := st.s.Services(ctx, host.ID+1); err != ErrNotFound {
		t.Errorf("a server that is not there: %v", err)
	}

	var ran []string
	ex := fakeHost(t, nil)
	withServices(ex, &ran)
	st.run(key, ex)
	st.wait(func(h Host) bool { return h.Connected })

	services, err := st.s.Services(ctx, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range services {
		names = append(names, s.Unit+"="+s.Active+"/"+s.Sub)
	}
	// The failed one first, then by name. What is not a service is left out.
	want := `nginx.service=failed/failed apt-daily.service=inactive/dead cron.service=active/running systemd-fsck@dev-disk-by\x2duuid-1.service=active/exited`
	if got := strings.Join(names, " "); got != want {
		t.Errorf("services:\n got %s\nwant %s", got, want)
	}
	if services[0].Description != "A high performance web server" || services[0].Load != "loaded" {
		t.Errorf("first service: %+v", services[0])
	}

	log, err := st.s.ServiceLog(ctx, host.ID, "nginx.service", 50)
	if err != nil {
		t.Fatal(err)
	}
	if log.Unit != "nginx.service" || log.Cut || !strings.HasSuffix(log.Text, "nginx[1]: [31mfailed[0m\n") || strings.Count(log.Text, "\n") != 2 {
		t.Errorf("log: %+v", log)
	}
	if last := ran[len(ran)-1]; last != "journalctl --unit=nginx.service --lines=50 --no-pager --quiet --output=short-iso" {
		t.Errorf("it ran %q", last)
	}

	// A name that is not a service never reaches the server.
	before := len(ran)
	for _, unit := range []string{"--file=/etc/shadow", "nginx", "a b.service", "x.service; id", "../x.service", ""} {
		if _, err := st.s.ServiceLog(ctx, host.ID, unit, 50); err != ErrUnit {
			t.Errorf("%q: %v", unit, err)
		}
	}
	if len(ran) != before {
		t.Errorf("it ran %v", ran[before:])
	}
}

func TestAServerCanKeepItsServicesToItself(t *testing.T) {
	st := newSite(t)
	key := newKey(t)
	if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), "quiet", key); err != nil {
		t.Fatal(err)
	}
	var ran []string
	ex := fakeHost(t, &policy.Policy{System: "read-only", Services: "off", Docker: "off"})
	withServices(ex, &ran)
	st.run(key, ex)
	host := st.wait(func(h Host) bool { return h.Connected && h.Facts != nil })
	ran = nil

	var refused Refused
	_, err := st.s.Services(t.Context(), host.ID)
	if !errors.As(err, &refused) || !strings.Contains(refused.Text, `The server refused: this host allows "off" for its services`) || !ForPerson(err) {
		t.Errorf("services: %v", err)
	}
	if _, err := st.s.ServiceLog(t.Context(), host.ID, "nginx.service", 10); !errors.As(err, &refused) {
		t.Errorf("log: %v", err)
	}
	if len(ran) != 0 {
		t.Errorf("it ran %v", ran)
	}
}

func TestAnAgentThatDoesNotAnswer(t *testing.T) {
	st := newSite(t)
	key := newKey(t)
	if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), "slow", key); err != nil {
		t.Fatal(err)
	}
	// The agent calls once, takes the question about its facts, and goes quiet.
	if code := st.call(key, "poll", `{}`); code != http.StatusOK {
		t.Fatalf("first call got %d", code)
	}
	host := st.wait(func(h Host) bool { return h.Connected })
	real := st.s.now
	st.s.now = func() time.Time { return real().Add(-20 * time.Second) } // so that the wait is short and the host still counts as connected
	start := time.Now()
	st.s.pollWait = 0
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	go func() { _, err := st.s.Services(ctx, host.ID); done <- err }()
	if err := <-done; err == nil || time.Since(start) > 5*time.Second {
		t.Errorf("got %v after %s", err, time.Since(start))
	}
	st.s.mu.Lock()
	left := len(st.s.queue[host.ID])
	st.s.mu.Unlock()
	if left != 0 {
		t.Errorf("%d questions are still waiting for the agent", left)
	}
}
