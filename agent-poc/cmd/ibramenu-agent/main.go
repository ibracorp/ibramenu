// ibramenu-agent is the proof-of-concept agent for a Linux or Docker host.
//
// It runs as two processes from one program:
//
//   - The link runs as the user ibramenu-agent with no special rights. It
//     holds the agent's key, calls the server, and passes requests on.
//   - The helper runs as root. It never touches the network. It checks every
//     request against the host's policy file and carries it out.
//
// A fault in the network code therefore gives an attacker the link's rights,
// and the link can only ask the helper for what the policy allows anyway.
//
//	ibramenu-agent enrol --server URL --pin PIN --code CODE [--level L] [--service S]... [--docker]
//	ibramenu-agent run        the service: helper plus link
//	ibramenu-agent op         one request on standard input, for an SSH carrier
//	ibramenu-agent version
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/agent-poc/internal/hostexec"
	"github.com/ibracorp/ibramenu/agent-poc/internal/ops"
	"github.com/ibracorp/ibramenu/agent-poc/internal/policy"
	"github.com/ibracorp/ibramenu/agent-poc/internal/trust"
	"github.com/ibracorp/ibramenu/agent-poc/internal/update"
)

// Set when the program is built.
var (
	version    = "0.0.0"
	releaseKey = "" // the project's public release key, base64
)

const (
	agentUser  = "ibramenu-agent"
	policyPath = "/etc/ibramenu-agent/policy.json"
	stateDir   = "/var/lib/ibramenu-agent"
	spoolDir   = stateDir + "/spool"
	runDir     = "/run/ibramenu-agent"
	socketPath = runDir + "/helper.sock"
	dockerSock = "/var/run/docker.sock"
	maxRequest = 64 << 10
	maxRelease = 100 << 20
)

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		log.Fatal("use: ibramenu-agent enrol|run|op|version")
	}
	switch os.Args[1] {
	case "enrol":
		enrol(os.Args[2:])
	case "run":
		runHelper()
	case "link":
		runLink()
	case "op":
		runOp()
	case "ask":
		// Sends one request from standard input to the helper, as the link
		// does. Tests use it to play a link that has been taken over.
		raw, _ := io.ReadAll(os.Stdin)
		var req ops.Request
		json.Unmarshal(raw, &req)
		json.NewEncoder(os.Stdout).Encode(askHelper(req))
	case "selfcheck":
		// A new release must get this far before it replaces the old one.
		fmt.Println("ok", version)
	case "version":
		fmt.Println(version)
	default:
		log.Fatal("use: ibramenu-agent enrol|run|op|version")
	}
}

func executor() *hostexec.Executor {
	return &hostexec.Executor{
		Version: version, PolicyPath: policyPath, StrictPolicy: true,
		DockerSocket: dockerSock, Run: hostexec.RunCommand,
	}
}

func agentIDs() (uid, gid uint32) {
	u, err := user.Lookup(agentUser)
	if err != nil {
		log.Fatalf("the user %s does not exist: create it first", agentUser)
	}
	a, _ := strconv.Atoi(u.Uid)
	b, _ := strconv.Atoi(u.Gid)
	return uint32(a), uint32(b)
}

func needRoot() {
	if os.Geteuid() != 0 {
		log.Fatal("this needs root")
	}
}

// ---- enrol ----

type serverInfo struct {
	URL string `json:"url"`
	Pin string `json:"pin"`
	ID  string `json:"id"`
}

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

