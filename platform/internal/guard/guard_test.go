package guard

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// logged collects what is written to the log during a test.
func logged(t *testing.T) *bytes.Buffer {
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	return &out
}

func TestACrashIsCaughtAndLoggedWithWhereItHappened(t *testing.T) {
	out := logged(t)
	var list []int
	if !Try("reading a list", func() { _ = list[3] }) {
		t.Fatal("the crash was not reported")
	}
	if Try("nothing wrong", func() {}) {
		t.Error("work that went well was reported as a crash")
	}
	text := out.String()
	for _, want := range []string{"task=\"reading a list\"", "index out of range [3]", "guard_test.go"} {
		if !strings.Contains(text, want) {
			t.Errorf("the log lacks %q:\n%s", want, text)
		}
	}
}

func TestATaskThatCrashesIsStartedAgain(t *testing.T) {
	logged(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var starts atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		keep(ctx, "a task", func(ctx context.Context) {
			if starts.Add(1) < 3 {
				var nothing *struct{ n int }
				_ = nothing.n // a nil pointer, twice
			}
			<-ctx.Done()
		}, time.Millisecond)
	}()
	for range 2000 {
		if starts.Load() == 3 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if got := starts.Load(); got != 3 {
		t.Fatalf("the task was started %d times, want 3", got)
	}
	// It ends with IBRAMENU, and is not started again after that.
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the task was kept after IBRAMENU stopped")
	}
	if got := starts.Load(); got != 3 {
		t.Errorf("the task was started %d times in the end", got)
	}
}

func TestATaskThatEndsByItselfIsNotStartedAgain(t *testing.T) {
	var starts atomic.Int32
	keep(t.Context(), "a task", func(context.Context) { starts.Add(1) }, time.Millisecond)
	if got := starts.Load(); got != 1 {
		t.Errorf("started %d times", got)
	}
}

func TestAThingThatKeepsCrashingIsGivenUp(t *testing.T) {
	var strikes Strikes
	crash := func() { panic("broken") }
	for try := 1; try < Limit; try++ {
		if strikes.Try("a test", 7, crash) {
			t.Fatalf("given up after %d crashes", try)
		}
	}
	// Another thing crashing does not count against this one.
	if strikes.Try("a test", 8, crash) {
		t.Fatal("given up on another thing")
	}
	if !strikes.Try("a test", 7, crash) {
		t.Fatalf("not given up after %d crashes", Limit)
	}
	// Work that goes well in between starts the count again.
	for try := 1; try < Limit; try++ {
		strikes.Try("a test", 7, crash)
	}
	if strikes.Try("a test", 7, func() {}) {
		t.Fatal("given up without a crash")
	}
	for try := 1; try < Limit; try++ {
		if strikes.Try("a test", 7, crash) {
			t.Fatalf("crashes from before the good try were counted, at %d", try)
		}
	}
}
