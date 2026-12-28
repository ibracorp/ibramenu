package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/hostexec"
	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

// How the agent replaces itself with a newer release:
//
//  1. The network half fetches the program and its signature from IBRAMENU.
//  2. The root half checks the signature against the project's release key
//     that was built in, and that the release is newer. IBRAMENU itself is
//     not trusted for this.
//  3. The running agent stops both of its halves and starts the new program
//     on trial. It stays in charge as the watchdog.
//  4. If the new program reaches IBRAMENU in time, it takes the old one's
//     place. If it stops or stays silent, it is deleted, and the old agent
//     starts again and reports what happened.

const (
	incomingDir = stateDir + "/incoming"
	trialOKPath = stateDir + "/trial-ok"
	// trialEnv tells a program that it runs on trial.
	trialEnv = "IBRAMENU_AGENT_TRIAL"
	// trialWaitEnv shortens or lengthens the trial, in seconds. For tests.
	trialWaitEnv = "IBRAMENU_AGENT_TRIAL_WAIT"
)

// trialWait is how long a new version gets to reach IBRAMENU.
func trialWait() time.Duration {
	if n, err := strconv.Atoi(os.Getenv(trialWaitEnv)); err == nil && n >= 5 && n <= 900 {
		return time.Duration(n) * time.Second
	}
	return 3 * time.Minute
}

// fetchRelease leaves the newest agent program and its signature where the
// root half looks for them. It runs in the network half.
func fetchRelease(ctx context.Context, info serverInfo, key ed25519.PrivateKey) error {
	if err := os.MkdirAll(incomingDir, 0o700); err != nil {
		return err
	}
	for _, file := range []struct {
		name, path string
		max        int64
	}{
		{hostexec.IncomingProgram, "/agent/v1/agent/" + runtime.GOARCH, release.MaxProgram},
		{hostexec.IncomingSignature, "/agent/v1/signature/" + runtime.GOARCH, 64 << 10},
	} {
		raw, err := link.Download(ctx, info.URL, info.Pin, key, file.path, file.max)
		if err != nil {
			return err
		}
		target := incomingDir + "/" + file.name
		os.Remove(target)
		if err := os.WriteFile(target, raw, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// note is what the agent remembers about its last update of itself.
type note struct {
	Version string `json:"version"`
	OK      bool   `json:"ok"`
	Reason  string `json:"reason,omitempty"`
	At      int64  `json:"at"`
}

func notePath(exe string) string { return exe + ".update.json" }

// updateNote returns what the agent tells IBRAMENU about an update that
// went wrong. A later update that works clears it.
func updateNote(exe string) func() string {
	return func() string {
		raw, err := os.ReadFile(notePath(exe))
		if err != nil {
			return ""
		}
		var n note
		if json.Unmarshal(raw, &n) != nil || n.OK {
			return ""
		}
		return fmt.Sprintf("The update to version %s on %s was undone: %s. Version %s runs again.",
			n.Version, time.Unix(n.At, 0).UTC().Format("2 January 2006, 15:04 UTC"), n.Reason, version)
	}
}

// switchTo tries the staged release and then starts whichever program is
// the agent from now on, in place of this process.
func switchTo(exe string, manifest release.Manifest) {
	staged := exe + ".new"
	reason := tryRelease(staged, manifest)
	n := note{Version: manifest.Version, OK: reason == "", Reason: reason, At: time.Now().Unix()}
	if reason == "" {
		// The old program is kept beside the new one, for a person to go back by hand.
		os.Remove(exe + ".old")
		if err := os.Link(exe, exe+".old"); err != nil {
			log.Printf("helper: the old program could not be kept: %v", err)
		}
		if err := os.Rename(staged, exe); err != nil {
			n.OK, n.Reason = false, "the new program could not be put in place"
		}
	}
	if n.OK {
		log.Printf("helper: version %s reached IBRAMENU and takes over from %s", manifest.Version, version)
	} else {
		os.Remove(staged)
		log.Printf("helper: the update to version %s is undone: %s", manifest.Version, n.Reason)
	}
	if raw, err := json.Marshal(n); err == nil {
		os.WriteFile(notePath(exe), raw, 0o644)
	}
	os.Remove(trialOKPath)
	// The same process goes on as the agent, so that systemd sees no stop.
	err := syscall.Exec(exe, []string{exe, "run"}, os.Environ())
	log.Fatalf("helper: the agent could not start again: %v", err)
}

// tryRelease runs the staged program as the whole agent and waits for it to
// reach IBRAMENU. It returns why the program is not good, or "".
func tryRelease(staged string, manifest release.Manifest) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	out, err := exec.CommandContext(ctx, staged, "version").Output()
	cancel()
	if err != nil {
		return "the new program does not start"
	}
	if says := strings.TrimSpace(string(out)); says != manifest.Version {
		return "the new program says that it is another version than the one that was signed"
	}
	os.Remove(trialOKPath)
	cmd := exec.Command(staged, "run")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", trialEnv + "=1"}
	// Its own group, so that it can be stopped together with its network half.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return "the new program does not start"
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	end := func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-exited
	}
	wait := trialWait()
	deadline := time.After(wait)
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-exited:
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			return "the new version stopped right after it was started"
		case <-deadline:
			end()
			return fmt.Sprintf("the new version did not reach IBRAMENU within %s", wait)
		case <-tick.C:
			if _, err := os.Stat(trialOKPath); err == nil {
				end()
				return ""
			}
		}
	}
}
