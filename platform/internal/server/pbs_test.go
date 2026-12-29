package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/pbs/pbstest"
)

func TestBackupServers(t *testing.T) {
	s := newSite(t, site)
	fake := pbstest.New()
	t.Cleanup(fake.Close)
	now := time.Now().Unix()
	fake.Set(func(f *pbstest.Server) {
		f.Stores = []pbstest.Store{{Name: "tank", Usage: map[string]any{"total": 1000, "used": 400, "avail": 600},
			Snapshots: map[string][]map[string]any{"": {
				{"backup-type": "vm", "backup-id": "101", "backup-time": now - 60, "files": []any{}, "size": 5, "comment": "web",
					"verification": map[string]any{"state": "ok", "upid": pbstest.UPID("verify", "tank", now-30)}},
			}}}}
		f.VerifyJobs = []map[string]any{{"id": "v", "store": "tank", "schedule": "daily"}}
	})

	for _, request := range [][2]string{{"GET", "/api/v1/backup-servers"}, {"POST", "/api/v1/backup-servers"}, {"DELETE", "/api/v1/backup-servers/1"},
		{"GET", "/api/v1/backup-servers/1/overview"}, {"GET", "/api/v1/backup-servers/1/datastores/tank/backups"}} {
		s.expect(s.send(request[0], request[1], "{}"), 401, `{"error":"Sign in first."}`)
	}
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.expect(s.send("GET", "/api/v1/backup-servers", "", signedIn), 200, `{"connections":[]}`)

	add := func(secret, more string) string {
		return fmt.Sprintf(`{"address":%q,"tokenId":%q,"secret":%q%s}`, fake.Address(), pbstest.TokenID, secret, more)
	}
	s.expect(s.send("POST", "/api/v1/backup-servers", add(pbstest.Secret, ""), signedIn), 200,
		`{"state":"confirm-certificate","fingerprint":"`+fake.Fingerprint()+`"}`)
	confirmed := `,"fingerprint":"` + fake.Fingerprint() + `"`
	s.expect(s.send("POST", "/api/v1/backup-servers", add("wrong-SECRET", confirmed), signedIn), 422,
		`{"error":"Proxmox Backup Server rejected the token. Check the token ID and secret."}`)
	fake.Set(func(f *pbstest.Server) {
		f.Rights = map[string]map[string]bool{"/": {"Datastore.Audit": true, "Datastore.Modify": true}}
	})
	s.expect(s.send("POST", "/api/v1/backup-servers", add(pbstest.Secret, confirmed), signedIn), 200,
		`{"state":"confirm-rights","rights":["Datastore.Modify"]}`)
	fake.Set(func(f *pbstest.Server) { f.Rights = pbstest.Audit() })
	connection := fmt.Sprintf(`{"id":1,"address":%q,"tokenId":%q,"fingerprint":%q,"version":"4.1.2"}`, fake.Address(), pbstest.TokenID, fake.Fingerprint())
	s.expect(s.send("POST", "/api/v1/backup-servers", add(pbstest.Secret, confirmed), signedIn), 200, `{"state":"connected","connection":`+connection+`}`)
	s.expect(s.send("POST", "/api/v1/backup-servers", add(pbstest.Secret, confirmed), signedIn), 409,
		`{"error":"This Proxmox Backup Server is already connected."}`)
	// The list never holds the secret.
	s.expect(s.send("GET", "/api/v1/backup-servers", "", signedIn), 200, `{"connections":[`+connection+`]}`)

	w := s.send("GET", "/api/v1/backup-servers/1/overview", "", signedIn)
	var overview struct {
		Datastores []struct {
			Name        string
			Total, Used int64
			VerifyJobs  []struct{ ID string }
		}
		Findings    []any
		FailedTasks []any
	}
	if err := json.Unmarshal(w.Body.Bytes(), &overview); err != nil || w.Code != 200 || len(overview.Datastores) != 1 ||
		overview.Datastores[0].Name != "tank" || overview.Datastores[0].Used != 400 || len(overview.Datastores[0].VerifyJobs) != 1 ||
		overview.Findings == nil || overview.FailedTasks == nil {
		t.Errorf("the overview is %d %s", w.Code, w.Body)
	}
	w = s.send("GET", "/api/v1/backup-servers/1/datastores/tank/backups", "", signedIn)
	if got := w.Body.String(); w.Code != 200 || !strings.Contains(got, `"kind":"vm","id":"101","note":"web","count":1`) || !strings.Contains(got, `"verify":"ok"`) {
		t.Errorf("the backups are %d %s", w.Code, got)
	}
	s.expect(s.send("GET", "/api/v1/backup-servers/1/datastores/gone/backups", "", signedIn), 404, `{"error":"That datastore no longer exists on the server."}`)
	s.expect(s.send("GET", "/api/v1/backup-servers/9/overview", "", signedIn), 404, `{"error":"This connection no longer exists."}`)
	s.expect(s.send("GET", "/api/v1/backup-servers/x/overview", "", signedIn), 404, `{"error":"This connection no longer exists."}`)

	s.expect(s.send("DELETE", "/api/v1/backup-servers/1", "", signedIn), 200, `{}`)
	s.expect(s.send("DELETE", "/api/v1/backup-servers/1", "", signedIn), 404, `{"error":"This connection no longer exists."}`)

	var audit string
	if err := s.db.QueryRow("SELECT group_concat(user || ' ' || action || ' [' || target || '] ' || result, '; ') FROM audit_log WHERE action LIKE '%Backup Server'").Scan(&audit); err != nil {
		t.Fatal(err)
	}
	want := "Ada connect Proxmox Backup Server [] failed: Proxmox Backup Server rejected the token. Check the token ID and secret.; " +
		"Ada connect Proxmox Backup Server [" + fake.Address() + "] ok; " +
		"Ada connect Proxmox Backup Server [] failed: This Proxmox Backup Server is already connected.; " +
		"Ada remove Proxmox Backup Server [" + fake.Address() + "] ok"
	if audit != want {
		t.Errorf("the audit log says %q, want %q", audit, want)
	}
	if strings.Contains(audit, "SECRET") || fake.Changes != 0 {
		t.Errorf("a secret was logged, or the server was asked to change something (%d times)", fake.Changes)
	}
}
