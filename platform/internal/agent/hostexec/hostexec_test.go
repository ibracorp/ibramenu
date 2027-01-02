package hostexec

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

func executor(t *testing.T, policy string) (*Executor, *[]string) {
	t.Helper()
	root := t.TempDir()
	ran := &[]string{}
	e := &Executor{
		Version: "1.2.3", PolicyPath: filepath.Join(root, "policy.json"), Root: root,
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			*ran = append(*ran, strings.Join(append([]string{name}, args...), " "))
			return []byte("none\n"), os.ErrNotExist
		},
	}
	if policy != "" {
		if err := os.WriteFile(e.PolicyPath, []byte(policy), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return e, ran
}

func TestRefusals(t *testing.T) {
	for _, test := range []struct{ name, policy, request, code, text string }{
		{"an operation that is not on the list", "", `{"op":"shell.run","params":{"cmd":"id"}}`, ops.CodeRefused, "not on the list"},
		{"no operation", "", `{}`, ops.CodeRefused, "not on the list"},
		{"an area that is off", `{"system":"off"}`, `{"op":"system.info"}`, ops.CodeRefused, `allows "off" for its system`},
		{"an area that the policy leaves out", `{"docker":"manage"}`, `{"op":"system.info"}`, ops.CodeRefused, `allows "off"`},
		{"a policy with a level that does not exist", `{"system":"root"}`, `{"op":"system.info"}`, ops.CodeRefused, "policy cannot be used"},
		{"a policy with something unknown in it", `{"system":"manage","shell":true}`, `{"op":"services.list"}`, ops.CodeRefused, "policy cannot be used"},
		{"a policy that is not JSON", `system=manage`, `{"op":"docker.info"}`, ops.CodeRefused, "policy cannot be used"},
		{"parameters where none are taken", "", `{"op":"system.info","params":{"path":"/etc/shadow"}}`, ops.CodeInvalid, "takes no parameters"},
	} {
		e, ran := executor(t, test.policy)
		var req ops.Request
		if err := json.Unmarshal([]byte(test.request), &req); err != nil {
			t.Fatal(err)
		}
		res := e.Do(t.Context(), req)
		if res.OK || res.Code != test.code || !strings.Contains(res.Error, test.text) || res.Data != nil {
			t.Errorf("%s: got %+v", test.name, res)
		}
		if len(*ran) != 0 {
			t.Errorf("%s: it ran %v", test.name, *ran)
		}
	}
}

func TestAgentInfoWorksWithEverythingOff(t *testing.T) {
	e, _ := executor(t, `{"system":"off","services":"off","docker":"off"}`)
	res := e.Do(t.Context(), ops.Request{Op: ops.AgentInfo})
	if !res.OK || string(res.Data) != `{"version":"1.2.3","limits":{"system":"off","services":"off","docker":"off"}}` {
		t.Errorf("got %+v %s", res, res.Data)
	}
}

func TestWithoutAPolicyTheHostIsReadOnly(t *testing.T) {
	e, ran := executor(t, "")
	res := e.Do(t.Context(), ops.Request{Op: ops.AgentInfo})
	if !res.OK || !strings.Contains(string(res.Data), `"limits":{"system":"read-only","services":"read-only","docker":"read-only"}`) {
		t.Errorf("got %+v %s", res, res.Data)
	}
	// Facts that cannot be read are left empty, and the rest still comes.
	res = e.Do(t.Context(), ops.Request{Op: ops.SystemInfo, Params: json.RawMessage(`{}`)})
	var facts ops.SystemFacts
	if err := json.Unmarshal(res.Data, &facts); !res.OK || err != nil || facts.OS != "" || facts.Virtualization != "" ||
		facts.RebootRequired || facts.CPUs == 0 || facts.DiskTotal == 0 {
		t.Errorf("got %+v %+v %v", res, facts, err)
	}
	if len(*ran) != 1 || (*ran)[0] != "systemd-detect-virt" {
		t.Errorf("it ran %v", *ran)
	}
}

func TestAStrictPolicyMustBelongToRoot(t *testing.T) {
	e, _ := executor(t, `{"system":"manage"}`)
	e.StrictPolicy = true
	if os.Geteuid() == 0 {
		// Root owns the file here, so make it writable by others instead.
		if err := os.Chmod(e.PolicyPath, 0o666); err != nil {
			t.Fatal(err)
		}
	}
	res := e.Do(t.Context(), ops.Request{Op: ops.SystemInfo})
	if res.OK || res.Code != ops.CodeRefused || !strings.Contains(res.Error, "must belong to root") {
		t.Errorf("got %+v", res)
	}
	// The agent says why, and that it allows nothing.
	var facts ops.AgentFacts
	res = e.Do(t.Context(), ops.Request{Op: ops.AgentInfo})
	if !res.OK || json.Unmarshal(res.Data, &facts) != nil || facts.Limits.System != "off" || !strings.Contains(facts.PolicyProblem, "must belong to root") {
		t.Errorf("got %+v", res)
	}
}

func TestRunCommandUsesNoShell(t *testing.T) {
	out, err := RunCommand(t.Context(), "echo", "$(id)", ";", "id")
	if err != nil || string(out) != "$(id) ; id\n" {
		t.Errorf("got %q %v", out, err)
	}
}

func TestServiceLogs(t *testing.T) {
	e, ran := executor(t, "")
	long := strings.Repeat("a line of the log\n", maxLog/10)
	e.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		*ran = append(*ran, strings.Join(append([]string{name}, args...), " "))
		return []byte(long + "the last line\xff\n"), nil
	}
	res := e.Do(t.Context(), ops.Request{Op: ops.ServiceLogs, Params: json.RawMessage(`{"unit":"ssh.service","lines":1000}`)})
	var log ops.ServiceLog
	if err := json.Unmarshal(res.Data, &log); !res.OK || err != nil {
		t.Fatalf("got %+v %v", res, err)
	}
	// The newest part is kept, from the start of a line, as valid text.
	if !log.Cut || len(log.Text) > maxLog+8 || !strings.HasPrefix(log.Text, "a line of the log\n") || !strings.HasSuffix(log.Text, "the last line\uFFFD\n") {
		t.Errorf("log: cut %v, %d bytes, starts %q", log.Cut, len(log.Text), log.Text[:20])
	}
	if len(*ran) != 1 || (*ran)[0] != "journalctl --unit=ssh.service --lines=1000 --no-pager --quiet --output=short-iso" {
		t.Errorf("it ran %v", *ran)
	}

	*ran = nil
	for _, params := range []string{
		`{"unit":"ssh.service","lines":1001}`, `{"unit":"ssh.service","lines":0}`, `{"unit":"ssh.service"}`,
		`{"unit":"--merge","lines":5}`, `{"unit":"ssh.service; reboot","lines":5}`, `{"unit":"ssh.socket","lines":5}`,
		`{"unit":"ssh.service","lines":5,"since":"1970"}`, `{"unit":"ssh.service","lines":5} {}`, ``, `[]`,
	} {
		res := e.Do(t.Context(), ops.Request{Op: ops.ServiceLogs, Params: json.RawMessage(params)})
		if res.OK || res.Code != ops.CodeInvalid {
			t.Errorf("%s: got %+v", params, res)
		}
	}
	if len(*ran) != 0 {
		t.Errorf("it ran %v", *ran)
	}

	// With services off, neither the list nor a log is read.
	off, ran := executor(t, `{"system":"manage","services":"off","docker":"manage"}`)
	for _, req := range []ops.Request{{Op: ops.ServicesList}, {Op: ops.ServiceLogs, Params: json.RawMessage(`{"unit":"ssh.service","lines":5}`)}} {
		if res := off.Do(t.Context(), req); res.OK || res.Code != ops.CodeRefused {
			t.Errorf("%s with services off: %+v", req.Op, res)
		}
	}
	if len(*ran) != 0 {
		t.Errorf("it ran %v", *ran)
	}
}

