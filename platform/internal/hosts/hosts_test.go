package hosts

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

type site struct {
	t   *testing.T
	s   *Service
	url string
	dir string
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
	srv := httptest.NewUnstartedServer(s.AgentHandler())
	if srv.TLS, err = s.TLSConfig(); err != nil {
		t.Fatal(err)
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return &site{t, s, srv.URL, dir}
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
		Version: "3.1.4", PolicyPath: filepath.Join(root, "policy.json"), Root: root,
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
	resp.Body.Close()
	return resp.StatusCode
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
