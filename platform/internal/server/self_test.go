package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestTheServerThatIBRAMENURunsOnIsRecognised(t *testing.T) {
	now := time.Unix(1798500000, 0)
	booted := now.Add(-4 * 24 * time.Hour)
	host := func(kernel string, bootedAt time.Time, macs ...string) hosts.Host {
		// The agent's report is a minute old.
		at := now.Add(-time.Minute)
		return hosts.Host{FactsAt: at.Unix(), Facts: &ops.SystemFacts{Kernel: kernel, UptimeSeconds: int64(at.Sub(bootedAt).Seconds()), MACs: macs}}
	}
	installed := machine{macs: []string{"bc:24:11:00:00:01"}, kernel: "6.12.0", bootedAt: booted}
	inDocker := machine{macs: []string{"02:42:ac:11:00:02"}, container: true, kernel: "6.12.0", bootedAt: booted}

	for _, test := range []struct {
		name string
		m    machine
		host hosts.Host
		want bool
	}{
		{"installed on the server", installed, host("6.12.0", booted, "aa:aa:aa:aa:aa:aa", "bc:24:11:00:00:01"), true},
		{"another server with the same kernel, started at the same time", installed, host("6.12.0", booted, "bc:24:11:00:00:02"), false},
		{"in Docker on the server", inDocker, host("6.12.0", booted.Add(time.Second), "bc:24:11:00:00:01"), true},
		{"in Docker, a container beside it that started later", inDocker, host("6.12.0", booted.Add(time.Hour), "bc:24:11:00:00:03"), false},
		{"in Docker, a server with another kernel", inDocker, host("6.8.0", booted, "bc:24:11:00:00:04"), false},
		{"a server that never reported", inDocker, hosts.Host{}, false},
		{"nothing known about this machine", machine{container: true}, host("", booted), false},
	} {
		if got := test.m.runsOn(test.host); got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}

	// Reading this machine never fails, whatever it runs on.
	if m := thisMachine(now); m.kernel == "" && !m.bootedAt.IsZero() {
		t.Errorf("got a start time without a kernel: %+v", m)
	}
}

// IBRAMENU can run in a guest of a Proxmox server that it manages. That
// guest is marked, and what would stop IBRAMENU in the middle is refused by
// the server, not only left out of the page.
func TestTheGuestThatIBRAMENURunsIn(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn)
	s.send("PUT", "/api/v1/proxmox/1/action-token", `{"tokenId":"`+proxmoxtest.ActionTokenID+`","secret":"`+proxmoxtest.ActionSecret+`"}`, signedIn)
	password := `,"password":"correct horse battery"}`
	// own lists the guests that the Proxmox page marks.
	own := func() string {
		t.Helper()
		w := s.send("GET", "/api/v1/proxmox/1/inventory", "", signedIn)
		var got struct {
			Guests []struct {
				ID   int  `json:"id"`
				Self bool `json:"self"`
			} `json:"guests"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
		var marked []string
		for _, guest := range got.Guests {
			if guest.Self {
				marked = append(marked, strconv.Itoa(guest.ID))
			}
		}
		return strings.Join(marked, ",")
	}
	rollback := func(guest int, name string) *httptest.ResponseRecorder {
		return s.send("POST", "/api/v1/proxmox/1/guests/"+strconv.Itoa(guest)+"/actions",
			`{"action":"rollback","snapshot":"clean-install","confirm":"`+name+`"`+password, signedIn)
	}
	backup := func(guest int, mode string) *httptest.ResponseRecorder {
		return s.send("POST", "/api/v1/proxmox/1/guests/"+strconv.Itoa(guest)+"/actions",
			`{"action":"backup","storage":"backups","mode":"`+mode+`"}`, signedIn)
	}
	done := func() { // the jobs so far have ended
		t.Helper()
		fake.Finish("OK")
		if _, err := s.db.Exec("UPDATE jobs SET state = 'ok' WHERE state IN ('starting', 'running')"); err != nil {
			t.Fatal(err)
		}
	}
	fresh := func() { // forget the guests' addresses, as after a few minutes
		s.server.proxmox.ForgetGuestNets(1)
	}

	// A machine whose addresses match no guest: IBRAMENU can't tell, so no
	// guest is marked and nothing is refused.
	s.server.self = func() machine { return machine{macs: []string{"02:00:00:00:00:01"}} }
	if got := own(); got != "" {
		t.Errorf("guests %s are marked on another machine", got)
	}
	if w := backup(201, "stop"); w.Code != 202 {
		t.Errorf("a stop-mode backup of another guest: %d %s", w.Code, w.Body)
	}
	done()

	// IBRAMENU in the container 201, as the one-command install leaves it.
	s.server.self = func() machine { return machine{macs: []string{"bc:24:11:aa:bb:01"}} }
	fresh()
	if got := own(); got != "201" {
		t.Errorf("marked %q, want 201", got)
	}
	before := len(fake.Tasks())
	s.expect(backup(201, "stop"), 409, `{"error":"`+proxmox.ErrOwnStopBackup.Error()+`"}`)
	fake.Snapshots[201] = []proxmoxtest.Snapshot{{Name: "clean-install"}}
	s.expect(rollback(201, "pihole"), 409, `{"error":"`+proxmox.ErrOwnRollback.Error()+`"}`)
	if tasks := fake.Tasks(); len(tasks) != before {
		t.Errorf("Proxmox was asked anyway: %+v", tasks[before:])
	}
	// The refusal is in the audit log.
	var refused int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE result IN (?, ?)",
		"refused: "+proxmox.ErrOwnStopBackup.Error(), "refused: "+proxmox.ErrOwnRollback.Error()).Scan(&refused); err != nil || refused != 2 {
		t.Errorf("the audit log has %d refusals, want 2 (%v)", refused, err)
	}
	// A backup while it keeps running is fine, and so is every other guest.
	if w := backup(201, "snapshot"); w.Code != 202 {
		t.Errorf("a snapshot-mode backup of its own guest: %d %s", w.Code, w.Body)
	}
	done()
	if w := rollback(100, "docker"); w.Code != 202 {
		t.Errorf("a rollback of another guest: %d %s", w.Code, w.Body)
	}
	done()

	// IBRAMENU in a container with a network of its own, on the Linux server
	// that is the VM 100: it shares the server's kernel and its start.
	now := time.Now()
	s.addHost("docker", "pin-1", `{"hostname":"docker","virtualization":"kvm","macs":["bc:24:11:2e:c5:4b"],"kernel":"6.12.1","uptimeSeconds":100}`)
	if _, err := s.db.Exec("UPDATE linux_hosts SET facts_at = ?", now.Unix()); err != nil {
		t.Fatal(err)
	}
	s.server.self = func() machine {
		return machine{macs: []string{"02:42:ac:11:00:02"}, container: true, kernel: "6.12.1", bootedAt: now.Add(-100 * time.Second)}
	}
	fresh()
	if got := own(); got != "100" {
		t.Errorf("marked %q, want 100", got)
	}
	done()
	s.expect(rollback(100, "docker"), 409, `{"error":"`+proxmox.ErrOwnRollback.Error()+`"}`)
	s.expect(backup(100, "stop"), 409, `{"error":"`+proxmox.ErrOwnStopBackup.Error()+`"}`)
	if w := backup(201, "stop"); w.Code != 202 {
		t.Errorf("a stop-mode backup of the guest beside it: %d %s", w.Code, w.Body)
	}
}
