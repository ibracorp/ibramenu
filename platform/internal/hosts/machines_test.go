package hosts

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/link"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// polls makes an agent's call by hand, so that a test decides what the
// agent says. It returns the name of the change that was handed over, if any.
func (st *site) polls(key []byte, say string) string {
	st.t.Helper()
	code, body := st.callBody(key, "poll?wait=0",
		`{"version":"3.1.4","limits":{"system":"manage","services":"manage","docker":"off"},`+say+`}`)
	if code != 200 && code != 204 {
		st.t.Fatalf("poll: %d %s", code, body)
	}
	var job struct{ ID string }
	json.Unmarshal([]byte(body), &job)
	return job.ID
}

// enrolled adds a server that only calls when the test makes it.
func (st *site) enrolled() ([]byte, Host) {
	st.t.Helper()
	key := newKey(st.t)
	if err := link.Enrol(st.t.Context(), st.url, st.s.pin, st.code(), "media", key); err != nil {
		st.t.Fatal(err)
	}
	st.polls(key, `"running":[]`)
	// The facts are asked for once: answer nothing, they are not needed.
	return key, st.wait(func(h Host) bool { return h.Connected })
}

func (st *site) later(by time.Duration) {
	st.s.now = func() time.Time { return time.Now().Add(by) }
}

func (st *site) newest(host int64) Job {
	st.t.Helper()
	jobs, err := st.s.Jobs(st.t.Context(), host)
	if err != nil || len(jobs) == 0 {
		st.t.Fatalf("jobs: %v %v", jobs, err)
	}
	return jobs[0]
}

