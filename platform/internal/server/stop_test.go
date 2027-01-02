package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

// connected adds the fake Proxmox server with all three tokens, as Ada.
func (s testSite) connected(t *testing.T, fake *proxmoxtest.Server, admin *http.Cookie) {
	t.Helper()
	for _, step := range [][3]string{
		{"POST", "/api/v1/proxmox", `{"address":"` + fake.Address() + `","tokenId":"` + proxmoxtest.TokenID + `","secret":"` + proxmoxtest.Secret + `","fingerprint":"` + fake.Fingerprint() + `"}`},
		{"PUT", "/api/v1/proxmox/1/action-token", `{"tokenId":"` + proxmoxtest.ActionTokenID + `","secret":"` + proxmoxtest.ActionSecret + `"}`},
		{"PUT", "/api/v1/proxmox/1/create-token", `{"tokenId":"` + proxmoxtest.CreateTokenID + `","secret":"` + proxmoxtest.CreateSecret + `"}`},
	} {
		if w := s.send(step[0], step[1], step[2], with(admin)); w.Code != 200 {
			t.Fatalf("%s %s: got %d %s", step[0], step[1], w.Code, w.Body)
		}
	}
}

// Whoever may start something may stop it: an operator a backup, an
// administrator a restore or a download as well.
func TestStopAJob(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	admin := s.setUp()
	s.connected(t, fake, admin)
	operator := s.person(admin, "Olga", auth.Operator)
	viewer := s.person(admin, "Vera", auth.Viewer)

	if w := s.send("POST", "/api/v1/proxmox/1/guests/101/actions", `{"action":"backup","storage":"backups","mode":"snapshot"}`, with(operator)); w.Code != 202 {
		t.Fatalf("a backup: got %d %s", w.Code, w.Body)
	}
	const stop = "/api/v1/proxmox/1/jobs/1/stop"
	s.expect(s.send("POST", stop, ""), 401, `{"error":"Sign in first."}`)
	if w := s.send("POST", stop, "", with(viewer)); w.Code != 403 {
		t.Errorf("as a viewer: got %d %s, want 403", w.Code, w.Body)
	}
	if w := s.send("POST", stop, "", with(operator), func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); w.Code != 403 {
		t.Errorf("from another website: got %d, want 403", w.Code)
	}
	// A job of another server, and one that does not exist.
	s.expect(s.send("POST", "/api/v1/proxmox/2/jobs/1/stop", "", with(operator)), 404, `{"error":"`+proxmox.ErrNoJob.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/proxmox/1/jobs/9/stop", "", with(operator)), 404, `{"error":"`+proxmox.ErrNoJob.Error()+`"}`)

	w := s.send("POST", stop, "", with(operator))
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"state":"running"`) || !strings.Contains(w.Body.String(), `"detail":"Stop requested by Olga."`) {
		t.Errorf("stop as an operator: got %d %s", w.Code, w.Body)
	}
	s.server.proxmox.CheckJobs(t.Context())
	if w := s.send("GET", "/api/v1/proxmox/1/jobs", "", with(viewer)); !strings.Contains(w.Body.String(), `"state":"stopped"`) {
		t.Errorf("the list of jobs: %s", w.Body)
	}
	s.expect(s.send("POST", stop, "", with(operator)), 409, `{"error":"`+proxmox.ErrJobEnded.Error()+`"}`)

	// A restore is an administrator's to start, and to stop.
	restore := `{"volume":"backups:backup/vzdump-qemu-100-2026_12_28-02_30_00.vma.zst","newId":300,"storage":"local"}`
	if w := s.send("POST", "/api/v1/proxmox/1/guests/100/restore", restore, with(admin)); w.Code != 202 {
		t.Fatalf("a restore: got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", "/api/v1/proxmox/1/jobs/2/stop", "", with(operator)), 403,
		`{"error":"Your account is an operator, so it can't stop a restore or a download. Ask an administrator."}`)
	if w := s.send("POST", "/api/v1/proxmox/1/jobs/2/stop", "", with(admin)); w.Code != 202 {
		t.Errorf("stop a restore as an administrator: got %d %s", w.Code, w.Body)
	}
	if len(fake.Tasks()) != 2 || fake.Tasks()[1].Exit != "interrupted by signal" {
		t.Errorf("Proxmox's tasks: %+v", fake.Tasks())
	}
}

func TestConfirmANewCertificate(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	admin := s.setUp()
	s.connected(t, fake, admin)
	operator := s.person(admin, "Olga", auth.Operator)
	const at = "/api/v1/proxmox/1/certificate"
	confirm := `{"fingerprint":"` + fake.Fingerprint() + `",` + adasPassword + `}`

	if w := s.send("GET", at, "", with(operator)); w.Code != 403 {
		t.Errorf("as an operator: got %d %s, want 403", w.Code, w.Body)
	}
	if w := s.send("GET", at, "", with(admin)); w.Code != 200 || !strings.Contains(w.Body.String(), `"changed":false`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", at, confirm, with(admin)), 409, `{"error":"`+proxmox.ErrCertSame.Error()+`"}`)

	// As if another certificate had been confirmed when the server was added.
	old := "00" + fake.Fingerprint()[2:]
	if _, err := s.server.db.Exec("UPDATE proxmox_connections SET fingerprint = ?", old); err != nil {
		t.Fatal(err)
	}
	if w := s.send("GET", "/api/v1/proxmox", "", with(admin)); !strings.Contains(w.Body.String(), `"certChanged":true`) {
		t.Errorf("the list of servers: %s", w.Body)
	}
	if w := s.send("GET", at, "", with(admin)); w.Code != 200 || !strings.Contains(w.Body.String(), `"fingerprint":"`+fake.Fingerprint()+`","trusted":false,"changed":true,"was":"`+old+`"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	// Not without the password, and not for a fingerprint the server doesn't show.
	if w := s.send("POST", at, `{"fingerprint":"`+fake.Fingerprint()+`","password":"a wrong password"}`, with(admin)); w.Code != 403 && w.Code != 401 && w.Code != 422 {
		t.Errorf("with a wrong password: got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", at, `{"fingerprint":"`+old+`",`+adasPassword+`}`, with(admin)), 409, `{"error":"`+proxmox.ErrCertMoved.Error()+`"}`)
	if w := s.send("GET", "/api/v1/proxmox/1/inventory", "", with(admin)); w.Code == 200 {
		t.Errorf("the server was read although nothing was confirmed: %s", w.Body)
	}

	if w := s.send("POST", at, confirm, with(admin)); w.Code != 200 || strings.Contains(w.Body.String(), "certChanged") {
		t.Errorf("confirm: got %d %s", w.Code, w.Body)
	}
	if w := s.send("GET", "/api/v1/proxmox/1/inventory", "", with(admin)); w.Code != 200 {
		t.Errorf("reading after confirming: got %d %s", w.Code, w.Body)
	}
	var lines int
	if err := s.server.db.QueryRow("SELECT count(*) FROM audit_log WHERE user = 'Ada' AND action = 'confirm a new certificate' AND result = ?",
		"ok: fingerprint "+fake.Fingerprint()).Scan(&lines); err != nil || lines != 1 {
		t.Errorf("the audit log has %d lines about it, %v", lines, err)
	}
}
