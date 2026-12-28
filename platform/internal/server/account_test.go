package server

import (
	"net/http"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
)

func with(c *http.Cookie) func(*http.Request) { return func(r *http.Request) { r.AddCookie(c) } }

func TestChangePassword(t *testing.T) {
	s := newSite(t, site)
	here := s.setUp()
	w := s.send("POST", "/api/v1/session", `{"name":"Ada","password":"correct horse battery"}`)
	elsewhere := w.Result().Cookies()[0]

	const path = "/api/v1/account/password"
	s.expect(s.send("POST", path, `{"current":"correct horse battery","new":"a much better password"}`),
		401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", path, `{"current":"wrong","new":"a much better password"}`, with(here)),
		403, `{"error":"`+auth.ErrNotConfirmed.Error()+`"}`)
	s.expect(s.send("POST", path, `{"current":"correct horse battery","new":"short"}`, with(here)),
		422, `{"error":"`+auth.ErrPassword.Error()+`"}`)
	s.expect(s.send("POST", path, `{"current":"correct horse battery","new":"a much better password"}`, with(here)),
		200, `{}`)

	s.expect(s.send("GET", "/api/v1/session", "", with(here)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9"}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(elsewhere)), 200, `{"state":"signed-out"}`)
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Ada","password":"correct horse battery"}`),
		403, `{"error":"`+auth.ErrWrongPassword.Error()+`"}`)

	// Both the refused attempt and the change are in the audit log.
	var refused, done int
	err := s.db.QueryRow(`SELECT count(*) FILTER (WHERE result LIKE 'refused%'), count(*) FILTER (WHERE result = 'ok')
		FROM audit_log WHERE action = 'change password'`).Scan(&refused, &done)
	if err != nil || refused != 1 || done != 1 {
		t.Errorf("audit log: %d refused, %d done, error %v; want 1 and 1", refused, done, err)
	}
}
