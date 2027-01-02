package provision

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

const (
	ErrSetupOff    = Problem("This IBRAMENU can't set up a new server, because the agent port is turned off. Create the guest without setup, or turn the port on.")
	ErrNoAgent     = Problem("This IBRAMENU has no agent binaries to serve, so it can't set up a new server. The guide explains where to put them.")
	ErrLevel       = Problem("Choose what IBRAMENU can do on the new server: read-only, or manage.")
	ErrServer      = Problem("Enter the address of this IBRAMENU as seen from the new server, such as 192.0.2.20.")
	ErrNoQuestion  = Problem("This run isn't waiting for an address.")
	ErrAddress     = Problem("Enter the new machine's address on your network, such as 192.0.2.50.")
	ErrDockerLevel = Problem("Docker can only be installed on a server that IBRAMENU manages.")
	ErrSetupSystem = Problem("IBRAMENU can only set up a server that runs Debian or Ubuntu, and this template is another system. Choose a Debian or Ubuntu template, or create the container without setup.")
	ErrAppsDocker  = Problem("Apps run in Docker. To install apps on the new server, have Docker installed as well.")
	ErrNothingMade = Problem("This run didn't create a guest, so there's nothing to keep. Try again, or leave it.")
)

// Setup is what a run does on the new server once it runs.
type Setup struct {
	// Level is what IBRAMENU may do there through its agent: "read-only" or "manage".
	Level string `json:"level"`
	// Docker installs Docker Engine and its Compose plugin.
	Docker bool `json:"docker"`
	// Server is the address of this IBRAMENU's agent port as the new
	// server reaches it, such as https://192.0.2.20:8443.
	Server string `json:"server"`
	// Key is the public half of a key that IBRAMENU makes for this run
	// alone, to sign in once. Its line is removed when the server is set up.
	Key string `json:"key,omitempty"`
	// Apps are the IDs of the catalogue apps to install once Docker is
	// there, each with its default settings.
	Apps []string `json:"apps,omitempty"`
}

// Hosts is what setting up a server needs from the list of Linux servers.
type Hosts interface {
	NewCode(ctx context.Context, user string) (string, time.Time, error)
	Port(port string) hosts.AgentPort
	// HostByCode names the Linux server that was added with a code, or 0.
	HostByCode(ctx context.Context, code string) (int64, error)
	Online(ctx context.Context, id int64) (bool, error)
	StartAppSet(ctx context.Context, id int64, user string, apps []hosts.SetApp) (hosts.AppSet, error)
	AppSetByID(ctx context.Context, id int64) (hosts.AppSet, error)
}

// EnableSetup lets runs set up the servers they create. agentPort is the
// port number that agents call.
func (s *Service) EnableSetup(box *secrets.Box, hostService Hosts, agentPort string) {
	s.box, s.hosts, s.agentPort = box, hostService, agentPort
}

func (r Run) setupKey() string {
	if r.Setup == nil {
		return ""
	}
	return r.Setup.Key
}

var (
	serverPattern = regexp.MustCompile(`^https://(\[[0-9a-f:.]+\]|[a-z0-9]([a-z0-9.-]{0,251}[a-z0-9])?):[0-9]{1,5}$`)
	pinPattern    = regexp.MustCompile(`^sha256//[A-Za-z0-9+/]{43}=$`)
	codePattern   = regexp.MustCompile(`^[A-Z0-9]{20,40}$`)
)

// loginName is what a sign-in name may be made of before it is part of a path.
var loginName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

const (
	keyPurpose      = "create run key"
	passwordPurpose = "create run console password"
)

// Protect gives the service the key that it encrypts secrets of runs with.
func (s *Service) Protect(box *secrets.Box) { s.box = box }