// A change whose hand-over was lost, or whose agent was restarted, used to
// block its server for 70 minutes.
func TestAChangeThatItsAgentDoesNotKnowEndsInAMinute(t *testing.T) {
	st := newSite(t)
	key, host := st.enrolled()
	if _, err := st.s.FetchLists(t.Context(), host.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	var token string
	for range 5 {
		if token = st.polls(key, `"running":[]`); len(token) > 20 {
			break
		}
	}
	if len(token) < 20 {
		t.Fatalf("the change was not handed over: %q", token)
	}
	// While the agent names it, it runs, however long that takes.
	st.polls(key, `"running":["`+token+`"]`)
	st.later(10 * time.Minute)
	st.polls(key, `"running":["`+token+`"]`)
	if job := st.newest(host.ID); job.State != "running" {
		t.Fatalf("a change that the agent is working on: %+v", job)
	}
	// The agent no longer names it. Not ended at once: the answer may be
	// on its way.
	st.polls(key, `"running":[]`)
	st.later(10*time.Minute + 30*time.Second)
	st.polls(key, `"running":[]`)
	if job := st.newest(host.ID); job.State != "running" {
		t.Fatalf("after half a minute: %+v", job)
	}
	st.later(11*time.Minute + 5*time.Second)
	st.polls(key, `"running":[]`)
	job := st.newest(host.ID)
	if job.State != "unknown" || !strings.Contains(job.Detail, "no longer working on this") {
		t.Fatalf("after a minute: %+v", job)
	}
	// The server is free for the next change.
	if _, err := st.s.FetchLists(t.Context(), host.ID, "ada"); err != nil {
		t.Errorf("the next change: %v", err)
	}
}

func TestAnAgentThatDoesNotSayWhatItRunsIsNotJudged(t *testing.T) {
	st := newSite(t)
	key, host := st.enrolled()
	if _, err := st.s.FetchLists(t.Context(), host.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if st.polls(key, `"note":""`) != "" {
			break
		}
	}
	st.later(5 * time.Minute)
	st.polls(key, `"note":""`)
	st.later(10 * time.Minute)
	st.polls(key, `"note":""`)
	if job := st.newest(host.ID); job.State != "running" {
		t.Errorf("an agent from before: %+v", job)
	}
}

// The old agent's answer to "update agent" can get lost when it makes way
// for the new one. The new version calling is the answer.
func TestAnAgentThatCallsWithANewVersionHasUpdated(t *testing.T) {
	st := newSite(t)
	key, host := st.enrolled()
	if _, err := st.s.UpdateAgent(t.Context(), host.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if st.polls(key, `"running":[]`) != "" {
			break
		}
	}
	code, body := st.callBody(key, "poll?wait=0", `{"version":"3.2.0","limits":{"system":"manage"},"running":[]}`)
	if code != 204 {
		t.Fatalf("poll: %d %s", code, body)
	}
	if job := st.newest(host.ID); job.State != "ok" || !strings.Contains(job.Output, "now runs version 3.2.0") {
		t.Errorf("got %+v", job)
	}
}

func TestTwoMachinesWithOneKey(t *testing.T) {
	st := newSite(t)
	key, host := st.enrolled()
	// One agent that is restarted moves on to a new mark and never back.
	for _, mark := range []string{"a", "a", "b", "b", "c"} {
		st.polls(key, `"running":[],"machine":"`+mark+`"`)
	}
	if h := st.wait(func(Host) bool { return true }); h.TwoMachines {
		t.Fatal("restarts look like two machines")
	}
	if _, err := st.s.FetchLists(t.Context(), host.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	// A mark that comes back after another called: two are running.
	st.polls(key, `"running":[],"machine":"b"`)
	if h := st.wait(func(Host) bool { return true }); !h.TwoMachines {
		t.Fatal("two machines were not noticed")
	}
	// Neither gets the change that was waiting, and no new one is taken.
	for _, mark := range []string{"c", "b", "c"} {
		if got := st.polls(key, `"running":[],"machine":"`+mark+`"`); got != "" {
			t.Fatalf("machine %s was handed a change", mark)
		}
	}
	st.s.Sweep(t.Context())
	st.later(3 * time.Minute)
	st.s.Sweep(t.Context())
	if job := st.newest(host.ID); job.State != "failed" {
		t.Errorf("the waiting change: %+v", job)
	}
	st.polls(key, `"running":[],"machine":"b"`)
	_, err := st.s.FetchLists(t.Context(), host.ID, "ada")
	if !errors.Is(err, ErrTwoMachines) || !ForPerson(err) {
		t.Errorf("a new change: %v", err)
	}
	// Once the copy has its own identity, only one calls, and it clears.
	st.later(3*time.Minute + clashLife + time.Second)
	st.polls(key, `"running":[],"machine":"b"`)
	if h := st.wait(func(Host) bool { return true }); h.TwoMachines {
		t.Error("it never cleared")
	}
	if _, err := st.s.FetchLists(t.Context(), host.ID, "ada"); err != nil {
		t.Errorf("afterwards: %v", err)
	}
}

func TestMarksAreKeptShortAndClean(t *testing.T) {
	saved := ""
	for i := range 20 {
		saved, _ = noteMark(saved, strings.Repeat("x", 100)+string(rune('a'+i)), time.Unix(int64(i), 0))
	}
	var list []mark
	if err := json.Unmarshal([]byte(saved), &list); err != nil || len(list) > maxMarks {
		t.Errorf("list: %s %v", saved, err)
	}
	if _, clash := noteMark("not json", "a", time.Unix(1, 0)); clash {
		t.Error("a damaged list is a clash")
	}
	if got, clash := noteMark(saved, "", time.Unix(1, 0)); clash || got != saved {
		t.Error("an agent without a mark changed the list")
	}
}

// A typing mistake in the policy file used to look like "everything is
// off", with no reason.
func TestABrokenPolicyFileIsShown(t *testing.T) {
	st := newSite(t)
	key := newKey(t)
	if err := link.Enrol(t.Context(), st.url, st.s.pin, st.code(), "media", key); err != nil {
		t.Fatal(err)
	}
	ex := fakeHost(t, managed)
	if err := os.WriteFile(ex.PolicyPath, []byte(`{"system": "manage" "docker": "manage"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st.run(key, ex)
	host := st.wait(func(h Host) bool { return h.Connected && h.PolicyProblem != "" })
	if !strings.Contains(host.PolicyProblem, "policy.json") || host.Limits.System != "off" {
		t.Errorf("got %+v, limits %+v", host.PolicyProblem, host.Limits)
	}
	// Mended, it clears by itself.
	if err := os.WriteFile(ex.PolicyPath, []byte(`{"system": "manage", "docker": "manage"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st.wait(func(h Host) bool { return h.PolicyProblem == "" && h.Limits.System == "manage" })
}

func TestFinishAnInterruptedInstall(t *testing.T) {
	st := newSite(t)
	host, ran := managedHost(t, st, managed, nil)
	if _, err := st.s.FinishInstall(t.Context(), host.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	job := st.finished(host.ID)
	if job.State != "ok" || job.Action != FinishInstall || !strings.Contains(job.Output, "The interrupted install is finished.") {
		t.Errorf("got %+v", job)
	}
	changes := ran.changes()
	if len(changes) != 2 || !strings.HasPrefix(changes[0], "dpkg --configure -a") || !strings.HasPrefix(changes[1], "apt-get install --fix-broken") {
		t.Errorf("it ran %q", changes)
	}
	readOnly := newSite(t)
	other, _ := managedHost(t, readOnly, nil, nil)
	if _, err := readOnly.s.FinishInstall(t.Context(), other.ID, "ada"); !errors.As(err, new(NotAllowed)) {
		t.Errorf("read-only: %v", err)
	}
}

// The real agent names a long change in every call, so it is never taken
// for lost, and a restarted agent stops naming it.
func TestARealAgentNamesItsLongChange(t *testing.T) {
	st := newSite(t)
	// The agent calls while the test moves the clock, so the clock is
	// set up before the agent starts and moved without touching it again.
	var shift atomic.Int64
	st.s.now = func() time.Time { return time.Now().Add(time.Duration(shift.Load())) }
	hold := make(chan struct{})
	host, _ := managedHost(t, st, managed, hold)
	if _, err := st.s.InstallUpdates(t.Context(), host.ID, "ada", []ops.Package{{Name: "nginx", Version: "1.22.1-10"}}); err != nil {
		t.Fatal(err)
	}
	for st.newest(host.ID).State != "running" {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // several calls
	shift.Store(int64(30 * time.Minute))
	time.Sleep(100 * time.Millisecond)
	if job := st.newest(host.ID); job.State != "running" {
		t.Fatalf("a long change was ended: %+v", job)
	}
	close(hold)
	if job := st.finished(host.ID); job.State != "ok" {
		t.Errorf("got %+v", job)
	}
}
