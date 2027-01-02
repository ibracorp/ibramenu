package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/guestlink"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// addHost saves a Linux server the way an agent's first call leaves it.
func (s testSite) addHost(name, pin, facts string) {
	s.t.Helper()
	if _, err := s.db.ExecContext(s.t.Context(), `INSERT INTO linux_hosts (name, key_pin, enrolled_at, enrolled_by, facts, facts_at)
		VALUES (?, ?, 1798500000, 'admin', ?, 1798500000)`, name, pin, facts); err != nil {
		s.t.Fatal(err)
	}
}

func TestALinuxServerIsLinkedToItsProxmoxGuest(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }

	s.addHost("docker", "pin-1", `{"hostname":"docker","virtualization":"kvm","macs":["bc:24:11:2e:c5:4b"]}`)
	s.addHost("pihole", "pin-2", `{"hostname":"pihole","virtualization":"lxc","macs":["aa:aa:aa:aa:aa:aa","bc:24:11:aa:bb:01"]}`)
	s.addHost("laptop", "pin-3", `{"hostname":"laptop","macs":["bc:24:11:00:00:01"]}`)
	s.addHost("old", "pin-4", `{"hostname":"old","virtualization":"kvm"}`)

	guestOf := func() map[string]string {
		t.Helper()
		w := s.send("GET", "/api/v1/hosts", "", signedIn)
		var got struct {
			Hosts []struct {
				Name  string          `json:"name"`
				Guest json.RawMessage `json:"guest"`
			} `json:"hosts"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
		guests := map[string]string{}
		for _, h := range got.Hosts {
			guests[h.Name] = string(h.Guest)
		}
		return guests
	}

	// Without a Proxmox server, nothing is linked and nothing fails.
	for name, guest := range guestOf() {
		if guest != "" {
			t.Errorf("%s is linked to %s without a Proxmox server", name, guest)
		}
	}

	request := `{"address":"` + fake.Address() + `","tokenId":"` + proxmoxtest.TokenID + `","secret":"` + proxmoxtest.Secret + `","fingerprint":"` + fake.Fingerprint() + `"}`
	if w := s.send("POST", "/api/v1/proxmox", request, signedIn); w.Code != 200 || !strings.Contains(w.Body.String(), `"connected"`) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	s.server.guests.at = s.server.guests.at.AddDate(0, 0, -1) // forget the empty answer

	got := guestOf()
	if want := `{"connectionId":1,"node":"pve1","id":100,"kind":"vm","name":"docker","status":"running"}`; got["docker"] != want {
		t.Errorf("docker: got %s, want %s", got["docker"], want)
	}
	if want := `{"connectionId":1,"node":"pve1","id":201,"kind":"container","name":"pihole","status":"running"}`; got["pihole"] != want {
		t.Errorf("pihole: got %s, want %s", got["pihole"], want)
	}
	if got["laptop"] != "" || got["old"] != "" {
		t.Errorf("laptop is %q and old is %q, want neither linked", got["laptop"], got["old"])
	}

	// The Proxmox page names the Linux server on its guest.
	inventory := s.send("GET", "/api/v1/proxmox/1/inventory", "", signedIn).Body.String()
	for _, want := range []string{`"hostId":1,"hostName":"docker"`, `"hostId":2,"hostName":"pihole"`} {
		if !strings.Contains(inventory, want) {
			t.Errorf("the inventory lacks %s", want)
		}
	}
	if strings.Count(inventory, `"hostId"`) != 2 {
		t.Errorf("the inventory links %d guests, want 2", strings.Count(inventory, `"hostId"`))
	}

	// With an action token, the list of Linux servers says that the guest
	// can be started, shut down and rebooted from there, and it shows the
	// guest's new state as soon as an action has finished.
	token := `{"tokenId":"` + proxmoxtest.ActionTokenID + `","secret":"` + proxmoxtest.ActionSecret + `"}`
	if w := s.send("PUT", "/api/v1/proxmox/1/action-token", token, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if want := `{"connectionId":1,"node":"pve1","id":100,"kind":"vm","name":"docker","status":"running","canAct":true}`; guestOf()["docker"] != want {
		t.Errorf("docker with an action token: got %s, want %s", guestOf()["docker"], want)
	}
	if w := s.send("POST", "/api/v1/proxmox/1/guests/100/actions", `{"action":"shutdown"}`, signedIn); w.Code != 202 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	fake.Finish("OK")
	if want := `"status":"stopped","canAct":true}`; !strings.HasSuffix(guestOf()["docker"], want) {
		t.Errorf("docker after a shutdown: got %s, want it to end with %s", guestOf()["docker"], want)
	}

	// For a guest that was just made: its server is found at once.
	srv := s.server
	if host, ok := srv.linkedHost(t.Context(), 1, 100); !ok || host.Name != "docker" {
		t.Errorf("guest 100: got %q, %v", host.Name, ok)
	}
	if _, ok := srv.linkedHost(t.Context(), 1, 101); ok {
		t.Error("guest 101 has no Linux server, but one was found")
	}
	fake.Configs[101] = map[string]any{"net0": "virtio=BC:24:11:00:00:01,bridge=vmbr0"}
	if host, ok := srv.linkedHost(t.Context(), 1, 101); !ok || host.Name != "laptop" {
		t.Errorf("guest 101 after its network changed: got %q, %v", host.Name, ok)
	}

	// A Proxmox server that is off never keeps the Linux servers from showing.
	fake.Close()
	srv.guests.at = srv.guests.at.AddDate(0, 0, -1)
	srv.proxmox.ForgetGuestNets(1)
	if got := guestOf(); len(got) != 4 || got["docker"] != "" {
		t.Errorf("with Proxmox off: got %v", got)
	}
}

// The bug this guards against: a patch window named server 2, server 2 was
// removed, and the next server that was added got number 2 and was patched
// by a window that nobody chose it for.
func TestARemovedServerLeavesItsSchedulesAndItsNumberIsNotUsedAgain(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.addHost("web", "pin-1", `{"hostname":"web"}`)
	s.addHost("dns", "pin-2", `{"hostname":"dns"}`)

	patch := `{"name":"DNS patch","kind":"patch","days":[0],"time":"03:00","zone":"UTC","checks":[],"allServers":false,"servers":[2],"windowMinutes":120,"securityOnly":true}`
	if w := s.send("POST", "/api/v1/schedules", patch, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	both := strings.NewReplacer("DNS patch", "Both", "[2]", "[2,1]").Replace(patch)
	if w := s.send("POST", "/api/v1/schedules", both, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	on := `{"enabled":true,"password":"correct horse battery"}`
	for _, id := range []string{"1", "2"} {
		if w := s.send("POST", "/api/v1/schedules/"+id+"/enabled", on, signedIn); w.Code != 200 {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}

	s.expect(s.send("DELETE", "/api/v1/hosts/2", "", signedIn), 200, `{}`)

	var list struct {
		Schedules []struct {
			Name      string
			Enabled   bool
			Servers   []int64
			NoServers bool
			NextDue   int64
		}
	}
	read := func() {
		t.Helper()
		w := s.send("GET", "/api/v1/schedules", "", signedIn)
		list.Schedules = nil
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list.Schedules) != 2 {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}
	read()
	if sch := list.Schedules[0]; sch.Name != "Both" || !sch.Enabled || len(sch.Servers) != 1 || sch.Servers[0] != 1 || sch.NoServers || sch.NextDue == 0 {
		t.Errorf("the window with a server left: %+v", sch)
	}
	if sch := list.Schedules[1]; sch.Name != "DNS patch" || sch.Enabled || len(sch.Servers) != 0 || !sch.NoServers || sch.NextDue != 0 {
		t.Errorf("the window with no server left: %+v", sch)
	}
	var lines string
	if err := s.db.QueryRow("SELECT group_concat(action || ' ' || target || ' ' || result, '; ') FROM (SELECT * FROM audit_log ORDER BY id DESC LIMIT 4)").Scan(&lines); err != nil ||
		!strings.Contains(lines, "turn off schedule DNS patch ok: none of the servers chosen for it are left in IBRAMENU") ||
		!strings.Contains(lines, "change schedule Both ok: dns was removed from IBRAMENU, so it was taken out of this schedule") ||
		!strings.Contains(lines, "remove Linux server dns ok") {
		t.Errorf("audit log: %q %v", lines, err)
	}
	s.expect(s.send("POST", "/api/v1/schedules/1/enabled", on, signedIn), 422,
		`{"error":"None of the servers chosen for this schedule are left in IBRAMENU. Edit it and choose its servers first."}`)

	// The next server gets a new number, so no schedule and no history means it.
	s.addHost("dns-new", "pin-3", `{"hostname":"dns-new"}`)
	var id int64
	if err := s.db.QueryRow("SELECT id FROM linux_hosts WHERE name = 'dns-new'").Scan(&id); err != nil || id != 3 {
		t.Errorf("the new server got number %d (error %v), want 3", id, err)
	}
	read()
	if sch := list.Schedules[1]; sch.Enabled || len(sch.Servers) != 0 {
		t.Errorf("after a new server was added: %+v", sch)
	}
}

// A package manager that loses power halfway leaves a server that can
// neither be patched nor repaired from IBRAMENU. So a guest is not shut
// down, restarted, stopped or backed up in stop mode through Proxmox while
// IBRAMENU installs updates on the Linux server that it is.
func TestAGuestIsNotTurnedOffWhileItsUpdatesAreInstalled(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn)
	s.send("PUT", "/api/v1/proxmox/1/action-token", `{"tokenId":"`+proxmoxtest.ActionTokenID+`","secret":"`+proxmoxtest.ActionSecret+`"}`, signedIn)
	// The Linux server "docker" is the VM 100.
	s.addHost("docker", "pin-1", `{"hostname":"docker","virtualization":"kvm","macs":["bc:24:11:2e:c5:4b"]}`)
	act := func(guest int, body string) *httptest.ResponseRecorder {
		return s.send("POST", "/api/v1/proxmox/1/guests/"+strconv.Itoa(guest)+"/actions", body, signedIn)
	}
	done := func() { // the jobs in Proxmox so far have ended
		t.Helper()
		fake.Finish("OK")
		if _, err := s.db.Exec("UPDATE jobs SET state = 'ok' WHERE state IN ('starting', 'running')"); err != nil {
			t.Fatal(err)
		}
	}
	install := func(state string) {
		t.Helper()
		if _, err := s.db.Exec("DELETE FROM linux_jobs"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO linux_jobs (host_id, host_name, user, action, subject, request, token, state, started_at)
			VALUES (1, 'docker', 'admin', 'install-updates', '12 packages', '', 'token', ?, ?)`, state, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	refusal := `{"error":"` + proxmox.InstallRunning{Server: "docker"}.Error() + `"}`

	for _, state := range []string{"queued", "running"} {
		install(state)
		before := len(fake.Tasks())
		for _, body := range []string{`{"action":"shutdown"}`, `{"action":"reboot"}`, `{"action":"stop"}`, `{"action":"backup","storage":"backups","mode":"stop"}`} {
			s.expect(act(100, body), 409, refusal)
		}
		if tasks := fake.Tasks(); len(tasks) != before {
			t.Errorf("an install that is %s: Proxmox was asked anyway: %+v", state, tasks[before:])
		}
	}
	var refused int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE result = ?", "refused: "+proxmox.InstallRunning{Server: "docker"}.Error()).Scan(&refused); err != nil || refused != 8 {
		t.Errorf("the audit log has %d refusals, want 8 (%v)", refused, err)
	}
	// What leaves the guest running is fine, and so is every other guest.
	if w := act(100, `{"action":"backup","storage":"backups","mode":"snapshot"}`); w.Code != 202 {
		t.Errorf("a snapshot-mode backup during an install: %d %s", w.Code, w.Body)
	}
	done()
	if w := act(201, `{"action":"shutdown"}`); w.Code != 202 {
		t.Errorf("shutting down another guest: %d %s", w.Code, w.Body)
	}
	done()
	// Another kind of change on the server holds nothing up, and neither
	// does an install that has ended.
	if _, err := s.db.Exec("UPDATE linux_jobs SET action = 'refresh-lists'"); err != nil {
		t.Fatal(err)
	}
	if w := act(100, `{"action":"backup","storage":"backups","mode":"stop"}`); w.Code != 202 {
		t.Errorf("a stop-mode backup while the package lists are fetched: %d %s", w.Code, w.Body)
	}
	done()
	install("ok")
	if w := act(100, `{"action":"shutdown"}`); w.Code != 202 {
		t.Errorf("a shutdown after the install: %d %s", w.Code, w.Body)
	}
}