// checkSetup checks what was asked for, and makes the temporary key. It
// returns the private half, encrypted.
// agentSystem reports whether a container template is a system that the
// agent and the setup support. Proxmox names its templates after the system,
// such as debian-13-standard or ubuntu-24.04-standard, and TurnKey's start
// with the Debian they are built on. A container from Alpine or another
// system starts, but has no SSH server to sign in to, no apt and no systemd,
// so its run could only wait and fail. A virtual machine's template has no
// such name to go by.
func agentSystem(template string) bool {
	_, file, _ := strings.Cut(template, "vztmpl/")
	return strings.HasPrefix(file, "debian-") || strings.HasPrefix(file, "ubuntu-")
}

func (s *Service) checkSetup(spec proxmox.Spec, setup *Setup, mark string) ([]byte, error) {
	setup.Server = strings.ToLower(strings.TrimSpace(setup.Server))
	switch {
	case s.box == nil || s.agentPort == "":
		return nil, ErrSetupOff
	case len(s.hosts.Port(s.agentPort).Architectures) == 0:
		return nil, ErrNoAgent
	case setup.Level != "read-only" && setup.Level != "manage":
		return nil, ErrLevel
	case setup.Docker && setup.Level != "manage":
		return nil, ErrDockerLevel
	case !serverPattern.MatchString(setup.Server):
		return nil, ErrServer
	case len(setup.Apps) > 0 && !setup.Docker:
		return nil, ErrAppsDocker
	case spec.Kind == "container" && !agentSystem(spec.Template):
		return nil, ErrSetupSystem
	}
	if len(setup.Apps) > 0 {
		chosen := make([]hosts.SetApp, len(setup.Apps))
		for i, id := range setup.Apps {
			chosen[i] = hosts.SetApp{ID: id}
		}
		items, err := hosts.CheckAppSet(chosen)
		if err != nil {
			if hosts.ForPerson(err) {
				err = Problem(err.Error())
			}
			return nil, err
		}
		known := hosts.Catalogue()
		for i, item := range items {
			// A new server allows apps nothing beyond the ordinary, and only
			// root on that server can change that.
			if at := slices.IndexFunc(known, func(app hosts.CatalogueApp) bool { return app.ID == item.App }); at >= 0 && len(known[at].Access) > 0 {
				return nil, Problem(item.Name + " needs extra access, which a new server doesn't allow yet. Leave it out here, and install it from the Apps page once the server is ready.")
			}
			setup.Apps[i] = item.App
		}
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return nil, err
	}
	line, err := ssh.NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	setup.Key = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(line))) + " " + keyName(mark)
	return s.box.Seal(string(pem.EncodeToMemory(block)), keyPurpose), nil
}

// keyName is what the temporary key is called in authorized_keys.
func keyName(mark string) string { return "ibramenu-setup-" + strings.ToLower(mark) }

// serverWork is a step that is being taken on a new server.
type serverWork struct {
	// cancel ends the sign-in to the server.
	cancel context.CancelFunc
	// stopped says that a person stopped the run, who has then also said
	// how the step ended.
	stopped bool
}

func (s *Service) isWorking(id int64) bool {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return s.working[id] != nil
}

// Settle waits until no server is being set up. Tests use it.
func (s *Service) Settle() { s.jobs.Wait() }

var (
	// errNotYet says that a step has to be looked at again in a moment.
	errNotYet = errors.New("not yet")
	// errInBackground says that a step goes on beside the others.
	errInBackground = errors.New("in the background")
)

// heed ends a step that did its part and found something the person should
// look at. The run goes on.
type heed string

func (h heed) Error() string { return string(h) }

// asking is what the person has to do before a run can go on.
type asking string

func (a asking) Error() string { return string(a) }

