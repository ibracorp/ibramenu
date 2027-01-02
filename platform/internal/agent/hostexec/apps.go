package hostexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"strings"

	"github.com/ibracorp/ibramenu/platform/internal/agent/apps"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

// appManager returns the part that looks after apps from the catalogue. It
// is made once, because it remembers how far a change has come.
func (e *Executor) appManager() *apps.Manager {
	e.appsOnce.Do(func() {
		if e.Apps == nil {
			e.Apps = &apps.Manager{}
		}
		m := e.Apps
		if m.Containers == nil {
			m.Containers = func(ctx context.Context) ([]apps.Container, error) {
				raw, err := e.rawContainers(ctx)
				if err != nil {
					return nil, err
				}
				list := make([]apps.Container, 0, len(raw))
				for _, c := range raw {
					list = append(list, apps.Container{Name: c.name(), Project: c.Labels[labelProject], Dir: c.Labels[labelDir], Running: c.State == "running"})
				}
				return list, nil
			}
		}
		if m.Run == nil {
			m.Run = func(ctx context.Context, out io.Writer, args ...string) error {
				// Tests replace the docker program for the whole agent.
				if e.RunDocker != nil {
					printed, err := e.RunDocker(ctx, args...)
					out.Write(printed)
					return err
				}
				return apps.RunDocker(ctx, out, args...)
			}
		}
		if m.PortFree == nil {
			m.PortFree = apps.PortFree
		}
		if m.Answers == nil {
			m.Answers = apps.Answers
		}
		if m.HostAddress == nil {
			m.HostAddress = apps.HostAddress
		}
		if m.TimeZone == nil {
			m.TimeZone = apps.TimeZone
		}
		if m.MemoryMB == nil {
			m.MemoryMB = func() int {
				for _, line := range strings.Split(e.read("/proc/meminfo"), "\n") {
					if rest, ok := strings.CutPrefix(line, "MemTotal:"); ok {
						kb, _ := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")))
						return kb / 1024
					}
				}
				return 0
			}
		}
		if m.Arch == "" {
			m.Arch = runtime.GOARCH
		}
	})
	return e.Apps
}

// outcomeOf writes the steps of a change as text, for the job's record.
func outcomeOf(p ops.AppProgress) ops.Outcome {
	var b strings.Builder
	marks := map[string]string{ops.StepOK: "done", ops.StepFailed: "FAILED", ops.StepSkipped: "not done", ops.StepRunning: "cut short", ops.StepWaiting: "not done"}
	for i, step := range p.Steps {
		fmt.Fprintf(&b, "%d. %s: %s\n", i+1, step.Name, marks[step.State])
		for _, line := range strings.Split(strings.TrimRight(step.Output, "\n"), "\n") {
			if line != "" {
				fmt.Fprintf(&b, "   %s\n", line)
			}
		}
	}
	return said([]byte(b.String()))
}

// appOps carries out the operations on apps from the catalogue.
func (e *Executor) appOps(ctx context.Context, req ops.Request, pol policy.Policy) ops.Result {
	m := e.appManager()
	switch req.Op {
	case ops.AppsList:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		list, err := m.List(ctx, pol)
		if err != nil {
			return failed(err)
		}
		return done(list)
	case ops.AppsLook:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		look, err := m.Look(ctx)
		if err != nil {
			return failed(err)
		}
		return done(look)
	case ops.AppsProgress:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
		return done(m.Progress())
	case ops.AppsPlan:
		var p ops.AppRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		plan, err := m.Plan(ctx, p, pol)
		if err != nil {
			return refused("%v", err)
		}
		return done(plan)
	case ops.AppsApply:
		var p ops.AppRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		progress, err := m.Apply(ctx, p, pol)
		return appResult(progress, err)
	case ops.AppsRemove:
		var p ops.AppRemoveRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		progress, err := m.Remove(ctx, p)
		return appResult(progress, err)
	case ops.AppsUndo:
		var p ops.AppUndoRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		progress, err := m.Undo(ctx, p)
		return appResult(progress, err)
	case ops.AppsPointRemove:
		var p ops.AppPointRemoveRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		progress, err := m.RemovePoint(ctx, p)
		return appResult(progress, err)
	}
	return refused("%s is planned and not built yet", req.Op)
}

func appResult(progress ops.AppProgress, err error) ops.Result {
	switch {
	case errors.Is(err, apps.ErrBusy):
		return refused("%v", err)
	case err != nil && len(progress.Steps) == 0:
		return refused("%v", err)
	case err != nil:
		return failedWith(err, outcomeOf(progress))
	}
	return done(outcomeOf(progress))
}