func TestServicesListFailsWithoutSystemd(t *testing.T) {
	e, _ := executor(t, "") // its Run always fails
	if res := e.Do(t.Context(), ops.Request{Op: ops.ServicesList}); res.OK || res.Code != ops.CodeFailed {
		t.Errorf("got %+v", res)
	}
}

const simulation = `NOTE: This is only a simulation!
Reading package lists...
Building dependency tree...
Calculating upgrade...
The following NEW packages will be installed:
  linux-image-6.1.0-28-amd64
The following packages will be upgraded:
  libssl3 nginx
Inst libssl3 [3.0.11-1~deb12u2] (3.0.15-1~deb12u1 Debian-Security:12/stable-security [amd64])
Inst linux-image-6.1.0-28-amd64 (6.1.119-1 Debian:12.8/stable [amd64])
Inst nginx [1.22.1-9] (1.22.1-9+deb12u1 Debian:12.8/stable [amd64]) []
Conf libssl3 (3.0.15-1~deb12u1 Debian-Security:12/stable-security [amd64])
Remv oldthing [1.0]
`

// withApt makes the stand-in programs answer like a Debian host.
func withApt(e *Executor, ran *[]string, fail string) {
	e.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		*ran = append(*ran, line)
		if fail != "" && strings.Contains(line, fail) {
			return []byte("E: something broke\n"), os.ErrInvalid
		}
		switch {
		case strings.HasPrefix(line, "apt-get --simulate"):
			return []byte(simulation), nil
		case strings.HasPrefix(line, "systemctl is-active"):
			return []byte("active\n"), nil
		}
		return []byte("done\n"), nil
	}
}