// setUp takes a step that is about the new server itself.
func (s *Service) setUp(ctx context.Context, run Run, step Step) (note string, err error) {
	switch step.Name {
	case "keyctl":
		features, err := s.proxmox.Setting(ctx, run.ConnectionID, run.Node, run.Kind, run.GuestID, "features")
		if err != nil {
			return "", err
		}
		if slices.Contains(strings.Split(features, ","), "keyctl=1") {
			return "", nil
		}
		// Proxmox lets only its root login change this setting.
		return "", asking(fmt.Sprintf("pct set %d --features nesting=1,keyctl=1", run.GuestID))
	case "address":
		address := ""
		if run.asksAddress() {
			// Proxmox does not know where a virtual machine is on the network,
			// unless the machine runs the QEMU guest agent.
			address = run.HostAddress
			agent, _ := s.proxmox.Setting(ctx, run.ConnectionID, run.Node, run.Kind, run.GuestID, "agent")
			hasAgent := proxmox.AgentOn(agent)
			if address == "" && hasAgent {
				address = s.proxmox.MachineAddress(ctx, run.ConnectionID, run.Node, run.GuestID)
				if address == "" && s.now().Sub(time.Unix(step.StartedAt, 0)) <= s.addressWait {
					return "Waiting for the machine to report its address through the QEMU guest agent.", errNotYet
				}
			}
			if address == "" {
				return "", asking("The machine gets its address from DHCP, and Proxmox can't tell IBRAMENU what it is.")
			}
		} else if run.spec.Address != "dhcp" {
			prefix, err := netip.ParsePrefix(run.spec.Address)
			if err != nil {
				return "", err
			}
			address = prefix.Addr().String()
		} else if address, err = s.proxmox.ContainerAddress(ctx, run.ConnectionID, run.Node, run.GuestID); err != nil {
			return "", err
		}
		if address == "" {
			if s.now().Sub(time.Unix(step.StartedAt, 0)) > s.addressWait {
				return "", Problem("The container didn't get an address from your network. Check that DHCP is running on that network, then try again.")
			}
			return "Waiting for the container to get an address from DHCP.", errNotYet
		}
		_, err := s.db.ExecContext(ctx, "UPDATE create_runs SET host_address = ? WHERE id = ?", address, run.ID)
		return "It is at " + address + ".", err
	case "backup":
		covered, err := s.proxmox.Covered(ctx, run.ConnectionID, run.GuestID)
		switch {
		case err != nil && !proxmox.ForPerson(err):
			return "", err
		case err != nil:
			return "Couldn't check whether a backup job covers it. " + err.Error(), nil
		case !covered:
			return "No backup job covers this guest yet. Add it to a job in Proxmox, under Datacenter, Backup, or back it up manually on the Proxmox page.", nil
		}
		return "", nil
	}
	// The other steps sign in to the server, which takes a while.
	if len(run.key) == 0 || run.HostAddress == "" {
		return "", Problem("This run's temporary key is gone, so IBRAMENU can no longer sign in to the server. Add the server manually on the Linux servers page.")
	}
	return "", errInBackground
}

// work takes a step on the new server beside everything else.
func (s *Service) work(run Run, step Step) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	work := &serverWork{cancel: cancel}
	s.wmu.Lock()
	s.working[run.ID] = work
	s.wmu.Unlock()
	s.jobs.Add(1)
	go func() {
		defer s.jobs.Done()
		defer cancel()
		// Only at the very end, so that the step never looks abandoned. A
		// run that was stopped and tried again has other work by then.
		defer func() {
			s.wmu.Lock()
			if s.working[run.ID] == work {
				delete(s.working, run.ID)
			}
			s.wmu.Unlock()
		}()
		defer guard.Recover("a step on a new server", nil)
		note, err := s.onServer(ctx, run, step)
		s.wmu.Lock()
		stopped := work.stopped
		s.wmu.Unlock()
		if stopped {
			return // Stop has written down how the step ended
		}
		switch {
		case err != nil && !ForPerson(err) && !proxmox.ForPerson(err):
			slog.Error("a step on a new server failed", "run", run.ID, "step", step.Name, "error", err)
			err = s.fail(ctx, run, step, "failed", "Something went wrong. The server's log has the details.")
		case err != nil:
			err = s.fail(ctx, run, step, "failed", err.Error())
		default:
			_, err = s.db.ExecContext(ctx, "UPDATE create_steps SET state = 'ok', detail = ?, finished_at = ? WHERE run_id = ? AND position = ? AND state = 'running'",
				note, s.now().Unix(), run.ID, step.position)
		}
		if err != nil {
			slog.Error("the end of a step could not be saved", "run", run.ID, "step", step.Name, "error", err)
		}
	}()
}

