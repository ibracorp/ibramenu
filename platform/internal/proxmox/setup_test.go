package proxmox_test

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

// fakePveum stands in for Proxmox's pveum. Like the real one, it refuses to
// add a user, a role or a token that exists, and it writes down every call.
const fakePveum = `#!/bin/bash
echo "$*" >>"$FAKE_PVE/log"
case "$1 $2" in
"user add" | "role add")
  [ ! -e "$FAKE_PVE/$1-$3" ] || { echo "$3 already exists" >&2; exit 2; }
  touch "$FAKE_PVE/$1-$3" ;;
"user modify" | "role modify")
  [ -e "$FAKE_PVE/$1-$3" ] || { echo "no such $1 $3" >&2; exit 2; } ;;
"acl modify" | "acl delete") ;;
"user token")
  file="$FAKE_PVE/token-$4-$5"
  case "$3" in
  remove)
    [ -e "$file" ] || { echo "no such token" >&2; exit 2; }
    rm "$file" ;;
  add)
    [ ! -e "$file" ] || { echo "token already exists" >&2; exit 2; }
    touch "$file"
    number=$(grep -c "token add" "$FAKE_PVE/log")
    if [ -n "${FAKE_PVE_TABLE:-}" ]; then
      printf '┌──────────────┬──────────────────────────────────────┐\n│ key          │ value                                │\n'
      printf '│ full-tokenid │ %s!%s │\n│ info         │ {"privsep":"0"}                      │\n' "$4" "$5"
      printf '│ value        │ 0000000%s-aaaa-bbbb-cccc-0123456789ab │\n' "$number"
    else
      printf '{"full-tokenid":"%s!%s","info":{"privsep":"0"},"value":"0000000%s-aaaa-bbbb-cccc-0123456789ab"}\n' "$4" "$5" "$number"
    fi ;;
  esac ;;
*)
  echo "unknown command: $*" >&2
  exit 2 ;;
esac
`

const fingerprint = "AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89"

// node is a pretend Proxmox node: a folder with stand-ins for the programs
// that the setup command calls.
type node struct {
	t   *testing.T
	dir string
	env []string
}

func newNode(t *testing.T) node {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"pveum":   fakePveum,
		"id":      "#!/bin/sh\necho 0\n",
		"openssl": "#!/bin/sh\necho 'sha256 Fingerprint=" + fingerprint + "'\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return node{t, dir, append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "FAKE_PVE="+dir)}
}

// run pastes a command into the node's shell. It returns what the shell
// showed and the calls to pveum since the last run.
func (n node) run(command string) (string, []string) {
	n.t.Helper()
	shell := exec.Command("bash", "-c", command)
	shell.Env = n.env
	out, err := shell.CombinedOutput()
	if err != nil {
		n.t.Fatalf("the command failed: %v\n%s", err, out)
	}
	log, _ := os.ReadFile(filepath.Join(n.dir, "log"))
	os.Remove(filepath.Join(n.dir, "log"))
	return string(out), strings.Split(strings.TrimSpace(string(log)), "\n")
}

// codeIn finds the setup code in what the shell showed.
func codeIn(t *testing.T, out string) proxmox.SetupCode {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "ibramenu-pve-") {
			code, err := proxmox.ParseSetupCode(line)
			if err != nil {
				t.Fatal(err)
			}
			return code
		}
	}
	t.Fatalf("no setup code in:\n%s", out)
	return proxmox.SetupCode{}
}

