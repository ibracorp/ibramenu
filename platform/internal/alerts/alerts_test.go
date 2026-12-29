package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/alerts/alertstest"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const webhook = "https://discord.com/api/webhooks/123456789/very-SECRET_token"

type fixture struct {
	*Service
	db *sql.DB
	// clock is what the service takes for the time.
	clock *time.Time
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 29, 6, 0, 0, 0, time.UTC)
	s := New(db, box)
	s.now = func() time.Time { return clock }
	s.started = clock
	return fixture{s, db, &clock}
}

func (f fixture) later(d time.Duration) { *f.clock = f.clock.Add(d) }

// discord is a fake Discord that the service's requests are led to.
type discord struct {
	mu sync.Mutex
	// code is what it answers with.
	code   int
	bodies []string
	paths  []string
}

func (d *discord) answer(code int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.code = code
}

func (d *discord) got() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.bodies...)
}

// leadTo sends every request of the client to the test server instead.
type leadTo struct{ to *url.URL }

func (l leadTo) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "discord.com" {
		return nil, errors.New("a request went to " + r.URL.Host)
	}
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = l.to.Scheme, l.to.Host
	return http.DefaultTransport.RoundTrip(r)
}

func (f fixture) fakeDiscord(t *testing.T) *discord {
	t.Helper()
	d := &discord{code: http.StatusNoContent}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.bodies, d.paths = append(d.bodies, string(body)), append(d.paths, r.Method+" "+r.URL.Path)
		w.WriteHeader(d.code)
	}))
	t.Cleanup(server.Close)
	to, _ := url.Parse(server.URL)
	f.http.Transport = leadTo{to}
	return d
}

