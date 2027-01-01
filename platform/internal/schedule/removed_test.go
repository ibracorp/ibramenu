package schedule

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

// forget removes a server from the list of Linux servers, as a person does
// on the Linux servers page, and tells the schedules.
func (st *site) forget(id int64) {
	st.t.Helper()
	at := slices.IndexFunc(st.hosts.list, func(host hosts.Host) bool { return host.ID == id })
	name := st.hosts.list[at].Name
	st.hosts.list = slices.Delete(slices.Clone(st.hosts.list), at, at+1)
	if err := st.s.ServerRemoved(st.t.Context(), id, name, "admin"); err != nil {
		st.t.Fatal(err)
	}
}

func (st *site) byName(name string) Schedule {
	st.t.Helper()
	list, err := st.s.List(st.t.Context())
	if err != nil {
		st.t.Fatal(err)
	}
	for _, sch := range list {
		if sch.Name == name {
			return sch
		}
	}
	st.t.Fatalf("no schedule named %s", name)
	return Schedule{}
}

func TestRemovingAServerTakesItOutOfItsSchedules(t *testing.T) {
	st := patchSite(t)
	both := weekly()
	both.Name, both.AllServers, both.Servers = "Both", false, []int64{2, 1}
	st.on(both)
	only := weekly()
	only.Name, only.AllServers, only.Servers = "Only beta", false, []int64{2}
	st.on(only)
	flow := chain()
	flow.Name, flow.AllServers, flow.Servers = "Beta's workflow", false, []int64{2}
	st.save(flow) // off: a person runs it by hand
	every := weekly()
	every.Name = "Every server"
	st.on(every)
	check := daily()
	check.Name, check.AllServers, check.Servers = "Check beta", false, []int64{2}
	st.save(check)
	nodes := daily()
	nodes.Name, nodes.Checks, nodes.AllServers = "Proxmox only", []string{Proxmox}, false
	st.save(nodes)

	st.forget(2)

	for name, want := range map[string]struct {
		servers   []int64
		on, empty bool
	}{
		"Both":            {[]int64{1}, true, false},
		"Only beta":       {[]int64{}, false, true},
		"Beta's workflow": {[]int64{}, false, true},
		"Every server":    {[]int64{}, true, false},
		"Check beta":      {[]int64{}, false, true},
		"Proxmox only":    {[]int64{}, true, false},
	} {
		sch := st.byName(name)
		if !slices.Equal(sch.Servers, want.servers) || sch.Enabled != want.on || sch.NoServers != want.empty || (sch.NextDue > 0) != want.on {
			t.Errorf("%s: servers %v, on %v, no servers %v, next %d; want %+v", name, sch.Servers, sch.Enabled, sch.NoServers, sch.NextDue, want)
		}
	}
	audit := st.audit()
	for _, want := range []string{
		"admin | change schedule | Both | ok: beta was removed from IBRAMENU, so it was taken out of this schedule",
		"admin | change schedule | Only beta | ok: beta was removed from IBRAMENU, so it was taken out of this schedule",
		"admin | turn off schedule | Only beta | ok: none of the servers chosen for it are left in IBRAMENU",
		"admin | turn off schedule | Check beta | ok: none of the servers chosen for it are left in IBRAMENU",
	} {
		if !strings.Contains(audit, want) {
			t.Errorf("the audit log lacks %q:\n%s", want, audit)
		}
	}
	if strings.Contains(audit, "turn off schedule | Beta's workflow") || strings.Contains(audit, "Every server | ok: beta") {
		t.Errorf("the audit log says too much:\n%s", audit)
	}

	// It can't be turned on again until it has servers.
	if _, err := st.s.SetEnabled(t.Context(), st.byName("Only beta").ID, "admin", true); !errors.Is(err, ErrNoServers) {
		t.Errorf("turning on a patch window without servers: %v", err)
	}
	// Nothing runs for it, and a server that is added later is not in it.
	st.hosts.list = append(st.hosts.list, hosts.Host{ID: 4, Name: "delta", Connected: true, Limits: allLimits("manage"), Facts: st.hosts.list[0].Facts})
	st.clock.set(monday.Add(8 * 24 * time.Hour))
	st.tick()
	for _, run := range st.runs() {
		if run.ScheduleName == "Only beta" || run.ScheduleName == "Check beta" {
			t.Errorf("a schedule without servers ran: %+v", run)
		}
	}
	// Removing a server that no schedule names changes nothing.
	before := st.audit()
	if err := st.s.ServerRemoved(t.Context(), 99, "nobody", "admin"); err != nil || st.audit() != before {
		t.Errorf("a server that no schedule names: %v", err)
	}
}

