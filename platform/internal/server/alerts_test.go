package server

import (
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
	s.expect(s.send("GET", "/api/v1/alerts", "", signedIn), 200, `{"alerts":[],"channels":[]}`)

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
	if want := "Ada add alert channel Homelab; Ada add alert channel Mail; Ada change alert channel Mail; Ada remove alert channel Homelab"; audit != want {
		t.Errorf("the audit log says %q, want %q", audit, want)
	}
}
