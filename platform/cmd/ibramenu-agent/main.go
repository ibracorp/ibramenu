// Command ibramenu-agent lets an IBRAMENU server look after the Linux host
// it is installed on, within limits that only root on that host can set.
//
// It runs as two processes from one program:
//
//   - The network half runs as the user ibramenu-agent with no special
//     rights. It holds the agent's key, calls the server, and passes
//     requests on.
//   - The root half never touches the network. It checks every request
//     against the host's policy file and carries it out.
//
// A fault in the network code therefore gives an attacker the rights of an
// ordinary user, who can only ask the root half for what the policy allows.
//
//	ibramenu-agent enrol --server URL --pin PIN --code CODE [--system L] [--services L] [--docker L]
//	                     [--app-access A,B] [--app-folders /x,/y]
//	ibramenu-agent run        the service: both halves
//	ibramenu-agent status     what this host allows, and its server
//	ibramenu-agent allow docker=manage [system=… services=… app-access=… app-folders=…]
//	                          changes what this host allows
//	ibramenu-agent server https://NEW-ADDRESS:8443
//	                          IBRAMENU has moved: where this host finds it now
//	ibramenu-agent uninstall  removes the agent and everything it made on this host
//	ibramenu-agent op         one request on standard input, answered on standard output
//	ibramenu-agent version
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/helper"
	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec"
	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
	"github.com/ibracorp/ibramenu/platform/internal/agent/trust"
)

// version is set when a release is built.
var version = "3.0.0-dev"

// thirdPartyLicences are the licences of what the agent is built with, which
// go wherever the agent goes. internal/credits keeps the file right.
//
//go:embed third-party-licenses.txt
var thirdPartyLicences string

const (
	agentUser  = "ibramenu-agent"
	stateDir   = "/var/lib/ibramenu-agent"
	keyPath    = stateDir + "/agent.key"
	serverPath = stateDir + "/server.json"
	runDir     = "/run/ibramenu-agent"
	socketPath = runDir + "/helper.sock"
	libDir     = "/usr/local/lib/ibramenu-agent"
	unitPath   = "/etc/systemd/system/ibramenu-agent.service"
	usage      = "use: ibramenu-agent enrol | run | status | allow | server | uninstall | op | version | licences"
)

func main() {
	log.SetFlags(0)
	// Whatever the caller's setting is, nothing the agent makes can be
	// changed by other users.
	syscall.Umask(0o022)
	if len(os.Args) < 2 {
		log.Fatal(usage)
	}
	switch os.Args[1] {
	case "enrol":
		enrol(os.Args[2:])
	case "run":
		runHelper()
	case "link":
		// Started by "run", as the unprivileged user.
		runLink()
	case "status":
		status()
	case "allow":
		allow(os.Args[2:])
	case "server":
		moveServer(os.Args[2:])
	case "op":
		runOp()
	case "uninstall":
		uninstall()
	case "version", "--version":
		fmt.Println(version)
	case "licences", "licenses":
		fmt.Print(thirdPartyLicences)
	default:
		log.Fatal(usage)
	}
}

func executor() *hostexec.Executor {
	return &hostexec.Executor{Version: version, PolicyPath: policy.Path, StrictPolicy: true, Run: hostexec.RunCommand, RunApart: hostexec.RunApart}
}

func agentIDs() (uid, gid uint32) {
	u, err := user.Lookup(agentUser)
	if err != nil {
		log.Fatalf("the user %s does not exist: the installer creates it", agentUser)
	}
	a, errA := strconv.ParseUint(u.Uid, 10, 32)
	b, errB := strconv.ParseUint(u.Gid, 10, 32)
	if errA != nil || errB != nil || a == 0 {
		log.Fatalf("the user %s must be an ordinary user, not root", agentUser)
	}
	return uint32(a), uint32(b)
}