// A schedule whose chosen servers are gone used to end as "ok", which sends
// no alert, so nobody learnt that it had stopped doing anything.
func TestARunWhoseChosenServersAreGoneAsksForAttention(t *testing.T) {
	const none = "Removed servers: attention: None of the servers chosen for this schedule are left in IBRAMENU, so it did nothing. Edit the schedule and choose its servers."
	const all = "Removed servers: attention: All of the servers chosen for this schedule were removed from IBRAMENU, so it did nothing. Edit the schedule and choose its servers."
	const one = "Removed servers: attention: 1 server chosen for this schedule was removed from IBRAMENU. Edit the schedule to choose its servers again."

	t.Run("a check run by hand after its last server was removed", func(t *testing.T) {
		st := newSite(t)
		sch := daily()
		sch.Checks, sch.AllServers, sch.Servers = []string{Health}, false, []int64{2}
		saved := st.save(sch)
		st.forget(2)
		if _, err := st.s.RunNow(t.Context(), saved.ID, "admin"); err != nil {
			t.Fatal(err)
		}
		st.s.working.Wait()
		run := st.runs()[0]
		if run.State != "attention" || run.Detail != "1 thing needs attention." || st.report(run.ID) != none {
			t.Errorf("run: %+v\n%s", run, st.report(run.ID))
		}
	})

	// The schedules below still name the server: it went without the
	// schedules being told, as in a backup of IBRAMENU from before this
	// version that is restored.
	gone := func(st *site, id int64) {
		st.hosts.list = slices.DeleteFunc(slices.Clone(st.hosts.list), func(host hosts.Host) bool { return host.ID == id })
	}
	t.Run("a check", func(t *testing.T) {
		st := newSite(t)
		sch := daily()
		sch.Checks, sch.AllServers, sch.Servers = []string{Health}, false, []int64{1, 2}
		st.save(sch)
		gone(st, 2)
		st.clock.set(monday.Add(time.Hour))
		st.tick()
		run := st.runs()[0]
		if run.State != "attention" || !strings.Contains(st.report(run.ID), one) {
			t.Errorf("run: %+v\n%s", run, st.report(run.ID))
		}
		gone(st, 1)
		st.clock.set(monday.Add(25 * time.Hour))
		st.tick()
		run = st.runs()[0]
		if run.State != "attention" || st.report(run.ID) != all {
			t.Errorf("run: %+v\n%s", run, st.report(run.ID))
		}
	})
	t.Run("a patch window", func(t *testing.T) {
		st := patchSite(t)
		sch := weekly()
		sch.AllServers, sch.Servers = false, []int64{2}
		st.on(sch)
		gone(st, 2)
		st.clock.set(monday.Add(time.Hour))
		st.tick()
		run := st.runs()[0]
		if run.State != "attention" || st.report(run.ID) != all || st.patcher.done() != "" {
			t.Errorf("run: %+v\n%s\n%s", run, st.report(run.ID), st.patcher.done())
		}
	})
	t.Run("a workflow", func(t *testing.T) {
		st := flowSite(t)
		sch := chain()
		sch.AllServers, sch.Servers = false, []int64{2}
		st.on(sch)
		gone(st, 2)
		st.clock.set(monday.Add(time.Hour))
		st.tick()
		run := st.runs()[0]
		if run.State != "attention" || st.report(run.ID) != all || st.patcher.done() != "" || st.pve.done() != "" {
			t.Errorf("run: %+v\n%s\n%s\n%s", run, st.report(run.ID), st.patcher.done(), st.pve.done())
		}
		if strings.Contains(run.Detail, "connected") {
			t.Errorf("detail: %s", run.Detail)
		}
	})
}
