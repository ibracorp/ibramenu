package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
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