func do(t *testing.T, e *Executor, op, params string) ops.Result {
	t.Helper()
	req := ops.Request{Op: op}
	if params != "" {
		req.Params = json.RawMessage(params)
	}
	return e.Do(t.Context(), req)
}

func TestUpdatesList(t *testing.T) {
	e, ran := executor(t, "")
	withApt(e, ran, "")
	lists := filepath.Join(e.Root, "/var/lib/apt/lists")
	os.MkdirAll(lists, 0o755)
	os.WriteFile(filepath.Join(lists, "deb.debian.org_dists_bookworm_InRelease"), nil, 0o644)
	os.MkdirAll(filepath.Join(e.Root, "run"), 0o755)
	os.WriteFile(filepath.Join(e.Root, "run/reboot-required"), nil, 0o644)

	res := do(t, e, ops.UpdatesList, "")
	var list ops.UpdateList
	if !res.OK || json.Unmarshal(res.Data, &list) != nil {
		t.Fatalf("got %+v", res)
	}
	want := []ops.Update{
		{Name: "libssl3", Current: "3.0.11-1~deb12u2", New: "3.0.15-1~deb12u1", Security: true},
		{Name: "linux-image-6.1.0-28-amd64", New: "6.1.119-1"},
		{Name: "nginx", Current: "1.22.1-9", New: "1.22.1-9+deb12u1"},
	}
	if len(list.Updates) != len(want) {
		t.Fatalf("updates: %+v", list.Updates)
	}
	for i := range want {
		if list.Updates[i] != want[i] {
			t.Errorf("update %d: got %+v, want %+v", i, list.Updates[i], want[i])
		}
	}
	if !list.RebootRequired || list.ListsAt == 0 {
		t.Errorf("got %+v", list)
	}
	// Listing changes nothing: only the simulation ran.
	if len(*ran) != 1 || (*ran)[0] != "apt-get --simulate --quiet upgrade --with-new-pkgs" {
		t.Errorf("it ran %v", *ran)
	}
}

func TestChangesNeedManage(t *testing.T) {
	for _, test := range []struct{ policy, op, params string }{
		{"", ops.UpdatesRefresh, ""},
		{"", ops.UpdatesInstall, `{"packages":[{"name":"nginx","version":"1.22.1-9+deb12u1"}]}`},
		{"", ops.ServiceRestart, `{"unit":"nginx.service"}`},
		{"", ops.SystemPower, `{"action":"reboot"}`},
		{`{"system":"read-only","services":"manage"}`, ops.SystemPower, `{"action":"shutdown"}`},
		// One area's limit does not open another.
		{`{"system":"manage","services":"read-only"}`, ops.ServiceRestart, `{"unit":"nginx.service"}`},
		{`{"system":"read-only","services":"manage"}`, ops.UpdatesInstall, `{"packages":[{"name":"nginx","version":"1.22.1-9+deb12u1"}]}`},
	} {
		e, ran := executor(t, test.policy)
		withApt(e, ran, "")
		res := do(t, e, test.op, test.params)
		if res.OK || res.Code != ops.CodeRefused || len(*ran) != 0 {
			t.Errorf("%s with policy %q: %+v, ran %v", test.op, test.policy, res, *ran)
		}
	}
}

const manage = `{"system":"manage","services":"manage"}`

