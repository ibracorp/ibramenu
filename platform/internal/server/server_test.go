package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/alerts"
	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

var site = fstest.MapFS{
	"index.html":        {Data: []byte("start page")},
	"assets/app-123.js": {Data: []byte("script")},
}

type testSite struct {
	t         *testing.T
	handler   http.Handler
	setupCode string
	breakDB   func() error
	db        *sql.DB
	server    *server
	// dir is the data folder.
	dir string
}

func newSite(t *testing.T, files fstest.MapFS, options ...Option) testSite {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	service, err := auth.New(t.Context(), db, box)
	if err != nil {
		t.Fatal(err)
	}
	hostService, err := hosts.NewService(t.Context(), db, box, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proxmoxService := proxmox.NewService(db, box)
	srv, handler := build("9.9.9", db, service, proxmoxService, hostService, provision.NewService(db, proxmoxService),
		schedule.New(db, hostService, proxmoxService), alerts.New(db, box), "8443", files, options...)
	return testSite{t, handler, service.SetupCode(), db.Close, db, srv, dir}
}

// send makes a request the way the web interface does. change can adjust it.
func (s testSite) send(method, path, body string, change ...func(*http.Request)) *httptest.ResponseRecorder {
	s.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, c := range change {
		c(r)
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

func (s testSite) expect(w *httptest.ResponseRecorder, code int, body string) {
	s.t.Helper()
	if got := strings.TrimSpace(w.Body.String()); w.Code != code || got != body {
		s.t.Errorf("got %d %s, want %d %s", w.Code, got, code, body)
	}
}

func (s testSite) setUp() *http.Cookie {
	s.t.Helper()
	w := s.send("POST", "/api/v1/setup", `{"code":"`+s.setupCode+`","name":"Ada","password":"correct horse battery"}`)
	s.expect(w, 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new"}`)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		s.t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	return cookies[0]
}

func TestPages(t *testing.T) {
	s := newSite(t, site)
	for _, tt := range []struct {
		name, method, path string
		code               int
		body               string
	}{
		{"health", "GET", "/api/v1/health", 200, `{"status":"ok"}`},
		{"start page", "GET", "/", 200, "start page"},
		{"page inside the interface", "GET", "/nodes/one", 200, "start page"},
		{"script", "GET", "/assets/app-123.js", 200, "script"},
		{"missing script", "GET", "/assets/old.js", 404, "404 page not found"},
		{"list of files", "GET", "/assets/", 200, "start page"},
		{"start page cannot be changed", "POST", "/", 405, "method not allowed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := s.send(tt.method, tt.path, "")
			s.expect(w, tt.code, tt.body)
			if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Error("the security headers are missing")
			}
		})
	}
	s.breakDB()
	s.expect(s.send("GET", "/api/v1/health", ""), 503, `{"status":"database unavailable"}`)
}

func TestInterfaceNotBuilt(t *testing.T) {
	w := newSite(t, fstest.MapFS{}).send("GET", "/", "")
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "make build") {
		t.Errorf("got %d %q, want a hint to run make build", w.Code, w.Body)
	}
}

func TestSetupSignInAndSignOut(t *testing.T) {
	s := newSite(t, site)
	s.expect(s.send("GET", "/api/v1/session", ""), 200, `{"state":"setup"}`)
	s.expect(s.send("POST", "/api/v1/setup", `{"code":"no","name":"Eve","password":"correct horse battery"}`),
		403, `{"error":"`+auth.ErrWrongCode.Error()+`"}`)

	first := s.setUp()
	if !first.HttpOnly || first.SameSite != http.SameSiteStrictMode || first.Secure {
		t.Errorf("the cookie is not protected as expected: %v", first)
	}
	s.expect(s.send("GET", "/api/v1/session", ""), 200, `{"state":"signed-out"}`)
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Ada","password":"wrong"}`),
		403, `{"error":"`+auth.ErrWrongPassword.Error()+`"}`)

	// Behind a reverse proxy with HTTPS, the cookie is only sent over HTTPS.
	w := s.send("POST", "/api/v1/session", `{"name":"Ada","password":"correct horse battery"}`,
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") })
	second := w.Result().Cookies()[0]
	if !second.Secure {
		t.Error("the cookie may be sent without encryption")
	}

	with := func(c *http.Cookie) func(*http.Request) { return func(r *http.Request) { r.AddCookie(c) } }
	s.expect(s.send("GET", "/api/v1/session", "", with(second)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new"}`)
	s.expect(s.send("DELETE", "/api/v1/session", "", with(second)), 200, `{"state":"signed-out"}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(second)), 200, `{"state":"signed-out"}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(first)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new"}`)
}

func TestAPIIsClosedByDefault(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		s.expect(s.send(method, "/api/v1/anything", ""), 401, `{"error":"Sign in first."}`)
	}
	s.expect(s.send("GET", "/api/v1/anything", "", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "made-up"})
	}), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/anything", "", func(r *http.Request) { r.AddCookie(cookie) }),
		404, `{"error":"Not found."}`)
}

func TestRefusedRequests(t *testing.T) {
	s := newSite(t, site)
	good := `{"code":"` + s.setupCode + `","name":"Ada","password":"correct horse battery"}`
	for _, tt := range []struct {
		name, body string
		change     func(*http.Request)
		code       int
	}{
		{"from another website", good, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"from another website in an old browser", good, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403},
		{"as a form", good, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		{"unknown field", `{"admin":true}`, func(*http.Request) {}, 400},
		{"too large", `{"name":"` + strings.Repeat("a", 10_000) + `"}`, func(*http.Request) {}, 400},
	} {
		if w := s.send("POST", "/api/v1/setup", tt.body, tt.change); w.Code != tt.code {
			t.Errorf("%s: got %d %s, want %d", tt.name, w.Code, w.Body, tt.code)
		}
	}
	s.expect(s.send("GET", "/api/v1/session", ""), 200, `{"state":"setup"}`)
}

func TestErrorsStayPrivate(t *testing.T) {
	s := newSite(t, site)
	s.setUp()
	s.breakDB()
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Ada","password":"x"}`),
		500, `{"error":"Something went wrong. The server's log has the details."}`)
}

