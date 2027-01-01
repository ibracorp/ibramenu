package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestTemplateDownloadRoutes(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	if w := s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	const list = "/api/v1/proxmox/1/nodes/pve1/templates"
	order := `{"storage":"local","template":"alpine-3.22-default_20250617_amd64.tar.xz"}`

	// Not without signing in, and a download not from another website.
	s.expect(s.send("GET", list, ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", list, order), 401, `{"error":"Sign in first."}`)
	if w := s.send("POST", list, order, signedIn, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); w.Code != 403 {
		t.Errorf("from another website: got %d, want 403", w.Code)
	}

	// Both need the create token.
	s.expect(s.send("GET", list, "", signedIn), 422, `{"error":"`+string(proxmox.ErrCreateOff)+`"}`)
	s.expect(s.send("POST", list, order, signedIn), 422, `{"error":"`+string(proxmox.ErrCreateOff)+`"}`)
	if w := s.send("PUT", "/api/v1/proxmox/1/create-token", `{"tokenId":"`+proxmoxtest.CreateTokenID+`","secret":"`+proxmoxtest.CreateSecret+`"}`, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}

	// The list says that the token can't download yet, and how to change that.
	w := s.send("GET", list, "", signedIn)
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), `{"canDownload":false,"command":"pveum role modify IbramenuCreate --append 1 --privs Datastore.AllocateTemplate","storage":["local"],"templates":[{"template":"alpine-3.22-default_20250617_amd64.tar.xz","os":"alpine-3.22","version":"20250617","section":"system","headline":"LXC default image for alpine 3.22 (20250617)"}`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", list, order, signedIn), 422, `{"error":"`+string(proxmox.ErrTemplateRight)+`"}`)
	s.expect(s.send("GET", "/api/v1/proxmox/1/nodes/pve2/templates", "", signedIn), 422, `{"error":"`+string(proxmox.ErrTemplateNode)+`"}`)

	fake.WithTemplateDownload()
	if w := s.send("GET", list, "", signedIn); w.Code != 200 || !strings.HasPrefix(w.Body.String(), `{"canDownload":true,`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	w = s.send("POST", list, order, signedIn)
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"action":"download-template","subject":"alpine-3.22-default_20250617_amd64.tar.xz to local on pve1","guestId":0`) ||
		!strings.Contains(w.Body.String(), `"state":"running"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", list, order, signedIn), 422, `{"error":"`+string(proxmox.ErrTemplateBusy)+`"}`)
	s.expect(s.send("POST", list, `{"storage":"local","template":"../x"}`, signedIn), 422, `{"error":"`+string(proxmox.ErrNoAppliance)+`"}`)
	// The download shows among the server's latest actions.
	if w := s.send("GET", "/api/v1/proxmox/1/jobs", "", signedIn); w.Code != 200 || !strings.Contains(w.Body.String(), `"action":"download-template"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}