func (f fixture) add(t *testing.T, in Request) Channel {
	t.Helper()
	c, err := f.Save(t.Context(), "ada", 0, in)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func discordChannel(events ...string) Request {
	return Request{Name: "Homelab", Kind: Discord, Enabled: true, Events: events, Webhook: webhook}
}

func mailChannel(port int) Request {
	return Request{Name: "Mail", Kind: Email, Enabled: true, Events: []string{Linux}, Email: &EmailSettings{
		Host: "127.0.0.1", Port: port, Security: None, From: "ibramenu@example.com", To: []string{"ada@example.com"}}}
}

func TestWhatAPersonEntersIsChecked(t *testing.T) {
	f := newFixture(t)
	mail := func(change func(*Request)) Request {
		r := mailChannel(25)
		change(&r)
		return r
	}
	for name, tt := range map[string]struct {
		in   Request
		want string
	}{
		"no name":        {Request{Kind: Discord, Events: []string{Linux}, Webhook: webhook}, "Give the channel a name"},
		"no events":      {Request{Name: "x", Kind: Discord, Webhook: webhook}, "Choose at least one thing"},
		"unknown event":  {Request{Name: "x", Kind: Discord, Events: []string{"all"}, Webhook: webhook}, "Choose at least one thing"},
		"unknown kind":   {Request{Name: "x", Kind: "pager", Events: []string{Linux}}, "Unknown channel type"},
		"no webhook":     {Request{Name: "x", Kind: Discord, Events: []string{Linux}}, "Paste the webhook URL"},
		"other website":  {Request{Name: "x", Kind: Discord, Events: []string{Linux}, Webhook: "https://example.com/api/webhooks/1/abc"}, "isn't a Discord webhook URL"},
		"this network":   {Request{Name: "x", Kind: Discord, Events: []string{Linux}, Webhook: "https://discord.com@10.0.0.1/api/webhooks/1/abc"}, "isn't a Discord webhook URL"},
		"plain HTTP":     {Request{Name: "x", Kind: Discord, Events: []string{Linux}, Webhook: "http://discord.com/api/webhooks/1/abc"}, "isn't a Discord webhook URL"},
		"other path":     {Request{Name: "x", Kind: Discord, Events: []string{Linux}, Webhook: "https://discord.com/api/users/1/abc"}, "isn't a Discord webhook URL"},
		"no mail server": {mail(func(r *Request) { r.Email.Host = "" }), "Enter the mail server's name"},
		"odd host":       {mail(func(r *Request) { r.Email.Host = "smtp.example.com/x" }), "Enter the mail server's name"},
		"no port":        {mail(func(r *Request) { r.Email.Port = 0 }), "Enter the mail server's port"},
		"no security":    {mail(func(r *Request) { r.Email.Security = "ssl3" }), "Choose how the connection is protected"},
		"bad sender":     {mail(func(r *Request) { r.Email.From = "Ada <ada@example.com>" }), "address the alerts are sent from"},
		"no recipient":   {mail(func(r *Request) { r.Email.To = []string{" "} }), "at least one address"},
		"bad recipient":  {mail(func(r *Request) { r.Email.To = []string{"ada@example.com\r\nBcc: eve@example.com"} }), "isn't an email address"},
		"password, no encryption": {mail(func(r *Request) { r.Email.Username, r.Password = "ada", "pw" }),
			"won't send a password over an unencrypted connection"},
		"user name, no password": {mail(func(r *Request) { r.Email.Username, r.Email.Security = "ada", StartTLS }), "Enter the password"},
	} {
		_, err := f.Save(t.Context(), "ada", 0, tt.in)
		if !errors.As(err, new(Invalid)) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
	}
	if list, _ := f.List(t.Context()); len(list) != 0 {
		t.Errorf("%d channels were saved", len(list))
	}
}

func TestTheWebhookAndPasswordStaySecret(t *testing.T) {
	f := newFixture(t)
	f.add(t, discordChannel(Linux))
	mail := mailChannel(587)
	mail.Email.Security, mail.Email.Username, mail.Password = StartTLS, "ada", "mail-PASSWORD"
	f.add(t, mail)

	list, err := f.List(t.Context())
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	shown, _ := json.Marshal(list)
	var saved string
	rows, _ := f.db.Query("SELECT settings || hex(secret) FROM alert_channels")
	for rows.Next() {
		var one string
		rows.Scan(&one)
		saved += one
	}
	rows.Close()
	for _, secret := range []string{"very-SECRET_token", "mail-PASSWORD"} {
		if strings.Contains(string(shown), secret) {
			t.Errorf("the list shows %s", secret)
		}
		if strings.Contains(saved, secret) || strings.Contains(strings.ToLower(saved), strings.ToLower(string(json.RawMessage(hexOf(secret))))) {
			t.Errorf("the database holds %s unencrypted", secret)
		}
	}
	var audit string
	f.db.QueryRow("SELECT group_concat(action || ' ' || target || ' ' || result, '; ') FROM audit_log").Scan(&audit)
	if want := "add alert channel Homelab ok: discord, on, for linux; add alert channel Mail ok: email, on, for linux"; audit != want {
		t.Errorf("the audit log says %q, want %q", audit, want)
	}
}

func hexOf(text string) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, 2*len(text))
	for _, b := range []byte(text) {
		out = append(out, digits[b>>4], digits[b&15])
	}
	return string(out)
}

func TestASavedPasswordStaysWithItsMailServer(t *testing.T) {
	f := newFixture(t)
	mail := mailChannel(587)
	mail.Email.Security, mail.Email.Username, mail.Password = StartTLS, "ada", "mail-PASSWORD"
	c := f.add(t, mail)

	// The same server, another recipient: the password is kept.
	keep := mailChannel(587)
	keep.Email.Security, keep.Email.Username, keep.Email.To = StartTLS, "ada", []string{"grace@example.com"}
	if _, err := f.Save(t.Context(), "ada", c.ID, keep); err != nil {
		t.Fatal(err)
	}
	row, _ := f.channel(t.Context(), c.ID)
	if got, err := f.box.Open(row.secret, purpose(Email, row.Email)); err != nil || got != "mail-PASSWORD" {
		t.Errorf("the password is %q, %v", got, err)
	}

	// Another server: the saved password must not go there.
	move := mailChannel(587)
	move.Email.Security, move.Email.Username, move.Email.Host = StartTLS, "ada", "mail.attacker.example"
	if _, err := f.Save(t.Context(), "ada", c.ID, move); !errors.As(err, new(Invalid)) || !strings.Contains(err.Error(), "Enter the password again") {
		t.Errorf("moving the channel to another mail server gave %v", err)
	}
	// And a change in the database alone makes it unreadable.
	if _, err := f.db.Exec(`UPDATE alert_channels SET settings = replace(settings, '127.0.0.1', 'mail.attacker.example') WHERE id = ?`, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.Test(t.Context(), c.ID, "ada"); !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), "can't be read") {
		t.Errorf("a test after the database was changed gave %v", err)
	}
	// A channel cannot become another kind under its name.
	if _, err := f.Save(t.Context(), "ada", c.ID, discordChannel(Linux)); !errors.Is(err, ErrNotFound) {
		t.Errorf("changing the kind gave %v", err)
	}
}

