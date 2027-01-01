package server

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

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

	s.expect(s.send("GET", "/api/v1/session", "", with(here)), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new"}`)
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

func TestTwoFactor(t *testing.T) {
	s := newSite(t, site)
	here := s.setUp()
	const password = `"password":"correct horse battery"`
	read := func(w *httptest.ResponseRecorder, into any) {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatal(err)
		}
	}

	s.expect(s.send("GET", "/api/v1/account", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/account", "", with(here)), 200, `{"twoFactor":false,"recoveryCodesLeft":0}`)
	s.expect(s.send("POST", "/api/v1/account/two-factor", `{"code":"123456"}`, with(here)),
		409, `{"error":"`+auth.ErrNoSetup.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/account/two-factor/setup", `{"password":"wrong"}`, with(here)),
		403, `{"error":"`+auth.ErrNotConfirmed.Error()+`"}`)

	var setup auth.TwoFactorSetup
	read(s.send("POST", "/api/v1/account/two-factor/setup", `{`+password+`}`, with(here)), &setup)
	code := func(steps int64) string { return appCode(t, setup.Secret, steps) }
	var on struct{ RecoveryCodes []string }
	read(s.send("POST", "/api/v1/account/two-factor", `{"code":"`+code(0)+`"}`, with(here)), &on)
	if len(on.RecoveryCodes) != 10 {
		t.Fatalf("got %d recovery codes", len(on.RecoveryCodes))
	}
	s.expect(s.send("GET", "/api/v1/account", "", with(here)), 200, `{"twoFactor":true,"recoveryCodesLeft":10}`)

	// Sign-in now takes two steps, and only the second one gives a cookie.
	w := s.send("POST", "/api/v1/session", `{"name":"Ada",`+password+`}`)
	s.expect(w, 200, `{"state":"code-needed"}`)
	if len(w.Result().Cookies()) != 0 {
		t.Error("the password alone gave a cookie")
	}
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Ada",`+password+`,"code":"AAAA-AAAA-AAAA"}`),
		403, `{"error":"`+auth.ErrWrongTwoFactor.Error()+`"}`)
	w = s.send("POST", "/api/v1/session", `{"name":"Ada",`+password+`,"code":"`+code(1)+`"}`)
	s.expect(w, 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new"}`)
	if len(w.Result().Cookies()) != 1 {
		t.Error("the right code gave no cookie")
	}

	// New recovery codes and turning it off need the password and a code.
	s.expect(s.send("POST", "/api/v1/account/recovery-codes", `{`+password+`,"code":"AAAA-AAAA-AAAA"}`, with(here)),
		403, `{"error":"`+auth.ErrWrongTwoFactor.Error()+`"}`)
	var fresh struct{ RecoveryCodes []string }
	read(s.send("POST", "/api/v1/account/recovery-codes", `{`+password+`,"code":"`+on.RecoveryCodes[0]+`"}`, with(here)), &fresh)
	s.expect(s.send("POST", "/api/v1/account/two-factor/off", `{"password":"wrong","code":"`+fresh.RecoveryCodes[0]+`"}`, with(here)),
		403, `{"error":"`+auth.ErrNotConfirmed.Error()+`"}`)
	s.expect(s.send("POST", "/api/v1/account/two-factor/off", `{`+password+`,"code":"`+fresh.RecoveryCodes[0]+`"}`, with(here)), 200, `{}`)
	s.expect(s.send("GET", "/api/v1/account", "", with(here)), 200, `{"twoFactor":false,"recoveryCodesLeft":0}`)
	s.expect(s.send("POST", "/api/v1/session", `{"name":"Ada",`+password+`}`), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new"}`)

	// The audit log tells the story, without any code or secret in it.
	rows, err := s.db.Query("SELECT action || ': ' || result FROM audit_log WHERE action <> 'sign in' OR result <> 'ok' ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		got = append(got, line)
	}
	want := []string{
		"turn on two-factor codes: refused: wrong password",
		"turn on two-factor codes: ok",
		"sign in: refused: wrong two-factor code, from 192.0.2.1",
		"make new recovery codes: refused: wrong two-factor code",
		"use recovery code: ok, 9 left",
		"make new recovery codes: ok",
		"turn off two-factor codes: refused: wrong password",
		"use recovery code: ok, 9 left",
		"turn off two-factor codes: ok",
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit log:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// appCode is what an authenticator app shows for a secret, steps of 30 seconds from now.
func appCode(t *testing.T, secret string, steps int64) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	binary.Write(mac, binary.BigEndian, time.Now().Unix()/30+steps)
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[at:at+4])&0x7fffffff)%1_000_000)
}

// A wrong password at sign-in is on the Activity page, with where it came
// from. What was typed as the name is kept only if it is an account.
func TestWrongPasswordsAreInTheAuditLog(t *testing.T) {
	s := newSite(t, site)
	s.setUp()
	wrong := `{"error":"Incorrect name or password."}`
	s.expect(s.send("POST", "/api/v1/session", `{"name":"ada","password":"a guess"}`), 403, wrong)
	s.expect(s.send("POST", "/api/v1/session", `{"name":"my-real-password-in-the-wrong-box","password":"Ada"}`), 403, wrong)
	lines := func() string {
		t.Helper()
		rows, err := s.db.Query("SELECT user || ' | ' || action || ' | ' || result FROM audit_log WHERE result LIKE 'refused%' ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			got = append(got, line)
		}
		return strings.Join(got, "\n")
	}
	want := "Ada | sign in | refused: wrong password, from 192.0.2.1\n" +
		"unknown | sign in | refused: no account has the name that was typed, from 192.0.2.1"
	if got := lines(); got != want {
		t.Errorf("audit log:\n%s\nwant:\n%s", got, want)
	}

	// Strangers can't fill the log: past the limit one line says so.
	var w wrongSignIns
	now := time.Now()
	listed, said := 0, 0
	for range 100 {
		l, first := w.next(now)
		if l {
			listed++
		}
		if first {
			said++
		}
	}
	if listed != wrongSignInsListed || said != 1 {
		t.Errorf("of 100 wrong passwords %d were listed and %d lines said that more follow", listed, said)
	}
	if l, _ := w.next(now.Add(wrongSignInsEvery)); !l {
		t.Error("after the time was up, a wrong password was still not listed")
	}
}

// Only what a person does counts against the quiet period: a change, or a
// request that the web interface marks.
func TestWhatCountsAsThePersonActing(t *testing.T) {
	for _, tt := range []struct {
		method, header string
		want           bool
	}{
		{"GET", "", false},
		{"HEAD", "", false},
		{"GET", "1", true},
		{"GET", "yes", false},
		{"POST", "", true},
		{"DELETE", "", true},
	} {
		r := httptest.NewRequest(tt.method, "/api/v1/hosts", nil)
		if tt.header != "" {
			r.Header.Set(activeHeader, tt.header)
		}
		if got := personActed(r); got != tt.want {
			t.Errorf("%s with %q: %v", tt.method, tt.header, got)
		}
	}

	// Signed in with a limit, the session says so and ends by itself.
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.server.auth.SignOutAfter(15 * time.Minute)
	s.expect(s.send("GET", "/api/v1/session", "", signedIn), 200, `{"state":"signed-in","name":"Ada","version":"9.9.9","role":"admin","tour":"new","signOutAfter":15}`)
	if _, err := s.db.Exec("UPDATE sessions SET seen_at = seen_at - 16 * 60"); err != nil {
		t.Fatal(err)
	}
	s.expect(s.send("GET", "/api/v1/hosts", "", signedIn), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("GET", "/api/v1/session", "", signedIn), 200, `{"state":"signed-out"}`)
}
