package server

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
)

const adasPassword = `"password":"correct horse battery"`

// person adds an account through the API and signs it in.
func (s testSite) person(admin *http.Cookie, name string, role auth.Role) *http.Cookie {
	s.t.Helper()
	w := s.send("POST", "/api/v1/people", `{"name":"`+name+`","role":"`+string(role)+`","newPassword":"a password for them",`+adasPassword+`}`, with(admin))
	if w.Code != 200 {
		s.t.Fatalf("add %s: %d %s", name, w.Code, w.Body)
	}
	w = s.send("POST", "/api/v1/session", `{"name":"`+name+`","password":"a password for them"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"role":"`+string(role)+`"`) {
		s.t.Fatalf("sign in as %s: %d %s", name, w.Code, w.Body)
	}
	return w.Result().Cookies()[0]
}

// What a viewer and an operator may change. Anything else that isn't a GET
// is for administrators. A new address that changes something has to be
// added here on purpose before one of them may use it.
var (
	viewerChanges = []string{
		"POST /api/v1/account/password",
		"POST /api/v1/account/recovery-codes",
		"POST /api/v1/account/two-factor",
		"POST /api/v1/account/two-factor/off",
		"POST /api/v1/account/two-factor/setup",
		"PUT /api/v1/tour", // only their own: whether the tour still opens for them
	}
	operatorChanges = []string{
		"POST /api/v1/hosts/{id}/apps/{app}/apply", // updates only: see TestOperatorLimits
		"POST /api/v1/hosts/{id}/apps/{app}/plan",
		"POST /api/v1/hosts/{id}/apps/{app}/undo",
		"POST /api/v1/hosts/{id}/docker/containers/{container}/actions",
		"POST /api/v1/hosts/{id}/docker/images/remove",
		"POST /api/v1/hosts/{id}/docker/projects/{project}/actions",
		"POST /api/v1/hosts/{id}/docker/projects/{project}/update",
		"POST /api/v1/hosts/{id}/power",
		"POST /api/v1/hosts/{id}/services/{unit}/restart",
		"POST /api/v1/hosts/{id}/updates/fetch",
		"POST /api/v1/hosts/{id}/updates/finish",
		"POST /api/v1/hosts/{id}/updates/install",
		"POST /api/v1/patch-runs",
		"POST /api/v1/patch-runs/{id}/stop",
		"POST /api/v1/proxmox/{id}/guests/{guest}/actions", // not what can't be undone: see TestOperatorLimits
		"POST /api/v1/proxmox/{id}/jobs/{job}/stop",        // a backup only: see TestStopAJob
		"POST /api/v1/schedules/{id}/run",
	}
	// What only an administrator may read.
	adminReads = []string{
		"GET /api/v1/backup",
		"GET /api/v1/backup-servers/{id}/certificate",
		"GET /api/v1/backup/saved/{name}",
		"GET /api/v1/diagnostics",
		"GET /api/v1/people",
		"GET /api/v1/proxmox/{id}/certificate",
		"GET /api/v1/proxmox/{id}/create-options",
		"GET /api/v1/proxmox/{id}/guests/{guest}/size",
		"GET /api/v1/proxmox/{id}/nodes/{node}/templates",
	}
)

func TestWhoMayChangeWhat(t *testing.T) {
	s := newSite(t, site)
	var viewer, operator, reads []string
	for _, route := range s.server.routes {
		get := strings.HasPrefix(route.pattern, "GET ")
		switch {
		case get && route.role == auth.Admin:
			reads = append(reads, route.pattern)
		case get && route.role != auth.Viewer:
			t.Errorf("%s needs %s: reading is for viewers or for administrators", route.pattern, route.role)
		case !get && route.role == auth.Viewer:
			viewer = append(viewer, route.pattern)
		case !get && route.role == auth.Operator:
			operator = append(operator, route.pattern)
		case route.role != auth.Admin && route.role != auth.Viewer:
			t.Errorf("%s has the role %q, which doesn't exist", route.pattern, route.role)
		}
	}
	for _, tt := range []struct {
		what      string
		got, want []string
	}{{"a viewer may change", viewer, viewerChanges}, {"an operator may change", operator, operatorChanges}, {"only an administrator may read", reads, adminReads}} {
		slices.Sort(tt.got)
		if !slices.Equal(tt.got, tt.want) {
			t.Errorf("%s:\n%s\nwant:\n%s", tt.what, strings.Join(tt.got, "\n"), strings.Join(tt.want, "\n"))
		}
	}
}