func enrol(args []string) {
	fs := flag.NewFlagSet("enrol", flag.ExitOnError)
	server := fs.String("server", "", "address of the server's agent port, such as https://ibramenu.lan:8443")
	pin := fs.String("pin", "", "fingerprint of the server's key")
	code := fs.String("code", "", "single-use code from the server")
	level := fs.String("level", "read-only", "what this host allows: read-only, maintenance or full")
	docker := fs.Bool("docker", false, "allow Docker management")
	var services list
	fs.Var(&services, "service", "a service that may be restarted (repeat for more)")
	fs.Parse(args)
	needRoot()
	if *server == "" || *pin == "" || *code == "" {
		log.Fatal("--server, --pin and --code are all needed")
	}
	if _, err := ops.ParseLevel(*level); err != nil {
		log.Fatal(err)
	}
	uid, gid := agentIDs()
	infoPath := filepath.Join(stateDir, "server.json")
	if _, err := os.Stat(infoPath); err == nil {
		log.Fatalf("this host is already enrolled: remove %s to start again", stateDir)
	}
	must(os.MkdirAll(spoolDir, 0o700))

	// The key is made here and never leaves this host.
	key, err := trust.NewKey()
	must(err)
	cert, err := trust.Certificate(key, "ibramenu-agent")
	must(err)
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: trust.ClientConfig(cert, *pin)}}
	name, _ := os.Hostname()
	body, _ := json.Marshal(map[string]string{"code": *code, "name": name})
	resp, err := client.Post(strings.TrimRight(*server, "/")+"/agent/v1/enrol", "application/json", bytes.NewReader(body))
	if err != nil {
		log.Fatalf("could not enrol: %v", err)
	}
	defer resp.Body.Close()
	var out struct{ ID, Error string }
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		log.Fatalf("the server refused: %s", out.Error)
	}

	must(trust.SaveKey(filepath.Join(stateDir, "agent.key"), key))
	raw, _ := json.Marshal(serverInfo{URL: strings.TrimRight(*server, "/"), Pin: *pin, ID: out.ID})
	must(os.WriteFile(infoPath, raw, 0o600))
	for _, p := range []string{stateDir, spoolDir, infoPath, filepath.Join(stateDir, "agent.key")} {
		must(os.Chown(p, int(uid), int(gid)))
	}

	// The policy is written once, from what the person at this host typed.
	// An existing policy is never replaced.
	must(os.MkdirAll(filepath.Dir(policyPath), 0o755))
	if _, err := os.Stat(policyPath); errors.Is(err, os.ErrNotExist) {
		must(policy.Save(policyPath, policy.Policy{Level: *level, Services: services, Docker: *docker, SelfUpdate: true}))
		fmt.Printf("enrolled as %s, this host allows: %s\n", out.ID, *level)
	} else {
		fmt.Printf("enrolled as %s, kept the existing policy in %s\n", out.ID, policyPath)
	}
}

// ---- helper: root, no network ----

func runHelper() {
	needRoot()
	uid, gid := agentIDs()
	exe, err := os.Executable()
	must(err)

	must(os.MkdirAll(runDir, 0o750))
	must(os.Chown(runDir, 0, int(gid)))
	os.Remove(socketPath)
	ln, err := net.Listen("unix", socketPath)
	must(err)
	must(os.Chown(socketPath, 0, int(gid)))
	must(os.Chmod(socketPath, 0o660))

	restart := make(chan struct{}, 1)
	ex := executor()
	ex.Update = func(ctx context.Context, p ops.AgentUpdate) (string, error) {
		v, err := installRelease(ctx, exe, p, uid, gid)
		if err == nil {
			select {
			case restart <- struct{}{}:
			default:
			}
		}
		return v, err
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn.(*net.UnixConn), ex, uid)
		}
	}()

	// Start the link as the unprivileged user, and start it again if it stops.
	var child *exec.Cmd
	exited := make(chan struct{}, 1)
	start := func() {
		child = exec.Command(exe, "link")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		child.Env = []string{"PATH=/usr/bin:/bin"}
		child.SysProcAttr = &syscall.SysProcAttr{
			Credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: []uint32{}},
			Pdeathsig:  syscall.SIGKILL,
		}
		if err := child.Start(); err != nil {
			log.Printf("helper: could not start the link: %v", err)
		}
		go func(c *exec.Cmd) { c.Wait(); exited <- struct{}{} }(child)
	}
	// Pdeathsig follows the thread that started the child, so keep it.
	runtime.LockOSThread()
	start()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	log.Printf("helper: version %s running, link started as %s", version, agentUser)
	for {
		select {
		case <-exited:
			time.Sleep(time.Second)
			start()
		case <-stop:
			child.Process.Kill()
			return
		case <-restart:
			// Give the link a moment to report the result, then become
			// the new version.
			time.Sleep(2 * time.Second)
			child.Process.Kill()
			ln.Close()
			log.Printf("helper: restarting into the new version")
			must(syscall.Exec(exe, os.Args, os.Environ()))
		}
	}
}

