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
