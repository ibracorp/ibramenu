package hostexec

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/agent-poc/internal/ops"
	"github.com/ibracorp/ibramenu/agent-poc/internal/policy"
)

// host is an Executor whose programs are recorded instead of run.
type host struct {
	*Executor
	ran []string
}

func newHost(t *testing.T, p policy.Policy) *host {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := policy.Save(path, p); err != nil {
		t.Fatal(err)
	}
	h := &host{}
	h.Executor = &Executor{
		Version: "1.0.0", PolicyPath: path, DockerSocket: filepath.Join(t.TempDir(), "none.sock"),
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			h.ran = append(h.ran, name+" "+strings.Join(args, " "))
			if name == "apt-cache" {
				return []byte("demo:\n  Installed: 1.0\n  Candidate: 2.0\n"), nil
			}
			return nil, nil
		},
	}
	return h
}

func req(op, params string) ops.Request {
	r := ops.Request{Op: op}
	if params != "" {
		r.Params = json.RawMessage(params)
	}
	return r
}

// Whatever the server sends, nothing outside the fixed list and the host's
// policy may start a program.
func TestHostileRequestsRunNothing(t *testing.T) {
	maintenance := policy.Policy{Level: "maintenance", Services: []string{"nginx.service"}}
	cases := []struct {
		name   string
		policy policy.Policy
		req    ops.Request
		code   string
	}{
		{"an operation that is not on the list", maintenance, req("shell.run", `{"cmd":"id"}`), ops.CodeRefused},
		{"a restart on a read-only host", policy.Policy{Level: "read-only", Services: []string{"nginx.service"}}, req("service.restart", `{"unit":"nginx.service"}`), ops.CodeRefused},
		{"an install on a read-only host", policy.Default, req("updates.install", `{"packages":[{"name":"demo","version":"2.0"}]}`), ops.CodeRefused},
		{"a service that is not on the host's list", maintenance, req("service.restart", `{"unit":"ssh.service"}`), ops.CodeRefused},
		{"a shell command in a service name", maintenance, req("service.restart", `{"unit":"nginx.service; rm -rf /"}`), ops.CodeInvalid},
		{"an option in place of a service name", maintenance, req("service.restart", `{"unit":"--help.service"}`), ops.CodeInvalid},
		{"a path in place of a service name", maintenance, req("service.restart", `{"unit":"../../etc/x.service"}`), ops.CodeInvalid},
		{"an extra field", maintenance, req("service.restart", `{"unit":"nginx.service","as":"root"}`), ops.CodeInvalid},
		{"a second value after the first", maintenance, req("service.restart", `{"unit":"nginx.service"}{"unit":"ssh.service"}`), ops.CodeInvalid},
		{"an option in place of a package", maintenance, req("updates.install", `{"packages":[{"name":"-o","version":"2.0"}]}`), ops.CodeInvalid},
		{"an option hidden in a version", maintenance, req("updates.install", `{"packages":[{"name":"demo","version":"2.0 -o APT::Update::Pre-Invoke::=id"}]}`), ops.CodeInvalid},
		{"a version that was not approved by apt's offer", maintenance, req("updates.install", `{"packages":[{"name":"demo","version":"3.0"}]}`), ops.CodeRefused},
		{"parameters on an operation that takes none", maintenance, req("updates.list", `{"refresh":"$(id)"}`), ops.CodeInvalid},
		{"Docker while it is switched off", maintenance, req("docker.containers.list", ""), ops.CodeRefused},
		{"a Compose deployment below full control", policy.Policy{Level: "maintenance", Docker: true}, req("compose.deploy", `{}`), ops.CodeRefused},
		{"an agent update while updates are off", maintenance, req("agent.update", `{"manifest":"m","signature":"s","file":"f"}`), ops.CodeRefused},
		{"a request to change the level", maintenance, req("policy.set", `{"level":"full"}`), ops.CodeRefused},
	}
	for _, c := range cases {
		h := newHost(t, c.policy)
		res := h.Do(context.Background(), c.req)
		if res.OK || res.Code != c.code {
			t.Errorf("%s: got ok=%v code=%q (%s), want %q", c.name, res.OK, res.Code, res.Error, c.code)
		}
		for _, cmd := range h.ran {
			if !strings.HasPrefix(cmd, "apt-cache policy -- ") {
				t.Errorf("%s: it ran %q", c.name, cmd)
			}
		}
	}
}

