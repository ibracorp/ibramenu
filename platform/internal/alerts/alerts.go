// Package alerts tells people when something needs attention: it keeps the
// places that alerts go to (a Discord channel, an email address, an ntfy
// topic, a Telegram chat, a webhook), sends each
// alert there, and tries again when a place does not answer.
package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

// Kinds of channel.
const (
	Discord = "discord"
	Email   = "email"
)

// What a channel can be told about.
const (
	Check   = "check"   // a scheduled check found something, or failed
	Patch   = "patch"   // a patch window or a workflow failed, was missed or left something to do
	Linux   = "linux"   // a Linux server stopped responding
	Proxmox = "proxmox" // a Proxmox server or one of its nodes stopped responding
	Backup  = "backup"  // a backup on a Proxmox server failed
)

// AllEvents lists what a channel can be told about, in the order of the page.
var AllEvents = []string{Backup, Linux, Proxmox, Guest, Disk, Check, Patch, App, Certificate, SignIn, Version, Summary}

// Levels of an alert.
const (
	Problem   = "problem"
	Recovered = "recovered" // the problem is over
	Notice    = "info"      // worth knowing, and nothing is wrong
	testLevel = "test"
)

const (
	// MaxChannels is the most channels that can be saved.
	MaxChannels = 20
	maxName     = 60 // characters
	// keepAlerts is how many alerts stay in the history.
	keepAlerts = 200
	// maxLines and maxLine limit what one alert says.
	maxLines = 20
	maxLine  = 400 // characters
	// keepTrying is how long after an alert was raised IBRAMENU keeps
	// trying a channel that fails. Alerts are raised when something is
	// wrong, which is often when the internet or the mail server is down
	// too, so giving up after minutes would lose the ones that matter.
	keepTrying = 24 * time.Hour
	// An alert that is sent this long after it was raised says when it
	// happened, because the place it goes to shows when it arrived.
	lateAfter = 15 * time.Minute
	// sendEvery is how often the alerts that wait are looked at.
	sendEvery = 10 * time.Second
	// sendTime is the longest that one attempt may take.
	sendTime = 45 * time.Second
)

// retryAfter is how long to wait after the first, second, third and fourth
// failure. After every later one it waits as long as after the fourth.
var retryAfter = [...]time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute}

// nextTry is when an alert that has failed this many times is sent again:
// after a growing wait, and one last time when its day is over. It reports
// false if the day is over already.
func nextTry(now, raised time.Time, attempts int) (time.Time, bool) {
	last := raised.Add(keepTrying)
	if !now.Before(last) {
		return time.Time{}, false
	}
	next := now.Add(retryAfter[min(attempts, len(retryAfter))-1])
	if next.After(last) {
		next = last
	}
	return next, true
}

// lateLine says when a late alert happened, in the time zone that the
// weekly summary uses.
func (s *Service) lateLine(ctx context.Context, raised time.Time) string {
	zone := time.UTC
	if settings, err := s.Settings(ctx); err == nil && settings.Zone != "" {
		if loaded, err := time.LoadLocation(settings.Zone); err == nil {
			zone = loaded
		}
	}
	return "This happened on " + raised.In(zone).Format("2 January at 15:04 (MST)") + ". It couldn't be sent until now."
}

// These errors are written for the person.
var (
	ErrNotFound = errors.New("That alert channel no longer exists.")
	ErrTooMany  = fmt.Errorf("You can have up to %d alert channels. Remove one first.", MaxChannels)
)

// Invalid says what is wrong with a channel that a person entered.
type Invalid struct{ Text string }

func (e Invalid) Error() string { return e.Text }

// NotSent says why a channel did not take a message, in words for the person.
type NotSent struct{ Text string }

func (e NotSent) Error() string { return e.Text }

// ForPerson reports whether the text of an error is meant for the person.
func ForPerson(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrTooMany) || errors.As(err, new(Invalid)) || errors.As(err, new(NotSent))
}