func TestInstallOnlyWhatWasApproved(t *testing.T) {
	e, ran := executor(t, manage)
	withApt(e, ran, "")
	res := do(t, e, ops.UpdatesInstall, `{"packages":[
		{"name":"nginx","version":"1.22.1-9+deb12u1"},
		{"name":"linux-image-6.1.0-28-amd64","version":"6.1.119-1"},
		{"name":"libssl3","version":"3.0.15-1~deb12u1"}]}`)
	if !res.OK {
		t.Fatalf("got %+v", res)
	}
	// The new package is not named: it comes along with what needs it.
	want := "apt-get install --yes --quiet --only-upgrade --no-remove -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -o DPkg::Lock::Timeout=120 -- nginx=1.22.1-9+deb12u1 libssl3=3.0.15-1~deb12u1"
	if len(*ran) != 2 || (*ran)[1] != want {
		t.Errorf("it ran %q", *ran)
	}
	var outcome ops.Outcome
	if json.Unmarshal(res.Data, &outcome) != nil || outcome.Output != "done\n" {
		t.Errorf("outcome: %s", res.Data)
	}
}

func TestInstallRefusals(t *testing.T) {
	for _, test := range []struct{ name, params, code string }{
		{"a version that is no longer the one offered", `{"packages":[{"name":"nginx","version":"1.22.1-9"}]}`, ops.CodeRefused},
		{"one of several is not offered", `{"packages":[{"name":"libssl3","version":"3.0.15-1~deb12u1"},{"name":"netcat","version":"1.10"}]}`, ops.CodeRefused},
		{"only a package that is not installed", `{"packages":[{"name":"linux-image-6.1.0-28-amd64","version":"6.1.119-1"}]}`, ops.CodeRefused},
		{"no packages", `{"packages":[]}`, ops.CodeInvalid},
		{"a name that is an option", `{"packages":[{"name":"--reinstall","version":"1"}]}`, ops.CodeInvalid},
		{"a name with a path", `{"packages":[{"name":"./evil.deb","version":"1"}]}`, ops.CodeInvalid},
		{"a version with an option in it", `{"packages":[{"name":"nginx","version":"1 -o APT::Update::Pre-Invoke::=id"}]}`, ops.CodeInvalid},
		{"the same package twice", `{"packages":[{"name":"nginx","version":"1.22.1-9+deb12u1"},{"name":"nginx","version":"1.22.1-9+deb12u1"}]}`, ops.CodeInvalid},
		{"something else beside the packages", `{"packages":[{"name":"nginx","version":"1.22.1-9+deb12u1"}],"options":["--allow-downgrades"]}`, ops.CodeInvalid},
	} {
		e, ran := executor(t, manage)
		withApt(e, ran, "")
		res := do(t, e, ops.UpdatesInstall, test.params)
		if res.OK || res.Code != test.code {
			t.Errorf("%s: got %+v", test.name, res)
		}
		for _, line := range *ran {
			if !strings.HasPrefix(line, "apt-get --simulate") {
				t.Errorf("%s: it ran %q", test.name, line)
			}
		}
	}
}

func TestAFailedInstallKeepsItsOutput(t *testing.T) {
	e, ran := executor(t, manage)
	withApt(e, ran, "apt-get install")
	res := do(t, e, ops.UpdatesInstall, `{"packages":[{"name":"nginx","version":"1.22.1-9+deb12u1"}]}`)
	var outcome ops.Outcome
	if res.OK || res.Code != ops.CodeFailed || json.Unmarshal(res.Data, &outcome) != nil || outcome.Output != "E: something broke\n" {
		t.Errorf("got %+v", res)
	}
}

