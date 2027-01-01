package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestResizeGuestRoutes(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	if w := s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	const size = "/api/v1/proxmox/1/guests/100/size"

	// Not without signing in, and no change from another website.
	s.expect(s.send("GET", size, ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", size, `{"cores":2}`), 401, `{"error":"Sign in first."}`)
	if w := s.send("POST", size, `{"cores":2}`, signedIn, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); w.Code != 403 {
		t.Errorf("from another website: got %d, want 403", w.Code)
	}

	// Reading works with the read-only token alone. Changing needs the create token.
	s.expect(s.send("GET", size, "", signedIn), 200, `{"kind":"vm","running":true,"cores":4,"memoryMb":8192,"disk":"scsi0","diskStorage":"local","diskGb":64,`+
		`"sockets":1,"maxCores":8,"maxMemoryMb":32768,"confirm":"docker"}`)
	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/999/size", "", signedIn), 404, `{"error":"`+proxmox.ErrNoGuest.Error()+`"}`)
	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/x/size", "", signedIn), 404, `{"error":"`+proxmox.ErrNoGuest.Error()+`"}`)
	s.expect(s.send("POST", size, `{"cores":2}`, signedIn), 422, `{"error":"`+string(proxmox.ErrCreateOff)+`"}`)
	if w := s.send("PUT", "/api/v1/proxmox/1/create-token", `{"tokenId":"`+proxmoxtest.CreateTokenID+`","secret":"`+proxmoxtest.CreateSecret+`"}`, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}

	// Processor and memory need no password: they can be changed back.
	w := s.send("POST", size, `{"cores":2,"memoryMb":4096}`, signedIn)
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"action":"resize","subject":"to 2 CPU cores, 4096 MB memory","guestId":100`) ||
		!strings.Contains(w.Body.String(), `"state":"ok"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if w := s.send("GET", size, "", signedIn); w.Code != 200 || !strings.Contains(w.Body.String(), `"pendingCores":2,"pendingMemoryMb":4096`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", size, `{"cores":99}`, signedIn), 422, `{"error":"Choose 1 to 8 CPU cores: that is what node pve1 has."}`)

	// A disk only grows and that can't be undone: the password and the guest's name.
	if w := s.send("POST", size, `{"diskGb":100,"confirm":"docker"}`, signedIn); w.Code != 403 {
		t.Errorf("a larger disk without the password: got %d %s", w.Code, w.Body)
	}
	if w := s.send("POST", size, `{"diskGb":100,"confirm":"docker","password":"wrong"}`, signedIn); w.Code != 403 {
		t.Errorf("a larger disk with a wrong password: got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", size, `{"diskGb":100,"confirm":"dokcer","password":"correct horse battery"}`, signedIn),
		422, `{"error":"`+proxmox.ErrConfirm.Error()+`"}`)
	if len(fake.Tasks()) != 0 {
		t.Fatal("Proxmox was asked to grow a disk that should have been refused")
	}
	w = s.send("POST", size, `{"diskGb":100,"confirm":"docker","password":"correct horse battery"}`, signedIn)
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"subject":"to disk scsi0 from 64 to 100 GB"`) || !strings.Contains(w.Body.String(), `"state":"running"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if tasks := fake.Tasks(); len(tasks) != 1 || tasks[0].Action != "resize" || tasks[0].Parameters["size"] != "100G" {
		t.Errorf("what Proxmox was asked: %+v", tasks)
	}
	s.expect(s.send("POST", size, `{"cores":3}`, signedIn), 409, `{"error":"`+proxmox.ErrBusy.Error()+`"}`)
}