func TestProxmoxConnections(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	request := `{"address":"` + fake.Address() + `","tokenId":"` + proxmoxtest.TokenID + `","secret":"` + proxmoxtest.Secret + `"`

	s.expect(s.send("GET", "/api/v1/proxmox", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", "/api/v1/proxmox", request+"}"), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("DELETE", "/api/v1/proxmox/1", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/proxmox", "", signedIn), 200, `{"connections":[]}`)

	s.expect(s.send("POST", "/api/v1/proxmox", request+"}", signedIn),
		200, `{"state":"confirm-certificate","fingerprint":"`+fake.Fingerprint()+`"}`)
	request += `,"fingerprint":"` + fake.Fingerprint() + `"`
	fake.Rights = map[string]map[string]int{"/": {"VM.Audit": 1, "VM.PowerMgmt": 1}}
	s.expect(s.send("POST", "/api/v1/proxmox", request+"}", signedIn), 200, `{"state":"confirm-rights","rights":["VM.PowerMgmt"]}`)
	connection := `{"id":1,"address":"https://` + fake.Address() + `","tokenId":"` + proxmoxtest.TokenID + `","fingerprint":"` + fake.Fingerprint() + `","version":"8.4.1"}`
	s.expect(s.send("POST", "/api/v1/proxmox", request+`,"allowChanges":true}`, signedIn), 200, `{"state":"connected","connection":`+connection+`}`)
	s.expect(s.send("POST", "/api/v1/proxmox", request+`,"allowChanges":true}`, signedIn), 422, `{"error":"`+proxmox.ErrExists.Error()+`"}`)

	// The home page reads the same server, and nothing without signing in.
	s.expect(s.send("GET", "/api/v1/overview", ""), 401, `{"error":"Sign in first."}`)
	w := s.send("GET", "/api/v1/overview", "", signedIn)
	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, `"linux":[],"proxmox":[{"id":1,"name":"`+fake.Address()+`","reachable":true,"version":"8.4.1"`) {
		t.Errorf("got %d %s", w.Code, got)
	}

	// An alert that some place hasn't got is worth a line on the home page,
	// which says nothing about alerts while they all got out.
	if strings.Contains(w.Body.String(), `"alerts"`) {
		t.Errorf("the overview names alerts: %s", w.Body)
	}
	if _, err := s.db.Exec(`INSERT INTO alerts (id, at, kind, level, title) VALUES (1, ?, 'linux', 'problem', 'down');
		INSERT INTO alert_deliveries (alert_id, channel_id, channel_name, state, attempts, next_try) VALUES (1, 1, 'Pager', 'pending', 2, ?)`,
		time.Now().Unix(), time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if w := s.send("GET", "/api/v1/overview", "", signedIn); w.Code != 200 || !strings.Contains(w.Body.String(), `,"alerts":{"waiting":1,"failed":0}}`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if _, err := s.db.Exec("DELETE FROM alerts"); err != nil {
		t.Fatal(err)
	}

	list := s.send("GET", "/api/v1/proxmox", "", signedIn)
	s.expect(list, 200, `{"connections":[`+connection+`]}`)

	s.expect(s.send("GET", "/api/v1/proxmox/1/inventory", ""), 401, `{"error":"Sign in first."}`)
	fake.Resources = []map[string]any{{"type": "node", "node": "pve1", "status": "online", "maxcpu": 8}}
	s.expect(s.send("GET", "/api/v1/proxmox/1/inventory", "", signedIn), 200,
		`{"nodes":[{"name":"pve1","online":true,"cpu":0,"cpus":8,"memory":0,"maxMemory":0,"uptime":0}],"guests":[],"storage":[],"backupJobs":[`+
			`{"id":"backup-0a1f3c2d-77e4","enabled":true,"schedule":"02:30","storage":"backups","covers":"All guests except 101, 202","nextRun":1798511400},`+
			`{"id":"backup-2b5e1c7a-91d0","enabled":false,"schedule":"sun 04:00","storage":"backups","covers":"Guests 101, 9000","nextRun":0}]}`)
	s.expect(s.send("GET", "/api/v1/proxmox/2/inventory", "", signedIn), 404, `{"error":"`+proxmox.ErrNotFound.Error()+`"}`)
	s.expect(s.send("GET", "/api/v1/proxmox/x/inventory", "", signedIn), 404, `{"error":"`+proxmox.ErrNotFound.Error()+`"}`)

	s.expect(s.send("DELETE", "/api/v1/proxmox/x", "", signedIn), 404, `{"error":"`+proxmox.ErrNotFound.Error()+`"}`)
	s.expect(s.send("DELETE", "/api/v1/proxmox/1", "", signedIn), 200, `{}`)
	s.expect(s.send("GET", "/api/v1/proxmox", "", signedIn), 200, `{"connections":[]}`)

	// The audit log says who did what, to which system, and the result.
	rows, err := s.db.Query("SELECT user || ' | ' || action || ' | ' || target || ' | ' || result FROM audit_log ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var log []string
	for rows.Next() {
		var line string
		rows.Scan(&line)
		log = append(log, line)
	}
	want := []string{
		"Ada | sign in | IBRAMENU | ok",
		"Ada | connect Proxmox | https://" + fake.Address() + " | ok",
		"Ada | connect Proxmox |  | failed: " + proxmox.ErrExists.Error(),
		"Ada | remove Proxmox | https://" + fake.Address() + " | ok",
	}
	if strings.Join(log, "\n") != strings.Join(want, "\n") {
		t.Errorf("audit log:\n%s\nwant:\n%s", strings.Join(log, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(strings.Join(log, " "), proxmoxtest.Secret) {
		t.Error("the audit log has the secret")
	}
}

func TestGuestActions(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.expect(s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn), 200,
		`{"state":"connected","connection":{"id":1,"address":"https://`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+
			`","fingerprint":"`+fake.Fingerprint()+`","version":"8.4.1"}}`)
	token := `{"tokenId":"` + proxmoxtest.ActionTokenID + `","secret":"` + proxmoxtest.ActionSecret + `"`

	// Nothing here works without signing in, or from another website.
	for _, request := range [][3]string{
		{"PUT", "/api/v1/proxmox/1/action-token", token + "}"},
		{"DELETE", "/api/v1/proxmox/1/action-token", ""},
		{"POST", "/api/v1/proxmox/1/guests/101/actions", `{"action":"start"}`},
		{"GET", "/api/v1/proxmox/1/jobs", ""},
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

	s.expect(s.send("POST", "/api/v1/proxmox/1/guests/101/actions", `{"action":"start"}`, signedIn),
		422, `{"error":"`+proxmox.ErrActionsOff.Error()+`"}`)
	fake.ActionRights = map[string]map[string]int{"/": {"VM.PowerMgmt": 1, "VM.Allocate": 1}}
	s.expect(s.send("PUT", "/api/v1/proxmox/1/action-token", token+"}", signedIn), 200, `{"state":"confirm-rights","rights":["VM.Allocate"]}`)
	fake.ActionRights = proxmoxtest.PowerOnly()
	saved := s.send("PUT", "/api/v1/proxmox/1/action-token", token+"}", signedIn)
	if saved.Code != 200 || !strings.Contains(saved.Body.String(), `"state":"saved"`) ||
		!strings.Contains(saved.Body.String(), `"actionTokenId":"`+proxmoxtest.ActionTokenID+`"`) {
		t.Errorf("got %d %s", saved.Code, saved.Body)
	}
	s.expect(s.send("PUT", "/api/v1/proxmox/9/action-token", token+"}", signedIn), 404, `{"error":"`+proxmox.ErrNotFound.Error()+`"}`)

	s.expect(s.send("POST", "/api/v1/proxmox/1/guests/101/actions", `{"action":"destroy"}`, signedIn), 422, `{"error":"`+proxmox.ErrAction.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/proxmox/1/guests/x/actions", `{"action":"start"}`, signedIn), 404, `{"error":"`+proxmox.ErrNoGuest.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/proxmox/1/guests/100/actions", `{"action":"start"}`, signedIn), 409, `{"error":"`+proxmox.ErrRunning.Error()+`"}`)
	w := s.send("POST", "/api/v1/proxmox/1/guests/101/actions", `{"action":"start"}`, signedIn)
	if w.Code != 202 || !strings.Contains(w.Body.String(), `"user":"Ada","action":"start","guestId":101,"guestName":"windows-test","guestKind":"vm","state":"running"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", "/api/v1/proxmox/1/guests/101/actions", `{"action":"start"}`, signedIn), 409, `{"error":"`+proxmox.ErrBusy.Error()+`"}`)
	if tasks := fake.Tasks(); len(tasks) != 1 || tasks[0].GuestID != 101 || tasks[0].Action != "start" {
		t.Errorf("Proxmox got %+v", tasks)
	}
	if jobs := s.send("GET", "/api/v1/proxmox/1/jobs", "", signedIn); jobs.Code != 200 || !strings.Contains(jobs.Body.String(), `"guestId":101`) {
		t.Errorf("got %d %s", jobs.Code, jobs.Body)
	}

	s.expect(s.send("DELETE", "/api/v1/proxmox/1/action-token", "", signedIn), 200, `{}`)
	s.expect(s.send("POST", "/api/v1/proxmox/1/guests/100/actions", `{"action":"stop"}`, signedIn), 422, `{"error":"`+proxmox.ErrActionsOff.Error()+`"}`)
	var log string
	if err := s.db.QueryRow("SELECT group_concat(action || ': ' || result, '\n') FROM audit_log WHERE action LIKE 'turn o%'").Scan(&log); err != nil {
		t.Fatal(err)
	}
	if log != "turn on actions: ok\nturn on actions: failed: "+proxmox.ErrNotFound.Error()+"\nturn off actions: ok" {
		t.Errorf("audit log:\n%s", log)
	}
}

func TestSnapshotsNeedThePasswordAgain(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	if w := s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := s.send("PUT", "/api/v1/proxmox/1/action-token", `{"tokenId":"`+proxmoxtest.ActionTokenID+`","secret":"`+proxmoxtest.ActionSecret+`"}`, signedIn); w.Code != 200 {
		t.Fatal(w.Body)
	}
	actions := "/api/v1/proxmox/1/guests/100/actions"

	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/100/snapshots", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/100/snapshots", "", signedIn), 200,
		`{"snapshots":[{"name":"clean-install","description":"","time":1790000000,"memory":false},`+
			`{"name":"before-upgrade","description":"Before Docker 29","time":1798300000,"memory":false}]}`)
	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/999/snapshots", "", signedIn), 404, `{"error":"`+proxmox.ErrNoGuest.Error()+`"}`)

	// Taking a snapshot loses nothing, so the session is enough.
	if w := s.send("POST", actions, `{"action":"snapshot","snapshot":"today","description":"Before the test"}`, signedIn); w.Code != 202 ||
		!strings.Contains(w.Body.String(), `"action":"snapshot","subject":"today"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	s.expect(s.send("POST", actions, `{"action":"snapshot","snapshot":"another"}`, signedIn), 409, `{"error":"`+proxmox.ErrBusy.Error()+`"}`)

	// Rolling back and deleting are refused without the password, whatever else is right.
	for _, body := range []string{
		`{"action":"rollback","snapshot":"clean-install","confirm":"docker"}`,
		`{"action":"rollback","snapshot":"clean-install","confirm":"docker","password":"wrong"}`,
		`{"action":"delete-snapshot","snapshot":"clean-install","confirm":"docker","password":"wrong"}`,
	} {
		s.expect(s.send("POST", actions, body, signedIn), 403, `{"error":"`+auth.ErrNotConfirmed.Error()+`"}`)
	}
	if tasks := fake.Tasks(); len(tasks) != 1 {
		t.Fatalf("Proxmox got %+v, want only the snapshot", tasks)
	}
	// Each wrong password is in the audit log.
	var wrong int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE action = 'confirm with password' AND target = 'guest 100' AND result = ?",
		"refused: "+auth.ErrNotConfirmed.Error()).Scan(&wrong); err != nil || wrong != 3 {
		t.Errorf("the audit log has %d wrong passwords, want 3 (%v)", wrong, err)
	}
}

func TestRiskyActionsWithThePassword(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn)
	s.send("PUT", "/api/v1/proxmox/1/action-token", `{"tokenId":"`+proxmoxtest.ActionTokenID+`","secret":"`+proxmoxtest.ActionSecret+`"}`, signedIn)
	actions := "/api/v1/proxmox/1/guests/100/actions"
	password := `,"password":"correct horse battery"}`

	s.expect(s.send("POST", actions, `{"action":"rollback","snapshot":"clean-install","confirm":"wrong"`+password, signedIn),
		422, `{"error":"`+proxmox.ErrConfirm.Error()+`"}`)
	s.expect(s.send("POST", actions, `{"action":"rollback","snapshot":"gone","confirm":"docker"`+password, signedIn),
		404, `{"error":"`+proxmox.ErrNoSnapshot.Error()+`"}`)
	if w := s.send("POST", actions, `{"action":"rollback","snapshot":"clean-install","confirm":"docker"`+password, signedIn); w.Code != 202 {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if tasks := fake.Tasks(); len(tasks) != 1 || tasks[0].Action != "rollback" || tasks[0].Snapshot != "clean-install" {
		t.Errorf("Proxmox got %+v", tasks)
	}
	// Neither the password nor what was typed to confirm is kept.
	var kept int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM audit_log WHERE result LIKE '%correct horse%' OR target LIKE '%correct horse%')
		+ (SELECT count(*) FROM jobs WHERE detail LIKE '%correct horse%')`).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("the password was saved (%v)", err)
	}
}

func TestGuestBackups(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn)
	s.send("PUT", "/api/v1/proxmox/1/action-token", `{"tokenId":"`+proxmoxtest.ActionTokenID+`","secret":"`+proxmoxtest.ActionSecret+`"}`, signedIn)

	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/201/backups", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/201/backups", "", signedIn), 200,
		`{"backups":[{"storage":"backups","volume":"backups:backup/vzdump-lxc-201-2026_12_28-02_30_00.tar.zst","time":1798425000,"size":734003200,"notes":"pihole","protected":false}]}`)
	s.expect(s.send("GET", "/api/v1/proxmox/1/guests/999/backups", "", signedIn), 404, `{"error":"`+proxmox.ErrNoGuest.Error()+`"}`)

	actions := "/api/v1/proxmox/1/guests/201/actions"
	s.expect(s.send("POST", actions, `{"action":"backup","storage":"local","mode":"snapshot"}`, signedIn), 422, `{"error":"`+proxmox.ErrNoStorage.Error()+`"}`)
	if w := s.send("POST", actions, `{"action":"backup","storage":"backups","mode":"snapshot"}`, signedIn); w.Code != 202 ||
		!strings.Contains(w.Body.String(), `"action":"backup","subject":"backups"`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if tasks := fake.Tasks(); len(tasks) != 1 || tasks[0].Parameters["remove"] != "0" || tasks[0].Parameters["vmid"] != "201" {
		t.Errorf("Proxmox got %+v", tasks)
	}
}

func TestRestoreBackup(t *testing.T) {
	s := newSite(t, site)
	fake := proxmoxtest.New()
	defer fake.Close()
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.send("POST", "/api/v1/proxmox", `{"address":"`+fake.Address()+`","tokenId":"`+proxmoxtest.TokenID+`","secret":"`+
		proxmoxtest.Secret+`","fingerprint":"`+fake.Fingerprint()+`"}`, signedIn)
	restore := "/api/v1/proxmox/1/guests/201/restore"
	order := `{"volume":"backups:backup/vzdump-lxc-201-2026_12_28-02_30_00.tar.zst","newId":300,"storage":"local"}`

	s.expect(s.send("POST", restore, order), 401, `{"error":"Sign in first."}`)
	if w := s.send("POST", restore, order, signedIn, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }); w.Code != 403 {
		t.Errorf("from another website: got %d, want 403", w.Code)
	}
	// Restoring creates a guest, so it is off until there is a create token.
	s.expect(s.send("POST", restore, order, signedIn), 422, `{"error":"`+string(proxmox.ErrCreateOff)+`"}`)
	s.send("PUT", "/api/v1/proxmox/1/create-token", `{"tokenId":"`+proxmoxtest.CreateTokenID+`","secret":"`+proxmoxtest.CreateSecret+`"}`, signedIn)
	s.expect(s.send("POST", restore, strings.Replace(order, "300", "100", 1), signedIn), 409, `{"error":"`+string(proxmox.ErrIDTaken)+`"}`)
	s.expect(s.send("POST", "/api/v1/proxmox/1/guests/999/restore", order, signedIn), 404, `{"error":"`+proxmox.ErrNoGuest.Error()+`"}`)
	if len(fake.Tasks()) != 0 {
		t.Fatal("Proxmox was asked to do something that should have been refused")
	}

	if w := s.send("POST", restore, order, signedIn); w.Code != 202 || !strings.Contains(w.Body.String(), `"action":"restore","subject":"300","guestId":201`) {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
	if tasks := fake.Tasks(); len(tasks) != 1 || tasks[0].Action != "restore" || tasks[0].GuestID != 300 || tasks[0].Parameters["restore"] != "1" {
		t.Errorf("Proxmox got %+v", tasks)
	}
}

func TestActivity(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.expect(s.send("GET", "/api/v1/activity/jobs", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/activity/audit", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/activity/jobs", "", signedIn), 200, `{"hostJobs":[],"jobs":[],"more":false,"moreHostJobs":false}`)

	// 60 jobs and 60 lines of the audit log, beside the sign-in.
	for i := 1; i <= 60; i++ {
		if _, err := s.db.Exec(`INSERT INTO jobs (connection_id, address, user, action, guest_id, guest_name, guest_kind, node, state, started_at)
			VALUES (7, 'https://gone.example.net:8006', 'Ada', 'start', ?, 'guest', 'vm', 'pve1', 'ok', ?)`, 100+i, i); err != nil {
			t.Fatal(err)
		}
		if err := store.Record(t.Context(), s.db, "Ada", "start guest", "somewhere", "ok"); err != nil {
			t.Fatal(err)
		}
	}
	var jobs struct {
		Jobs []proxmox.Job
		More bool
	}
	read := func(path string, into any) {
		t.Helper()
		w := s.send("GET", path, "", signedIn)
		if err := json.Unmarshal(w.Body.Bytes(), into); w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	// Newest first, with the server of a connection that is gone, and in pages.
	read("/api/v1/activity/jobs", &jobs)
	if len(jobs.Jobs) != 50 || !jobs.More || jobs.Jobs[0].GuestID != 160 || jobs.Jobs[0].Address != "https://gone.example.net:8006" {
		t.Errorf("first page of jobs: %d, more %v, first %+v", len(jobs.Jobs), jobs.More, jobs.Jobs[0])
	}
	read("/api/v1/activity/jobs?before="+strconv.FormatInt(jobs.Jobs[49].ID, 10), &jobs)
	if len(jobs.Jobs) != 10 || jobs.More || jobs.Jobs[9].GuestID != 101 {
		t.Errorf("second page of jobs: %d, more %v", len(jobs.Jobs), jobs.More)
	}
	var audit struct {
		Entries []store.Entry
		More    bool
	}
	read("/api/v1/activity/audit", &audit)
	if len(audit.Entries) != 50 || !audit.More || audit.Entries[0].Action != "start guest" || audit.Entries[0].At == 0 {
		t.Errorf("first page of the audit log: %d, more %v", len(audit.Entries), audit.More)
	}
	read("/api/v1/activity/audit?before="+strconv.FormatInt(audit.Entries[49].ID, 10), &audit)
	if len(audit.Entries) != 11 || audit.More || audit.Entries[10].Action != "sign in" {
		t.Errorf("second page of the audit log: %d, more %v", len(audit.Entries), audit.More)
	}
	read("/api/v1/activity/audit?before=nonsense", &audit)
	if len(audit.Entries) != 50 {
		t.Errorf("a made-up page starts with the newest: got %d lines", len(audit.Entries))
	}
}

func TestLinuxServers(t *testing.T) {
	s := newSite(t, site)
	s.expect(s.send("GET", "/api/v1/hosts", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", "/api/v1/hosts/codes", "{}"), 401, `{"error":"Sign in first."}`)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }

	w := s.send("GET", "/api/v1/hosts", "", signedIn)
	if got := w.Body.String(); w.Code != 200 || !strings.HasPrefix(got, `{"hosts":[],"agentPort":{"port":"8443","pin":"sha256//`) ||
		!strings.Contains(got, `"architectures":[]`) {
		t.Errorf("got %d %s", w.Code, got)
	}

	w = s.send("POST", "/api/v1/hosts/codes", "{}", signedIn)
	var code struct {
		Code      string
		ExpiresAt int64
	}
	if err := json.Unmarshal(w.Body.Bytes(), &code); err != nil || len(code.Code) < 20 || code.ExpiresAt == 0 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	// Who asked for a code is recorded, and the code is not.
	var action, target string
	if err := s.db.QueryRow("SELECT action, target FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&action, &target); err != nil ||
		action != "make a code for a Linux server" || strings.Contains(target, code.Code) {
		t.Errorf("audit log: %q %q %v", action, target, err)
	}
	var saved int
	if err := s.db.QueryRow("SELECT count(*) FROM linux_host_codes WHERE hash = ?", code.Code).Scan(&saved); err != nil || saved != 0 {
		t.Errorf("the code is saved as it is: %d %v", saved, err)
	}

	s.expect(s.send("DELETE", "/api/v1/hosts/7", "", signedIn), 404, `{"error":"That Linux server has been removed."}`)
	s.expect(s.send("DELETE", "/api/v1/hosts/x", "", signedIn), 404, `{"error":"That Linux server has been removed."}`)
	s.expect(s.send("GET", "/api/v1/hosts/7/services", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/hosts/7/services", "", signedIn), 404, `{"error":"That Linux server has been removed."}`)
	s.expect(s.send("GET", "/api/v1/hosts/7/services/cron.service/log", "", signedIn), 404, `{"error":"That Linux server has been removed."}`)
	s.expect(s.send("GET", "/api/v1/hosts/7/services/--file=x/log", "", signedIn), 422, `{"error":"That isn't a valid service name."}`)
	// Updates, restarts and the changes that were asked for.
	gone := `{"error":"That Linux server has been removed."}`
	for _, call := range [][2]string{
		{"GET", "/api/v1/hosts/7/updates"}, {"GET", "/api/v1/hosts/7/jobs"}, {"POST", "/api/v1/hosts/7/updates/fetch"},
		{"POST", "/api/v1/hosts/7/updates/install"}, {"POST", "/api/v1/hosts/7/services/cron.service/restart"},
		{"POST", "/api/v1/hosts/7/agent/update"}, {"POST", "/api/v1/hosts/7/power"},
	} {
		s.expect(s.send(call[0], call[1], `{"packages":[{"name":"nginx","version":"1.2"}]}`), 401, `{"error":"Sign in first."}`)
		if call[1] == "/api/v1/hosts/7/jobs" {
			s.expect(s.send(call[0], call[1], "", signedIn), 200, `{"jobs":[]}`)
			continue
		}
		body := `{"packages":[{"name":"nginx","version":"1.2"}]}`
		if strings.HasSuffix(call[1], "/power") {
			body = `{"action":"reboot"}`
		}
		s.expect(s.send(call[0], call[1], body, signedIn), 404, gone)
	}
	// Updating every agent at once: with no server there is nothing to do.
	for _, path := range []string{"/api/v1/hosts/agent-updates", "/api/v1/hosts/agent-updates/stop"} {
		s.expect(s.send("POST", path, "{}"), 401, `{"error":"Sign in first."}`)
	}
	s.expect(s.send("POST", "/api/v1/hosts/agent-updates", "{}", signedIn), 409, `{"error":"No agent can be updated from here right now."}`)
	s.expect(s.send("POST", "/api/v1/hosts/agent-updates/stop", "{}", signedIn), 409, `{"error":"That agent update has already ended."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/power", `{"action":"halt"}`, signedIn), 422, `{"error":"Choose reboot or shutdown."}`)
	choose := `{"error":"Choose at least one update, with the versions exactly as listed."}`
	s.expect(s.send("POST", "/api/v1/hosts/7/updates/install", `{"packages":[]}`, signedIn), 422, choose)
	s.expect(s.send("POST", "/api/v1/hosts/7/updates/install", `{"packages":[{"name":"--reinstall","version":"1"}]}`, signedIn), 422, choose)
	s.expect(s.send("POST", "/api/v1/hosts/7/updates/install", `{"packages":[{"name":"nginx","version":"1"}],"force":true}`, signedIn), 400,
		`{"error":"Couldn't read the request."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/services/--now/restart", "{}", signedIn), 422, `{"error":"That isn't a valid service name."}`)

	// Patch runs.
	s.expect(s.send("GET", "/api/v1/patch-runs", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", "/api/v1/patch-runs", `{"servers":[]}`), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", "/api/v1/patch-runs/1/stop", "{}"), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/patch-runs", "", signedIn), 200, `{"runs":[]}`)
	servers := `{"error":"Choose at least one server with updates, each server only once, with the versions exactly as listed."}`
	s.expect(s.send("POST", "/api/v1/patch-runs", `{"servers":[]}`, signedIn), 422, servers)
	s.expect(s.send("POST", "/api/v1/patch-runs", `{"servers":[{"hostId":7,"packages":[{"name":"-o","version":"1"}]}]}`, signedIn), 422, servers)
	s.expect(s.send("POST", "/api/v1/patch-runs", `{"servers":[{"hostId":7,"packages":[{"name":"nginx","version":"1"}]}]}`, signedIn), 404, gone)
	s.expect(s.send("POST", "/api/v1/patch-runs/1/stop", "{}", signedIn), 404, `{"error":"That patch run doesn't exist."}`)
	s.expect(s.send("POST", "/api/v1/patch-runs/x/stop", "{}", signedIn), 404, `{"error":"That patch run doesn't exist."}`)
}

func TestSchedules(t *testing.T) {
	s := newSite(t, site)
	s.expect(s.send("GET", "/api/v1/schedules", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", "/api/v1/schedules", "{}"), 401, `{"error":"Sign in first."}`)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.expect(s.send("GET", "/api/v1/schedules", "", signedIn), 200, `{"backupStorages":[],"runs":[],"schedules":[],"servers":[]}`)

	check := `{"name":"Nightly","kind":"check","enabled":false,"days":[1,3],"time":"03:30","zone":"Australia/Sydney","checks":["proxmox"],"allServers":false,"servers":[]}`
	s.expect(s.send("POST", "/api/v1/schedules", strings.Replace(check, "03:30", "3.30", 1), signedIn), 422,
		`{"error":"Enter the time as hours and minutes, such as 03:30."}`)
	s.expect(s.send("POST", "/api/v1/schedules", strings.Replace(check, `"kind":"check"`, `"kind":"reboot"`, 1), signedIn), 422,
		`{"error":"Unknown schedule type."}`)
	s.expect(s.send("POST", "/api/v1/schedules", strings.Replace(check, `{"name"`, `{"reboot":true,"name"`, 1), signedIn), 400,
		`{"error":"Couldn't read the request."}`)
	saved := `{"id":1,"name":"Nightly","kind":"check","enabled":false,"days":[1,3],"time":"03:30","zone":"Australia/Sydney","checks":["proxmox"],"allServers":false,"servers":[]}`
	s.expect(s.send("POST", "/api/v1/schedules", check, signedIn), 200, saved)
	s.expect(s.send("PUT", "/api/v1/schedules/1", strings.Replace(check, "Nightly", "Every night", 1), signedIn), 200,
		strings.Replace(saved, "Nightly", "Every night", 1))
	s.expect(s.send("PUT", "/api/v1/schedules/9", check, signedIn), 404, `{"error":"That schedule no longer exists."}`)
	s.expect(s.send("PUT", "/api/v1/schedules/x", check, signedIn), 404, `{"error":"That schedule no longer exists."}`)

	// Turned on, it has a next time.
	w := s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":true}`, signedIn)
	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, `"enabled":true`) || !strings.Contains(got, `"nextDue":`) {
		t.Errorf("got %d %s", w.Code, got)
	}
	s.expect(s.send("POST", "/api/v1/schedules/9/enabled", `{"enabled":true}`, signedIn), 404, `{"error":"That schedule no longer exists."}`)

	// Run now: nothing is connected, so there is nothing to look at.
	w = s.send("POST", "/api/v1/schedules/1/run", "{}", signedIn)
	if got := w.Body.String(); w.Code != 202 || !strings.Contains(got, `"state":"running"`) || !strings.Contains(got, `"startedBy":"Ada"`) {
		t.Fatalf("got %d %s", w.Code, got)
	}
	var got string
	for range 200 {
		if got = s.send("GET", "/api/v1/schedule-runs/1", "", signedIn).Body.String(); !strings.Contains(got, `"state":"running"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(got, `"state":"ok","detail":"There was nothing to check: none of its servers are connected to IBRAMENU.","attention":0,"report":{"systems":[]}`) {
		t.Errorf("the result: %s", got)
	}
	s.expect(s.send("GET", "/api/v1/schedule-runs/9", "", signedIn), 404, `{"error":"That result no longer exists."}`)
	s.expect(s.send("POST", "/api/v1/schedules/9/run", "{}", signedIn), 404, `{"error":"That schedule no longer exists."}`)
	if got := s.send("GET", "/api/v1/schedules", "", signedIn).Body.String(); !strings.Contains(got, `"lastRun":{"id":1,`) ||
		!strings.Contains(got, `"runs":[{"id":1,`) || strings.Contains(got, `"report"`) {
		t.Errorf("the list: %s", got)
	}

	s.expect(s.send("DELETE", "/api/v1/schedules/1", "", signedIn), 200, `{}`)
	s.expect(s.send("DELETE", "/api/v1/schedules/1", "", signedIn), 404, `{"error":"That schedule no longer exists."}`)
	// The result stays, and who did what is recorded.
	if got := s.send("GET", "/api/v1/schedules", "", signedIn).Body.String(); !strings.Contains(got, `"schedules":[]`) || !strings.Contains(got, `"runs":[{"id":1,`) {
		t.Errorf("the list after the removal: %s", got)
	}
	var actions string
	if err := s.db.QueryRow("SELECT group_concat(action, ', ') FROM (SELECT action FROM audit_log WHERE action LIKE '%schedule%' ORDER BY id)").Scan(&actions); err != nil ||
		actions != "add schedule, change schedule, turn on schedule, run schedule now, scheduled check, remove schedule" {
		t.Errorf("audit log: %q %v", actions, err)
	}
}

func TestAPatchWindowNeedsThePasswordToBeTurnedOn(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	patch := `{"name":"Sunday patch","kind":"patch","enabled":true,"days":[0],"time":"03:00","zone":"Australia/Sydney","checks":[],"allServers":true,"servers":[],"windowMinutes":120,"securityOnly":true}`
	s.expect(s.send("POST", "/api/v1/schedules", strings.Replace(patch, "120", "5", 1), signedIn), 422,
		`{"error":"The window must be between 15 minutes and 12 hours."}`)
	// Asking for "on" while saving does not turn it on.
	saved := `{"id":1,"name":"Sunday patch","kind":"patch","enabled":false,"days":[0],"time":"03:00","zone":"Australia/Sydney","checks":[],"allServers":true,"servers":[],"windowMinutes":120,"securityOnly":true}`
	s.expect(s.send("POST", "/api/v1/schedules", patch, signedIn), 200, saved)
	s.expect(s.send("POST", "/api/v1/schedules/1/run", "{}", signedIn), 409,
		`{"error":"Updates are only installed inside the schedule's window, so this can't be run now. To patch now, use a patch run on the Linux servers page."}`)

	s.expect(s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":true}`, signedIn), 403, `{"error":"Incorrect password."}`)
	s.expect(s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":true,"password":"wrong"}`, signedIn), 403, `{"error":"Incorrect password."}`)
	var action, result string
	if err := s.db.QueryRow("SELECT action, result FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&action, &result); err != nil ||
		action != "confirm with password" || !strings.HasPrefix(result, "refused") {
		t.Errorf("audit log: %q %q %v", action, result, err)
	}
	w := s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":true,"password":"correct horse battery"}`, signedIn)
	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, `"enabled":true`) || !strings.Contains(got, `"nextDue":`) {
		t.Fatalf("got %d %s", w.Code, got)
	}
	// Changing it turns it off again, and turning it off needs no password.
	s.expect(s.send("PUT", "/api/v1/schedules/1", strings.Replace(patch, "120", "180", 1), signedIn), 200, strings.Replace(saved, "120", "180", 1))
	s.expect(s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":false}`, signedIn), 200, strings.Replace(saved, "120", "180", 1))
}

func TestAWorkflowNeedsThePasswordToRunAndToBeTurnedOn(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	flow := `{"name":"Safe updates","kind":"workflow","enabled":true,"days":[0],"time":"03:00","zone":"Australia/Sydney","checks":["health"],"allServers":true,"servers":[],"securityOnly":true,"steps":["snapshot","patch","check"],"keepSnapshots":2,"protect":"snapshot"}`
	s.expect(s.send("POST", "/api/v1/schedules", strings.Replace(flow, `["snapshot","patch","check"]`, `["patch"]`, 1), signedIn), 422,
		`{"error":"Choose at least two steps, or only app updates. For a check or system updates alone, add a scheduled check or a patch window."}`)
	// Asking for "on" while saving does not turn it on.
	saved := `{"id":1,"name":"Safe updates","kind":"workflow","enabled":false,"days":[0],"time":"03:00","zone":"Australia/Sydney","checks":["health"],"allServers":true,"servers":[],"securityOnly":true,"steps":["snapshot","patch","check"],"keepSnapshots":2,"protect":"snapshot"}`
	s.expect(s.send("POST", "/api/v1/schedules", flow, signedIn), 200, saved)

	// Neither an open browser nor a guess is enough to change servers.
	s.expect(s.send("POST", "/api/v1/schedules/1/run", "{}", signedIn), 403, `{"error":"Incorrect password."}`)
	s.expect(s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":true}`, signedIn), 403, `{"error":"Incorrect password."}`)
	s.expect(s.send("POST", "/api/v1/schedules/1/run", `{"password":"wrong"}`, signedIn), 403, `{"error":"Incorrect password."}`)
	s.expect(s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":true,"password":"wrong"}`, signedIn), 403, `{"error":"Incorrect password."}`)
	var action, target string
	if err := s.db.QueryRow("SELECT action, target FROM audit_log ORDER BY id DESC LIMIT 1").Scan(&action, &target); err != nil ||
		action != "confirm with password" || target != "schedule Safe updates" {
		t.Errorf("audit log: %q %q %v", action, target, err)
	}
	if got := s.send("GET", "/api/v1/schedules", "", signedIn).Body.String(); !strings.Contains(got, `"runs":[]`) {
		t.Errorf("something ran: %s", got)
	}

	// With the password it runs, also while it is off. No server is connected.
	w := s.send("POST", "/api/v1/schedules/1/run", `{"password":"correct horse battery"}`, signedIn)
	if got := w.Body.String(); w.Code != 202 || !strings.Contains(got, `"kind":"workflow"`) || !strings.Contains(got, `"state":"running"`) {
		t.Fatalf("got %d %s", w.Code, got)
	}
	var got string
	for range 200 {
		if got = s.send("GET", "/api/v1/schedule-runs/1", "", signedIn).Body.String(); !strings.Contains(got, `"state":"running"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(got, `"state":"ok","detail":"There was nothing to do: none of its servers are connected to IBRAMENU."`) {
		t.Errorf("the result: %s", got)
	}
	w = s.send("POST", "/api/v1/schedules/1/enabled", `{"enabled":true,"password":"correct horse battery"}`, signedIn)
	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, `"enabled":true`) || !strings.Contains(got, `"nextDue":`) {
		t.Fatalf("got %d %s", w.Code, got)
	}
	// Changing it turns it off again.
	s.expect(s.send("PUT", "/api/v1/schedules/1", strings.Replace(flow, `"keepSnapshots":2`, `"keepSnapshots":3`, 1), signedIn), 200,
		strings.Replace(saved, `"keepSnapshots":2`, `"keepSnapshots":3`, 1))
}

func TestUsageNeedsSignInAndAnswersWithHistory(t *testing.T) {
	s := newSite(t, site)
	if w := s.send("GET", "/api/v1/hosts/1/usage", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("without signing in: got %d, want 401", w.Code)
	}
	cookie := with(s.setUp())
	if _, err := s.db.Exec(`INSERT INTO usage_series (id, kind, owner, ref, name) VALUES (1, 'linux', 1, '', 'media'), (2, 'guest', 4, '101', 'web');
		INSERT INTO usage_samples (series, at, cpu, memory, disk) VALUES (1, ?1, 1500, 250, 400), (2, ?1, 500, NULL, NULL)`,
		time.Now().Add(-time.Hour).Truncate(5*time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/api/v1/hosts/1/usage":                            `"name":"media","points":[[`,
		"/api/v1/hosts/1/usage?hours=168":                  `,1.5,0.25,0.4]]`,
		"/api/v1/proxmox/4/usage?show=guest&guest=101":     `,0.5,null,null]]`,
		"/api/v1/proxmox/4/usage?show=guest&guest=102":     `"series":[]`,
		"/api/v1/proxmox/4/usage":                          `"series":[]`,
		"/api/v1/proxmox/4/usage?show=storage&hours=168":   `"step":1800`,
		"/api/v1/proxmox/4/usage?hours=48":                 `Choose 24 hours or 7 days.`,
		"/api/v1/proxmox/4/usage?show=guest":               `Choose a guest.`,
		"/api/v1/proxmox/4/usage?show=everything&hours=24": `Choose nodes, storage or a guest.`,
	} {
		w := s.send("GET", path, "", cookie)
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: got %d %s, want %s in it", path, w.Code, w.Body, want)
		}
	}
}