// Every address is asked for as each role. A role that isn't enough is
// refused before the request is even read.
func TestRolesOnEveryRoute(t *testing.T) {
	s := newSite(t, site)
	admin := s.setUp()
	cookies := map[auth.Role]*http.Cookie{
		auth.Admin:    admin,
		auth.Operator: s.person(admin, "Olga", auth.Operator),
		auth.Viewer:   s.person(admin, "Vik", auth.Viewer),
	}
	if len(s.server.routes) < 90 {
		t.Fatalf("only %d addresses are listed", len(s.server.routes))
	}
	placeholder := regexp.MustCompile(`\{[^}]+\}`)
	for _, route := range s.server.routes {
		method, path, _ := strings.Cut(route.pattern, " ")
		path = placeholder.ReplaceAllString(path, "1")
		if w := s.send(method, path, ""); w.Code != 401 {
			t.Errorf("%s without signing in: %d, want 401", route.pattern, w.Code)
		}
		for role, cookie := range cookies {
			// The body is not valid on purpose: no handler gets far enough to change anything.
			w := s.send(method, path, "", with(cookie))
			refused := w.Code == 403 && strings.Contains(w.Body.String(), "Ask an administrator.")
			if allowed := role.Allows(route.role); allowed == refused {
				t.Errorf("%s as %s: %d %s; allowed should be %v", route.pattern, role, w.Code, strings.TrimSpace(w.Body.String()), allowed)
			}
		}
	}
	// An address that doesn't exist says so to everyone who is signed in.
	s.expect(s.send("POST", "/api/v1/nothing", "", with(cookies[auth.Viewer])), 404, `{"error":"Not found."}`)
}

func TestOperatorLimits(t *testing.T) {
	s := newSite(t, site)
	admin := s.setUp()
	operator := s.person(admin, "Olga", auth.Operator)
	refused := func(what string) string {
		return `{"error":"Your account is an operator, so it can't ` + what + `. Ask an administrator."}`
	}

	// Snapshots: taking one is fine, what can't be undone isn't. The password doesn't help.
	const guest = "/api/v1/proxmox/1/guests/100/actions"
	for _, action := range []string{"rollback", "delete-snapshot"} {
		s.expect(s.send("POST", guest, `{"action":"`+action+`","snapshot":"clean","confirm":"docker","password":"a password for them"}`, with(operator)),
			403, refused("roll back or delete snapshots"))
	}
	for _, action := range []string{"start", "shutdown", "reboot", "stop", "snapshot", "backup"} {
		// There is no Proxmox server, which is as far as the request has to get.
		if w := s.send("POST", guest, `{"action":"`+action+`","snapshot":"clean"}`, with(operator)); w.Code == 403 || w.Code < 400 {
			t.Errorf("%s as an operator: %d %s, want it to get as far as the missing server", action, w.Code, w.Body)
		}
	}

	// Apps: an update that keeps the settings is fine.
	const app = "/api/v1/hosts/1/apps/jellyfin/apply"
	for _, body := range []string{
		`{"mode":"install","recipe":"x"}`,
		`{"mode":"adopt","recipe":"x"}`,
		`{"mode":"","recipe":"x"}`,
		`{"mode":"update","recipe":"x","values":{"PORT":"8097"}}`,
	} {
		s.expect(s.send("POST", app, body, with(operator)), 403, refused("install apps or change their settings"))
	}
	// Neither gets further than the recipe, which is far enough.
	if w := s.send("POST", app, `{"mode":"update","recipe":"x"}`, with(operator)); w.Code == 403 || w.Code < 400 {
		t.Errorf("an update as an operator: %d %s, want it to get as far as the recipe", w.Code, w.Body)
	}
	if w := s.send("POST", app, `{"mode":"install","recipe":"x"}`, with(admin)); w.Code == 403 || w.Code < 400 {
		t.Errorf("an install as an administrator: %d %s, want it to get as far as the recipe", w.Code, w.Body)
	}

	// Each refused change is in the audit log, under the operator's name.
	var traces int
	if err := s.db.QueryRow(`SELECT count(*) FROM audit_log WHERE user = 'Olga' AND result = 'refused: the account is an operator'`).Scan(&traces); err != nil || traces != 6 {
		t.Errorf("%d refusals in the audit log, %v; want 6", traces, err)
	}

	// A very long address doesn't fill the log: only its start is kept.
	s.expect(s.send("DELETE", "/api/v1/hosts/"+strings.Repeat("9", 5000), "", with(operator)), 403, refused("do that"))
	var longest int
	if err := s.db.QueryRow(`SELECT max(length(action)) FROM audit_log WHERE user = 'Olga'`).Scan(&longest); err != nil || longest > 250 {
		t.Errorf("the longest refused address in the audit log has %d characters, %v; want at most 250", longest, err)
	}
}

