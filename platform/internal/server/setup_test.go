package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestProxmoxSetupCode(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	code := func(lines ...string) string {
		return "ibramenu-pve-" + base64.StdEncoding.EncodeToString([]byte("v=1\n"+strings.Join(lines, "\n")+"\n"))
	}
	look := "look " + proxmoxtest.TokenID + " " + proxmoxtest.Secret
	control := "control " + proxmoxtest.ActionTokenID + " " + proxmoxtest.ActionSecret
	create := "create " + proxmoxtest.CreateTokenID + " " + proxmoxtest.CreateSecret

	// Nothing here works without signing in, or from another website.
	for _, request := range [][3]string{
		{"POST", "/api/v1/proxmox/setup-command", `{"look":true}`},
		{"PUT", "/api/v1/proxmox/1/setup-code", `{"code":"` + code(control) + `"}`},
	} {
		s.expect(s.send(request[0], request[1], request[2]), 401, `{"error":"Sign in first."}`)
		w := s.send(request[0], request[1], request[2], signedIn, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
		if w.Code != 403 {
			t.Errorf("%s %s from another website: got %d, want 403", request[0], request[1], w.Code)
		}
	}

	// The command is made from the choices, and odd names never reach it.
	w := s.send("POST", "/api/v1/proxmox/setup-command", `{"look":true,"control":true,"guests":[105],"storages":["backups"]}`, signedIn)
	var answer struct{ Command string }
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	for _, part := range []string{
		"bash <<'IBRAMENU_SETUP'\n",
		"account look ibramenu@pve PVEAuditor \"\" /\n",
		"Datastore.AllocateSpace\" /vms/105 /storage/backups\n",
		"\nIBRAMENU_SETUP\n",
	} {
		if !strings.Contains(answer.Command, part) {
			t.Errorf("the command lacks %q:\n%s", part, answer.Command)
		}
	}
	if strings.Contains(answer.Command, "ibramenu-create") {
		t.Error("the command makes an account that was not chosen")
	}
	s.expect(s.send("POST", "/api/v1/proxmox/setup-command", `{}`, signedIn), 422, `{"error":"`+proxmox.ErrSetupLevels.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/proxmox/setup-command", `{"create":true,"storages":["a b"]}`, signedIn), 422,
		`{"error":"`+proxmox.ErrSetupStorage.Error()+`"}`)

	// One code connects the server and turns on control. The certificate is
	// the one the command read, so nothing has to be confirmed.
	s.expect(s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","code":"nonsense"}`, signedIn), 422,
		`{"error":"`+proxmox.ErrSetupCode.Error()+`"}`)
	w = s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","code":"`+code(look, control, "fingerprint "+fake.Fingerprint())+`"}`, signedIn)
	s.expect(w, 200, `{"state":"connected","connection":{"id":1,"address":"https://`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+
		`","actionTokenId":"`+proxmoxtest.ActionTokenID+`","fingerprint":"`+fake.Fingerprint()+`","version":"8.4.1"},`+
		`"levels":[{"level":"control","tokenId":"`+proxmoxtest.ActionTokenID+`"}]}`)

	// A later code adds creating, and a token that Proxmox refuses is reported.
	fake.CreateRights = proxmoxtest.Creator()
	w = s.send("PUT", "/api/v1/proxmox/1/setup-code", `{"code":"`+code(create, "control nobody@pve!setup 12345678-90ab-cdef-1234-567890abcdef")+`"}`, signedIn)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"createTokenId":"`+proxmoxtest.CreateTokenID+`"`) ||
		!strings.Contains(w.Body.String(), `"levels":[{"level":"control","problem":"`+proxmox.ErrRefused.Error()+`"},{"level":"create","tokenId":"`+proxmoxtest.CreateTokenID+`"}]`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("PUT", "/api/v1/proxmox/9/setup-code", `{"code":"`+code(create)+`"}`, signedIn), 404, `{"error":"`+proxmox.ErrNotFound.Error()+`"}`)
	s.expect(s.send("PUT", "/api/v1/proxmox/1/setup-code", `{"code":"12345678-90ab-cdef-1234-567890abcdef"}`, signedIn), 422,
		`{"error":"`+proxmox.ErrSetupCode.Error()+`"}`)

	// Every token that was saved or refused is in the audit log, never a secret.
	w = s.send("GET", "/api/v1/activity/audit", "", signedIn)
	for _, part := range []string{`"action":"connect Proxmox"`, `"action":"turn on actions"`, `"action":"turn on creating"`, `failed: ` + proxmox.ErrRefused.Error()} {
		if !strings.Contains(w.Body.String(), part) {
			t.Errorf("the audit log lacks %s: %s", part, w.Body)
		}
	}
	if strings.Contains(w.Body.String(), proxmoxtest.ActionSecret) || strings.Contains(w.Body.String(), proxmoxtest.Secret) {
		t.Error("a secret is in the audit log")
	}
}