func TestAllowedRequestsRunFixedCommands(t *testing.T) {
	h := newHost(t, policy.Policy{Level: "maintenance", Services: []string{"nginx.service"}})
	if res := h.Do(context.Background(), req("service.restart", `{"unit":"nginx.service"}`)); !res.OK {
		t.Fatalf("restart refused: %s", res.Error)
	}
	if res := h.Do(context.Background(), req("updates.install", `{"packages":[{"name":"demo","version":"2.0"}]}`)); !res.OK {
		t.Fatalf("install refused: %s", res.Error)
	}
	want := []string{
		"systemctl restart -- nginx.service",
		"apt-cache policy -- demo",
		"apt-get install --yes --only-upgrade --no-install-recommends -- demo=2.0",
	}
	if strings.Join(h.ran, "\n") != strings.Join(want, "\n") {
		t.Errorf("ran:\n%s\nwant:\n%s", strings.Join(h.ran, "\n"), strings.Join(want, "\n"))
	}
}

func TestNoPolicyFileMeansReadOnly(t *testing.T) {
	h := newHost(t, policy.Default)
	os.Remove(h.PolicyPath)
	if res := h.Do(context.Background(), req("system.info", "")); !res.OK {
		t.Errorf("reading was refused: %s", res.Error)
	}
	if res := h.Do(context.Background(), req("service.restart", `{"unit":"nginx.service"}`)); res.Code != ops.CodeRefused {
		t.Errorf("a host without a policy allowed a restart")
	}
}

func TestPolicyOthersCanChangeAllowsNothing(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to own the file")
	}
	h := newHost(t, policy.Policy{Level: "full"})
	h.StrictPolicy = true
	os.Chmod(h.PolicyPath, 0o666)
	if res := h.Do(context.Background(), req("system.info", "")); res.Code != ops.CodeRefused {
		t.Errorf("a policy file that anyone can write was trusted")
	}
}

func TestParseUpgrades(t *testing.T) {
	out := `Reading package lists...
The following packages will be upgraded:
  libssl3 demo
Inst libssl3 [3.0.11-1] (3.0.13-1~deb12u1 Debian-Security:12/stable-security [amd64])
Inst demo [1.0] (2.0 local [all])
Inst newdep (1.5 Debian:12.5/stable [amd64])
Conf libssl3 (3.0.13-1~deb12u1 Debian-Security:12/stable-security [amd64])
`
	got := ParseUpgrades([]byte(out))
	want := []Update{
		{Name: "libssl3", Current: "3.0.11-1", New: "3.0.13-1~deb12u1", Security: true},
		{Name: "demo", Current: "1.0", New: "2.0"},
		{Name: "newdep", New: "1.5"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d updates, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("update %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A stand-in Docker socket shows which calls reach Docker, and that
// passwords in container settings do not come back.
func TestDockerCallsAreFixedAndSecretsStayBehind(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var calls []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.URL.Path == "/containers/json" {
			w.Write([]byte(`[{"Id":"` + id + `","Names":["/db"],"Image":"postgres","State":"running","Status":"Up",
			 "Labels":{"com.docker.compose.project":"shop","secret":"hunter2"},"Env":["POSTGRES_PASSWORD=hunter2"]}]`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h := newHost(t, policy.Policy{Level: "maintenance", Docker: true})
	ln, err := net.Listen("unix", h.DockerSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go http.Serve(ln, mux)

	res := h.Do(context.Background(), req("docker.containers.list", ""))
	if !res.OK || strings.Contains(string(res.Data), "hunter2") || !strings.Contains(string(res.Data), `"project":"shop"`) {
		t.Errorf("list: ok=%v data=%s err=%s", res.OK, res.Data, res.Error)
	}
	for _, bad := range []string{`{"id":"../../images/json"}`, `{"id":"0123456789ab/exec"}`, `{"id":"ffffffffffff"}`} {
		if res := h.Do(context.Background(), req("docker.container.restart", bad)); res.Code != ops.CodeInvalid {
			t.Errorf("restart %s: got %q (%s)", bad, res.Code, res.Error)
		}
	}
	if res := h.Do(context.Background(), req("docker.container.restart", `{"id":"0123456789ab"}`)); !res.OK {
		t.Errorf("restart refused: %s", res.Error)
	}
	for _, c := range calls {
		if c != "GET /containers/json?all=1" && c != "POST /containers/"+id+"/restart?t=10" {
			t.Errorf("an unexpected call reached Docker: %s", c)
		}
	}
}