func TestPeople(t *testing.T) {
	s := newSite(t, site)
	admin := s.setUp()
	viewer := s.person(admin, "Vik", auth.Viewer)

	// Only an administrator sees or changes the accounts.
	s.expect(s.send("GET", "/api/v1/people", "", with(viewer)), 403, `{"error":"Your account is a viewer, so it can't do that. Ask an administrator."}`)
	s.expect(s.send("PUT", "/api/v1/people/2/role", `{"role":"admin","password":"a password for them"}`, with(viewer)),
		403, `{"error":"Your account is a viewer, so it can't do that. Ask an administrator."}`)

	// Every change asks for the administrator's own password.
	for _, tt := range []struct{ method, path, body string }{
		{"POST", "/api/v1/people", `{"name":"Eve","role":"admin","newPassword":"a password for them","password":"wrong"}`},
		{"PUT", "/api/v1/people/2/role", `{"role":"admin","password":"wrong"}`},
		{"POST", "/api/v1/people/2/password", `{"newPassword":"another password","password":"wrong"}`},
		{"POST", "/api/v1/people/2/remove", `{}`},
	} {
		s.expect(s.send(tt.method, tt.path, tt.body, with(admin)), 403, `{"error":"`+auth.ErrNotConfirmed.Error()+`"}`)
	}

	s.expect(s.send("POST", "/api/v1/people", `{"name":"vik","role":"viewer","newPassword":"a password for them",`+adasPassword+`}`, with(admin)),
		409, `{"error":"`+auth.ErrNameTaken.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/people", `{"name":"Eve","role":"root","newPassword":"a password for them",`+adasPassword+`}`, with(admin)),
		422, `{"error":"`+auth.ErrRole.Error()+`"}`)
	s.expect(s.send("PUT", "/api/v1/people/1/role", `{"role":"viewer",`+adasPassword+`}`, with(admin)), 409, `{"error":"`+auth.ErrOwnRole.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/people/1/remove", `{`+adasPassword+`}`, with(admin)), 409, `{"error":"`+auth.ErrOwnRemove.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/people/9/remove", `{`+adasPassword+`}`, with(admin)), 404, `{"error":"`+auth.ErrNoUser.Error()+`"}`)

	// A new role counts at once, in the session that is already open.
	s.expect(s.send("POST", "/api/v1/patch-runs", `{}`, with(viewer)), 403, `{"error":"Your account is a viewer, so it can't do that. Ask an administrator."}`)
	if w := s.send("PUT", "/api/v1/people/2/role", `{"role":"operator",`+adasPassword+`}`, with(admin)); w.Code != 200 || !strings.Contains(w.Body.String(), `"role":"operator"`) {
		t.Fatalf("change the role: %d %s", w.Code, w.Body)
	}
	s.expect(s.send("GET", "/api/v1/session", "", with(viewer)), 200, `{"state":"signed-in","name":"Vik","version":"9.9.9","role":"operator","tour":"new"}`)
	if w := s.send("POST", "/api/v1/patch-runs", `{}`, with(viewer)); w.Code == 403 {
		t.Errorf("the new operator is still refused: %s", w.Body)
	}

	if w := s.send("GET", "/api/v1/people", "", with(admin)); w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Ada","role":"admin","twoFactor":false`) ||
		!strings.Contains(w.Body.String(), `"name":"Vik","role":"operator"`) || strings.Contains(w.Body.String(), "hash") {
		t.Errorf("the list of people: %d %s", w.Code, w.Body)
	}

	// A reset and a removal both end the person's session.
	s.expect(s.send("POST", "/api/v1/people/2/password", `{"newPassword":"another password",`+adasPassword+`}`, with(admin)), 200, `{}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(viewer)), 200, `{"state":"signed-out"}`)
	w := s.send("POST", "/api/v1/session", `{"name":"Vik","password":"another password"}`)
	if w.Code != 200 {
		t.Fatalf("sign in after the reset: %d %s", w.Code, w.Body)
	}
	again := w.Result().Cookies()[0]
	s.expect(s.send("POST", "/api/v1/people/2/remove", `{`+adasPassword+`}`, with(admin)), 200, `{}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(again)), 200, `{"state":"signed-out"}`)
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Vik","password":"another password"}`), 403, `{"error":"`+auth.ErrWrongPassword.Error()+`"}`)

	var done int
	if err := s.db.QueryRow(`SELECT count(*) FROM audit_log WHERE user = 'Ada' AND result = 'ok' AND action IN
		('add an account', 'change a role', 'reset a password', 'remove an account')`).Scan(&done); err != nil || done != 4 {
		t.Errorf("%d account changes in the audit log, %v; want 4", done, err)
	}
}