func TestAnAlertReachesDiscord(t *testing.T) {
	f := newFixture(t)
	d := f.fakeDiscord(t)
	f.add(t, discordChannel(Linux, Backup))
	off := discordChannel(Linux)
	off.Name, off.Enabled = "Off", false
	f.add(t, off)
	other := discordChannel(Check)
	other.Name = "Checks only"
	f.add(t, other)

	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "@everyone isn't responding",
		Lines: []string{"Its agent hasn't connected\nfor *ages*.", ""}})
	f.SendPending(t.Context())
	got := d.got()
	if len(got) != 1 {
		t.Fatalf("Discord got %d messages, want 1", len(got))
	}
	var body struct {
		Username string
		Mentions struct{ Parse []string } `json:"allowed_mentions"`
		Embeds   []struct {
			Title, Description string
			Color              int
		}
	}
	if err := json.Unmarshal([]byte(got[0]), &body); err != nil {
		t.Fatal(err)
	}
	if body.Username != "IBRAMENU" || body.Mentions.Parse == nil || len(body.Mentions.Parse) != 0 || len(body.Embeds) != 1 {
		t.Fatalf("got %s", got[0])
	}
	if e := body.Embeds[0]; e.Title != "@everyone isn't responding" || e.Description != `• Its agent hasn't connected for \*ages\*.` || e.Color != red {
		t.Errorf("got %+v", e)
	}
	if d.paths[0] != "POST /api/webhooks/123456789/very-SECRET_token" {
		t.Errorf("the request was %s", d.paths[0])
	}

	recent, err := f.Recent(t.Context(), 10)
	if err != nil || len(recent) != 1 || len(recent[0].Deliveries) != 1 {
		t.Fatal(recent, err)
	}
	if got := recent[0].Deliveries[0]; got != (Delivery{Channel: "Homelab", State: "sent"}) {
		t.Errorf("got %+v", got)
	}
	// Sent once only.
	f.SendPending(t.Context())
	if len(d.got()) != 1 {
		t.Error("the alert was sent twice")
	}
	// Nothing is kept for a kind that nobody wants.
	f.Raise(t.Context(), Event{Kind: Patch, Level: Problem, Title: "nobody listens"})
	if recent, _ := f.Recent(t.Context(), 10); len(recent) != 1 {
		t.Errorf("%d alerts are kept, want 1", len(recent))
	}
	// A recovery is green.
	f.Raise(t.Context(), Event{Kind: Linux, Level: Recovered, Title: "back"})
	f.SendPending(t.Context())
	if got := d.got(); len(got) != 2 || !strings.Contains(got[1], `"color":1409085`) {
		t.Errorf("got %v", got)
	}
}