// EmailSettings say how email is sent. The password is not among them.
type EmailSettings struct {
	// Host and Port are the mail server, such as smtp.gmail.com and 587.
	Host string `json:"host"`
	Port int    `json:"port"`
	// Security is how the connection is protected: "starttls", "tls" or "none".
	Security string `json:"security"`
	// Username is empty for a mail server that asks for no sign-in.
	Username string `json:"username"`
	// From is the sender's address, and To are the recipients.
	From string   `json:"from"`
	To   []string `json:"to"`
}

// Channel is a place that alerts are sent to. It never includes the webhook
// address or the password.
type Channel struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Kind is "discord", "email", "ntfy", "telegram" or "webhook".
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
	// Events is what it is told about.
	Events []string `json:"events"`
	// Email is set for an email channel, Ntfy for an ntfy channel, Telegram
	// for a Telegram chat and Webhook for a webhook.
	Email    *EmailSettings    `json:"email,omitempty"`
	Ntfy     *NtfySettings     `json:"ntfy,omitempty"`
	Telegram *TelegramSettings `json:"telegram,omitempty"`
	Webhook  *WebhookSettings  `json:"webhook,omitempty"`
	// Last is how the latest alert to this channel went.
	Last *Delivery `json:"last,omitempty"`
}

// Request is what a person enters to add or change a channel.
type Request struct {
	Name    string
	Kind    string
	Enabled bool
	Events  []string
	// Webhook is the webhook address of a Discord channel, or the address
	// of a webhook. Empty keeps the saved one.
	Webhook string
	Email   *EmailSettings
	// Password is the mail server's password. Empty keeps the saved one, as
	// long as the mail server and the user name stay the same.
	Password string
	// Ntfy names the ntfy server, and Topic the topic on it. An empty topic
	// keeps the saved topic and access token, as long as the server stays
	// the same.
	Ntfy  *NtfySettings
	Topic string
	// Token is the access token of an ntfy topic, which is optional, or the
	// token of a Telegram bot, where empty keeps the saved one.
	Token string
	// Telegram names the chat that the bot writes to.
	Telegram *TelegramSettings
	// host is the part of a webhook's address that may be shown.
	host string
}

// Event is something that people may want to be told about.
type Event struct {
	// Kind is one of AllEvents, and Level is Problem or Recovered.
	Kind, Level string
	// Title says it in one line, and Lines add the details.
	Title string
	Lines []string
	// About narrows the kind down where that changes the page the alert
	// links to: OwnBackup for a backup of IBRAMENU itself. Usually empty.
	About string
}

// OwnBackup marks a backup alert as being about IBRAMENU's own backup, which
// is on the Backup page and not on a Proxmox server.
const OwnBackup = "ibramenu"

// saved is how an alert's kind is kept: with what it is about after a slash.
func (e Event) saved() string {
	if e.About == "" {
		return e.Kind
	}
	return e.Kind + "/" + e.About
}

// plainKind takes what an alert is about off its saved kind again.
func plainKind(saved string) string {
	kind, _, _ := strings.Cut(saved, "/")
	return kind
}

// Delivery is one alert on its way to one channel.
type Delivery struct {
	Channel string `json:"channel"`
	// State is "pending", "sent" or "failed".
	State string `json:"state"`
	// Detail says why the last attempt failed.
	Detail string `json:"detail,omitempty"`
	// At is the Unix time of the alert.
	At int64 `json:"at,omitempty"`
}

// Alert is an alert that was raised, with where it went.
type Alert struct {
	ID int64 `json:"id"`
	// At is a Unix time.
	At         int64      `json:"at"`
	Kind       string     `json:"kind"`
	Level      string     `json:"level"`
	Title      string     `json:"title"`
	Lines      []string   `json:"lines"`
	Deliveries []Delivery `json:"deliveries"`
}