// An administrator who uses two-factor codes gives one for every change to
// the accounts, so a stolen password alone can't hand out access.
func TestPeopleChangesNeedTheTwoFactorCode(t *testing.T) {
	s := newSite(t, site)
	admin := s.setUp()
	vik := s.person(admin, "Vik", auth.Viewer)
	var setup auth.TwoFactorSetup
	json.Unmarshal(s.send("POST", "/api/v1/account/two-factor/setup", `{`+adasPassword+`}`, with(admin)).Body.Bytes(), &setup)
	var on struct{ RecoveryCodes []string }
	json.Unmarshal(s.send("POST", "/api/v1/account/two-factor", `{"code":"`+appCode(t, setup.Secret, 0)+`"}`, with(admin)).Body.Bytes(), &on)
	if len(on.RecoveryCodes) < 4 {
		t.Fatal("two-factor codes are not on")
	}
	wrong := `{"error":"` + auth.ErrWrongTwoFactor.Error() + `"}`
	changes := []struct{ method, path, body string }{
		{"POST", "/api/v1/people", `"name":"Eve","role":"admin","newPassword":"a password for them",`},
		{"PUT", "/api/v1/people/2/role", `"role":"admin",`},
		{"POST", "/api/v1/people/2/password", `"newPassword":"another password",`},
		{"POST", "/api/v1/people/2/remove", ``},
	}
	// The right password without a code changes nothing.
	for _, change := range changes {
		s.expect(s.send(change.method, change.path, `{`+change.body+adasPassword+`}`, with(admin)), 403, wrong)
	}
	s.expect(s.send("GET", "/api/v1/session", "", with(vik)), 200, `{"state":"signed-in","name":"Vik","version":"9.9.9","role":"viewer","tour":"new"}`)
	var people int
	if err := s.db.QueryRow("SELECT count(*) FROM users").Scan(&people); err != nil || people != 2 {
		t.Errorf("%d accounts, %v; want 2", people, err)
	}
	// With a code each of them works. A code only works once, so each gets its own.
	for i, change := range changes {
		if w := s.send(change.method, change.path, `{`+change.body+adasPassword+`,"code":"`+on.RecoveryCodes[i]+`"}`, with(admin)); w.Code != 200 {
			t.Errorf("%s %s with a code: %d %s", change.method, change.path, w.Code, w.Body)
		}
	}
}

// The trouble this guards against: every refused change is a line in the
// audit log, a viewer can cause as many as they like, and the lines that
// matter are buried.
func TestRefusedRequestsDoNotFillTheAuditLog(t *testing.T) {
	s := newSite(t, site)
	admin := s.setUp()
	viewer := s.person(admin, "Vik", auth.Viewer)
	operator := s.person(admin, "Olga", auth.Operator)
	for range refusalsListed + 30 {
		s.send("POST", "/api/v1/people", `{}`, with(viewer))
	}
	s.send("POST", "/api/v1/people", `{}`, with(operator))
	count := func(where string) int {
		t.Helper()
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE " + where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(`user = 'Vik' AND action = 'use POST /api/v1/people'`); got != refusalsListed {
		t.Errorf("%d refused requests of the viewer are listed, want %d", got, refusalsListed)
	}
	if got := count(`user = 'Vik' AND action = 'use what the account may not' AND result = 'refused: more than 20 refused requests in 10 minutes. The rest is in the server''s log for now.'`); got != 1 {
		t.Errorf("%d lines say that more follow, want 1", got)
	}
	// Each account is counted by itself: one can't hide what another does.
	if got := count(`user = 'Olga' AND action = 'use POST /api/v1/people'`); got != 1 {
		t.Errorf("%d refused requests of the operator are listed, want 1", got)
	}

	var f refusals
	now := time.Now()
	for n := range refusalsListed + 2 {
		if listed, first := f.next(7, now); listed != (n < refusalsListed) || first != (n == refusalsListed) {
			t.Errorf("request %d: listed %v, first %v", n+1, listed, first)
		}
	}
	if listed, _ := f.next(7, now.Add(refusalsEvery)); !listed {
		t.Error("ten minutes later, a refused request is not listed again")
	}
	if len(f.counts) != 1 {
		t.Errorf("%d counts are kept, want 1", len(f.counts))
	}
}