func TestRestartAService(t *testing.T) {
	e, ran := executor(t, manage)
	withApt(e, ran, "")
	if res := do(t, e, ops.ServiceRestart, `{"unit":"nginx.service"}`); !res.OK {
		t.Fatalf("got %+v", res)
	}
	if got := strings.Join(*ran, "; "); got != "systemctl restart -- nginx.service; systemctl is-active -- nginx.service" {
		t.Errorf("it ran %q", got)
	}

	for _, test := range []struct{ name, params, code string }{
		{"the agent itself", `{"unit":"ibramenu-agent.service"}`, ops.CodeRefused},
		{"an option", `{"unit":"--force.service"}`, ops.CodeInvalid},
		{"not a service", `{"unit":"dev-sda1.device"}`, ops.CodeInvalid},
		{"two names", `{"unit":"a.service b.service"}`, ops.CodeInvalid},
	} {
		e, ran := executor(t, manage)
		withApt(e, ran, "")
		if res := do(t, e, ops.ServiceRestart, test.params); res.OK || res.Code != test.code || len(*ran) != 0 {
			t.Errorf("%s: got %+v, ran %v", test.name, res, *ran)
		}
	}

	// A service that fails to come back is a failure.
	e, ran = executor(t, manage)
	e.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if args[0] == "is-active" {
			return []byte("failed\n"), os.ErrInvalid
		}
		return nil, nil
	}
	if res := do(t, e, ops.ServiceRestart, `{"unit":"nginx.service"}`); res.OK || !strings.Contains(res.Error, `is now "failed"`) {
		t.Errorf("got %+v", res)
	}
}

// updater gives an executor what it needs to update itself, with a release
// key that the test holds.
func updater(t *testing.T, e *Executor) (key ed25519.PrivateKey, tried chan release.Manifest) {
	t.Helper()
	private, public, err := release.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	key, _ = release.PrivateKey(private)
	trusted, _ := release.Trusted(public)
	tried = make(chan release.Manifest, 1)
	incoming := filepath.Join(e.Root, "incoming")
	os.MkdirAll(incoming, 0o755)
	e.Update = &Updater{
		Incoming: incoming, Staged: filepath.Join(e.Root, "agent.new"), Trusted: trusted, Arch: "amd64",
		Try: func(m release.Manifest) { tried <- m },
	}
	return key, tried
}

func leave(t *testing.T, e *Executor, key ed25519.PrivateKey, version string, program []byte) {
	t.Helper()
	sig, err := release.Sign(key, version, "amd64", program)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(e.Update.Incoming, IncomingProgram), program, 0o644)
	os.WriteFile(filepath.Join(e.Update.Incoming, IncomingSignature), sig, 0o644)
}

func TestTheAgentTakesASignedNewerRelease(t *testing.T) {
	e, ran := executor(t, manage)
	key, tried := updater(t, e)
	leave(t, e, key, "1.3.0", []byte("new agent"))
	res := do(t, e, ops.AgentUpdate, "")
	if !res.OK || !strings.Contains(string(res.Data), "will roll back to 1.2.3") {
		t.Fatalf("got %+v", res)
	}
	if m := <-tried; m.Version != "1.3.0" {
		t.Errorf("tried %+v", m)
	}
	staged, err := os.ReadFile(e.Update.Staged)
	info, _ := os.Stat(e.Update.Staged)
	if err != nil || string(staged) != "new agent" || info.Mode().Perm() != 0o755 {
		t.Errorf("staged: %q %v %v", staged, info, err)
	}
	if len(*ran) != 0 {
		t.Errorf("it ran %v", *ran)
	}
}