func needRoot() {
	if os.Geteuid() != 0 {
		log.Fatal("this needs root")
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// serverInfo is what the network half needs to find its server again.
type serverInfo struct {
	URL string `json:"url"`
	Pin string `json:"pin"`
}

// ---- enrol ----

func enrol(args []string) {
	fs := flag.NewFlagSet("enrol", flag.ExitOnError)
	server := fs.String("server", "", "address of the server's agent port, such as https://ibramenu.example:8443")
	pin := fs.String("pin", "", "fingerprint of the server's key")
	code := fs.String("code", "", "single-use code from the server")
	pol := policy.Default
	fs.StringVar(&pol.System, "system", pol.System, "what this host allows for its system: off, read-only or manage")
	fs.StringVar(&pol.Services, "services", pol.Services, "what this host allows for its services: off, read-only or manage")
	fs.StringVar(&pol.Docker, "docker", pol.Docker, "what this host allows for Docker: off, read-only or manage")
	access := fs.String("app-access", "", "extra access that catalogue apps may have on this host, comma-separated, such as docker-socket,host-network")
	folders := fs.String("app-folders", "", "folders that apps may use, comma-separated (default "+strings.Join(policy.DefaultAppFolders, ",")+")")
	fs.Parse(args)
	if *access != "" {
		pol.AppAccess = strings.Split(*access, ",")
	}
	if *folders != "" {
		pol.AppFolders = strings.Split(*folders, ",")
	}
	needRoot()
	if *server == "" || *pin == "" || *code == "" || fs.NArg() > 0 {
		log.Fatal("--server, --pin and --code are all needed, and nothing else after them")
	}
	address, err := link.CheckServer(*server)
	must(err)
	must(pol.Check())
	uid, gid := agentIDs()
	if _, err := os.Stat(serverPath); err == nil {
		log.Fatalf("this host is already enrolled: to start again, stop the service and remove %s", stateDir)
	}

	// The key is made here and never leaves this host. It is saved before
	// the server learns it, so that a host the server knows always has its key.
	key, err := trust.NewKey()
	must(err)
	must(os.MkdirAll(stateDir, 0o700))
	os.Remove(keyPath) // left by an attempt that did not finish
	must(trust.SaveKey(keyPath, key))
	name, _ := os.Hostname()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := link.Enrol(ctx, address, *pin, *code, name, key); err != nil {
		os.Remove(keyPath)
		log.Fatalf("could not enrol: %v", err)
	}
	raw, _ := json.Marshal(serverInfo{URL: address, Pin: *pin})
	// Root never follows a link in this folder, and hands the folder over
	// last: once it belongs to the agent's user, that user decides what
	// its names point at.
	must(trust.WriteOwned(serverPath, raw, int(uid), int(gid)))
	must(trust.GiveFile(keyPath, int(uid), int(gid)))
	must(os.Lchown(stateDir, int(uid), int(gid)))

	// The policy is written once, from what the person at this host typed.
	// An existing policy is never replaced.
	must(os.MkdirAll(filepath.Dir(policy.Path), 0o755))
	if _, err := os.Stat(policy.Path); errors.Is(err, os.ErrNotExist) {
		must(policy.Save(policy.Path, pol))
		fmt.Printf("Enrolled with %s.\n", address)
	} else {
		fmt.Printf("Enrolled with %s. Kept the policy that was already in %s.\n", address, policy.Path)
	}
	printLimits()
}

func printLimits() {
	pol, err := policy.Load(policy.Path, true)
	if err != nil {
		fmt.Printf("The policy is invalid, so this host allows nothing: %v\n", err)
		return
	}
	limits := pol.Limits()
	fmt.Printf("This host allows IBRAMENU: system %s, services %s, Docker %s.\n", limits.System, limits.Services, limits.Docker)
	if limits.Docker == "manage" {
		access := "none"
		if len(pol.AppAccess) > 0 {
			access = strings.Join(pol.AppAccess, ", ")
		}
		fmt.Printf("Catalogue apps may use folders in %s, and may have this extra access: %s.\n", strings.Join(pol.Folders(), ", "), access)
	}
	fmt.Printf("Only root on this host can change that, for example with: %s allow docker=manage\n", libDir+"/ibramenu-agent")
}

// ---- allow: change what this host allows ----

// allow changes the policy file for the person at this host, so that
// nobody has to edit JSON by hand, where one missing comma turns
// everything off. The agent reads the file again at its next call.
func allow(args []string) {
	fs := flag.NewFlagSet("allow", flag.ExitOnError)
	replace := fs.Bool("replace", false, "write a new policy instead of changing the one that is there")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, `use: ibramenu-agent allow [--replace] system=LEVEL services=LEVEL docker=LEVEL
       LEVEL is off, read-only or manage. Name only what you want to change.
       app-access=docker-socket,host-network   extra access that catalogue apps may have (empty: none)
       app-folders=/mnt,/srv                   folders that apps may use (empty: the usual ones)
       app-access+=host-network                adds to a list instead of replacing it
`)
	}
	fs.Parse(args)
	needRoot()
	pol, err := policy.Load(policy.Path, true)
	switch {
	case *replace:
		// Nothing is carried over, so every area must be named.
		pol = policy.Policy{}
	case err != nil:
		log.Fatalf("The policy on this host can't be used, so there is nothing to change: %v\nTo write a new one, name all three areas, for example:\n  %s allow --replace system=read-only services=read-only docker=read-only", err, libDir+"/ibramenu-agent")
	}
	pol, err = policy.Change(pol, fs.Args())
	if err != nil {
		log.Fatalf("Nothing was changed: %v", err)
	}
	must(os.MkdirAll(filepath.Dir(policy.Path), 0o755))
	must(policy.Replace(policy.Path, pol))
	printLimits()
	fmt.Println("IBRAMENU shows the change within a minute.")
}

