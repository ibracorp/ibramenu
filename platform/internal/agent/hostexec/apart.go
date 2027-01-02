package hostexec

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// commandEnv is what every program that the agent starts gets to see.
var commandEnv = []string{
	"PATH=/usr/sbin:/usr/bin:/sbin:/bin",
	"LANG=C", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive",
}

// apartLogDir is where a program that runs apart writes what it prints.
// Only root can write there.
const apartLogDir = "/run"

// RunApart is the normal RunApart. On a host with systemd it starts the
// program as a service of its own and waits for it. systemd stops
// everything inside a service together with it, so a package manager that
// ran inside the agent's service would be stopped halfway whenever the agent
// is restarted, replaced or stopped, and would leave packages half
// installed. Run like this, it carries on to its end whatever happens to
// the agent. The same holds when the time in ctx is up: the agent stops
// waiting, and the program is not stopped.
//
// Without systemd it is RunCommand.
func RunApart(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return RunCommand(ctx, name, args...)
	}
	runner, err := exec.LookPath("/usr/bin/systemd-run")
	if err != nil {
		return RunCommand(ctx, name, args...)
	}
	// What the program prints goes to a file, not to a pipe: a program
	// that writes to a pipe stops when the reader has gone.
	log, err := os.CreateTemp(apartLogDir, "ibramenu-agent-apart-*.log")
	if err != nil {
		return RunCommand(ctx, name, args...)
	}
	log.Close()
	defer os.Remove(log.Name())

	unit := "ibramenu-agent-apart-" + strings.ToLower(rand.Text()[:12])
	run := []string{
		"--unit=" + unit, "--description=IBRAMENU agent: " + name,
		"--wait", "--collect", "--quiet",
		"--property=StandardOutput=file:" + log.Name(),
	}
	for _, pair := range commandEnv {
		run = append(run, "--setenv="+pair)
	}
	run = append(append(run, "--", name), args...)
	cmd := exec.CommandContext(ctx, runner, run...)
	cmd.Env = commandEnv
	cmd.WaitDelay = 5 * time.Second
	var said bytes.Buffer
	cmd.Stderr = &said
	err = cmd.Run()
	out, _ := os.ReadFile(log.Name())
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		return out, fmt.Errorf("%s did not finish in time. It was not stopped and is still running on this host as %s.service", name, unit)
	}
	// systemd could not start it at all, so nothing has run yet.
	if len(out) == 0 && strings.HasPrefix(strings.TrimSpace(said.String()), "Failed to ") {
		return RunCommand(ctx, name, args...)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if last := lastLines(out, 3); last != "" {
			return out, fmt.Errorf("%w: %s", err, last)
		}
	}
	return out, err
}