func TestAFailedAlertIsTriedAgain(t *testing.T) {
	f := newFixture(t)
	d := f.fakeDiscord(t)
	d.answer(http.StatusInternalServerError)
	c := f.add(t, discordChannel(Linux))
	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "down"})

	state := func() Delivery {
		t.Helper()
		recent, err := f.Recent(t.Context(), 1)
		if err != nil || len(recent) != 1 || len(recent[0].Deliveries) != 1 {
			t.Fatal(recent, err)
		}
		return recent[0].Deliveries[0]
	}
	f.SendPending(t.Context())
	f.SendPending(t.Context()) // too early for the second attempt
	if got := state(); len(d.got()) != 1 || got.State != "pending" || got.Detail != "Discord refused the message (HTTP 500)." {
		t.Fatalf("after one attempt: %d requests, %+v", len(d.got()), got)
	}
	for _, wait := range retryAfter {
		f.later(wait)
		f.SendPending(t.Context())
	}
	if got := state(); len(d.got()) != maxAttempts || got.State != "failed" {
		t.Fatalf("after all attempts: %d requests, %+v", len(d.got()), got)
	}
	f.later(time.Hour)
	f.SendPending(t.Context())
	if len(d.got()) != maxAttempts {
		t.Error("a failed alert was tried again")
	}
	list, _ := f.List(t.Context())
	if list[0].Last == nil || list[0].Last.State != "failed" {
		t.Errorf("the channel's last result is %+v", list[0].Last)
	}

	// The second attempt works.
	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "down again"})
	f.SendPending(t.Context())
	d.answer(http.StatusNoContent)
	f.later(retryAfter[0])
	f.SendPending(t.Context())
	if got := state(); got.State != "sent" || got.Detail != "" {
		t.Errorf("got %+v", got)
	}

	// A webhook that Discord no longer knows, and a Discord that cannot be
	// reached: neither answer names the webhook, which is the secret.
	d.answer(http.StatusNotFound)
	if err := f.Test(t.Context(), c.ID, "ada"); err == nil || !strings.Contains(err.Error(), "doesn't know this webhook") {
		t.Errorf("got %v", err)
	}
	f.http.Transport = leadTo{&url.URL{Scheme: "http", Host: "127.0.0.1:1"}}
	err := f.Test(t.Context(), c.ID, "ada")
	if !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), "Couldn't reach Discord") || strings.Contains(err.Error(), "SECRET") ||
		strings.Contains(err.Error(), "webhooks") {
		t.Errorf("got %v", err)
	}
	var audit string
	f.db.QueryRow("SELECT group_concat(user || ': ' || action || ' ' || result, '; ') FROM audit_log WHERE action LIKE 'send%'").Scan(&audit)
	if strings.Contains(audit, "SECRET") || !strings.Contains(audit, "alerts: send alert failed after 4 attempts: Discord refused the message (HTTP 500).") ||
		!strings.Contains(audit, "ada: send test alert failed: Discord doesn't know this webhook.") {
		t.Errorf("the audit log says %q", audit)
	}
}

func TestAChannelThatIsGoneGetsNothing(t *testing.T) {
	f := newFixture(t)
	d := f.fakeDiscord(t)
	c := f.add(t, discordChannel(Linux))
	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "down"})
	if err := f.Remove(t.Context(), c.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	f.SendPending(t.Context())
	recent, _ := f.Recent(t.Context(), 1)
	if got := recent[0].Deliveries[0]; len(d.got()) != 0 || got.State != "failed" || got.Detail != "The channel was removed before this was sent." {
		t.Errorf("%d requests, %+v", len(d.got()), got)
	}
	if err := f.Remove(t.Context(), c.ID, "ada"); !errors.Is(err, ErrNotFound) {
		t.Errorf("removing it twice gave %v", err)
	}
}

func TestOldAlertsLeaveTheHistory(t *testing.T) {
	f := newFixture(t)
	f.fakeDiscord(t)
	f.add(t, discordChannel(Linux))
	for range keepAlerts + 5 {
		if err := f.raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "down"}); err != nil {
			t.Fatal(err)
		}
	}
	var alerts, deliveries int
	f.db.QueryRow("SELECT (SELECT count(*) FROM alerts), (SELECT count(*) FROM alert_deliveries)").Scan(&alerts, &deliveries)
	if alerts != keepAlerts || deliveries != keepAlerts {
		t.Errorf("%d alerts and %d deliveries are kept, want %d", alerts, deliveries, keepAlerts)
	}
}