func TestSetupCommand(t *testing.T) {
	n := newNode(t)
	command, err := proxmox.SetupCommand(proxmox.SetupChoice{Look: true, Control: true, Create: true})
	if err != nil {
		t.Fatal(err)
	}
	out, calls := n.run(command)
	want := []string{
		"user add ibramenu@pve --comment IBRAMENU",
		"acl modify / --users ibramenu@pve --roles PVEAuditor",
		"user token remove ibramenu@pve setup",
		"user token add ibramenu@pve setup --privsep 0 --comment IBRAMENU --output-format json",
		"user add ibramenu-actions@pve --comment IBRAMENU",
		"role add IbramenuPower --privs VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace",
		"acl modify /vms --users ibramenu-actions@pve --roles IbramenuPower",
		"acl modify /storage --users ibramenu-actions@pve --roles IbramenuPower",
		"user token remove ibramenu-actions@pve setup",
		"user token add ibramenu-actions@pve setup --privsep 0 --comment IBRAMENU --output-format json",
		"user add ibramenu-create@pve --comment IBRAMENU",
		"role add IbramenuCreate --privs " + strings.Join(proxmox.CreateRights(), " ") + " VM.Audit Datastore.Audit",
		"acl modify /vms --users ibramenu-create@pve --roles IbramenuCreate",
		"acl modify /storage --users ibramenu-create@pve --roles IbramenuCreate",
		"acl modify /sdn/zones --users ibramenu-create@pve --roles IbramenuCreate",
		"user token remove ibramenu-create@pve setup",
		"user token add ibramenu-create@pve setup --privsep 0 --comment IBRAMENU --output-format json",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("pveum was called with:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	wantCode := proxmox.SetupCode{
		Look:        proxmox.Token{ID: "ibramenu@pve!setup", Secret: "00000001-aaaa-bbbb-cccc-0123456789ab"},
		Control:     proxmox.Token{ID: "ibramenu-actions@pve!setup", Secret: "00000002-aaaa-bbbb-cccc-0123456789ab"},
		Create:      proxmox.Token{ID: "ibramenu-create@pve!setup", Secret: "00000003-aaaa-bbbb-cccc-0123456789ab"},
		Fingerprint: fingerprint,
	}
	if code := codeIn(t, out); code != wantCode {
		t.Errorf("got the code %+v, want %+v", code, wantCode)
	}

	// A second run finds everything in place: it keeps the users, brings the
	// roles up to date and replaces only its own tokens.
	out, calls = n.run(command)
	for _, call := range []string{
		"user modify ibramenu@pve --comment IBRAMENU",
		"role modify IbramenuPower --privs VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace",
		"user token add ibramenu-create@pve setup --privsep 0 --comment IBRAMENU --output-format json",
	} {
		if !strings.Contains(strings.Join(calls, "\n"), call) {
			t.Errorf("the second run did not call: pveum %s", call)
		}
	}
	if code := codeIn(t, out); code.Create.Secret != "00000003-aaaa-bbbb-cccc-0123456789ab" || code.Look.ID != "ibramenu@pve!setup" {
		t.Errorf("the second run gave the code %+v", code)
	}

	// The secret is also found when Proxmox answers with a table.
	n.env = append(n.env, "FAKE_PVE_TABLE=1")
	out, _ = n.run(command)
	if code := codeIn(t, out); code.Control.Secret != "00000002-aaaa-bbbb-cccc-0123456789ab" {
		t.Errorf("with a table: got the code %+v", code)
	}
}

func TestSetupCommandForOneLevelAndSomeGuests(t *testing.T) {
	n := newNode(t)
	// Someone who made the accounts by hand has a token of another name.
	if _, calls := n.run("pveum user add ibramenu-actions@pve; pveum role add IbramenuPower; pveum user token add ibramenu-actions@pve actions"); len(calls) != 3 {
		t.Fatal(calls)
	}
	command, err := proxmox.SetupCommand(proxmox.SetupChoice{Control: true, Guests: []int{105, 101, 105}, Storages: []string{"backups"}})
	if err != nil {
		t.Fatal(err)
	}
	out, calls := n.run(command)
	want := []string{
		"user add ibramenu-actions@pve --comment IBRAMENU",
		"user modify ibramenu-actions@pve --comment IBRAMENU",
		"role add IbramenuPower --privs VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace",
		"role modify IbramenuPower --privs VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback VM.Backup Datastore.AllocateSpace",
		"acl modify /vms/101 --users ibramenu-actions@pve --roles IbramenuPower",
		"acl modify /vms/105 --users ibramenu-actions@pve --roles IbramenuPower",
		"acl modify /storage/backups --users ibramenu-actions@pve --roles IbramenuPower",
		"user token remove ibramenu-actions@pve setup",
		"user token add ibramenu-actions@pve setup --privsep 0 --comment IBRAMENU --output-format json",
		// What an earlier setup gave on every guest and storage is taken back.
		"acl delete /vms --users ibramenu-actions@pve --roles IbramenuPower",
		"acl delete /storage --users ibramenu-actions@pve --roles IbramenuPower",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("pveum was called with:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
	if code := codeIn(t, out); code.Look.ID != "" || code.Create.ID != "" || code.Control.ID != "ibramenu-actions@pve!setup" {
		t.Errorf("got the code %+v", code)
	}
	if _, err := os.Stat(filepath.Join(n.dir, "token-ibramenu-actions@pve-actions")); err != nil {
		t.Error("the token that was made by hand is gone")
	}
}

func TestSetupCommandStopsWithoutRoot(t *testing.T) {
	n := newNode(t)
	if err := os.WriteFile(filepath.Join(n.dir, "id"), []byte("#!/bin/sh\necho 1000\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	command, _ := proxmox.SetupCommand(proxmox.SetupChoice{Look: true})
	shell := exec.Command("bash", "-c", command)
	shell.Env = n.env
	out, err := shell.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "Run this as root.") {
		t.Errorf("got %v, %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(n.dir, "log")); err == nil {
		t.Error("pveum was called")
	}
}

func TestSetupCommandRefuses(t *testing.T) {
	for _, test := range []struct {
		choice proxmox.SetupChoice
		want   error
	}{
		{proxmox.SetupChoice{}, proxmox.ErrSetupLevels},
		{proxmox.SetupChoice{Control: true, Guests: []int{99}}, proxmox.ErrSetupGuests},
		{proxmox.SetupChoice{Control: true, Storages: []string{"local; rm -rf /"}}, proxmox.ErrSetupStorage},
		{proxmox.SetupChoice{Create: true, Storages: []string{"$(reboot)"}}, proxmox.ErrSetupStorage},
		{proxmox.SetupChoice{Create: true, Storages: []string{"IBRAMENU_SETUP\nreboot"}}, proxmox.ErrSetupStorage},
	} {
		if _, err := proxmox.SetupCommand(test.choice); !errors.Is(err, test.want) {
			t.Errorf("%+v gave %v, want %v", test.choice, err, test.want)
		}
	}
}

// codeFor writes a setup code the way the command does.
func codeFor(lines ...string) string {
	return "ibramenu-pve-" + base64.StdEncoding.EncodeToString([]byte("v=1\n"+strings.Join(lines, "\n")+"\n"))
}

func TestParseSetupCode(t *testing.T) {
	whole := codeFor("look a@pve!setup 12345678-90ab-cdef-1234-567890abcdef", "later b@pve!setup x", "fingerprint "+strings.ToLower(fingerprint))
	// A terminal breaks a long line, and a copy can bring the breaks along.
	broken := "  " + whole[:40] + "\n" + whole[40:90] + " \r\n" + whole[90:] + "\n"
	code, err := proxmox.ParseSetupCode(broken)
	want := proxmox.SetupCode{Look: proxmox.Token{ID: "a@pve!setup", Secret: "12345678-90ab-cdef-1234-567890abcdef"}, Fingerprint: fingerprint}
	if err != nil || code != want {
		t.Errorf("got %+v, %v", code, err)
	}
	for text, want := range map[string]error{
		"":                                     proxmox.ErrSetupCode,
		"12345678-90ab-cdef-1234-567890abcdef": proxmox.ErrSetupCode,
		"ibramenu-pve-!!!":                     proxmox.ErrSetupCode,
		"ibramenu-pve-" + base64.StdEncoding.EncodeToString([]byte("v=2\nlook a@pve!b c\n")): proxmox.ErrSetupCode,
		codeFor("look not-a-token secret"):                                                   proxmox.ErrSetupCode,
		codeFor("look a@pve!setup"):                                                          proxmox.ErrSetupCode,
		codeFor("fingerprint " + fingerprint):                                                proxmox.ErrCodeEmpty,
		codeFor(strings.Repeat("x", 4000)):                                                   proxmox.ErrSetupCode,
	} {
		if _, err := proxmox.ParseSetupCode(text); !errors.Is(err, want) {
			t.Errorf("%q gave %v, want %v", text, err, want)
		}
	}
}

func TestConnectWithASetupCode(t *testing.T) {
	f := newFixture(t)
	f.fake.CreateRights = proxmoxtest.Creator()
	look := "look " + proxmoxtest.TokenID + " " + proxmoxtest.Secret
	control := "control " + proxmoxtest.ActionTokenID + " " + proxmoxtest.ActionSecret
	create := "create " + proxmoxtest.CreateTokenID + " " + proxmoxtest.CreateSecret

	// A code without the token for looking cannot make a connection.
	if _, err := f.service.Add(t.Context(), proxmox.Request{Address: f.fake.Address(), Code: codeFor(control)}); !errors.Is(err, proxmox.ErrCodeNoLook) {
		t.Errorf("got %v, want ErrCodeNoLook", err)
	}
	// The certificate in the code is another one than the server shows, so
	// the person is asked as before, and the token is not sent.
	var untrusted proxmox.Untrusted
	_, err := f.service.Add(t.Context(), proxmox.Request{Address: f.fake.Address(), Code: codeFor(look, "fingerprint "+fingerprint)})
	if !errors.As(err, &untrusted) || untrusted.Fingerprint != f.fake.Fingerprint() || f.fake.Requests.Load() != 0 {
		t.Errorf("got %v after %d requests, want a question about the certificate", err, f.fake.Requests.Load())
	}

	// The certificate that the command read on the node is the one the server
	// shows: connected without a question, and tied to that certificate.
	text := codeFor(look, control, create, "fingerprint "+f.fake.Fingerprint())
	c, err := f.service.Add(t.Context(), proxmox.Request{Address: f.fake.Address(), Code: text})
	if err != nil || c.TokenID != proxmoxtest.TokenID || c.Fingerprint != f.fake.Fingerprint() || c.Version != "8.4.1" {
		t.Fatalf("got %+v, %v", c, err)
	}
	code, err := proxmox.ParseSetupCode(text)
	if err != nil {
		t.Fatal(err)
	}
	c, levels, err := f.service.UseSetupCode(t.Context(), c.ID, code, false)
	want := []proxmox.LevelResult{
		{Level: "control", TokenID: proxmoxtest.ActionTokenID},
		{Level: "create", TokenID: proxmoxtest.CreateTokenID},
	}
	if err != nil || !reflect.DeepEqual(levels, want) || c.ActionTokenID != proxmoxtest.ActionTokenID || c.CreateTokenID != proxmoxtest.CreateTokenID {
		t.Errorf("got %+v, %+v, %v", c, levels, err)
	}
	if _, err := f.service.Act(t.Context(), c.ID, 100, proxmox.Order{Action: "shutdown"}, "Ada"); err != nil {
		t.Errorf("an action with the token from the code: %v", err)
	}
}

func TestUseASetupCodeOnAConnectedServer(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, true)
	use := func(lines ...string) (proxmox.Connection, []proxmox.LevelResult, error) {
		code, err := proxmox.ParseSetupCode(codeFor(lines...))
		if err != nil {
			t.Fatal(err)
		}
		return f.service.UseSetupCode(t.Context(), id, code, true)
	}

	// A token that Proxmox refuses is reported, and the one that was saved
	// before stays in use.
	c, levels, err := use("look "+proxmoxtest.TokenID+" "+proxmoxtest.Secret, "control wrong@pve!setup 12345678-90ab-cdef-1234-567890abcdef")
	want := []proxmox.LevelResult{{Level: "look", TokenID: proxmoxtest.TokenID}, {Level: "control", Problem: proxmox.ErrRefused.Error()}}
	if err != nil || !reflect.DeepEqual(levels, want) || c.ActionTokenID != proxmoxtest.ActionTokenID {
		t.Errorf("got %+v, %+v, %v", c, levels, err)
	}
	if _, err := f.service.Act(t.Context(), id, 100, proxmox.Order{Action: "shutdown"}, "Ada"); err != nil {
		t.Errorf("an action after a refused code: %v", err)
	}

	// A token for looking that can change things is not taken from a code:
	// the command never makes one.
	f.fake.Rights = map[string]map[string]int{"/": {"Sys.Audit": 1, "VM.PowerMgmt": 1}}
	_, levels, err = use("look " + proxmoxtest.TokenID + " " + proxmoxtest.Secret)
	if err != nil || len(levels) != 1 || !strings.HasPrefix(levels[0].Problem, "This token can do more than read. It also has these privileges: VM.PowerMgmt") {
		t.Errorf("got %+v, %v", levels, err)
	}
	f.fake.Rights = proxmoxtest.ReadOnly()

	// A token for creating with a right that IBRAMENU does not use.
	rights := proxmoxtest.Creator()
	rights["/"] = map[string]int{"Sys.Modify": 1}
	f.fake.CreateRights = rights
	c, levels, err = use("create " + proxmoxtest.CreateTokenID + " " + proxmoxtest.CreateSecret)
	if err != nil || len(levels) != 1 || !strings.HasSuffix(levels[0].Problem, "It also has these privileges: Sys.Modify.") || c.CreateTokenID != "" {
		t.Errorf("got %+v, %+v, %v", c, levels, err)
	}
	f.fake.CreateRights = proxmoxtest.Creator()
	if c, levels, err = use("create " + proxmoxtest.CreateTokenID + " " + proxmoxtest.CreateSecret); err != nil || levels[0].Problem != "" || c.CreateTokenID != proxmoxtest.CreateTokenID {
		t.Errorf("got %+v, %+v, %v", c, levels, err)
	}

	if _, _, err := f.service.UseSetupCode(t.Context(), id+1, proxmox.SetupCode{Look: proxmox.Token{ID: "a@pve!b", Secret: "c"}}, true); !errors.Is(err, proxmox.ErrNotFound) {
		t.Errorf("a connection that does not exist gave %v", err)
	}
}

func TestSetupCommandWithTemplateDownload(t *testing.T) {
	const role = "role add IbramenuCreate --privs "
	for _, tt := range []struct {
		choice proxmox.SetupChoice
		want   bool
	}{
		{proxmox.SetupChoice{Create: true, Templates: true}, true},
		{proxmox.SetupChoice{Create: true}, false},
		// Without creating there is no role to add it to.
		{proxmox.SetupChoice{Look: true, Control: true, Templates: true}, false},
	} {
		command, err := proxmox.SetupCommand(tt.choice)
		if err != nil {
			t.Fatal(err)
		}
		_, calls := newNode(t).run(command)
		text := strings.Join(calls, "\n")
		if got := strings.Contains(text, "Datastore.AllocateTemplate"); got != tt.want {
			t.Errorf("%+v: the privilege to download is given: %v, want %v\n%s", tt.choice, got, tt.want, text)
		}
		if tt.want && !strings.Contains(text, role+strings.Join(proxmox.CreateRights(), " ")+" VM.Audit Datastore.Audit Datastore.AllocateTemplate\n") {
			t.Errorf("the role for creating:\n%s", text)
		}
		// The command says what it adds, and only then.
		if got := strings.Contains(command, "download container templates"); got != tt.want {
			t.Errorf("%+v: the command explains the privilege: %v, want %v", tt.choice, got, tt.want)
		}
	}
}