// Service keeps the channels and sends the alerts.
type Service struct {
	db  *sql.DB
	box *secrets.Box
	now func() time.Time
	// strikes counts how often sending each alert crashed in a row.
	strikes guard.Strikes
	// http sends to Discord and Telegram, and open to the addresses that
	// people enter themselves: an ntfy server or a webhook.
	http *http.Client
	open *http.Client
	// Where the watcher looks. Nil until Watch is given them.
	linux   LinuxServers
	proxmox ProxmoxServers
	// started is when this program began to watch.
	started time.Time

	mu sync.Mutex
	// failing holds when each problem was first seen that has not lasted
	// long enough for an alert yet.
	failing map[string]time.Time
	// running holds the Proxmox guests that were running at the last look.
	running map[string]bool
	// working holds the apps that were seen working, so that only one
	// that stops is an alert, not one that was never started.
	working map[string]bool
	// What else the watcher asks. Nil until it is given them.
	certificate func() (time.Time, bool)
	newer       func() (Release, bool)
	overview    Overview
	// nudge wakes the sender when there is something new to send.
	nudge chan struct{}
}

// New returns a Service.
func New(db *sql.DB, box *secrets.Box) *Service {
	return &Service{db: db, box: box, now: time.Now, http: discordClient(), open: openClient(), failing: map[string]time.Time{}, running: map[string]bool{}, working: map[string]bool{}, nudge: make(chan struct{}, 1)}
}

func (s *Service) audit(ctx context.Context, user, action, target, result string) {
	slog.Info("audit", "user", user, "action", action, "target", target, "result", result)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := store.Record(ctx, s.db, user, action, target, result); err != nil {
		slog.Error("the audit log could not be written", "error", err)
	}
}

// clean makes text safe to save, show and send: one line, without signs
// that cannot be printed, and not longer than max characters.
func clean(text string, max int) string {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, text)), " ")
	if runes := []rune(text); len(runes) > max {
		text = string(runes[:max-1]) + "…"
	}
	return text
}

// purpose ties a saved secret to what it is for. A mail password can only
// be read for the mail server and user name it was saved with, and an ntfy
// topic and token for their server, so nobody gets them sent elsewhere by
// changing the database.
func (c Channel) purpose() string {
	switch {
	case c.Kind == Email && c.Email != nil:
		return fmt.Sprintf("alerts:email:%s:%d:%s:%s", c.Email.Host, c.Email.Port, c.Email.Security, c.Email.Username)
	case c.Kind == Ntfy && c.Ntfy != nil:
		return "alerts:ntfy:" + c.Ntfy.Server
	}
	return "alerts:" + c.Kind
}

// asChannel is what a request says about a channel without its secrets.
func (r Request) asChannel() Channel {
	c := Channel{Name: r.Name, Kind: r.Kind, Enabled: r.Enabled, Events: r.Events, Email: r.Email, Ntfy: r.Ntfy, Telegram: r.Telegram}
	if r.Kind == Webhook && r.host != "" {
		c.Webhook = &WebhookSettings{Host: r.host}
	}
	return c
}

// secret is what a request wants saved encrypted. Empty keeps the saved one.
func (r Request) secret() string {
	switch r.Kind {
	case Email:
		return r.Password
	case Ntfy:
		if r.Topic == "" {
			return ""
		}
		raw, _ := json.Marshal(ntfySecret{Topic: r.Topic, Token: r.Token})
		return string(raw)
	case Telegram:
		return r.Token
	}
	return r.Webhook
}

