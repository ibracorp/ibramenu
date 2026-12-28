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