// What the last start ended is on Home.
func TestHomeSaysWhatTheLastStartEnded(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	if w := s.send("GET", "/api/v1/overview", "", signedIn); w.Code != 200 || strings.Contains(w.Body.String(), "interrupted") {
		t.Fatalf("before: %d %s", w.Code, w.Body)
	}
	now := time.Now()
	if _, err := s.db.Exec(`INSERT INTO schedule_runs (schedule_id, schedule_name, kind, started_by, due_at, started_at, state)
		VALUES (1, 'Safe update night', 'workflow', 'schedule', 1, 1, 'running')`); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkAlive(t.Context(), s.db, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AtStart(t.Context(), s.db, now, false, ""); err != nil {
		t.Fatal(err)
	}
	w := s.send("GET", "/api/v1/overview", "", signedIn)
	want := fmt.Sprintf(`"interrupted":{"at":%d,"from":%d,"ended":["the workflow Safe update night"]}`, now.Unix(), now.Add(-2*time.Hour).Unix())
	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, want) {
		t.Errorf("got %d %s\nwant it to hold %s", w.Code, got, want)
	}
}

// What ran by itself in the last day is on Home.
func TestHomeSaysWhatRanOvernight(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	// Nothing ran: nothing is said.
	if w := s.send("GET", "/api/v1/overview", "", signedIn); w.Code != 200 || strings.Contains(w.Body.String(), "automation") {
		t.Fatalf("before: %d %s", w.Code, w.Body)
	}
	now := time.Now().Unix()
	for _, run := range []struct {
		name, kind, state, detail string
		started, finished         int64
	}{
		{"Old check", "check", "ok", "Nothing needs attention.", now - 30*3600, now - 30*3600},
		{"Safe update night", "workflow", "running", "Step 1 of 3", now - 7*3600, 0},
		{"Nightly check", "check", "attention", "2 things need attention.", now - 3600, now - 3500},
	} {
		if _, err := s.db.Exec(`INSERT INTO schedule_runs (schedule_id, schedule_name, kind, started_by, due_at, started_at, finished_at, state, detail, attention)
			VALUES (?, ?, ?, 'schedule', ?, ?, ?, ?, ?, 2)`, len(run.name), run.name, run.kind, run.started, run.started, run.finished, run.state, run.detail); err != nil {
			t.Fatal(err)
		}
	}
	w := s.send("GET", "/api/v1/overview", "", signedIn)
	var answer struct {
		Automation struct {
			Runs []struct {
				Name, State, Detail string
				At                  int64
				Slow                bool
			}
			Backup any
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != 200 {
		t.Fatalf("%d %s %v", w.Code, w.Body, err)
	}
	runs := answer.Automation.Runs
	if len(runs) != 2 || runs[0].Name != "Nightly check" || runs[0].State != "attention" || runs[0].At != now-3500 ||
		runs[1].Name != "Safe update night" || !runs[1].Slow || runs[1].At != now-7*3600 || answer.Automation.Backup != nil {
		t.Errorf("automation: %+v", answer.Automation)
	}
}

// The danger this guards against: a server that was taken over reports a
// neighbour's hardware address, and a shutdown or a snapshot meant for it
// lands on the neighbour's guest.
func TestAServerThatClaimsAnotherGuestWaitsForAnAdministrator(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	admin := s.setUp()
	with := func(cookie *http.Cookie) func(*http.Request) { return func(r *http.Request) { r.AddCookie(cookie) } }
	request := `{"address":"` + fake.Address() + `","tokenId":"` + proxmoxtest.TokenID + `","secret":"` + proxmoxtest.Secret + `","fingerprint":"` + fake.Fingerprint() + `"}`
	if w := s.send("POST", "/api/v1/proxmox", request, with(admin)); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	s.addHost("docker", "pin-1", `{"hostname":"docker","virtualization":"kvm","macs":["bc:24:11:2e:c5:4b"]}`)
	s.addHost("pihole", "pin-2", `{"hostname":"pihole","virtualization":"lxc","macs":["bc:24:11:aa:bb:01"]}`)
	if _, err := s.db.Exec("UPDATE linux_hosts SET last_seen = ?", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	type host struct {
		Name  string `json:"name"`
		Guest *struct {
			ID int `json:"id"`
		} `json:"guest"`
		GuestQuestion json.RawMessage `json:"guestQuestion"`
	}
	read := func() map[string]host {
		t.Helper()
		s.server.guests.at = time.Time{}
		s.server.proxmox.ForgetGuestNets(1)
		w := s.send("GET", "/api/v1/hosts", "", with(admin))
		var got struct {
			Hosts []host `json:"hosts"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
		by := map[string]host{}
		for _, h := range got.Hosts {
			by[h.Name] = h
		}
		return by
	}
	if got := read(); got["docker"].Guest == nil || got["docker"].Guest.ID != 100 || got["pihole"].Guest == nil || got["pihole"].Guest.ID != 201 {
		t.Fatalf("the first look: %+v", got)
	}

	// "pihole" now reports the address of guest 100 and not its own.
	if _, err := s.db.Exec(`UPDATE linux_hosts SET facts = '{"hostname":"pihole","virtualization":"lxc","macs":["bc:24:11:2e:c5:4b"]}' WHERE name = 'pihole'`); err != nil {
		t.Fatal(err)
	}
	got := read()
	if got["docker"].Guest == nil || got["docker"].Guest.ID != 100 {
		t.Errorf("docker lost its guest: %+v", got["docker"])
	}
	if got["pihole"].Guest != nil {
		t.Errorf("pihole is linked to guest %d on its own word", got["pihole"].Guest.ID)
	}
	want := `{"was":{"connectionId":1,"node":"","id":201,"kind":"","name":"pihole"},"candidates":[{"connectionId":1,"node":"pve1","id":100,"kind":"vm","name":"docker","server":"docker"}]}`
	if string(got["pihole"].GuestQuestion) != want {
		t.Errorf("the question:\n got %s\nwant %s", got["pihole"].GuestQuestion, want)
	}
	// The Proxmox page still names the right server on guest 100, and Home
	// says that a server waits.
	if inventory := s.send("GET", "/api/v1/proxmox/1/inventory", "", with(admin)).Body.String(); !strings.Contains(inventory, `"hostId":1,"hostName":"docker"`) || strings.Contains(inventory, `"hostName":"pihole"`) {
		t.Errorf("the inventory: %s", inventory)
	}
	if home := s.send("GET", "/api/v1/overview", "", with(admin)).Body.String(); !strings.Contains(home, `"guestQuestions":["pihole"]`) {
		t.Errorf("Home doesn't say that pihole waits: %s", home)
	}

	// Only an administrator may answer.
	operator := s.person(admin, "Olga", auth.Operator)
	yes := `{"connectionId":1,"guest":100,"answer":"yes"}`
	s.expect(s.send("POST", "/api/v1/hosts/2/guest-link", yes, with(operator)), 403, `{"error":"Your account is an operator, so it can't do that. Ask an administrator."}`)
	s.expect(s.send("DELETE", "/api/v1/hosts/2/guest-link", "", with(operator)), 403, `{"error":"Your account is an operator, so it can't do that. Ask an administrator."}`)
	s.expect(s.send("POST", "/api/v1/hosts/2/guest-link", `{"connectionId":1,"guest":100,"answer":"maybe"}`, with(admin)), 422, `{"error":"Answer yes or no."}`)
	s.expect(s.send("POST", "/api/v1/hosts/2/guest-link", `{"connectionId":1,"guest":101,"answer":"yes"}`, with(admin)), 409, `{"error":"`+guestlink.ErrNoMatch.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/hosts/9/guest-link", yes, with(admin)), 404, `{"error":"`+hosts.ErrNotFound.Error()+`"}`)

	// A no is kept: nothing asks any more, and nothing changed.
	s.expect(s.send("POST", "/api/v1/hosts/2/guest-link", `{"connectionId":1,"guest":100,"answer":"no"}`, with(admin)), 200, `{}`)
	if got := read(); got["pihole"].Guest != nil || got["pihole"].GuestQuestion != nil || got["docker"].Guest == nil {
		t.Errorf("after a no: %+v", got)
	}
	// Forgetting starts over, and a yes moves the guest to the server.
	s.expect(s.send("DELETE", "/api/v1/hosts/2/guest-link", "", with(admin)), 200, `{}`)
	if got := read(); got["pihole"].GuestQuestion == nil {
		t.Errorf("after forgetting, nothing is asked: %+v", got["pihole"])
	}
	s.expect(s.send("POST", "/api/v1/hosts/2/guest-link", yes, with(admin)), 200, `{}`)
	if got := read(); got["pihole"].Guest == nil || got["pihole"].Guest.ID != 100 || got["docker"].Guest != nil {
		t.Errorf("after a yes: %+v", got)
	}
	var lines []string
	rows, err := s.db.Query("SELECT user || '|' || action || '|' || target || '|' || result FROM audit_log WHERE action LIKE '%Proxmox guest%' ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		rows.Scan(&line)
		lines = append(lines, line)
	}
	wantLines := []string{
		"IBRAMENU|link a Linux server to its Proxmox guest|docker|ok: it has a network hardware address of docker (100)",
		"IBRAMENU|link a Linux server to its Proxmox guest|pihole|ok: it has a network hardware address of pihole (201)",
		"Ada|link a Linux server to its Proxmox guest|pihole|refused: it is not docker (100)",
		"Ada|forget a Linux server's Proxmox guest|pihole|ok",
		"Ada|link a Linux server to its Proxmox guest|pihole|ok: now docker (100)",
	}
	if !slices.Equal(lines, wantLines) {
		t.Errorf("audit log:\n got %q\nwant %q", lines, wantLines)
	}
}