// quote puts a value in a shell script so that the shell takes it as it is.
func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

// noGuestAgent is what the agent script prints when it could not install
// the QEMU guest agent.
const noGuestAgent = "IBRAMENU: qemu-guest-agent was not installed"

const agentScript = `set -eu
export DEBIAN_FRONTEND=noninteractive
# A new virtual machine may still be setting itself up.
if command -v cloud-init >/dev/null 2>&1; then cloud-init status --wait >/dev/null 2>&1 || true; fi
# The program that Proxmox talks to when the QEMU guest agent is turned on
# for a virtual machine. Without it the run goes on, and says so.
if [ "$QGA" = 1 ] && ! command -v qemu-ga >/dev/null 2>&1; then
    if apt-get update -qq && apt-get install -y -qq qemu-guest-agent; then
        systemctl start qemu-guest-agent >/dev/null 2>&1 || true
    else
        echo "` + noGuestAgent + `"
    fi
fi
if [ -e /var/lib/ibramenu-agent/server.json ]; then
    echo "The agent is already installed."
    exit 0
fi
command -v curl >/dev/null 2>&1 || { apt-get update -qq && apt-get install -y -qq curl ca-certificates; }
# The whole installer first, so that half of one never runs.
installer="$(mktemp)"
trap 'rm -f "$installer"' EXIT
curl -fsSk --proto '=https' --pinnedpubkey "$PIN" -o "$installer" "$SERVER/agent/v1/install.sh"
sh "$installer" --server "$SERVER" --pin "$PIN" --code "$CODE" --system "$LEVEL" --services "$LEVEL" --docker "$LEVEL"
[ -e /var/lib/ibramenu-agent/server.json ] || { echo "The agent failed to install." >&2; exit 1; }
`

const dockerScript = `set -eu
export DEBIAN_FRONTEND=noninteractive
if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    echo "Docker is already installed."
    exit 0
fi
. /etc/os-release
case "${ID:-}" in
debian | ubuntu) ;;
*)
    echo "IBRAMENU only installs Docker on Debian and Ubuntu, and this is ${ID:-unknown}." >&2
    exit 1
    ;;
esac
apt-get update -qq
apt-get install -y -qq ca-certificates curl
install -m 0755 -d /etc/apt/keyrings
curl -fsSL "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
chmod a+r /etc/apt/keyrings/docker.asc
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/$ID $VERSION_CODENAME stable" >/etc/apt/sources.list.d/docker.list
apt-get update -qq
apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
systemctl enable --now docker
docker compose version
`

// keyScript removes the line of the temporary key from the one file that
// the run put it in. It runs as root, so it does not follow a link and does
// not write beside the file, where the folder's owner could plant one.
const keyScript = `set -eu
[ -f "$FILE" ] && [ ! -L "$FILE" ] || { echo "There is no plain file $FILE." >&2; exit 1; }
rest="$(mktemp /run/ibramenu-key.XXXXXX)"
trap 'rm -f "$rest"' EXIT
# grep ends with 1 when no line is left, which is fine, and with 2 when it
# could not read or write. Then the file stays as it is.
grep -v -- " $KEYNAME\$" "$FILE" >"$rest" || [ "$?" -eq 1 ]
cat "$rest" >"$FILE"
`

