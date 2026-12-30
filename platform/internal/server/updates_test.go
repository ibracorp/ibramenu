package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/updates"
)

// An administrator is told about a newer version. Other people are not:
// they can't install it.
func TestNewerVersionInSession(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"tag_name":"v9.9.10"}]`))
	}))
	defer github.Close()
	checker := updates.NewFrom("9.9.9", github.URL)
	s := newSite(t, site, WithUpdates(checker))
	admin := s.setUp()
	viewer := s.person(admin, "Vera", auth.Viewer)

	// Nothing is known before the first check.
	s.expect(s.send("GET", "/api/v1/session", "", with(admin)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new"}`)
	if err := checker.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.expect(s.send("GET", "/api/v1/session", "", with(admin)), 200,
		`{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new","update":{"version":"9.9.10","url":"https://github.com/ibracorp/ibramenu/releases/tag/v9.9.10"}}`)
	s.expect(s.send("GET", "/api/v1/session", "", with(viewer)), 200, `{"state":"signed-in","name":"Vera","version":"9.9.9","role":"viewer","tour":"new"}`)
	// Someone who is not signed in learns nothing about the installation.
	s.expect(s.send("GET", "/api/v1/session", ""), 200, `{"state":"signed-out"}`)
}