func peerUID(c *net.UnixConn) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if cerr != nil {
		return 0, cerr
	}
	return cred.Uid, nil
}

func serve(conn *net.UnixConn, ex *hostexec.Executor, uid uint32) {
	defer conn.Close()
	reply := func(r ops.Result) { json.NewEncoder(conn).Encode(r) }
	peer, err := peerUID(conn)
	if err != nil || (peer != uid && peer != 0) {
		reply(ops.Result{Code: ops.CodeRefused, Error: "only the agent's own link may ask"})
		return
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := bufio.NewReaderSize(io.LimitReader(conn, maxRequest+1), maxRequest+1).ReadBytes('\n')
	if err != nil {
		reply(ops.Result{Code: ops.CodeInvalid, Error: "the request is too long or incomplete"})
		return
	}
	var req ops.Request
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		reply(ops.Result{Code: ops.CodeInvalid, Error: "the request is not valid"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	res := ex.Do(ctx, req)
	log.Printf("helper: %s -> ok=%v %s %s", req.Op, res.OK, res.Code, res.Error)
	reply(res)
}

// installRelease checks a downloaded release and puts it in place of the
// running program. The old program is kept beside it as ".prev".
func installRelease(ctx context.Context, exe string, p ops.AgentUpdate, uid, gid uint32) (string, error) {
	if filepath.Dir(p.File) != spoolDir {
		return "", fmt.Errorf("the download is not in the agent's own folder")
	}
	// Do not follow a link the unprivileged side could have planted.
	fd, err := syscall.Open(p.File, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", fmt.Errorf("cannot open the download: %w", err)
	}
	f := os.NewFile(uintptr(fd), p.File)
	defer f.Close()
	defer os.Remove(p.File)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxRelease {
		return "", fmt.Errorf("the download is not a plain file of a sensible size")
	}
	file, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	pub, _ := base64.StdEncoding.DecodeString(releaseKey)
	sig, err := base64.StdEncoding.DecodeString(p.Signature)
	if err != nil {
		return "", fmt.Errorf("the signature is not readable")
	}
	m, err := update.Verify(ed25519.PublicKey(pub), []byte(p.Manifest), sig, file, version, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}

	next := exe + ".new"
	if err := os.WriteFile(next, file, 0o755); err != nil {
		return "", err
	}
	// Try the new program, without root, before trusting it with anything.
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	check := exec.CommandContext(tctx, next, "selfcheck")
	check.Env = []string{"PATH=/usr/bin:/bin"}
	check.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: []uint32{}}}
	out, err := check.Output()
	if err != nil || strings.TrimSpace(string(out)) != "ok "+m.Version {
		os.Remove(next)
		return "", fmt.Errorf("version %s did not pass its start-up check, so %s stays", m.Version, version)
	}
	os.Remove(exe + ".prev")
	if err := os.Link(exe, exe+".prev"); err != nil {
		os.Remove(next)
		return "", err
	}
	if err := os.Rename(next, exe); err != nil {
		return "", err
	}
	return m.Version, nil
}

// ---- op: one request without the agent's link, as an SSH carrier would ----

func runOp() {
	needRoot()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, maxRequest))
	must(err)
	var req ops.Request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	res := ops.Result{Code: ops.CodeInvalid, Error: "the request is not valid"}
	if dec.Decode(&req) == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		res = executor().Do(ctx, req)
	}
	json.NewEncoder(os.Stdout).Encode(res)
	if !res.OK {
		os.Exit(1)
	}
}

// ---- link: unprivileged, talks to the server ----

func askHelper(req ops.Request) ops.Result {
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		return ops.Result{Code: ops.CodeFailed, Error: "the agent's helper is not running"}
	}
	defer conn.Close()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return ops.Result{Code: ops.CodeFailed, Error: err.Error()}
	}
	var res ops.Result
	if err := json.NewDecoder(conn).Decode(&res); err != nil {
		return ops.Result{Code: ops.CodeFailed, Error: "the agent's helper gave no answer"}
	}
	return res
}

type link struct {
	info   serverInfo
	client *http.Client
}

func (l *link) post(path string, in any) (*http.Response, error) {
	body, _ := json.Marshal(in)
	return l.client.Post(l.info.URL+path, "application/json", bytes.NewReader(body))
}

var versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// fetchRelease downloads a release for the helper to check. The link cannot
// install anything itself: it has no right to write the program's folder.
func (l *link) fetchRelease(params json.RawMessage) (ops.Request, error) {
	var in struct{ Version string }
	if err := json.Unmarshal(params, &in); err != nil || !versionRE.MatchString(in.Version) {
		return ops.Request{}, fmt.Errorf("the update names no usable version")
	}
	get := func(file string, limit int64) ([]byte, error) {
		resp, err := l.client.Get(l.info.URL + "/agent/v1/release/" + in.Version + "/" + file)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("the server has no %s for version %s", file, in.Version)
		}
		return io.ReadAll(io.LimitReader(resp.Body, limit))
	}
	manifest, err := get("manifest.json", 4096)
	if err != nil {
		return ops.Request{}, err
	}
	sig, err := get("manifest.sig", 4096)
	if err != nil {
		return ops.Request{}, err
	}
	file, err := get("binary", maxRelease)
	if err != nil {
		return ops.Request{}, err
	}
	path := filepath.Join(spoolDir, "release-"+in.Version)
	if err := os.WriteFile(path, file, 0o600); err != nil {
		return ops.Request{}, err
	}
	p, _ := json.Marshal(ops.AgentUpdate{Manifest: string(manifest), Signature: base64.StdEncoding.EncodeToString(sig), File: path})
	return ops.Request{Op: "agent.update", Params: p}, nil
}

func runLink() {
	if os.Geteuid() == 0 {
		log.Fatal("the link must not run as root")
	}
	var l link
	raw, err := os.ReadFile(filepath.Join(stateDir, "server.json"))
	if err != nil {
		log.Fatal("link: this host is not enrolled yet")
	}
	must(json.Unmarshal(raw, &l.info))
	key, err := trust.LoadKey(filepath.Join(stateDir, "agent.key"))
	must(err)
	cert, err := trust.Certificate(key, "ibramenu-agent")
	must(err)
	l.client = &http.Client{
		Timeout:   90 * time.Second,
		Transport: &http.Transport{TLSClientConfig: trust.ClientConfig(cert, l.info.Pin)},
	}

	type answer struct {
		ID     string     `json:"id"`
		Result ops.Result `json:"result"`
	}
	var pending []answer
	const minWait, maxWait = 500 * time.Millisecond, 10 * time.Second
	wait := minWait
	pause := func(why string) {
		log.Printf("link: %s, trying again in %s", why, wait)
		time.Sleep(wait)
		if wait *= 2; wait > maxWait {
			wait = maxWait
		}
	}
	for {
		// Answers that could not be delivered are sent first.
		for len(pending) > 0 {
			resp, err := l.post("/agent/v1/result", pending[0])
			if err != nil {
				break
			}
			resp.Body.Close()
			// Delivered, or the server no longer wants it.
			pending = pending[1:]
		}
		if len(pending) > 0 {
			pause("cannot reach the server")
			continue
		}

		level := "unknown"
		if info := askHelper(ops.Request{Op: "system.info"}); info.OK {
			var d struct{ Level string }
			json.Unmarshal(info.Data, &d)
			level = d.Level
		}
		resp, err := l.post("/agent/v1/poll", map[string]string{"version": version, "level": level})
		if err != nil {
			pause("cannot reach the server")
			continue
		}
		switch resp.StatusCode {
		case http.StatusNoContent:
			resp.Body.Close()
			wait = minWait
		case http.StatusOK:
			var job struct {
				ID      string
				Request ops.Request
			}
			err := json.NewDecoder(io.LimitReader(resp.Body, maxRequest)).Decode(&job)
			resp.Body.Close()
			if err != nil {
				pause("the server sent something unreadable")
				continue
			}
			wait = minWait
			req := job.Request
			var res ops.Result
			if req.Op == "agent.update" {
				if req, err = l.fetchRelease(req.Params); err != nil {
					res = ops.Result{Code: ops.CodeFailed, Error: err.Error()}
				}
			}
			if res.Code == "" {
				res = askHelper(req)
			}
			pending = append(pending, answer{ID: job.ID, Result: res})
		default:
			resp.Body.Close()
			pause(fmt.Sprintf("the server refuses this agent (%s)", resp.Status))
		}
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