// check reads a channel that a person entered, and says what is wrong with it.
func (r *Request) check() error {
	r.Name = clean(r.Name, maxName+1)
	if r.Name == "" || len([]rune(r.Name)) > maxName {
		return Invalid{fmt.Sprintf("Give the channel a name of up to %d characters.", maxName)}
	}
	chosen := []string{}
	for _, name := range AllEvents {
		if slices.Contains(r.Events, name) {
			chosen = append(chosen, name)
		}
	}
	if len(chosen) == 0 || len(chosen) != len(slices.Compact(slices.Sorted(slices.Values(r.Events)))) {
		return Invalid{"Choose at least one thing to be alerted about."}
	}
	r.Events = chosen
	if r.Kind != Email {
		r.Email, r.Password = nil, ""
	}
	if r.Kind != Ntfy {
		r.Ntfy, r.Topic = nil, ""
	}
	if r.Kind != Telegram {
		r.Telegram = nil
	}
	if r.Kind != Ntfy && r.Kind != Telegram {
		r.Token = ""
	}
	if r.Kind != Discord && r.Kind != Webhook {
		r.Webhook = ""
	}
	switch r.Kind {
	case Discord:
		if r.Webhook == "" {
			return nil // keeps the saved one
		}
		webhook, err := cleanWebhook(r.Webhook)
		if err != nil {
			return err
		}
		r.Webhook = webhook
	case Webhook:
		if r.Webhook == "" {
			return nil // keeps the saved one
		}
		address, host, err := cleanWebhookURL(r.Webhook)
		if err != nil {
			return err
		}
		r.Webhook, r.host = address, host
	case Ntfy:
		if r.Ntfy == nil {
			r.Ntfy = &NtfySettings{}
		}
		server, err := cleanNtfyServer(r.Ntfy.Server)
		if err != nil {
			return err
		}
		r.Ntfy = &NtfySettings{Server: server}
		r.Topic, r.Token = strings.TrimSpace(r.Topic), strings.TrimSpace(r.Token)
		if r.Topic != "" && !ntfyTopic.MatchString(r.Topic) {
			return Invalid{"A topic is up to 64 letters, digits, hyphens and underscores, such as homelab-alerts-x7k2p9."}
		}
		if len(r.Token) > 200 || strings.ContainsAny(r.Token, " \t\r\n\x00") {
			return Invalid{"That access token isn't valid. It starts with tk_ and comes from the ntfy server's account page."}
		}
		if r.Topic == "" && r.Token != "" {
			return Invalid{"Enter the topic together with the access token."}
		}
	case Telegram:
		if r.Telegram == nil {
			r.Telegram = &TelegramSettings{}
		}
		r.Telegram = &TelegramSettings{Chat: strings.TrimSpace(r.Telegram.Chat)}
		if !telegramChat.MatchString(r.Telegram.Chat) {
			return Invalid{"Enter the chat ID: a number such as 123456789 (a group's starts with a minus sign), or the @name of a public channel."}
		}
		if r.Token = strings.TrimSpace(r.Token); r.Token != "" && !telegramToken.MatchString(r.Token) {
			return Invalid{"That isn't a bot token. It looks like 123456789:AAE… and comes from @BotFather."}
		}
	case Email:
		if r.Email == nil {
			return Invalid{"Enter the mail server's details."}
		}
		if err := r.Email.check(); err != nil {
			return err
		}
		if len(r.Password) > 500 || strings.ContainsAny(r.Password, "\r\n\x00") {
			return Invalid{"That password isn't valid."}
		}
		if r.Email.Username == "" {
			r.Password = ""
		}
	default:
		return Invalid{"Unknown channel type."}
	}
	return nil
}

type row struct {
	Channel
	settings string
	secret   []byte
}

const channelColumns = "id, name, kind, enabled, events, settings, secret"

func scanChannel(from interface{ Scan(...any) error }) (row, error) {
	var c row
	var events string
	if err := from.Scan(&c.ID, &c.Name, &c.Kind, &c.Enabled, &events, &c.settings, &c.secret); err != nil {
		return row{}, err
	}
	c.Events = strings.Split(events, ",")
	switch c.Kind {
	case Email:
		c.Email = &EmailSettings{To: []string{}}
		json.Unmarshal([]byte(c.settings), c.Email)
	case Ntfy:
		c.Ntfy = &NtfySettings{}
		json.Unmarshal([]byte(c.settings), c.Ntfy)
	case Telegram:
		c.Telegram = &TelegramSettings{}
		json.Unmarshal([]byte(c.settings), c.Telegram)
	case Webhook:
		c.Webhook = &WebhookSettings{}
		json.Unmarshal([]byte(c.settings), c.Webhook)
	}
	return c, nil
}

