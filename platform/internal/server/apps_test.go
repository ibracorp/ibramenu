package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestAppsOnLinuxServers(t *testing.T) {
	s := newSite(t, nil)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	const (
		gone   = `{"error":"This Linux server is not in the list any more."}`
		unread = `{"error":"The request could not be read."}`
		noApp  = `{"error":"The catalogue has no such app."}`
	)
	for _, call := range [][3]string{
		{"GET", "/api/v1/hosts/7/apps", ""}, {"GET", "/api/v1/hosts/7/apps/progress", ""},
		{"POST", "/api/v1/hosts/7/apps/sonarr/plan", `{"mode":"install"}`},
		{"POST", "/api/v1/hosts/7/apps/sonarr/remove", `{"deleteData":false}`},
	} {
		s.expect(s.send(call[0], call[1], call[2]), 401, `{"error":"Sign in first."}`)
		s.expect(s.send(call[0], call[1], call[2], signedIn), 404, gone)
	}
	s.expect(s.send("GET", "/api/v1/catalogue", ""), 401, `{"error":"Sign in first."}`)
	answer := s.send("GET", "/api/v1/catalogue", "", signedIn)
	if body := answer.Body.String(); answer.Code != 200 || !strings.Contains(body, `"id":"sonarr"`) || !strings.Contains(body, `"type":"docker-socket"`) {
		t.Errorf("catalogue: %d %.300s", answer.Code, body)
	}

	// What is not in the catalogue, or not the recipe that was shown, is
	// refused before any server is asked.
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/evil/plan", `{"mode":"install"}`, signedIn), 422, noApp)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/evil/apply", `{"mode":"install","recipe":""}`, signedIn), 422, noApp)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/evil/remove", `{}`, signedIn), 422, noApp)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/apply", `{"mode":"install","recipe":"0000"}`, signedIn), 422,
		`{"error":"The app's recipe has changed since this page was loaded. Load the page again and look at what the app needs before you go on."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/plan", `{"mode":"run"}`, signedIn), 422, `{"error":"Choose install, update or take over."}`)
	// A request cannot carry a Compose file or anything else.
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/apply", `{"mode":"install","recipe":"","compose":"services: {}"}`, signedIn), 400, unread)

	// Deleting an app's data needs the password again.
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/remove", `{"deleteData":true}`, signedIn), 403, `{"error":"The password is not right."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/remove", `{"deleteData":true,"password":"wrong"}`, signedIn), 403, `{"error":"The password is not right."}`)
}