func TestAnAlertReachesEmail(t *testing.T) {
	f := newFixture(t)
	smtp, err := alertstest.NewSMTP()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(smtp.Close)
	in := mailChannel(smtp.Port())
	in.Email.To = []string{"ada@example.com", "grace@example.com", "ada@example.com"}
	c := f.add(t, in)

	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "büro-nas isn't responding",
		Lines: []string{"Its agent hasn't connected to IBRAMENU for about 6 minutes.", strings.Repeat("long ", 30)}})
	f.SendPending(t.Context())
	mails := smtp.Mails()
	if len(mails) != 1 {
		t.Fatalf("the mail server got %d messages", len(mails))
	}
	m := mails[0]
	if m.From != "ibramenu@example.com" || strings.Join(m.To, " ") != "ada@example.com grace@example.com" || m.Encrypted {
		t.Errorf("got %+v", m)
	}
	for _, want := range []string{
		`From: "IBRAMENU" <ibramenu@example.com>`,
		"To: ada@example.com, grace@example.com",
		"Subject: =?utf-8?q?[IBRAMENU]_b=C3=BCro-nas_isn't_responding?=",
		"Date: Tue, 29 Dec 2026 06:00:00 +0000",
		"Content-Type: text/plain; charset=utf-8",
		"Auto-Submitted: auto-generated",
		"\n\nb=C3=BCro-nas isn't responding\n\n- Its agent hasn't connected to IBRAMENU for about 6 minutes.\n- long long",
		"Sent by IBRAMENU.",
	} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the message lacks %q:\n%s", want, m.Text)
		}
	}
	for _, line := range strings.Split(m.Text, "\n") {
		if len(line) > 78 {
			t.Errorf("a line of %d characters: %s", len(line), line)
		}
	}

	smtp.Refuse = "grace@example.com"
	if err := f.Test(t.Context(), c.ID, "ada"); !errors.As(err, new(NotSent)) ||
		!strings.Contains(err.Error(), "refused the recipient grace@example.com. (550 ") || !strings.Contains(err.Error(), "No such user here") {
		t.Errorf("got %v", err)
	}
	smtp.Close()
	if err := f.Test(t.Context(), c.ID, "ada"); !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), "Couldn't connect to the mail server") {
		t.Errorf("got %v", err)
	}
}

func TestEmailSignsInOnAnEncryptedConnectionOnly(t *testing.T) {
	f := newFixture(t)
	smtp, err := alertstest.NewSMTP()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(smtp.Close)
	smtp.Username, smtp.Password = "ada", "app password"
	in := mailChannel(smtp.Port())
	in.Email.Security, in.Email.Username, in.Password = StartTLS, "ada", "app password"
	c := f.add(t, in)

	// A certificate that this computer does not trust.
	if err := f.Test(t.Context(), c.ID, "ada"); !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), "Its certificate must be valid") {
		t.Errorf("an untrusted certificate gave %v", err)
	}
	if len(smtp.Mails()) != 0 {
		t.Fatal("a message went to a server with an untrusted certificate")
	}
	trusted = smtp.Roots()
	t.Cleanup(func() { trusted = nil })
	for _, loginOnly := range []bool{false, true} {
		smtp.LoginOnly = loginOnly
		if err := f.Test(t.Context(), c.ID, "ada"); err != nil {
			t.Fatalf("LOGIN only %v: %v", loginOnly, err)
		}
	}
	mails := smtp.Mails()
	if len(mails) != 2 || !mails[0].Encrypted || mails[0].User != "ada" || !mails[1].Encrypted || mails[1].User != "ada" {
		t.Fatalf("got %+v", mails)
	}
	if !strings.Contains(mails[0].Text, "Test alert from IBRAMENU") {
		t.Errorf("got %s", mails[0].Text)
	}

	smtp.Password = "changed"
	err = f.Test(t.Context(), c.ID, "ada")
	if !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), "refused the user name or password") || strings.Contains(err.Error(), "app password)") {
		t.Errorf("a wrong password gave %v", err)
	}

	// TLS from the first byte against a server that starts unencrypted.
	in.Email.Security = TLS
	if _, err := f.Save(t.Context(), "ada", c.ID, in); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := f.Test(ctx, c.ID, "ada"); !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), "choose STARTTLS") {
		t.Errorf("TLS against a STARTTLS port gave %v", err)
	}
}