func TestWhatTheAgentDoesNotUpdateTo(t *testing.T) {
	stranger, _, _ := release.NewKey()
	strangerKey, _ := release.PrivateKey(stranger)
	for _, test := range []struct {
		name, policy, want string
		code               string
		prepare            func(e *Executor, key ed25519.PrivateKey)
	}{
		{"a host that only allows reading", "", `needs "manage"`, ops.CodeRefused, func(e *Executor, key ed25519.PrivateKey) {
			leave(t, e, key, "1.3.0", []byte("new"))
		}},
		{"an older release", manage, "never goes back", ops.CodeRefused, func(e *Executor, key ed25519.PrivateKey) {
			leave(t, e, key, "1.2.2", []byte("old"))
		}},
		{"the release that runs", manage, "is not newer", ops.CodeRefused, func(e *Executor, key ed25519.PrivateKey) {
			leave(t, e, key, "1.2.3", []byte("same"))
		}},
		{"a program signed by someone else", manage, "not signed by the project's release key", ops.CodeRefused, func(e *Executor, _ ed25519.PrivateKey) {
			leave(t, e, strangerKey, "9.0.0", []byte("evil"))
		}},
		{"a program that was swapped after signing", manage, "not the one that was signed", ops.CodeRefused, func(e *Executor, key ed25519.PrivateKey) {
			leave(t, e, key, "1.3.0", []byte("new"))
			os.WriteFile(filepath.Join(e.Update.Incoming, IncomingProgram), []byte("evil"), 0o644)
		}},
		{"a link to a file of root", manage, "could not be read", ops.CodeFailed, func(e *Executor, key ed25519.PrivateKey) {
			leave(t, e, key, "1.3.0", []byte("new"))
			secret := filepath.Join(e.Root, "shadow")
			os.WriteFile(secret, []byte("new"), 0o600)
			os.Remove(filepath.Join(e.Update.Incoming, IncomingProgram))
			os.Symlink(secret, filepath.Join(e.Update.Incoming, IncomingProgram))
		}},
		{"nothing fetched", manage, "could not be read", ops.CodeFailed, func(*Executor, ed25519.PrivateKey) {}},
		{"an agent without a release key", manage, "built without a release key", ops.CodeRefused, func(e *Executor, key ed25519.PrivateKey) {
			leave(t, e, key, "1.3.0", []byte("new"))
			e.Update.Trusted = nil
		}},
	} {
		e, _ := executor(t, test.policy)
		key, tried := updater(t, e)
		test.prepare(e, key)
		res := do(t, e, ops.AgentUpdate, "")
		if res.OK || res.Code != test.code || !strings.Contains(res.Error, test.want) {
			t.Errorf("%s: got %+v", test.name, res)
		}
		if _, err := os.Stat(e.Update.Staged); err == nil {
			t.Errorf("%s: a program was staged", test.name)
		}
		select {
		case m := <-tried:
			t.Errorf("%s: it tried %+v", test.name, m)
		default:
		}
	}
	// An agent that is itself on trial does not start another update.
	e, _ := executor(t, manage)
	if res := do(t, e, ops.AgentUpdate, ""); res.OK || res.Code != ops.CodeRefused {
		t.Errorf("without an updater: %+v", res)
	}
}