// onServer signs in to the new server and takes one step there.
func (s *Service) onServer(ctx context.Context, run Run, step Step) (string, error) {
	private, err := s.box.Open(run.key, keyPurpose)
	if err != nil {
		return "", err
	}
	signer, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		return "", err
	}
	target := Target{Address: run.HostAddress, User: "root", Signer: signer, HostKey: run.hostKey}
	if run.Kind == "vm" {
		target.User = run.spec.Login
	}
	// run signs in, and waits for a server that is still starting.
	shell := func(script string) (string, error) {
		deadline := s.now().Add(s.shellWait)
		said := false
		for {
			output, seen, err := s.shell.Run(ctx, target, script)
			if seen != "" && target.HostKey == "" {
				target.HostKey = seen
				if _, err := s.db.ExecContext(ctx, "UPDATE create_runs SET host_key = ? WHERE id = ?", seen, run.ID); err != nil {
					return "", err
				}
			}
			switch {
			case errors.Is(err, errUnreachable) && s.now().Before(deadline) && ctx.Err() == nil:
				// So that the wait is not a silent "In progress".
				if !said {
					said = true
					if _, err := s.db.ExecContext(ctx, "UPDATE create_steps SET detail = ? WHERE run_id = ? AND position = ? AND state = 'running'",
						"Waiting to sign in to the server at "+target.Address+" over SSH. IBRAMENU keeps trying for "+minutes(s.shellWait)+".", run.ID, step.position); err != nil {
						slog.Warn("a waiting step could not say so", "run", run.ID, "step", step.Name, "error", err)
					}
					// Saving the note must not count against the wait.
					deadline = s.now().Add(s.shellWait)
				}
				select {
				case <-ctx.Done():
				case <-time.After(s.shellPause):
				}
				continue
			case errors.Is(err, errUnreachable):
				return "", Problem("IBRAMENU couldn't sign in to the new server at " + target.Address +
					" on port 22. Check that this IBRAMENU can reach that address, and that the server has started. Then try again, or add the server manually on the Linux servers page.")
			case errors.Is(err, errHostKey):
				return "", Problem("The server at " + target.Address + " is showing a different key than a moment ago, so IBRAMENU stopped. Another machine may have that address.")
			case err != nil:
				return "", Problem("The step failed on the server. Last output: " + lastWords(output))
			}
			return output, nil
		}
	}

	switch step.Name {
	case "agent":
		port := s.hosts.Port(s.agentPort)
		code, _, err := s.hosts.NewCode(ctx, run.User)
		if err != nil {
			return "", err
		}
		if !pinPattern.MatchString(port.Pin) || !codePattern.MatchString(code) || !serverPattern.MatchString(run.Setup.Server) {
			return "", errors.New("a value for the install command has an unexpected form")
		}
		guestAgent := "0"
		if run.Kind == "vm" && run.spec.GuestAgent != nil && *run.spec.GuestAgent {
			guestAgent = "1"
		}
		script := "SERVER=" + quote(run.Setup.Server) + " PIN=" + quote(port.Pin) + " CODE=" + quote(code) + " LEVEL=" + quote(run.Setup.Level) +
			" QGA=" + quote(guestAgent) + "\n" + agentScript
		output, err := shell(script)
		if err != nil {
			return "", err
		}
		s.audit(ctx, run.User, "install the agent on a new guest", run.target(), "ok")
		// Which Linux server the guest became, for the steps that go through its agent.
		if host, err := s.hosts.HostByCode(ctx, code); err != nil {
			return "", err
		} else if host != 0 {
			if _, err := s.db.ExecContext(ctx, "UPDATE create_runs SET host_id = ? WHERE id = ?", host, run.ID); err != nil {
				return "", err
			}
		}
		// So that the new server is recognised as this guest at once.
		s.proxmox.ForgetGuestNets(run.ConnectionID)
		note := "The agent is installed, with access set to \"" + run.Setup.Level + "\". The server's key is " + target.HostKey + "."
		switch {
		case strings.Contains(output, noGuestAgent):
			note += " The QEMU guest agent couldn't be installed, and it's turned on for this machine in Proxmox. Until it is there, a shutdown from Proxmox waits for it and then fails. Install the package qemu-guest-agent on the server, or turn the QEMU Guest Agent option off in Proxmox, under the machine's Options."
		case guestAgent == "1":
			note += " The QEMU guest agent is installed too."
		}
		return note, nil
	case "docker":
		output, err := shell(dockerScript)
		if err != nil {
			return "", err
		}
		return lastWords(output), nil
	case "key":
		file := "/root/.ssh/authorized_keys"
		if run.Kind == "vm" {
			if !loginName.MatchString(run.spec.Login) {
				return "", errors.New("the sign-in name has an unexpected form")
			}
			file = "/home/" + run.spec.Login + "/.ssh/authorized_keys"
		}
		if run.Kind == "vm" {
			// Proxmox would hand the key out again when the machine is set up
			// anew. This comes before the last sign-in, which then also shows
			// that the machine still answers after the change in Proxmox.
			if _, cfgErr := s.proxmox.ForgetSetupKey(ctx, run.ConnectionID, run.spec); cfgErr != nil {
				slog.Warn("the temporary key could not be taken out of the Cloud-Init settings", "run", run.ID, "error", cfgErr)
			}
			select {
			case <-ctx.Done():
			case <-time.After(s.settleWait):
			}
		}
		_, err := shell("KEYNAME=" + quote(keyName(run.mark)) + " FILE=" + quote(file) + "\n" + keyScript)
		// Whatever happened there, the private half is destroyed here.
		if _, dbErr := s.db.ExecContext(ctx, "UPDATE create_runs SET setup_key = NULL WHERE id = ?", run.ID); dbErr != nil {
			return "", dbErr
		}
		if err != nil {
			// Not a success: the person should look at the server.
			return "", Problem("The last sign-in to the server didn't work, so the temporary key's line is still in authorized_keys. " +
				"Its private half has been destroyed, so the line is useless, and you can delete the line that ends in " + keyName(run.mark) + ". " +
				"Check that the server is still on the network. What happened: " + err.Error())
		}
		return "The temporary key has been removed from the server and destroyed.", nil
	}
	return "", fmt.Errorf("unknown step %q", step.Name)
}

