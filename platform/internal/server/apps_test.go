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
		gone   = `{"error":"That Linux server has been removed."}`
		unread = `{"error":"Couldn't read the request."}`
		noApp  = `{"error":"That app isn't in the catalogue."}`
	)
	for _, call := range [][3]string{
		{"GET", "/api/v1/hosts/7/apps", ""}, {"GET", "/api/v1/hosts/7/apps/progress", ""},
		{"POST", "/api/v1/hosts/7/apps/sonarr/plan", `{"mode":"install"}`},
		{"POST", "/api/v1/hosts/7/apps/sonarr/remove", `{"deleteData":false}`},
		{"POST", "/api/v1/hosts/7/apps/sonarr/undo", `{"point":"20261229-070000","password":"correct horse battery"}`},
		{"POST", "/api/v1/hosts/7/apps/sonarr/points/20261229-070000/remove", `{"password":"correct horse battery"}`},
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
		`{"error":"The app's recipe has changed since this page was loaded. Reload the page and review what the app needs before you continue."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/plan", `{"mode":"run"}`, signedIn), 422, `{"error":"Choose install, update or take over."}`)
	// A request cannot carry a Compose file or anything else.
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/apply", `{"mode":"install","recipe":"","compose":"services: {}"}`, signedIn), 400, unread)

	// Deleting an app's data needs the password again.
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/remove", `{"deleteData":true}`, signedIn), 403, `{"error":"Incorrect password."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/remove", `{"deleteData":true,"password":"wrong"}`, signedIn), 403, `{"error":"Incorrect password."}`)

	// Only a restore point is named, never a path.
	const noPoint = `{"error":"That restore point no longer exists."}`
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/undo", `{"point":"../previous","password":"correct horse battery"}`, signedIn), 422, noPoint)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/sonarr/points/previous/remove", `{"password":"correct horse battery"}`, signedIn), 422, noPoint)
	s.expect(s.send("POST", "/api/v1/hosts/7/apps/evil/undo", `{"point":"20261229-070000","password":"correct horse battery"}`, signedIn), 422, noApp)
	// Undoing an update loses what the app saved since, and a deleted restore
	// point does not come back. Both need the password again.
	for _, path := range []string{"/api/v1/hosts/7/apps/sonarr/undo", "/api/v1/hosts/7/apps/sonarr/points/20261229-070000/remove"} {
		s.expect(s.send("POST", path, `{"password":"wrong"}`, signedIn), 403, `{"error":"Incorrect password."}`)
	}
}

func TestSeveralAppsAtOnce(t *testing.T) {
	s := newSite(t, nil)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	const gone = `{"error":"That Linux server has been removed."}`
	for _, call := range [][3]string{
		{"GET", "/api/v1/hosts/7/app-sets", ""},
		{"POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"sonarr"}]}`},
		{"POST", "/api/v1/hosts/7/app-sets/1/stop", ""},
	} {
		s.expect(s.send(call[0], call[1], call[2]), 401, `{"error":"Sign in first."}`)
	}
	// A server that never had a set says so with nothing.
	s.expect(s.send("GET", "/api/v1/hosts/7/app-sets", "", signedIn), 200, `{"set":null}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"sonarr"},{"id":"radarr"}]}`, signedIn), 404, gone)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets/1/stop", "", signedIn), 404, gone)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets/x/stop", "", signedIn), 404, gone)

	// What can't be installed together is refused before any server is asked.
	const count = `{"error":"Choose between 1 and 20 apps, each only once."}`
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[]}`, signedIn), 422, count)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"sonarr"},{"id":"sonarr"}]}`, signedIn), 422, count)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"evil"}]}`, signedIn), 422, `{"error":"That app isn't in the catalogue."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"sonarr","recipe":"0000"}]}`, signedIn), 422,
		`{"error":"The app's recipe has changed since this page was loaded. Reload the page and review what the app needs before you continue."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"unpackerr"}]}`, signedIn), 422,
		`{"error":"Unpackerr needs settings that only you can enter, so it can't be installed together with others. Install it on its own."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"npm"},{"id":"traefik"}]}`, signedIn), 422,
		`{"error":"Traefik needs settings that only you can enter, so it can't be installed together with others. Install it on its own."}`)
	// A set takes default settings only: nothing else can come with it.
	s.expect(s.send("POST", "/api/v1/hosts/7/app-sets", `{"apps":[{"id":"sonarr","values":{"WEB_PORT":"1"}}]}`, signedIn), 400, `{"error":"Couldn't read the request."}`)

	answer := s.send("GET", "/api/v1/catalogue", "", signedIn)
	if body := answer.Body.String(); !strings.Contains(body, `"bundles":[{"id":"media","name":"Media server"`) {
		t.Errorf("the catalogue has no bundles: %.300s", body)
	}
}
