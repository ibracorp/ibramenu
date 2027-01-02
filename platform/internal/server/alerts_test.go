package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAlertChannels(t *testing.T) {
	s := newSite(t, site)
	s.expect(s.send("GET", "/api/v1/alerts", ""), 401, `{"error":"Sign in first."}`)
	s.expect(s.send("POST", "/api/v1/alerts/channels", "{}"), 401, `{"error":"Sign in first."}`)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	s.expect(s.send("GET", "/api/v1/alerts", "", signedIn), 200,
		`{"alerts":[],"channels":[],"settings":{"address":"","summaryDay":1,"summaryTime":"08:00","zone":""}}`)

	discord := `{"name":"Homelab","kind":"discord","enabled":true,"events":["linux","backup"],"webhook":"https://discord.com/api/webhooks/1234/SECRET-token"}`
	s.expect(s.send("POST", "/api/v1/alerts/channels", strings.Replace(discord, "discord.com", "example.com", 1), signedIn), 422,
		`{"error":"That isn't a Discord webhook URL. It starts with https://discord.com/api/webhooks/"}`)
	s.expect(s.send("POST", "/api/v1/alerts/channels", strings.Replace(discord, `{"name"`, `{"admin":true,"name"`, 1), signedIn), 400,
		`{"error":"Couldn't read the request."}`)
	// The answer never repeats the webhook, and lists the events in the order of the page.
	s.expect(s.send("POST", "/api/v1/alerts/channels", discord, signedIn), 200,
		`{"id":1,"name":"Homelab","kind":"discord","enabled":true,"events":["backup","linux"]}`)

	mail := `{"name":"Mail","kind":"email","enabled":false,"events":["check"],"email":{"host":"SMTP.example.com","port":587,"security":"starttls","username":"ada","from":"ibramenu@example.com","to":["ada@example.com"]},"password":"mail-SECRET"}`
	savedMail := `{"id":2,"name":"Mail","kind":"email","enabled":false,"events":["check"],"email":{"host":"smtp.example.com","port":587,"security":"starttls","username":"ada","from":"ibramenu@example.com","to":["ada@example.com"]}}`
	s.expect(s.send("POST", "/api/v1/alerts/channels", mail, signedIn), 200, savedMail)
	// Without a password the saved one is kept, unless the mail server changes.
	noPassword := strings.Replace(mail, `,"password":"mail-SECRET"`, "", 1)
	s.expect(s.send("PUT", "/api/v1/alerts/channels/2", noPassword, signedIn), 200, savedMail)
	s.expect(s.send("PUT", "/api/v1/alerts/channels/2", strings.Replace(noPassword, "SMTP.example.com", "mail.attacker.example", 1), signedIn), 422,
		`{"error":"Enter the password again, because the mail server or the user name changed."}`)
	s.expect(s.send("PUT", "/api/v1/alerts/channels/9", mail, signedIn), 404, `{"error":"That alert channel no longer exists."}`)
	s.expect(s.send("PUT", "/api/v1/alerts/channels/x", mail, signedIn), 404, `{"error":"That alert channel no longer exists."}`)

	// A phone, a Telegram chat and a webhook: what is secret never comes back.
	s.expect(s.send("POST", "/api/v1/alerts/channels", `{"name":"Phone","kind":"ntfy","enabled":true,"events":["linux"],"ntfy":{"server":""},"topic":"SECRET-topic","token":"tk_SECRET"}`, signedIn), 200,
		`{"id":3,"name":"Phone","kind":"ntfy","enabled":true,"events":["linux"],"ntfy":{"server":"https://ntfy.sh"}}`)
	// Nothing said where IBRAMENU is yet. A browser that adds a channel does.
	if got := s.send("GET", "/api/v1/alerts", "", signedIn).Body.String(); !strings.Contains(got, `"settings":{"address":"","summaryDay":1,"summaryTime":"08:00","zone":""}`) {
		t.Errorf("got %s", got)
	}
	fromBrowser := func(r *http.Request) {
		r.AddCookie(cookie)
		r.Header.Set("Origin", "http://"+r.Host)
	}
	s.expect(s.send("POST", "/api/v1/alerts/channels", `{"name":"Bot","kind":"telegram","enabled":true,"events":["summary"],"telegram":{"chat":"42"},"token":"12345678:SECRET-SECRET-SECRET-SECRET-SECRET-0","zone":"Australia/Sydney"}`, fromBrowser), 200,
		`{"id":4,"name":"Bot","kind":"telegram","enabled":true,"events":["summary"],"telegram":{"chat":"42"}}`)
	if got := s.send("GET", "/api/v1/alerts", "", signedIn).Body.String(); !strings.Contains(got, `"settings":{"address":"http://example.com","summaryDay":1,"summaryTime":"08:00","zone":"Australia/Sydney"}`) {
		t.Errorf("got %s", got)
	}
	s.expect(s.send("DELETE", "/api/v1/alerts/channels/4", "", signedIn), 200, `{}`)
	s.expect(s.send("POST", "/api/v1/alerts/channels", `{"name":"Bot","kind":"telegram","enabled":true,"events":["linux"],"telegram":{"chat":"42"},"token":"12345678:SECRET-SECRET-SECRET-SECRET-SECRET-0"}`, signedIn), 200,
		`{"id":4,"name":"Bot","kind":"telegram","enabled":true,"events":["linux"],"telegram":{"chat":"42"}}`)
	s.expect(s.send("POST", "/api/v1/alerts/channels", `{"name":"Hook","kind":"webhook","enabled":true,"events":["linux"],"webhook":"https://ha.example.com/api/webhook/SECRET-hook"}`, signedIn), 200,
		`{"id":5,"name":"Hook","kind":"webhook","enabled":true,"events":["linux"],"webhook":{"host":"ha.example.com"}}`)
	s.expect(s.send("POST", "/api/v1/alerts/telegram-chats", `{"token":"nonsense"}`, signedIn), 422,
		`{"error":"That isn't a bot token. It looks like 123456789:AAE… and comes from @BotFather."}`)
	s.expect(s.send("POST", "/api/v1/alerts/telegram-chats", `{"token":"nonsense"}`), 401, `{"error":"Sign in first."}`)

	// The first channel was added from a browser, so alerts link back to where it was open.
	s.expect(s.send("PUT", "/api/v1/alerts/settings", `{"address":"https://ibramenu.example.com/x","summaryDay":1,"summaryTime":"08:00","zone":""}`, signedIn), 422,
		`{"error":"Enter the address you open IBRAMENU at, such as https://ibramenu.example.com:8090, without a page after it."}`)
	s.expect(s.send("PUT", "/api/v1/alerts/settings", `{"address":"https://ibramenu.example.com","summaryDay":0,"summaryTime":"18:30","zone":"Australia/Sydney"}`, signedIn), 200,
		`{"address":"https://ibramenu.example.com","summaryDay":0,"summaryTime":"18:30","zone":"Australia/Sydney"}`)
	s.expect(s.send("POST", "/api/v1/alerts/summary", `{}`, signedIn), 422,
		`{"error":"No place gets the weekly summary yet. Tick “The weekly summary” for one of them first."}`)
	s.expect(s.send("PUT", "/api/v1/alerts/settings", `{}`), 401, `{"error":"Sign in first."}`)

	w := s.send("GET", "/api/v1/alerts", "", signedIn)
	if got := w.Body.String(); w.Code != 200 || strings.Contains(got, "SECRET") || !strings.Contains(got, `"name":"Homelab"`) || !strings.Contains(got, `"name":"Mail"`) {
		t.Errorf("got %d %s", w.Code, got)
	}
	s.expect(s.send("POST", "/api/v1/alerts/channels/9/test", "{}", signedIn), 404, `{"error":"That alert channel no longer exists."}`)
	s.expect(s.send("DELETE", "/api/v1/alerts/channels/1", "", signedIn), 200, `{}`)
	s.expect(s.send("DELETE", "/api/v1/alerts/channels/1", "", signedIn), 404, `{"error":"That alert channel no longer exists."}`)

	var audit string
	if err := s.db.QueryRow("SELECT group_concat(user || ' ' || action || ' ' || target, '; ') FROM audit_log WHERE action LIKE '%alert%'").Scan(&audit); err != nil {
		t.Fatal(err)
	}
	if want := "Ada add alert channel Homelab; Ada add alert channel Mail; Ada change alert channel Mail; Ada add alert channel Phone; Ada add alert channel Bot; Ada remove alert channel Bot; Ada add alert channel Bot; Ada add alert channel Hook; Ada change alert settings IBRAMENU; Ada remove alert channel Homelab"; audit != want {
		t.Errorf("the audit log says %q, want %q", audit, want)
	}
}

