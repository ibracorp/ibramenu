package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/backup"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
)

// backupSite is a site that can back up and restore. restarts counts how
// often it asked to be started again.
func backupSite(t *testing.T) (testSite, chan struct{}) {
	t.Helper()
	restarts := make(chan struct{}, 4)
	s := newSite(t, site, func(srv *server) {
		srv.restart = func() { restarts <- struct{}{} }
	})
	s.server.backupPaths = backup.Paths{DataDir: s.dir, KeyFile: filepath.Join(s.dir, "secret.key")}
	return s, restarts
}

// form sends fields and then a file, the way the web interface does.
func (s testSite) form(path string, cookie *http.Cookie, file []byte, fields ...string) *httptest.ResponseRecorder {
	s.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for i := 0; i < len(fields); i += 2 {
		form.WriteField(fields[i], fields[i+1])
	}
	if file != nil {
		part, _ := form.CreateFormFile("file", "backup.ibramenu")
		part.Write(file)
	}
	form.Close()
	r := httptest.NewRequest("POST", path, &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

func asked(restarts chan struct{}) bool {
	select {
	case <-restarts:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

func TestBackupAndRestore(t *testing.T) {
	s, restarts := backupSite(t)
	cookie := s.setUp()
	with := func(r *http.Request) { r.AddCookie(cookie) }

	s.expect(s.send("POST", "/api/v1/backup", `{"password":"correct horse battery","passphrase":"a backup password"}`), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", "/api/v1/backup", `{"password":"wrong","passphrase":"a backup password"}`, with), 403, `{"error":"Incorrect password."}`)
	s.expect(s.send("POST", "/api/v1/backup", `{"password":"correct horse battery","passphrase":"short"}`, with), 422,
		`{"error":"The backup password must be 12 to 256 characters."}`)

	w := s.send("POST", "/api/v1/backup", `{"password":"correct horse battery","passphrase":"a backup password"}`, with)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(w.Header().Get("Content-Disposition"), `attachment; filename="ibramenu-backup-`) ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("download: %d %v", w.Code, w.Header())
	}
	file := w.Body.Bytes()
	if !bytes.HasPrefix(file, []byte("IBRAMENU-BACKUP\n")) {
		t.Fatalf("the download is not a backup: %q", file[:min(len(file), 40)])
	}

	// A restore needs the account's password, the backup's password and a real backup.
	s.expect(s.form("/api/v1/restore", nil, file, "password", "correct horse battery", "code", "", "passphrase", "a backup password"), 401, `{"error":"Sign in first."}`)
	s.expect(s.form("/api/v1/restore", cookie, file, "password", "wrong", "code", "", "passphrase", "a backup password"), 403, `{"error":"Incorrect password."}`)
	s.expect(s.form("/api/v1/restore", cookie, file, "password", "correct horse battery", "code", "", "passphrase", "another password"), 422,
		`{"error":"Incorrect backup password, or the file is damaged."}`)
	s.expect(s.form("/api/v1/restore", cookie, []byte("holiday.jpg"), "password", "correct horse battery", "code", "", "passphrase", "a backup password"), 422,
		`{"error":"That file isn't an IBRAMENU backup."}`)
	s.expect(s.form("/api/v1/restore", cookie, nil, "password", "correct horse battery", "code", "", "passphrase", "a backup password"), 400,
		`{"error":"Choose a backup file first."}`)
	// The file before the passwords is not read.
	s.expect(s.form("/api/v1/restore", cookie, file), 400, `{"error":"Couldn't read the request."}`)
	if backup.Pending(s.server.backupPaths) {
		t.Fatal("a refused restore is waiting")
	}
	select {
	case <-restarts:
		t.Fatal("a refused restore asked for a restart")
	default:
	}

	w = s.form("/api/v1/restore", cookie, file, "password", "correct horse battery", "code", "", "passphrase", "a backup password")
	var answer struct {
		State, Version string
		Created        int64
	}
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != 200 || answer.State != "restarting" || answer.Version != "9.9.9" || answer.Created == 0 {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	if !backup.Pending(s.server.backupPaths) {
		t.Error("no restore is waiting")
	}
	if !asked(restarts) {
		t.Error("the restore did not ask for a restart")
	}

	var actions []string
	rows, err := s.db.Query("SELECT action || ': ' || result FROM audit_log WHERE action LIKE '%backup%' ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var line string
		rows.Scan(&line)
		actions = append(actions, line)
	}
	want := []string{
		"download a backup: refused: wrong password",
		"download a backup: ok",
		"restore a backup: refused: wrong password",
		"restore a backup: refused: Incorrect backup password, or the file is damaged.",
		"restore a backup: refused: That file isn't an IBRAMENU backup.",
		"restore a backup: ok, restarting",
	}
	if strings.Join(actions, "\n") != strings.Join(want, "\n") {
		t.Errorf("audit log:\n%s\nwant:\n%s", strings.Join(actions, "\n"), strings.Join(want, "\n"))
	}
}

func TestBackupNeedsTheTwoFactorCode(t *testing.T) {
	s, _ := backupSite(t)
	cookie := s.setUp()
	with := func(r *http.Request) { r.AddCookie(cookie) }
	var setup auth.TwoFactorSetup
	json.Unmarshal(s.send("POST", "/api/v1/account/two-factor/setup", `{"password":"correct horse battery"}`, with).Body.Bytes(), &setup)
	var on struct{ RecoveryCodes []string }
	json.Unmarshal(s.send("POST", "/api/v1/account/two-factor", `{"code":"`+appCode(t, setup.Secret, 0)+`"}`, with).Body.Bytes(), &on)
	if len(on.RecoveryCodes) == 0 {
		t.Fatal("two-factor codes are not on")
	}
	code := on.RecoveryCodes[0]

	s.expect(s.send("POST", "/api/v1/backup", `{"password":"correct horse battery","passphrase":"a backup password"}`, with), 403,
		`{"error":"`+auth.ErrWrongTwoFactor.Error()+`"}`)
	w := s.send("POST", "/api/v1/backup", `{"password":"correct horse battery","code":"`+code+`","passphrase":"a backup password"}`, with)
	if w.Code != 200 {
		t.Errorf("download with a recovery code: %d %s", w.Code, w.Body)
	}
}

func TestRestoreIntoANewInstallation(t *testing.T) {
	old, _ := backupSite(t)
	cookie := old.setUp()
	file := old.send("POST", "/api/v1/backup", `{"password":"correct horse battery","passphrase":"a backup password"}`,
		func(r *http.Request) { r.AddCookie(cookie) }).Body.Bytes()

	fresh, restarts := backupSite(t)
	fresh.expect(fresh.form("/api/v1/setup/restore", nil, file, "code", "AAAA-BBBB-CCCC", "passphrase", "a backup password"), 403,
		`{"error":"That setup code is incorrect. Use the latest one in the server's log."}`)
	if backup.Pending(fresh.server.backupPaths) {
		t.Fatal("a restore without the setup code is waiting")
	}
	w := fresh.form("/api/v1/setup/restore", nil, file, "code", fresh.setupCode, "passphrase", "a backup password")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"restarting"`) {
		t.Fatalf("restore at setup: %d %s", w.Code, w.Body)
	}
	if !backup.Pending(fresh.server.backupPaths) || !asked(restarts) {
		t.Error("the restore is not waiting for a restart")
	}

	// Once there is an account, the setup code no longer opens this door.
	old.expect(old.form("/api/v1/setup/restore", nil, file, "code", old.setupCode, "passphrase", "a backup password"), 409,
		`{"error":"IBRAMENU is already set up. Sign in instead."}`)
}

func TestNoBackupsWithoutARestart(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	with := func(r *http.Request) { r.AddCookie(cookie) }
	s.expect(s.send("GET", "/api/v1/backup", "", with), 200, `{"available":false}`)
	s.expect(s.send("POST", "/api/v1/backup", `{"password":"correct horse battery","passphrase":"a backup password"}`, with), 404,
		`{"error":"Backups aren't available here."}`)
}

func TestScheduledBackups(t *testing.T) {
	s, _ := backupSite(t)
	cookie := s.setUp()
	with := func(r *http.Request) { r.AddCookie(cookie) }
	const plan = `"enabled":true,"days":[1,4],"time":"02:30","zone":"Australia/Sydney","keep":3`

	// Without the scheduler there is nothing to plan.
	s.expect(s.send("PUT", "/api/v1/backup/schedule", `{`+plan+`,"password":"correct horse battery","passphrase":"a backup password"}`, with), 404,
		`{"error":"Backups aren't available here."}`)
	s.expect(s.send("GET", "/api/v1/backup", "", with), 200, `{"available":true}`)

	box, err := secrets.Load(s.server.backupPaths.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(s.dir, "elsewhere")
	s.server.scheduled = backup.NewScheduler(s.db, box, s.server.backupPaths, folder, "9.9.9")

	s.expect(s.send("PUT", "/api/v1/backup/schedule", `{`+plan+`,"password":"correct horse battery","passphrase":"a backup password"}`), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("PUT", "/api/v1/backup/schedule", `{`+plan+`,"password":"wrong","passphrase":"a backup password"}`, with), 403, `{"error":"Incorrect password."}`)
	s.expect(s.send("PUT", "/api/v1/backup/schedule", `{`+plan+`,"password":"correct horse battery","passphrase":""}`, with), 422,
		`{"error":"Choose a backup password first."}`)
	s.expect(s.send("POST", "/api/v1/backup/schedule/run", "", with), 422, `{"error":"Choose a backup password first."}`)

	type answer struct {
		Available bool
		Scheduled backup.Status
	}
	read := func(w *httptest.ResponseRecorder) answer {
		t.Helper()
		var a answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return a
	}
	a := read(s.send("PUT", "/api/v1/backup/schedule", `{`+plan+`,"password":"correct horse battery","passphrase":"a backup password"}`, with))
	if !a.Scheduled.Enabled || !a.Scheduled.HasPassword || a.Scheduled.Keep != 3 || a.Scheduled.NextDue == 0 || a.Scheduled.Folder != folder || !a.Scheduled.SameDisk {
		t.Fatalf("saved plan: %+v", a.Scheduled)
	}
	if strings.Contains(s.send("GET", "/api/v1/backup", "", with).Body.String(), "a backup password") {
		t.Fatal("the backup password is sent back")
	}
	// Scheduled backups count as the backup step of the getting started list.
	if body := s.send("GET", "/api/v1/tour", "", with).Body.String(); !strings.Contains(body, `{"id":"backup","done":true}`) {
		t.Fatalf("the getting started list: %s", body)
	}
	// A change keeps the saved backup password.
	a = read(s.send("PUT", "/api/v1/backup/schedule", `{"enabled":false,"days":[1],"time":"03:00","zone":"UTC","keep":5,"password":"correct horse battery"}`, with))
	if a.Scheduled.Enabled || !a.Scheduled.HasPassword || a.Scheduled.NextDue != 0 {
		t.Fatalf("changed plan: %+v", a.Scheduled)
	}

	a = read(s.send("POST", "/api/v1/backup/schedule/run", "", with))
	if a.Scheduled.Last == nil || !a.Scheduled.Last.OK || len(a.Scheduled.Copies) != 1 {
		t.Fatalf("back up now: %+v", a.Scheduled)
	}
	if !a.Scheduled.Last.Checked {
		t.Fatalf("the backup doesn't say that it was read back: %+v", a.Scheduled.Last)
	}
	// Home says so too, for a day.
	if body := s.send("GET", "/api/v1/overview", "", with).Body.String(); !strings.Contains(body, `"automation":{"runs":[],"backup":{"at":`) ||
		!strings.Contains(body, `"ok":true,"checked":true}`) {
		t.Fatalf("home after a backup: %s", body)
	}
	name := a.Scheduled.Copies[0].Name
	s.expect(s.send("GET", "/api/v1/backup/saved/"+name, ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/backup/saved/secret.key", "", with), 404, `{"error":"That backup is no longer in the folder."}`)
	w := s.send("GET", "/api/v1/backup/saved/"+name, "", with)
	if w.Code != 200 || w.Header().Get("Content-Disposition") != `attachment; filename="`+name+`"` || !bytes.HasPrefix(w.Body.Bytes(), []byte("IBRAMENU-BACKUP\n")) {
		t.Fatalf("download a saved backup: %d %v", w.Code, w.Header())
	}
	// The saved backup restores with the saved password.
	if w := s.form("/api/v1/restore", cookie, w.Body.Bytes(), "password", "correct horse battery", "code", "", "passphrase", "a backup password"); w.Code != 200 {
		t.Fatalf("restore a saved backup: %d %s", w.Code, w.Body)
	}
	for _, action := range []string{"change scheduled backups", "back up to the folder", "download a saved backup"} {
		var lines int
		if err := s.db.QueryRow("SELECT count(*) FROM audit_log WHERE action = ? AND user = 'Ada'", action).Scan(&lines); err != nil || lines == 0 {
			t.Errorf("no audit line for %q (%v)", action, err)
		}
	}
}