// ---- server: IBRAMENU has a new address ----

// moveServer saves a new address for the IBRAMENU server that this host
// is enrolled with. The key that the server must show stays the one that
// was pinned when this host was added, so this can't hand the host to
// another server: at a wrong address the agent simply finds nobody it trusts.
func moveServer(args []string) {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	force := fs.Bool("force", false, "save the address even if IBRAMENU can't be reached there right now")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "use: ibramenu-agent server [--force] https://NEW-ADDRESS:8443")
	}
	fs.Parse(args)
	needRoot()
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	raw, err := trust.ReadPlain(serverPath)
	if err != nil {
		log.Fatal("This host isn't enrolled with a server yet. Add it from IBRAMENU first.")
	}
	var info serverInfo
	must(json.Unmarshal(raw, &info))
	address, err := link.CheckServer(fs.Arg(0))
	must(err)
	if address == info.URL {
		fmt.Printf("This host already calls %s.\n", address)
		return
	}
	key, err := trust.LoadKey(keyPath)
	must(err)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := link.Reach(ctx, address, info.Pin, key); err != nil {
		if !*force {
			log.Fatalf("Nothing was changed: %v\nCheck the address and the port of IBRAMENU's agent port (8443 unless you changed it). If IBRAMENU isn't running there yet, add --force.", err)
		}
		fmt.Printf("Note: %v\n", err)
	}
	was := info.URL
	info.URL = address
	raw, _ = json.Marshal(info)
	// The folder belongs to the agent's user, so root follows no link
	// there: see trust.WriteOwned.
	uid, gid := agentIDs()
	must(trust.WriteOwned(serverPath, raw, int(uid), int(gid)))
	fmt.Printf("This host now calls %s instead of %s.\n", address, was)
	// The network half reads the address when it starts.
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		cmd := exec.Command("systemctl", "try-restart", "ibramenu-agent.service")
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Printf("The agent couldn't be restarted: %v %s\nRestart it yourself: systemctl restart ibramenu-agent\n", err, out)
			return
		}
		fmt.Println("The agent was restarted. The server is back in IBRAMENU within a minute.")
		return
	}
	fmt.Println("Restart the agent so that it uses the new address.")
}

func status() {
	fmt.Printf("ibramenu-agent %s\n", version)
	printLimits()
	// Only root and the agent's user can read which server it is.
	if raw, err := trust.ReadPlain(serverPath); err == nil {
		var info serverInfo
		if json.Unmarshal(raw, &info) == nil {
			fmt.Printf("Server: %s (key %s)\n", info.URL, info.Pin)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		fmt.Println("This host isn't enrolled with a server.")
	}
}

// ---- the root half ----

func runHelper() {
	needRoot()
	uid, gid := agentIDs()
	exe, err := os.Executable()
	must(err)

	// Only root and the agent's group can reach the socket.
	must(os.MkdirAll(runDir, 0o750))
	must(os.Chown(runDir, 0, int(gid)))
	must(os.Chmod(runDir, 0o750))
	os.Remove(socketPath)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	must(err)
	must(os.Chown(socketPath, 0, int(gid)))
	must(os.Chmod(socketPath, 0o660))
	// A newer release is tried by this process, which stays in charge until
	// the new one has reached the server.
	trial := os.Getenv(trialEnv) == "1"
	try := make(chan release.Manifest, 1)
	ex := executor()
	ex.Note = updateNote(exe)
	if !trial {
		os.Remove(exe + ".new") // left behind if a trial was cut short
		trusted, err := release.Trusted(release.PublicKeys)
		if err != nil {
			log.Printf("helper: %v", err)
		}
		ex.Update = &hostexec.Updater{
			Incoming: incomingDir, Staged: exe + ".new", Trusted: trusted, Arch: runtime.GOARCH, Delay: 5 * time.Second,
			Try: func(m release.Manifest) {
				select {
				case try <- m:
				default:
				}
			},
		}
	}
	go helper.Serve(ln, ex, uid)

	// Start the network half as the unprivileged user, and start it again if
	// it stops. It gets no groups, no capabilities and an empty environment.
	var child *exec.Cmd
	exited := make(chan struct{}, 1)
	start := func() {
		child = exec.Command(exe, "link")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		child.Env = []string{"PATH=/usr/bin:/bin"}
		if trial {
			child.Env = append(child.Env, trialEnv+"=1")
		}
		child.Dir = "/"
		child.SysProcAttr = &syscall.SysProcAttr{
			Credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: []uint32{}},
			// The network half must not outlive the root half.
			Pdeathsig: syscall.SIGKILL,
		}
		if err := child.Start(); err != nil {
			log.Printf("helper: could not start the network half: %v", err)
			child = nil
			time.AfterFunc(0, func() { exited <- struct{}{} })
			return
		}
		go func(c *exec.Cmd) { c.Wait(); exited <- struct{}{} }(child)
	}
	// Pdeathsig follows the thread that started the child, so keep it.
	runtime.LockOSThread()
	start()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	log.Printf("helper: version %s is running, and the network half runs as %s", version, agentUser)
	for {
		select {
		case <-exited:
			time.Sleep(2 * time.Second)
			start()
		case <-stop:
			if child != nil {
				child.Process.Kill()
			}
			ln.Close()
			return
		case manifest := <-try:
			// Both halves of the running agent make way for the new one.
			if child != nil {
				child.Process.Kill()
			}
			ln.Close()
			os.Remove(socketPath)
			switchTo(exe, manifest)
		}
	}
}