func TestSystemInfoReportsHardwareAddresses(t *testing.T) {
	e, _ := executor(t, `{"system":"read-only"}`)
	for name, address := range map[string]string{
		"eth0":        "BC:24:11:2E:C5:4A\n",
		"ens19":       "bc:24:11:2e:c5:4b\n",
		"eth1":        "bc:24:11:2e:c5:4a\n", // the same address twice
		"lo":          "00:00:00:00:00:00\n",
		"docker0":     "02:42:ac:11:00:01\n",
		"veth1a2b3c":  "9a:11:22:33:44:55\n",
		"br-0f1e2d3c": "02:42:11:22:33:44\n",
		"sit0":        "00:00:00:00\n",
		"dummy0":      "00:00:00:00:00:00\n",
	} {
		dir := filepath.Join(e.Root, "sys/class/net", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "address"), []byte(address), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := e.Do(t.Context(), ops.Request{Op: ops.SystemInfo})
	if !res.OK {
		t.Fatalf("got %+v", res)
	}
	var facts ops.SystemFacts
	if err := json.Unmarshal(res.Data, &facts); err != nil {
		t.Fatal(err)
	}
	if want := []string{"bc:24:11:2e:c5:4a", "bc:24:11:2e:c5:4b"}; !slices.Equal(facts.MACs, want) {
		t.Errorf("got %v, want %v", facts.MACs, want)
	}
}

func TestSystemInfoReportsEveryDiskOfItsOwn(t *testing.T) {
	e, _ := executor(t, `{"system":"read-only"}`)
	for _, dir := range []string{"proc", "var", "srv/my films", "mnt/share", "var/lib/docker/overlay2/x", "home"} {
		if err := os.MkdirAll(filepath.Join(e.Root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mounts := `/dev/sda2 / ext4 rw 0 0
proc /proc proc rw 0 0
tmpfs /run tmpfs rw 0 0
/dev/sda3 /var xfs rw 0 0
/dev/sdb1 /srv/my\040films ext4 rw 0 0
/dev/sdb1 /home ext4 rw 0 0
nas:/films /mnt/share nfs4 rw 0 0
overlay /var/lib/docker/overlay2/x overlay rw 0 0
/dev/sdc1 /gone ext4 rw 0 0
`
	if err := os.WriteFile(filepath.Join(e.Root, "proc/mounts"), []byte(mounts), 0o644); err != nil {
		t.Fatal(err)
	}
	res := e.Do(t.Context(), ops.Request{Op: ops.SystemInfo})
	var facts ops.SystemFacts
	if err := json.Unmarshal(res.Data, &facts); err != nil || !res.OK {
		t.Fatalf("got %+v, %v", res, err)
	}
	var places []string
	for _, d := range facts.Disks {
		places = append(places, d.Mount+" "+d.Type)
		if d.Total <= 0 || d.Used < 0 || d.Used > d.Total {
			t.Errorf("%s: %d of %d", d.Mount, d.Used, d.Total)
		}
	}
	if want := []string{"/ ext4", "/var xfs", "/srv/my films ext4"}; !slices.Equal(places, want) {
		t.Errorf("got %q, want %q", places, want)
	}
	if d, ok := facts.DiskFor("/var/cache/apt"); !ok || d.Mount != "/var" {
		t.Errorf("the disk of /var/cache/apt: %+v", d)
	}
	if d, ok := facts.DiskFor("/variable"); !ok || d.Mount != "/" {
		t.Errorf("the disk of /variable: %+v", d)
	}
}

func TestRebootAndShutDown(t *testing.T) {
	for _, test := range []struct{ action, runs, says string }{
		{"reboot", "systemctl reboot", "reboots"},
		{"shutdown", "systemctl poweroff", "shuts down"},
	} {
		e, ran := executor(t, manage)
		withApt(e, ran, "")
		os.MkdirAll(filepath.Join(e.Root, "run/systemd/system"), 0o755)
		var later func()
		e.Later = func(wait time.Duration, f func()) {
			if wait < time.Second {
				t.Errorf("%s: it waits %v, which leaves no time for the answer", test.action, wait)
			}
			later = f
		}
		res := do(t, e, ops.SystemPower, `{"action":"`+test.action+`"}`)
		var outcome ops.Outcome
		if !res.OK || json.Unmarshal(res.Data, &outcome) != nil || !strings.Contains(outcome.Output, test.says) {
			t.Fatalf("%s: got %+v", test.action, res)
		}
		// The answer comes first, and the host goes down afterwards.
		if len(*ran) != 0 || later == nil {
			t.Fatalf("%s: before the answer it ran %v", test.action, *ran)
		}
		later()
		if got := strings.Join(*ran, "; "); got != test.runs {
			t.Errorf("%s: it ran %q, want %q", test.action, got, test.runs)
		}
	}

	// Nothing else can be asked for, and a host without systemd is left alone.
	for _, test := range []struct{ name, params, code string }{
		{"another action", `{"action":"halt"}`, ops.CodeInvalid},
		{"an option", `{"action":"reboot --force"}`, ops.CodeInvalid},
		{"more than an action", `{"action":"reboot","force":true}`, ops.CodeInvalid},
		{"no action", ``, ops.CodeInvalid},
		{"no systemd", `{"action":"reboot"}`, ops.CodeRefused},
	} {
		e, ran := executor(t, manage)
		withApt(e, ran, "")
		e.Later = func(time.Duration, func()) { t.Errorf("%s: it planned a reboot", test.name) }
		if res := do(t, e, ops.SystemPower, test.params); res.OK || res.Code != test.code || len(*ran) != 0 {
			t.Errorf("%s: got %+v, ran %v", test.name, res, *ran)
		}
	}

}

// A typing mistake in the policy file must not look like "everything is
// off" with no reason: the agent still says what it is and what is wrong.
func TestABrokenPolicyIsReported(t *testing.T) {
	for _, policy := range []string{`{"system":"manage" "docker":"manage"}`, `{"system":"root"}`, `{"system":"manage","shell":true}`} {
		e, ran := executor(t, policy)
		res := do(t, e, ops.AgentInfo, "")
		var facts ops.AgentFacts
		if !res.OK || json.Unmarshal(res.Data, &facts) != nil {
			t.Fatalf("%s: got %+v", policy, res)
		}
		if facts.Version != "1.2.3" || facts.Limits != (ops.Limits{System: "off", Services: "off", Docker: "off"}) ||
			!strings.Contains(facts.PolicyProblem, "policy.json") {
			t.Errorf("%s: facts %+v", policy, facts)
		}
		// Everything else stays refused.
		if res := do(t, e, ops.SystemInfo, ""); res.OK || res.Code != ops.CodeRefused {
			t.Errorf("%s: system.info got %+v", policy, res)
		}
		if len(*ran) != 0 {
			t.Errorf("it ran %v", *ran)
		}
	}
	e, _ := executor(t, manage)
	var facts ops.AgentFacts
	if res := do(t, e, ops.AgentInfo, ""); !res.OK || json.Unmarshal(res.Data, &facts) != nil || facts.PolicyProblem != "" {
		t.Errorf("a good policy: %+v", res)
	}
}

// interrupt leaves what dpkg leaves when it is stopped halfway.
func interrupt(t *testing.T, e *Executor) string {
	t.Helper()
	dir := filepath.Join(e.Root, "var/lib/dpkg/updates")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0001"), []byte("Package: nginx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "0001")
}

func TestAnInterruptedInstallIsReportedAndRefused(t *testing.T) {
	e, ran := executor(t, manage)
	withApt(e, ran, "")
	var list ops.UpdateList
	if res := do(t, e, ops.UpdatesList, ""); !res.OK || json.Unmarshal(res.Data, &list) != nil || list.Interrupted {
		t.Fatalf("before: %+v", res)
	}
	interrupt(t, e)
	if res := do(t, e, ops.UpdatesList, ""); !res.OK || json.Unmarshal(res.Data, &list) != nil || !list.Interrupted {
		t.Fatalf("after: %+v", res)
	}
	*ran = nil
	res := do(t, e, ops.UpdatesInstall, `{"packages":[{"name":"nginx","version":"1.22.1-9+deb12u1"}]}`)
	if res.OK || res.Code != ops.CodeRefused || !strings.Contains(res.Error, "Finish the interrupted install") {
		t.Errorf("install: %+v", res)
	}
	for _, line := range *ran {
		if !strings.HasPrefix(line, "apt-get --simulate") {
			t.Errorf("it ran %q", line)
		}
	}
}

func TestFinishAnInterruptedInstall(t *testing.T) {
	e, ran := executor(t, manage)
	withApt(e, ran, "")
	journal := interrupt(t, e)
	var apart []string
	e.RunApart = func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		apart = append(apart, line)
		if name == "dpkg" {
			os.Remove(journal)
		}
		return []byte("ran " + name + "\n"), nil
	}
	res := do(t, e, ops.UpdatesRepair, "")
	var outcome ops.Outcome
	if !res.OK || json.Unmarshal(res.Data, &outcome) != nil || !strings.Contains(outcome.Output, "ran dpkg\nran apt-get\nThe interrupted install is finished.") {
		t.Fatalf("got %+v", res)
	}
	want := []string{
		"dpkg --configure -a --force-confdef --force-confold",
		"apt-get install --fix-broken --yes --quiet --no-remove -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -o DPkg::Lock::Timeout=120",
	}
	if !slices.Equal(apart, want) {
		t.Errorf("it ran %q", apart)
	}
	// It needs "manage", takes no parameters, and says so when it didn't help.
	if res := do(t, e, ops.UpdatesRepair, `{"force":true}`); res.OK || res.Code != ops.CodeInvalid {
		t.Errorf("with parameters: %+v", res)
	}
	interrupt(t, e)
	e.RunApart = func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	if res := do(t, e, ops.UpdatesRepair, ""); res.OK || res.Code != ops.CodeFailed {
		t.Errorf("still interrupted: %+v", res)
	}
	readOnly, _ := executor(t, "")
	if res := do(t, readOnly, ops.UpdatesRepair, ""); res.OK || res.Code != ops.CodeRefused {
		t.Errorf("read-only: %+v", res)
	}
}

// The package manager runs apart from the agent's service, so that a
// restart of the agent doesn't stop it halfway.
func TestInstallsRunApart(t *testing.T) {
	e, ran := executor(t, manage)
	withApt(e, ran, "")
	var apart []string
	e.RunApart = func(_ context.Context, name string, args ...string) ([]byte, error) {
		apart = append(apart, name+" "+args[0])
		return []byte("done\n"), nil
	}
	if res := do(t, e, ops.UpdatesInstall, `{"packages":[{"name":"nginx","version":"1.22.1-9+deb12u1"}]}`); !res.OK {
		t.Fatalf("got %+v", res)
	}
	if !slices.Equal(apart, []string{"apt-get install"}) || len(*ran) != 1 {
		t.Errorf("apart %q, inside %q", apart, *ran)
	}
}
