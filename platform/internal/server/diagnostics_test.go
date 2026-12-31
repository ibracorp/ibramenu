package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

// The diagnostics file is for administrators, and through the whole server
// it still names nothing: not the person, the Proxmox server, its token, a
// node, a guest or a Linux server.
func TestDiagnostics(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	s.expect(s.send("GET", "/api/v1/diagnostics", ""), 401, `{"error":"Sign in first."}`)
	admin := s.setUp()
	for _, role := range []auth.Role{auth.Viewer, auth.Operator} {
		w := s.send("GET", "/api/v1/diagnostics", "", with(s.person(admin, "a-"+string(role), role)))
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: got %d %s, want 403", role, w.Code, w.Body)
		}
	}

	request := `{"address":"` + fake.Address() + `","tokenId":"` + proxmoxtest.TokenID + `","secret":"` + proxmoxtest.Secret +
		`","fingerprint":"` + fake.Fingerprint() + `"}`
	if w := s.send("POST", "/api/v1/proxmox", request, with(admin)); w.Code != 200 || !strings.Contains(w.Body.String(), `"connected"`) {
		t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	fake.Resources = []map[string]any{
		{"type": "node", "node": "pve-in-the-cellar", "status": "online", "maxcpu": 8},
		{"type": "qemu", "vmid": 101, "name": "family-photos", "node": "pve-in-the-cellar", "status": "running"},
		{"type": "storage", "storage": "tank-of-secrets", "node": "pve-in-the-cellar", "plugintype": "zfspool", "status": "available"},
	}
	s.addHost("nas.home.example", "pin-1", `{"hostname":"nas.home.example","osId":"debian","osVersion":"13","kernel":"6.12.9-amd64","arch":"amd64","macs":["bc:24:11:2e:c5:4b"]}`)

	w := s.send("GET", "/api/v1/diagnostics", "", with(admin))
	got := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, got)
	}
	for _, want := range []string{`"version":"9.9.9"`, `"administrators":1`, `"viewers":1`, `"proxmoxServers":[{"server":1,"version":"8.4.1","answers":true`,
		`"nodes":1`, `"virtualMachines":1`, `"storageByKind":{"zfspool":1}`, `"os":"debian"`, `"kernel":"6.12.9-amd64"`, `"agentPort":true`} {
		if !strings.Contains(got, want) {
			t.Errorf("the file lacks %s:\n%s", want, got)
		}
	}
	for _, private := range []string{"Ada", "a-viewer", fake.Address(), "127.0.0.1", proxmoxtest.TokenID, proxmoxtest.Secret, fake.Fingerprint(),
		"cellar", "family", "tank", "nas", "example", "bc:24", "pin-1", "incomplete"} {
		if strings.Contains(got, private) {
			t.Errorf("the file holds %q:\n%s", private, got)
		}
	}
}