// ---- the network half ----

func runLink() {
	if os.Geteuid() == 0 {
		log.Fatal("the network half must not run as root")
	}
	raw, err := os.ReadFile(serverPath)
	if err != nil {
		log.Fatal("link: this host is not enrolled yet")
	}
	var info serverInfo
	must(json.Unmarshal(raw, &info))
	key, err := trust.LoadKey(keyPath)
	must(err)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	l := link.Link{
		Server: info.URL, ServerPin: info.Pin, Key: key, Version: version,
		Ask:  func(req ops.Request) ops.Result { return helper.Ask(socketPath, req) },
		Logf: log.Printf,
		// The root half never uses the network, so this half fetches a new
		// release. The root half trusts nothing about it but its signature.
		Before: func(ctx context.Context, req ops.Request) *ops.Result {
			if req.Op != ops.AgentUpdate {
				return nil
			}
			if err := fetchRelease(ctx, info, key); err != nil {
				return &ops.Result{Code: ops.CodeFailed, Error: "couldn't download the new agent from IBRAMENU: " + err.Error()}
			}
			return nil
		},
	}
	if os.Getenv(trialEnv) == "1" {
		// Tells the agent that started this trial that the new version works.
		l.Connected = func() {
			if err := os.WriteFile(trialOKPath, nil, 0o600); err != nil {
				log.Printf("link: %v", err)
			}
		}
	}
	must(l.Run(ctx))
}

// ---- op: one request without the network half ----

// runOp carries out one request on this host with the same checks as the
// service. It is what an SSH or Ansible carrier would call.
func runOp() {
	needRoot()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, helper.MaxRequest))
	must(err)
	res := ops.Result{Code: ops.CodeInvalid, Error: "the request isn't valid"}
	if req, err := ops.DecodeRequest(raw); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 65*time.Minute)
		defer cancel()
		res = executor().Do(ctx, req)
	}
	json.NewEncoder(os.Stdout).Encode(res)
	if !res.OK {
		os.Exit(1)
	}
}

// ---- uninstall ----

// uninstall removes what the installer and the agent made on this host. The
// IBRAMENU server keeps the host in its list until someone removes it there.
func uninstall() {
	needRoot()
	run := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Printf("note: %s %v: %v %s\n", name, args, err, out)
		}
	}
	if _, err := os.Stat(unitPath); err == nil {
		run("systemctl", "disable", "--now", "ibramenu-agent.service")
		must(os.Remove(unitPath))
		run("systemctl", "daemon-reload")
	}
	for _, dir := range []string{stateDir, runDir, filepath.Dir(policy.Path), libDir} {
		must(os.RemoveAll(dir))
	}
	if _, err := user.Lookup(agentUser); err == nil {
		run("userdel", agentUser)
	}
	fmt.Println("The agent has been removed from this host. Remove the host in IBRAMENU too, so it disappears from the list.")
}
