package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestCreateRuns(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	if w := s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	token := `{"tokenId":"` + proxmoxtest.CreateTokenID + `","secret":"` + proxmoxtest.CreateSecret + `"`
	guest := `{"connectionId":1,"kind":"container","node":"pve1","id":120,"name":"media","template":"local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst",` +
		`"storage":"local","diskGb":16,"cores":2,"memoryMb":2048,"bridge":"vmbr0","address":"dhcp"}`

	// Nothing here works without signing in, or from another website.
	for _, request := range [][3]string{
		{"PUT", "/api/v1/proxmox/1/create-token", token + "}"},
		{"DELETE", "/api/v1/proxmox/1/create-token", ""},
		{"GET", "/api/v1/proxmox/1/create-options", ""},
		{"GET", "/api/v1/create-runs", ""},
		{"POST", "/api/v1/create-runs", guest},
		{"POST", "/api/v1/create-runs/1/retry", ""},
		{"POST", "/api/v1/create-runs/1/keep", ""},
		{"POST", "/api/v1/create-runs/1/address", `{"address":"192.0.2.50"}`},
		{"POST", "/api/v1/create-runs/1/remove", `{"confirm":"media","password":"correct horse battery"}`},
	} {
		s.expect(s.send(request[0], request[1], request[2]), 401, `{"error":"Sign in first."}`)
		if request[0] == "GET" {
			continue
		}
		w := s.send(request[0], request[1], request[2], signedIn, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
		if w.Code != 403 {
			t.Errorf("%s %s from another website: got %d, want 403", request[0], request[1], w.Code)
		}
	}

	// Creating is off until a create token is added, and reading the choices is not.
	s.expect(s.send("POST", "/api/v1/create-runs", guest, signedIn), 422, `{"error":"`+string(proxmox.ErrCreateOff)+`"}`)
	if w := s.send("GET", "/api/v1/proxmox/1/create-options", "", signedIn); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"nextId":102,"nodes":[{"name":"pve1","cpus":8,"maxMemoryMb":32768,"bridges":["vmbr0","vmbr1"]`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	rights := proxmoxtest.Creator()
	rights["/"] = map[string]int{"Sys.Modify": 1}
	fake.CreateRights = rights
	s.expect(s.send("PUT", "/api/v1/proxmox/1/create-token", token+"}", signedIn), 200, `{"state":"confirm-rights","rights":["Sys.Modify"]}`)
	fake.CreateRights = proxmoxtest.Creator()
	if w := s.send("PUT", "/api/v1/proxmox/1/create-token", token+"}", signedIn); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"state":"saved"`) || !strings.Contains(w.Body.String(), `"createTokenId":"`+proxmoxtest.CreateTokenID+`"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}

	s.expect(s.send("POST", "/api/v1/create-runs", strings.Replace(guest, `"id":120`, `"id":100`, 1), signedIn),
		409, `{"error":"`+string(proxmox.ErrIDTaken)+`"}`)
	s.expect(s.send("POST", "/api/v1/create-runs", strings.Replace(guest, `"media"`, `"my media"`, 1), signedIn),
		422, `{"error":"`+string(proxmox.ErrGuestName)+`"}`)
	// This test site has no agent programs to hand out, so it cannot set a server up.
	s.expect(s.send("POST", "/api/v1/create-runs", strings.Replace(guest, `{`, `{"setup":{"level":"manage","server":"https://192.0.2.20:8443"},`, 1), signedIn),
		422, `{"error":"`+string(provision.ErrSetupOff)+`"}`)
	w := s.send("POST", "/api/v1/create-runs", guest, signedIn)
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"user":"Ada","kind":"container","node":"pve1","guestId":120,"name":"media","state":"running"`) ||
		!strings.Contains(w.Body.String(), `"steps":[{"name":"create","state":"waiting"},{"name":"start","state":"waiting"},{"name":"backup","state":"waiting"}]`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	// A container takes no console password, and an answer never repeats one.
	if w := s.send("POST", "/api/v1/create-runs", strings.Replace(guest, `{`, `{"password":"correct-horse-battery",`, 1), signedIn); w.Code != 422 ||
		strings.Contains(w.Body.String(), "correct-horse") {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	// The mark and the key of the run stay on the server.
	if strings.Contains(w.Body.String(), "mark") || strings.Contains(w.Body.String(), "spec") {
		t.Errorf("the answer shows too much: %s", w.Body)
	}
	s.expect(s.send("POST", "/api/v1/create-runs", guest, signedIn), 409, `{"error":"`+string(provision.ErrBusy)+`"}`)
	if w := s.send("GET", "/api/v1/create-runs", "", signedIn); w.Code != 200 || !strings.Contains(w.Body.String(), `"runs":[{"id":1,`) || strings.Contains(w.Body.String(), "setupPort") {
		t.Errorf("got %d %s", w.Code, w.Body)
	}

	// Only a run that has failed can be tried again or removed.
	s.expect(s.send("POST", "/api/v1/create-runs/1/retry", "", signedIn), 409, `{"error":"`+string(provision.ErrNotFailed)+`"}`)
	s.expect(s.send("POST", "/api/v1/create-runs/9/retry", "", signedIn), 404, `{"error":"`+string(provision.ErrNotFound)+`"}`)
	if _, err := s.db.Exec("UPDATE create_runs SET state = 'failed'; UPDATE create_steps SET state = 'failed' WHERE name = 'create'"); err != nil {
		t.Fatal(err)
	}
	// Nothing was made, so there is nothing to keep.
	s.expect(s.send("POST", "/api/v1/create-runs/1/keep", "", signedIn), 422, `{"error":"`+string(provision.ErrNothingMade)+`"}`)
	s.expect(s.send("POST", "/api/v1/create-runs/1/address", `{"address":"192.0.2.50"}`, signedIn), 422, `{"error":"`+string(provision.ErrNoQuestion)+`"}`)
	// Removing cannot be undone: it needs the password and the name.
	s.expect(s.send("POST", "/api/v1/create-runs/1/remove", `{"confirm":"media","password":"wrong"}`, signedIn),
		403, `{"error":"`+auth.ErrNotConfirmed.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/create-runs/1/remove", `{"confirm":"pihole","password":"correct horse battery"}`, signedIn),
		422, `{"error":"`+string(provision.ErrConfirm)+`"}`)
	w = s.send("POST", "/api/v1/create-runs/1/remove", `{"confirm":"media","password":"correct horse battery"}`, signedIn)
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"state":"removing"`) ||
		!strings.Contains(w.Body.String(), `{"name":"stop","state":"waiting"},{"name":"delete","state":"waiting"}`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if len(fake.Tasks()) != 0 {
		t.Errorf("Proxmox was asked for %+v before any step was taken", fake.Tasks())
	}

	s.expect(s.send("DELETE", "/api/v1/proxmox/1/create-token", "", signedIn), 200, `{}`)
	var log string
	if err := s.db.QueryRow("SELECT group_concat(action || ': ' || result, '\n') FROM audit_log WHERE action LIKE 'turn o%'").Scan(&log); err != nil {
		t.Fatal(err)
	}
	if log != "turn on creating: ok\nturn off creating: ok" {
		t.Errorf("audit log:\n%s", log)
	}
}
