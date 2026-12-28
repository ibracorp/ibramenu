package hostexec

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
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
		{"a policy with something unknown in it", `{"system":"manage","shell":true}`, `{"op":"agent.info"}`, ops.CodeRefused, "policy cannot be used"},
		{"a policy that is not JSON", `system=manage`, `{"op":"agent.info"}`, ops.CodeRefused, "policy cannot be used"},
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
	res := e.Do(t.Context(), ops.Request{Op: ops.AgentInfo})
	if res.OK || res.Code != ops.CodeRefused || !strings.Contains(res.Error, "must belong to root") {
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
	want := "apt-get install --yes --quiet --only-upgrade --no-remove -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold -- nginx=1.22.1-9+deb12u1 libssl3=3.0.15-1~deb12u1"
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
