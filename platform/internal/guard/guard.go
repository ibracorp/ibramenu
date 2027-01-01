// Package guard keeps a crash in one background task from stopping all of
// IBRAMENU. Go ends the whole program when any goroutine panics, so without
// this a nil pointer in, say, the usage graphs would take the web interface
// down with it. If the cause were saved data, every start would crash again
// before anyone could sign in to fix it.
package guard

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"
)

// The pauses before a task that crashed is started again.
const (
	firstPause = 5 * time.Second
	// The longest pause is this many times the first: five minutes.
	longest = 60
	// A task that ran this long without a crash starts over with the first pause.
	calm = 10 * time.Minute
)

// Recover is deferred at the top of a goroutine. It stops a panic there,
// writes it to the log with where it happened, and reports it to caught,
// which may be nil.
//
//	defer guard.Recover("the setup of a new server", nil)
func Recover(task string, caught func(problem any)) {
	problem := recover()
	if problem == nil {
		return
	}
	report(task, problem)
	if caught != nil {
		caught(problem)
	}
}

func report(task string, problem any) {
	slog.Error("a background task crashed, and IBRAMENU carries on without it for now. Please report this with the lines below",
		"task", task, "problem", fmt.Sprint(problem), "stack", string(debug.Stack()))
}

// Try runs one piece of work and reports whether it crashed.
func Try(task string, work func()) (crashed bool) {
	defer Recover(task, func(any) { crashed = true })
	work()
	return false
}

// Keep runs a task that is meant to run until ctx ends, such as a loop
// that looks at the servers every few seconds. If the task crashes, Keep
// logs it and starts the task again after a pause that grows with every
// crash in a row, so that a task that crashes at once does not fill the
// log. Everything such a task needs is saved, so starting again is what a
// restart of IBRAMENU would do.
func Keep(ctx context.Context, task string, run func(context.Context)) {
	keep(ctx, task, run, firstPause)
}

func keep(ctx context.Context, task string, run func(context.Context), first time.Duration) {
	pause := first
	for ctx.Err() == nil {
		began := time.Now()
		if !Try(task, func() { run(ctx) }) {
			return // it ended by itself, as it does when IBRAMENU stops
		}
		if time.Since(began) > calm {
			pause = first
		}
		slog.Warn("starting a background task again after a crash", "task", task, "in", pause.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		if pause *= 2; pause > longest*first {
			pause = longest * first
		}
	}
}
