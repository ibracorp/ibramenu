package server

import (
	"net/http"
	"testing"
)

func TestDockerOnLinuxServers(t *testing.T) {
	s := newSite(t, nil)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	const (
		id      = "aaaaaaaaaaaa"
		gone    = `{"error":"This Linux server is not in the list any more."}`
		notID   = `{"error":"That is not the ID of a container."}`
		unread  = `{"error":"The request could not be read."}`
		digest  = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
		approve = `{"images":[{"image":"nginx:1.27","digest":"` + digest + `"}]}`
	)
	for _, call := range [][3]string{
		{"GET", "/api/v1/hosts/7/docker", ""}, {"GET", "/api/v1/hosts/7/docker/images", ""}, {"GET", "/api/v1/hosts/7/docker/networks", ""},
		{"GET", "/api/v1/hosts/7/docker/volumes", ""}, {"GET", "/api/v1/hosts/7/docker/image-updates", ""},
		{"GET", "/api/v1/hosts/7/docker/containers/" + id, ""}, {"GET", "/api/v1/hosts/7/docker/containers/" + id + "/log?lines=50", ""},
		{"POST", "/api/v1/hosts/7/docker/containers/" + id + "/actions", `{"action":"stop"}`},
		{"POST", "/api/v1/hosts/7/docker/projects/demo/actions", `{"action":"restart"}`},
		{"POST", "/api/v1/hosts/7/docker/projects/demo/update", approve},
	} {
		s.expect(s.send(call[0], call[1], call[2]), 401, `{"error":"Sign in first."}`)
		s.expect(s.send(call[0], call[1], call[2], signedIn), 404, gone)
	}
	// What is not an ID, an action or a project is refused before any server is asked.
	s.expect(s.send("GET", "/api/v1/hosts/7/docker/containers/demo-web-1", "", signedIn), 422, notID)
	s.expect(s.send("GET", "/api/v1/hosts/7/docker/containers/..%2Finfo/log", "", signedIn), 422, notID)
	s.expect(s.send("POST", "/api/v1/hosts/7/docker/containers/demo-web-1/actions", `{"action":"stop"}`, signedIn), 422, notID)
	s.expect(s.send("POST", "/api/v1/hosts/7/docker/containers/"+id+"/actions", `{"action":"kill"}`, signedIn), 422,
		`{"error":"Choose start, stop or restart."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/docker/containers/"+id+"/actions", `{"action":"stop","force":true}`, signedIn), 400, unread)
	s.expect(s.send("POST", "/api/v1/hosts/7/docker/projects/--all/actions", `{"action":"stop"}`, signedIn), 422,
		`{"error":"That is not the name of a Compose project."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/docker/projects/demo/update", `{"images":[{"image":"nginx:1.27","digest":"latest"}]}`, signedIn), 422,
		`{"error":"Choose at least one image, as the check for updates listed it."}`)
	s.expect(s.send("POST", "/api/v1/hosts/7/docker/projects/demo/update", `{"images":[],"pull":"always"}`, signedIn), 400, unread)
}