// installApps has the new server's agent install the apps that were chosen,
// one after the other. An app that fails does not stop the others or the
// run: the step then ends with what the person should look at.
func (s *Service) installApps(ctx context.Context, run Run, step Step) (string, error) {
	const elsewhere = " The server itself is ready: install the apps from the Apps page."
	if run.hostID == 0 {
		return "", heed("IBRAMENU couldn't tell which Linux server this guest became, so no app was installed." + elsewhere)
	}
	if run.appSet == 0 {
		online, err := s.hosts.Online(ctx, run.hostID)
		switch {
		case errors.Is(err, hosts.ErrNotFound):
			return "", heed("The new server was removed from IBRAMENU before its apps were installed.")
		case err != nil:
			return "", err
		case !online && s.now().Sub(time.Unix(step.StartedAt, 0)) > s.addressWait:
			return "", heed("The new server's agent didn't connect in time, so no app was installed. Once the server shows as connected under Linux servers, install the apps from the Apps page.")
		case !online:
			return "Waiting for the new server's agent to connect.", errNotYet
		}
		chosen := make([]hosts.SetApp, len(run.Setup.Apps))
		for i, id := range run.Setup.Apps {
			chosen[i] = hosts.SetApp{ID: id}
		}
		set, err := s.hosts.StartAppSet(ctx, run.hostID, run.User, chosen)
		if err != nil {
			if !hosts.ForPerson(err) {
				return "", err
			}
			return "", heed("No app was installed. " + err.Error() + elsewhere)
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE create_runs SET app_set = ? WHERE id = ?", set.ID, run.ID); err != nil {
			return "", err
		}
		return fmt.Sprintf("Installing apps: 0 of %d done.", len(set.Items)), errNotYet
	}
	set, err := s.hosts.AppSetByID(ctx, run.appSet)
	switch {
	case errors.Is(err, hosts.ErrNotFound):
		return "", heed("The record of this install is gone. The Apps page shows which apps are on the server.")
	case err != nil:
		return "", err
	case !set.Ended():
		done := 0
		for _, item := range set.Items {
			if item.State != "waiting" && item.State != "installing" {
				done++
			}
		}
		return fmt.Sprintf("Installing apps: %d of %d done.", done, len(set.Items)), errNotYet
	case set.State == "ok":
		return set.Detail, nil
	}
	return "", heed(set.Detail + " The server itself is ready: once you've sorted that out, install the missing apps from the Apps page.")
}