func (s *Service) channel(ctx context.Context, id int64) (row, error) {
	c, err := scanChannel(s.db.QueryRowContext(ctx, "SELECT "+channelColumns+" FROM alert_channels WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return row{}, ErrNotFound
	}
	return c, err
}

func (s *Service) channels(ctx context.Context) ([]row, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+channelColumns+" FROM alert_channels ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []row{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// List returns every channel by name, each with how its latest alert went.
func (s *Service) List(ctx context.Context) ([]Channel, error) {
	rows, err := s.channels(ctx)
	if err != nil {
		return nil, err
	}
	list := []Channel{}
	for _, c := range rows {
		var last Delivery
		err := s.db.QueryRowContext(ctx, `SELECT d.channel_name, d.state, d.detail, a.at FROM alert_deliveries d JOIN alerts a ON a.id = d.alert_id
			WHERE d.channel_id = ? ORDER BY d.id DESC LIMIT 1`, c.ID).Scan(&last.Channel, &last.State, &last.Detail, &last.At)
		if err == nil {
			c.Last = &last
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		list = append(list, c.Channel)
	}
	return list, nil
}

// Save adds a channel, or changes the one with the number id.
func (s *Service) Save(ctx context.Context, user string, id int64, in Request) (Channel, error) {
	if err := in.check(); err != nil {
		return Channel{}, err
	}
	entered := in.asChannel()
	var shown any
	switch in.Kind {
	case Email:
		shown = in.Email
	case Ntfy:
		shown = in.Ntfy
	case Telegram:
		shown = in.Telegram
	case Webhook:
		shown = entered.Webhook // nil keeps the saved one
	}
	settings := "{}"
	if shown != nil && !(in.Kind == Webhook && entered.Webhook == nil) {
		raw, err := json.Marshal(shown)
		if err != nil {
			return Channel{}, err
		}
		settings = string(raw)
	}
	secret := in.secret()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Channel{}, err
	}
	defer tx.Rollback()
	var sealed []byte
	if secret != "" {
		sealed = s.box.Seal(secret, entered.purpose())
	}
	action := "change alert channel"
	if id == 0 {
		action = "add alert channel"
		if in.Kind == Discord && secret == "" {
			return Channel{}, Invalid{"Paste the webhook URL of the Discord channel."}
		}
		if in.Kind == Email && in.Email.Username != "" && secret == "" {
			return Channel{}, Invalid{"Enter the password for that user name."}
		}
		if in.Kind == Ntfy && secret == "" {
			return Channel{}, Invalid{"Enter the topic that the alerts are published to."}
		}
		if in.Kind == Telegram && secret == "" {
			return Channel{}, Invalid{"Paste the bot token that @BotFather gave you."}
		}
		if in.Kind == Webhook && secret == "" {
			return Channel{}, Invalid{"Paste the address that the alert is posted to."}
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM alert_channels").Scan(&count); err != nil {
			return Channel{}, err
		}
		if count >= MaxChannels {
			return Channel{}, ErrTooMany
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO alert_channels (name, kind, enabled, events, settings, secret, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, in.Name, in.Kind, in.Enabled, strings.Join(in.Events, ","), settings, sealed, user, s.now().Unix())
		if err != nil {
			return Channel{}, err
		}
		if id, err = result.LastInsertId(); err != nil {
			return Channel{}, err
		}
	} else {
		old, err := scanChannel(tx.QueryRowContext(ctx, "SELECT "+channelColumns+" FROM alert_channels WHERE id = ?", id))
		// The kind stays: a channel never turns into another under its name.
		if errors.Is(err, sql.ErrNoRows) || err == nil && old.Kind != in.Kind {
			return Channel{}, ErrNotFound
		}
		if err != nil {
			return Channel{}, err
		}
		if sealed == nil {
			sealed = old.secret
			// A saved password is only ever sent to the mail server it was
			// entered for: someone at an open browser cannot point it elsewhere.
			if in.Kind == Email && in.Email.Username != "" && (old.secret == nil || old.purpose() != entered.purpose()) {
				return Channel{}, Invalid{"Enter the password again, because the mail server or the user name changed."}
			}
			// The same holds for an ntfy topic and its access token.
			if in.Kind == Ntfy && old.purpose() != entered.purpose() {
				return Channel{}, Invalid{"Enter the topic again, because the ntfy server changed."}
			}
			// A webhook that stays keeps the name of where it goes.
			if in.Kind == Webhook {
				settings, entered.Webhook = old.settings, old.Webhook
			}
			if in.Kind == Email && in.Email.Username == "" {
				sealed = nil
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE alert_channels SET name = ?, enabled = ?, events = ?, settings = ?, secret = ? WHERE id = ?",
			in.Name, in.Enabled, strings.Join(in.Events, ","), settings, sealed, id); err != nil {
			return Channel{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Channel{}, err
	}
	state := "on"
	if !in.Enabled {
		state = "off"
	}
	s.audit(ctx, user, action, in.Name, fmt.Sprintf("ok: %s, %s, for %s", in.Kind, state, strings.Join(in.Events, " ")))
	entered.ID = id
	return entered, nil
}

// Remove forgets a channel and its secret. The history of what was sent
// there stays.
func (s *Service) Remove(ctx context.Context, id int64, user string) error {
	var name string
	err := s.db.QueryRowContext(ctx, "DELETE FROM alert_channels WHERE id = ? RETURNING name", id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.audit(ctx, user, "remove alert channel", name, "ok")
	return nil
}

// Test sends a test message to a channel now, whether it is on or off, and
// reports why if that fails.
func (s *Service) Test(ctx context.Context, id int64, user string) error {
	c, err := s.channel(ctx, id)
	if err != nil {
		return err
	}
	err = s.send(ctx, c, message{Kind: "test", Level: testLevel, Title: "Test alert from IBRAMENU",
		Lines: []string{fmt.Sprintf("Alerts to “%s” are working.", c.Name)}, Link: s.linkFor(ctx, "test")})
	result := "ok"
	if err != nil {
		result = "failed: " + personText(err)
	}
	s.audit(ctx, user, "send test alert", c.Name, result)
	return err
}

// personText is what to show a person about a failed attempt.
func personText(err error) string {
	if ForPerson(err) {
		return err.Error()
	}
	return "Something went wrong. The server's log has the details."
}

// message is what a channel is sent.
type message struct {
	Kind, Level, Title string
	Lines              []string
	// Link is the address of the page in IBRAMENU that shows more, if
	// IBRAMENU knows its own address.
	Link string
}

// send delivers one message to one channel.
func (s *Service) send(ctx context.Context, c row, m message) error {
	ctx, cancel := context.WithTimeout(ctx, sendTime)
	defer cancel()
	secret := ""
	if c.secret != nil {
		var err error
		if secret, err = s.box.Open(c.secret, c.purpose()); err != nil {
			return NotSent{"Its saved webhook, token or password can't be read with this key file. Enter it again."}
		}
	}
	var err error
	switch c.Kind {
	case Discord:
		err = sendDiscord(ctx, s.http, secret, m)
	case Email:
		err = sendEmail(ctx, *c.Email, secret, m, s.now())
	case Ntfy:
		var saved ntfySecret
		if json.Unmarshal([]byte(secret), &saved) != nil || saved.Topic == "" || c.Ntfy == nil {
			err = NotSent{"Its saved topic can't be read. Enter it again."}
		} else {
			err = sendNtfy(ctx, s.open, c.Ntfy.Server, saved, m)
		}
	case Telegram:
		if c.Telegram == nil || secret == "" {
			err = NotSent{"Its saved bot token can't be read. Enter it again."}
		} else {
			err = sendTelegram(ctx, s.http, secret, c.Telegram.Chat, m)
		}
	case Webhook:
		err = sendWebhook(ctx, s.open, secret, m, s.now())
	default:
		err = NotSent{"Unknown channel type."}
	}
	if err != nil && !ForPerson(err) {
		slog.Error("an alert could not be sent", "channel", c.Name, "error", err)
	}
	return err
}

// Raise saves an alert and sends it to every channel that is on and wants
// to hear of its kind. Without such a channel, nothing is saved.
func (s *Service) Raise(ctx context.Context, e Event) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.raise(ctx, e); err != nil {
		slog.Error("an alert could not be saved", "title", e.Title, "error", err)
	}
}

// RaiseOnce raises an alert about something that lasts, the first time it
// is called with a key. Forget makes the key new again.
func (s *Service) RaiseOnce(ctx context.Context, key string, e Event) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	result, err := s.db.ExecContext(ctx, "INSERT INTO alert_states (key, since) VALUES (?, ?) ON CONFLICT (key) DO NOTHING", key, s.now().Unix())
	if err != nil {
		slog.Error("an alert could not be noted", "title", e.Title, "error", err)
		return
	}
	if n, _ := result.RowsAffected(); n > 0 {
		s.Raise(ctx, e)
	}
}

// Forget drops what RaiseOnce remembers under a key.
func (s *Service) Forget(ctx context.Context, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM alert_states WHERE key = ?", key); err != nil {
		slog.Error("a note about an alert could not be removed", "error", err)
	}
}

func (s *Service) raise(ctx context.Context, e Event) error {
	e.Title = clean(e.Title, 200)
	lines := []string{}
	for _, line := range e.Lines {
		if line = clean(line, maxLine); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > maxLines {
		more := len(lines) - (maxLines - 1)
		lines = append(lines[:maxLines-1], fmt.Sprintf("And %d more.", more))
	}
	text, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	channels, err := s.channels(ctx)
	if err != nil {
		return err
	}
	channels = slices.DeleteFunc(channels, func(c row) bool { return !c.Enabled || !slices.Contains(c.Events, e.Kind) })
	if len(channels) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	result, err := tx.ExecContext(ctx, "INSERT INTO alerts (at, kind, level, title, lines) VALUES (?, ?, ?, ?, ?)", now, e.saved(), e.Level, e.Title, string(text))
	if err != nil {
		return err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	for _, c := range channels {
		if _, err := tx.ExecContext(ctx, "INSERT INTO alert_deliveries (alert_id, channel_id, channel_name, state, next_try) VALUES (?, ?, ?, 'pending', ?)",
			id, c.ID, c.Name, now); err != nil {
			return err
		}
	}
	// Old alerts leave the history, and take what was sent of them along.
	if _, err := tx.ExecContext(ctx, "DELETE FROM alerts WHERE id <= ?", id-keepAlerts); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	slog.Info("alert", "kind", e.Kind, "level", e.Level, "title", e.Title)
	select {
	case s.nudge <- struct{}{}:
	default:
	}
	return nil
}

// Recent returns the latest alerts, newest first, with where each went.
func (s *Service) Recent(ctx context.Context, limit int) ([]Alert, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, at, kind, level, title, lines FROM alerts ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	list := []Alert{}
	for rows.Next() {
		a := Alert{Lines: []string{}, Deliveries: []Delivery{}}
		var lines string
		if err := rows.Scan(&a.ID, &a.At, &a.Kind, &a.Level, &a.Title, &lines); err != nil {
			rows.Close()
			return nil, err
		}
		json.Unmarshal([]byte(lines), &a.Lines)
		a.Kind = plainKind(a.Kind)
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range list {
		rows, err := s.db.QueryContext(ctx, "SELECT channel_name, state, detail FROM alert_deliveries WHERE alert_id = ? ORDER BY id", list[i].ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var d Delivery
			if err := rows.Scan(&d.Channel, &d.State, &d.Detail); err != nil {
				rows.Close()
				return nil, err
			}
			list[i].Deliveries = append(list[i].Deliveries, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// NotSent counts the alerts that some place hasn't got: those that failed
// and are tried again, and those that were given up in the last day. Ones
// whose place was removed or turned off first are not counted.
func (s *Service) NotSent(ctx context.Context) (waiting, failed int, err error) {
	// An alert is given up a day after it was raised.
	since := s.now().Add(-2 * keepTrying).Unix()
	err = s.db.QueryRowContext(ctx, `SELECT count(DISTINCT CASE WHEN d.state = 'pending' THEN d.alert_id END),
		count(DISTINCT CASE WHEN d.state = 'failed' AND a.at >= ? THEN d.alert_id END)
		FROM alert_deliveries d JOIN alerts a ON a.id = d.alert_id WHERE d.attempts > 0 AND d.state IN ('pending', 'failed')`, since).Scan(&waiting, &failed)
	return waiting, failed, err
}

// SendPending sends the alerts that wait for their first or next attempt.
func (s *Service) SendPending(ctx context.Context) {
	type waiting struct {
		id, channel, at int64
		attempts        int
		m               message
	}
	rows, err := s.db.QueryContext(ctx, `SELECT d.id, d.channel_id, d.attempts, a.at, a.kind, a.level, a.title, a.lines FROM alert_deliveries d
		JOIN alerts a ON a.id = d.alert_id WHERE d.state = 'pending' AND d.next_try <= ? ORDER BY d.id`, s.now().Unix())
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("the alerts that wait could not be read", "error", err)
		}
		return
	}
	var list []waiting
	for rows.Next() {
		var w waiting
		var lines string
		if rows.Scan(&w.id, &w.channel, &w.attempts, &w.at, &w.m.Kind, &w.m.Level, &w.m.Title, &lines) == nil {
			json.Unmarshal([]byte(lines), &w.m.Lines)
			list = append(list, w)
		}
	}
	rows.Close()
	save := func(w waiting, state, detail string, next int64) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := s.db.ExecContext(ctx, "UPDATE alert_deliveries SET state = ?, detail = ?, attempts = ?, next_try = ? WHERE id = ?",
			state, detail, w.attempts, next, w.id); err != nil {
			slog.Error("the result of an alert could not be saved", "error", err)
		}
	}
	// deliver reports false when IBRAMENU is stopping: what is left stays
	// pending and is sent after the next start.
	deliver := func(w waiting) bool {
		state, detail, next := "sent", "", int64(0)
		c, err := s.channel(ctx, w.channel)
		switch {
		case errors.Is(err, ErrNotFound):
			state, detail = "failed", "The channel was removed before this was sent."
		case err != nil:
			return true
		case !c.Enabled:
			state, detail = "failed", "The channel was turned off before this was sent."
		default:
			raised := time.Unix(w.at, 0)
			// The link is chosen by the whole kind, and the message carries the plain one.
			w.m.Link, w.m.Kind = s.linkFor(ctx, w.m.Kind), plainKind(w.m.Kind)
			if s.now().Sub(raised) >= lateAfter {
				w.m.Lines = append(w.m.Lines, s.lateLine(ctx, raised))
			}
			err = s.send(ctx, c, w.m)
			if ctx.Err() != nil {
				return false
			}
			w.attempts++
			if err != nil {
				state, detail = "pending", personText(err)
				if again, ok := nextTry(s.now(), raised, w.attempts); ok {
					next = again.Unix()
				} else {
					state = "failed"
					s.audit(ctx, "alerts", "send alert", c.Name, fmt.Sprintf("failed after %d attempts in a day: %s", w.attempts, detail))
				}
			}
		}
		save(w, state, detail, next)
		return true
	}
	for _, w := range list {
		if ctx.Err() != nil {
			return // it stays pending and is sent after the next start
		}
		goOn := true
		// An alert that IBRAMENU can't cope with must not keep the alerts
		// after it from being sent.
		if s.strikes.Try("sending an alert", w.id, func() { goOn = deliver(w) }) {
			save(w, "failed", "IBRAMENU ran into an error of its own while sending this. Its log has the details: please report them.", 0)
		}
		if !goOn {
			return
		}
	}
}
