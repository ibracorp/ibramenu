package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/hosts"
)

func TestActivityHasTheChangesOnLinuxServers(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.expect(s.send("GET", "/api/v1/activity/host-jobs", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/activity/host-jobs", "", signedIn), 200, `{"jobs":[],"more":false}`)

	// 60 changes on a server that has since been removed.
	for i := 1; i <= 60; i++ {
		if _, err := s.db.Exec(`INSERT INTO linux_jobs (host_id, host_name, user, action, subject, request, token, state, detail, output, started_at)
			VALUES (9, 'media', 'Ada', 'docker-restart', ?, '{}', ?, 'ok', 'Done.', 'a secret that a program printed', ?)`,
			"web-"+strconv.Itoa(i), "token-"+strconv.Itoa(i), i); err != nil {
			t.Fatal(err)
		}
	}
	var page struct {
		Jobs, HostJobs     []hosts.Job
		More, MoreHostJobs bool
	}
	read := func(path string) string {
		t.Helper()
		w := s.send("GET", path, "", signedIn)
		page.Jobs, page.HostJobs = nil, nil
		if err := json.Unmarshal(w.Body.Bytes(), &page); w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	// The first page of the actions brings the newest changes along.
	body := read("/api/v1/activity/jobs")
	if len(page.HostJobs) != 50 || !page.MoreHostJobs || page.HostJobs[0].Subject != "web-60" || page.HostJobs[0].HostName != "media" {
		t.Errorf("with the actions: %d, more %v", len(page.HostJobs), page.MoreHostJobs)
	}
	// What programs printed stays with the server's own list.
	if strings.Contains(body, "a secret") {
		t.Error("the history has what a program printed")
	}
	// Older pages of the actions do not repeat them.
	if body := read("/api/v1/activity/jobs?before=5"); strings.Contains(body, "hostJobs") {
		t.Errorf("an older page of actions has changes on Linux servers: %s", body)
	}
	read("/api/v1/activity/host-jobs?before=11")
	if len(page.Jobs) != 10 || page.More || page.Jobs[0].Subject != "web-10" || page.Jobs[9].Subject != "web-1" {
		t.Errorf("the older page: %d, more %v", len(page.Jobs), page.More)
	}
}