// asksAddress reports whether only the person, or the machine's guest
// agent, can say where the new server is.
func (r Run) asksAddress() bool {
	return r.Setup != nil && r.Kind == "vm" && r.spec.Address == "dhcp"
}

// SetAddress takes the address of a new virtual machine from the person and
// lets the run go on. It also corrects an address that turned out wrong.
func (s *Service) SetAddress(ctx context.Context, id int64, text, user string) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.run(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if !run.asksAddress() || (run.State != "failed" && run.State != "paused") || slices.ContainsFunc(run.Steps, Step.removes) {
		return Run{}, ErrNoQuestion
	}
	for _, step := range run.Steps {
		if (step.Name == "agent" || step.Name == "docker" || step.Name == "key") && step.done() {
			return Run{}, ErrNoQuestion // IBRAMENU has been on the server already
		}
	}
	address, err := netip.ParseAddr(strings.TrimSpace(text))
	if err != nil || !address.Is4() || address.IsLoopback() || address.IsUnspecified() || address.IsMulticast() || address.IsLinkLocalUnicast() {
		return Run{}, ErrAddress
	}
	// Another address is another machine as far as its key goes.
	if _, err := s.db.ExecContext(ctx, "UPDATE create_runs SET host_address = ?, host_key = '' WHERE id = ?", address.String(), run.ID); err != nil {
		return Run{}, err
	}
	if err := s.again(ctx, run, "running"); err != nil {
		return Run{}, err
	}
	s.audit(ctx, user, "give the address of a new guest", run.target()+" at "+address.String(), "ok")
	return s.run(ctx, id)
}

// lastWords is the end of what a script printed, on one line.
func lastWords(output string) string {
	lines := strings.FieldsFunc(output, func(r rune) bool { return r == '\n' || r == '\r' })
	text := ""
	for i := len(lines) - 1; i >= 0 && len(text) < 300; i-- {
		line := strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < ' ' || r == 0x7f {
				return -1
			}
			return r
		}, lines[i]))
		if line != "" {
			text = line + " " + text
		}
	}
	text = strings.TrimSpace(text)
	if len(text) > 400 {
		text = "…" + strings.ToValidUTF8(text[len(text)-400:], "")
	}
	if text == "" {
		return "(it printed nothing)"
	}
	return text
}

// Keep ends a run that stopped, with the guest as it is. Steps that were
// not taken are left out, and the temporary key is destroyed.
func (s *Service) Keep(ctx context.Context, id int64, user string) (Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, err := s.run(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if run.State != "failed" && run.State != "paused" || slices.ContainsFunc(run.Steps, Step.removes) {
		return Run{}, ErrNotFailed
	}
	if !slices.ContainsFunc(run.Steps, func(s Step) bool { return (s.Name == "create" || s.Name == "clone") && s.State == "ok" }) {
		return Run{}, ErrNothingMade
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	for _, step := range run.Steps {
		if step.done() {
			continue
		}
		detail := "Skipped, because you kept the guest as is."
		if step.Name == "key" && run.HostAddress != "" {
			detail = "The temporary key's private half has been destroyed, so its line is useless. You can delete the line that ends in " +
				keyName(run.mark) + " from authorized_keys on the server."
		}
		if step.Detail != "" {
			detail = step.Detail + " " + detail
		}
		if _, err := tx.ExecContext(ctx, "UPDATE create_steps SET state = 'skipped', detail = ? WHERE run_id = ? AND position = ?",
			detail, run.ID, step.position); err != nil {
			return Run{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE create_runs SET state = 'kept', setup_key = NULL, console_password = NULL, finished_at = ? WHERE id = ?", s.now().Unix(), run.ID); err != nil {
		return Run{}, err
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	s.audit(ctx, user, auditName(run.Kind), run.target(), "kept as it is")
	return s.run(ctx, id)
}

// minutes says a wait in words, such as "5 minutes".
func minutes(wait time.Duration) string {
	if n := int(wait.Round(time.Minute) / time.Minute); n != 1 {
		return fmt.Sprintf("%d minutes", n)
	}
	return "a minute"
}