// Someone who guesses one account's password from many addresses is named
// once in the audit log and to the places that alerts go to.
func TestPasswordGuessingRaisesOneAlert(t *testing.T) {
	s := newSite(t, site)
	cookie := s.setUp()
	signedIn := func(r *http.Request) { r.AddCookie(cookie) }
	place := `{"name":"Homelab","kind":"discord","enabled":true,"events":["signin"],"webhook":"https://discord.com/api/webhooks/123/SECRET-token"}`
	if w := s.send("POST", "/api/v1/alerts/channels", place, signedIn); w.Code != 200 {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	for n := range 25 {
		from := func(r *http.Request) { r.RemoteAddr = fmt.Sprintf("198.51.100.%d:4000", n+1) }
		w := s.send("POST", "/api/v1/session", `{"name":"Ada","password":"a wrong password"}`, from)
		if want := map[bool]int{true: 403, false: 429}[n <= 20]; w.Code != want {
			t.Errorf("guess %d: got %d %s, want %d", n+1, w.Code, w.Body, want)
		}
	}
	var lines, alerts int
	var title string
	if err := s.db.QueryRow(`SELECT count(*) FROM audit_log WHERE user = 'Ada' AND action = 'sign in' AND result LIKE 'refused: many wrong passwords for this account%'`).Scan(&lines); err != nil || lines != 1 {
		t.Errorf("%d lines in the audit log say that the account is being guessed at (error %v), want 1", lines, err)
	}
	if err := s.db.QueryRow(`SELECT count(*), coalesce(max(title), '') FROM alerts WHERE kind = 'signin'`).Scan(&alerts, &title); err != nil || alerts != 1 ||
		title != "Someone may be guessing the password of Ada" {
		t.Errorf("%d alerts, titled %q (error %v)", alerts, title, err)
	}
	// The owner still gets in from where they signed in before.
	if w := s.send("POST", "/api/v1/session", `{"name":"Ada","password":"correct horse battery"}`); w.Code != 200 {
		t.Errorf("the owner from a known address: got %d %s", w.Code, w.Body)
	}
}
