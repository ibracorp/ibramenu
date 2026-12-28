package helper

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

func start(t *testing.T, allowedUID uint32) string {
	t.Helper()
	dir := t.TempDir()
	socket := filepath.Join(dir, "helper.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go Serve(ln, &hostexec.Executor{Version: "1.2.3", PolicyPath: filepath.Join(dir, "policy.json")}, allowedUID)
	return socket
}

func TestTheHelperAnswersItsOwnUser(t *testing.T) {
	socket := start(t, uint32(os.Getuid()))
	if res := Ask(socket, ops.Request{Op: ops.AgentInfo}); !res.OK || !strings.Contains(string(res.Data), `"version":"1.2.3"`) {
		t.Errorf("got %+v", res)
	}
	if res := Ask(socket, ops.Request{Op: "shell.run"}); res.OK || res.Code != ops.CodeRefused {
		t.Errorf("got %+v", res)
	}
}

func TestTheHelperRefusesOtherUsers(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may always ask")
	}
	socket := start(t, uint32(os.Getuid())+1)
	res := Ask(socket, ops.Request{Op: ops.AgentInfo})
	if res.OK || res.Code != ops.CodeRefused || !strings.Contains(res.Error, "only the agent's own network half") {
		t.Errorf("got %+v", res)
	}
}

func TestTheHelperRefusesWhatItCannotRead(t *testing.T) {
	socket := start(t, uint32(os.Getuid()))
	for name, text := range map[string]string{
		"something unknown in the request": `{"op":"agent.info","as":"root"}` + "\n",
		"two requests in one":              `{"op":"agent.info"}{"op":"agent.info"}` + "\n",
		"not JSON":                         "agent.info\n",
		"a request that is too long":       `{"op":"` + strings.Repeat("a", MaxRequest) + `"}` + "\n",
	} {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		go conn.Write([]byte(text))
		buf := make([]byte, 4096)
		n, _ := conn.Read(buf)
		conn.Close()
		if got := string(buf[:n]); !strings.Contains(got, `"code":"invalid"`) {
			t.Errorf("%s: got %s", name, got)
		}
	}
	if res := Ask(filepath.Join(t.TempDir(), "none"), ops.Request{Op: ops.AgentInfo}); res.OK || res.Code != ops.CodeFailed {
		t.Errorf("without a helper: %+v", res)
	}
}
