package server

import (
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
)

func TestTour(t *testing.T) {
	s := newSite(t, site)
	admin := s.setUp()
	const nothing = `[{"id":"server","done":false},{"id":"two-factor","done":false},{"id":"schedule","done":false},{"id":"alerts","done":false},{"id":"backup","done":false}]`

	// A new installation: the tour opens, and nothing is set up yet.
	s.expect(s.send("GET", "/api/v1/tour", "", with(admin)), 200, `{"state":"new","steps":`+nothing+`}`)

	// Added now: once Ada has two-factor codes, adding someone asks for one.
	viewer := s.person(admin, "Vik", auth.Viewer)

	// Each step is ticked by what is really there, not by the tour.
	s.addHost("docker", "pin-1", `{"hostname":"docker"}`)
	for _, change := range []string{
		`UPDATE users SET totp_secret = x'00' WHERE name = 'Ada'`,
		`INSERT INTO alert_channels (name, kind, events, created_by, created_at) VALUES ('Discord', 'discord', 'check', 'Ada', 1)`,
		`INSERT INTO audit_log (at, user, action, target, result) VALUES (1, 'Ada', 'download a backup', 'IBRAMENU', 'failed')`,
	} {
		if _, err := s.db.ExecContext(t.Context(), change); err != nil {
			t.Fatal(err)
		}
	}
	const some = `[{"id":"server","done":true},{"id":"two-factor","done":true},{"id":"schedule","done":false},{"id":"alerts","done":true},{"id":"backup","done":false}]`
	s.expect(s.send("PUT", "/api/v1/tour", `{"state":"guide"}`, with(admin)), 200, `{"state":"guide","steps":`+some+`}`)
	s.expect(s.send("GET", "/api/v1/tour", "", with(admin)), 200, `{"state":"guide","steps":`+some+`}`)

	// Someone who can't set anything up gets the tour without the list, and
	// their tour is their own.
	s.expect(s.send("GET", "/api/v1/tour", "", with(viewer)), 200, `{"state":"new","steps":[]}`)
	s.expect(s.send("PUT", "/api/v1/tour", `{"state":"done"}`, with(viewer)), 200, `{"state":"done","steps":[]}`)
	s.expect(s.send("GET", "/api/v1/tour", "", with(admin)), 200, `{"state":"guide","steps":`+some+`}`)

	// It can be taken again, and only the three states exist.
	s.expect(s.send("PUT", "/api/v1/tour", `{"state":"new"}`, with(viewer)), 200, `{"state":"new","steps":[]}`)
	s.expect(s.send("PUT", "/api/v1/tour", `{"state":"later"}`, with(viewer)), 422, `{"error":"The tour can be new, guide or done."}`)
	s.expect(s.send("GET", "/api/v1/tour", ""), 401, `{"error":"Sign in first."}`)

	// The session says whether the tour opens, and leaves it out once it is over.
	s.expect(s.send("GET", "/api/v1/session", "", with(admin)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"guide"}`)
	s.expect(s.send("PUT", "/api/v1/tour", `{"state":"done"}`, with(admin)), 200, `{"state":"done","steps":`+some+`}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(admin)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin"}`)

	// A preference isn't worth a line in the audit log.
	var lines int
	if err := s.db.QueryRowContext(t.Context(), "SELECT count(*) FROM audit_log WHERE action LIKE '%tour%'").Scan(&lines); err != nil || lines != 0 {
		t.Errorf("%d lines about the tour in the audit log, %v", lines, err)
	}
}
