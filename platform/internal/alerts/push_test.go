package alerts

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const botToken = "123456789:AAE-very_SECRET-bot-token-0123456789abc"

// place is a fake ntfy server, Telegram or webhook receiver.
type place struct {
	mu     sync.Mutex
	code   int
	answer string
	bodies []map[string]any
	paths  []string
	auth   []string
	url    string
}

func newPlace(t *testing.T) *place {
	t.Helper()
	p := &place{code: http.StatusOK, answer: `{"ok":true,"result":[]}`}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.bodies, p.paths, p.auth = append(p.bodies, body), append(p.paths, r.Method+" "+r.URL.RequestURI()), append(p.auth, r.Header.Get("Authorization"))
		w.WriteHeader(p.code)
		io.WriteString(w, p.answer)
	}))
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

func (p *place) answers(code int, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.code, p.answer = code, text
}

func (p *place) last(t *testing.T) (map[string]any, string, string) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.bodies) == 0 {
		t.Fatal("nothing was sent")
	}
	n := len(p.bodies) - 1
	return p.bodies[n], p.paths[n], p.auth[n]
}

func (p *place) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.bodies)
}

// telegram leads the calls to Telegram to a fake one.
func telegram(t *testing.T) *place {
	p := newPlace(t)
	old := telegramAPI
	telegramAPI = p.url
	t.Cleanup(func() { telegramAPI = old })
	return p
}

func TestWhatAPersonEntersForAPhoneIsChecked(t *testing.T) {
	f := newFixture(t)
	events := []string{Linux}
	for name, tt := range map[string]struct {
		in   Request
		want string
	}{
		"ntfy: no topic":       {Request{Name: "x", Kind: Ntfy, Events: events}, "Enter the topic"},
		"ntfy: odd topic":      {Request{Name: "x", Kind: Ntfy, Events: events, Topic: "my topic/x"}, "A topic is up to 64"},
		"ntfy: topic in URL":   {Request{Name: "x", Kind: Ntfy, Events: events, Topic: "t", Ntfy: &NtfySettings{Server: "https://ntfy.sh/mytopic"}}, "without the topic"},
		"ntfy: no scheme":      {Request{Name: "x", Kind: Ntfy, Events: events, Topic: "t", Ntfy: &NtfySettings{Server: "ntfy.example.com"}}, "Enter the address of the ntfy server"},
		"ntfy: password":       {Request{Name: "x", Kind: Ntfy, Events: events, Topic: "t", Ntfy: &NtfySettings{Server: "https://ada:pw@ntfy.example.com"}}, "Enter the address of the ntfy server"},
		"ntfy: odd token":      {Request{Name: "x", Kind: Ntfy, Events: events, Topic: "t", Token: "tk_a\r\nX-Other: 1"}, "access token isn't valid"},
		"telegram: no token":   {Request{Name: "x", Kind: Telegram, Events: events, Telegram: &TelegramSettings{Chat: "42"}}, "Paste the bot token"},
		"telegram: odd token":  {Request{Name: "x", Kind: Telegram, Events: events, Token: "abc/../x", Telegram: &TelegramSettings{Chat: "42"}}, "isn't a bot token"},
		"telegram: no chat":    {Request{Name: "x", Kind: Telegram, Events: events, Token: botToken}, "Enter the chat ID"},
		"telegram: odd chat":   {Request{Name: "x", Kind: Telegram, Events: events, Token: botToken, Telegram: &TelegramSettings{Chat: "my chat"}}, "Enter the chat ID"},
		"webhook: none":        {Request{Name: "x", Kind: Webhook, Events: events}, "Paste the address"},
		"webhook: no scheme":   {Request{Name: "x", Kind: Webhook, Events: events, Webhook: "ha.example.com/api/webhook/x"}, "starting with https:// or http://"},
		"webhook: file":        {Request{Name: "x", Kind: Webhook, Events: events, Webhook: "file:///etc/passwd"}, "starting with https:// or http://"},
		"webhook: password":    {Request{Name: "x", Kind: Webhook, Events: events, Webhook: "https://ada:pw@ha.example.com/hook"}, "Leave the user name and password out"},
		"webhook: is Discord":  {Request{Name: "x", Kind: Webhook, Events: events, Webhook: webhook}, "Add it as a Discord channel"},
		"webhook: line breaks": {Request{Name: "x", Kind: Webhook, Events: events, Webhook: "https://ha.example.com/hook\r\nHost: other"}, "starting with https:// or http://"},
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

func TestTopicsTokensAndAddressesStaySecret(t *testing.T) {
	f := newFixture(t)
	f.add(t, Request{Name: "Phone", Kind: Ntfy, Enabled: true, Events: []string{Linux}, Topic: "SECRET-topic", Token: "tk_SECRETtoken"})
	f.add(t, Request{Name: "Bot", Kind: Telegram, Enabled: true, Events: []string{Linux}, Token: botToken, Telegram: &TelegramSettings{Chat: "-100123"}})
	f.add(t, Request{Name: "Home Assistant", Kind: Webhook, Enabled: true, Events: []string{Linux}, Webhook: "http://HA.example.com:8123/api/webhook/SECRET-hook?token=SECRET-query"})

	list, err := f.List(t.Context())
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	shown, _ := json.Marshal(list)
	for _, want := range []string{`"server":"https://ntfy.sh"`, `"chat":"-100123"`, `"host":"ha.example.com:8123"`} {
		if !strings.Contains(string(shown), want) {
			t.Errorf("the list doesn't show %s: %s", want, shown)
		}
	}
	var saved string
	rows, _ := f.db.Query("SELECT settings || hex(secret) FROM alert_channels")
	for rows.Next() {
		var one string
		rows.Scan(&one)
		saved += one
	}
	rows.Close()
	for _, secret := range []string{"SECRET-topic", "tk_SECRETtoken", botToken, "SECRET-hook", "SECRET-query"} {
		if strings.Contains(string(shown), secret) {
			t.Errorf("the list shows %s", secret)
		}
		if strings.Contains(saved, secret) || strings.Contains(saved, hexOf(secret)) {
			t.Errorf("the database holds %s unencrypted", secret)
		}
	}
}

func TestAnAlertReachesNtfy(t *testing.T) {
	f := newFixture(t)
	ntfy := newPlace(t)
	c := f.add(t, Request{Name: "Phone", Kind: Ntfy, Enabled: true, Events: []string{Linux}, Ntfy: &NtfySettings{Server: ntfy.url + "/"},
		Topic: "homelab-x7", Token: "tk_abc"})
	if c.Ntfy == nil || c.Ntfy.Server != ntfy.url {
		t.Fatalf("saved as %+v", c.Ntfy)
	}
	f.Raise(t.Context(), Event{Kind: Linux, Level: Problem, Title: "media isn't responding", Lines: []string{"First line.", "Second line."}})
	f.SendPending(t.Context())
	body, path, auth := ntfy.last(t)
	if path != "POST /" || auth != "Bearer tk_abc" {
		t.Errorf("sent as %s with %q", path, auth)
	}
	if body["topic"] != "homelab-x7" || body["title"] != "media isn't responding" || body["message"] != "First line.\nSecond line." || body["priority"] != 4.0 {
		t.Errorf("sent %v", body)
	}
	if _, linked := body["click"]; linked {
		t.Errorf("a link without an address: %v", body)
	}

	// Without lines, the title is the message.
	if err := f.Test(t.Context(), c.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	if body, _, _ := ntfy.last(t); body["title"] != "Test alert from IBRAMENU" || body["priority"] != 3.0 {
		t.Errorf("the test was sent as %v", body)
	}

	for code, want := range map[int]string{401: "refused the access token", 429: "too many messages", 404: "doesn't answer like an ntfy server", 500: "(HTTP 500)"} {
		ntfy.answers(code, "")
		if err := f.Test(t.Context(), c.ID, "ada"); !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), want) {
			t.Errorf("code %d: got %v, want %q", code, err, want)
		}
	}

	// The topic and token only ever go to the server they were entered for.
	changed := Request{Name: "Phone", Kind: Ntfy, Enabled: true, Events: []string{Linux}, Ntfy: &NtfySettings{Server: "https://ntfy.example.com"}}
	if _, err := f.Save(t.Context(), "ada", c.ID, changed); err == nil || !strings.Contains(err.Error(), "Enter the topic again") {
		t.Errorf("the saved topic moved to another server: %v", err)
	}
	// A change that keeps the server keeps them.
	ntfy.answers(200, "")
	same := Request{Name: "My phone", Kind: Ntfy, Enabled: true, Events: []string{Linux, Backup}, Ntfy: &NtfySettings{Server: ntfy.url}}
	if _, err := f.Save(t.Context(), "ada", c.ID, same); err != nil {
		t.Fatal(err)
	}
	if err := f.Test(t.Context(), c.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	if body, _, auth := ntfy.last(t); body["topic"] != "homelab-x7" || auth != "Bearer tk_abc" {
		t.Errorf("after a change it sent %v with %q", body, auth)
	}
}

func TestAnNtfyTopicThatNeedsAToken(t *testing.T) {
	f := newFixture(t)
	ntfy := newPlace(t)
	c := f.add(t, Request{Name: "Phone", Kind: Ntfy, Enabled: true, Events: []string{Linux}, Ntfy: &NtfySettings{Server: ntfy.url}, Topic: "t"})
	ntfy.answers(403, "")
	if err := f.Test(t.Context(), c.ID, "ada"); err == nil || !strings.Contains(err.Error(), "needs an access token") {
		t.Errorf("got %v", err)
	}
	if _, _, auth := ntfy.last(t); auth != "" {
		t.Errorf("sent %q without a token", auth)
	}
}

func TestAnAlertReachesTelegram(t *testing.T) {
	f := newFixture(t)
	api := telegram(t)
	f.http.Transport = nil
	c := f.add(t, Request{Name: "Bot", Kind: Telegram, Enabled: true, Events: []string{Backup}, Token: botToken, Telegram: &TelegramSettings{Chat: "-100123"}})
	f.Raise(t.Context(), Event{Kind: Backup, Level: Problem, Title: "Backup of <web> (101) failed", Lines: []string{"On node pve1 & co."}})
	f.SendPending(t.Context())
	body, path, _ := api.last(t)
	if path != "POST /bot"+botToken+"/sendMessage" {
		t.Errorf("sent to %s", path)
	}
	if want := "🔴 <b>Backup of &lt;web&gt; (101) failed</b>\n• On node pve1 &amp; co."; body["chat_id"] != "-100123" || body["text"] != want || body["parse_mode"] != "HTML" {
		t.Errorf("sent %v", body)
	}

	for _, tt := range []struct {
		code       int
		text, want string
	}{
		{401, `{"ok":false,"description":"Unauthorized"}`, "doesn't know this bot token"},
		{400, `{"ok":false,"description":"Bad Request: chat not found"}`, "Send your bot a message first"},
		{403, `{"ok":false,"description":"Forbidden: bot was blocked by the user"}`, "isn't allowed to write to that chat"},
		{400, `{"ok":false,"description":"Bad Request: message is too long"}`, "Telegram refused: Bad Request: message is too long"},
	} {
		api.answers(tt.code, tt.text)
		err := f.Test(t.Context(), c.ID, "ada")
		if !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("code %d: got %v, want %q", tt.code, err, tt.want)
		}
		if strings.Contains(err.Error(), botToken) {
			t.Errorf("the failure shows the token: %v", err)
		}
	}

	// A bot that can't be reached doesn't give its token away either.
	telegramAPI = "http://127.0.0.1:1"
	if err := f.Test(t.Context(), c.ID, "ada"); err == nil || !strings.Contains(err.Error(), "Couldn't reach Telegram") || strings.Contains(err.Error(), "AAE") {
		t.Errorf("got %v", err)
	}
	var audit string
	f.db.QueryRow("SELECT group_concat(result, ' ') FROM audit_log").Scan(&audit)
	if strings.Contains(audit, "AAE") {
		t.Errorf("the audit log holds the token: %s", audit)
	}
}

func TestTheChatsOfATelegramBotAreFound(t *testing.T) {
	f := newFixture(t)
	api := telegram(t)
	f.http.Transport = nil
	api.answers(200, `{"ok":true,"result":[
		{"update_id":1,"message":{"chat":{"id":4242,"first_name":"Ada","last_name":"L","type":"private"}}},
		{"update_id":2,"message":{"chat":{"id":4242,"first_name":"Ada","type":"private"}}},
		{"update_id":3,"my_chat_member":{"chat":{"id":-1001234567890,"title":"Homelab","type":"supergroup"}}},
		{"update_id":4,"channel_post":{"chat":{"id":-100999,"title":"News","type":"channel"}}},
		{"update_id":5,"edited_message":{"chat":{"id":7}}}]}`)
	chats, err := f.TelegramChats(t.Context(), " "+botToken+" ")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(chats)
	if want := `[{"id":"4242","name":"Ada L"},{"id":"-1001234567890","name":"Homelab"},{"id":"-100999","name":"News"}]`; string(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if _, path, _ := api.last(t); path != "POST /bot"+botToken+"/getUpdates" {
		t.Errorf("asked %s", path)
	}

	api.answers(409, `{"ok":false,"description":"Conflict: can't use getUpdates method while webhook is active"}`)
	if _, err := f.TelegramChats(t.Context(), botToken); err == nil || !strings.Contains(err.Error(), "Another program is reading") {
		t.Errorf("got %v", err)
	}
	before := api.count()
	if _, err := f.TelegramChats(t.Context(), "../../etc"); !errors.As(err, new(Invalid)) || api.count() != before {
		t.Errorf("an odd token was sent on: %v", err)
	}
}

func TestAnAlertReachesAWebhook(t *testing.T) {
	f := newFixture(t)
	hook := newPlace(t)
	c := f.add(t, Request{Name: "Gotify", Kind: Webhook, Enabled: true, Events: []string{Linux}, Webhook: hook.url + "/message?token=SECRET-query"})
	f.Raise(t.Context(), Event{Kind: Linux, Level: Recovered, Title: "media is responding again", Lines: []string{"It was unreachable for about 12 minutes."}})
	f.SendPending(t.Context())
	body, path, _ := hook.last(t)
	if path != "POST /message?token=SECRET-query" {
		t.Errorf("sent to %s", path)
	}
	for key, want := range map[string]any{
		"source": "IBRAMENU", "kind": "linux", "level": "recovered", "title": "media is responding again",
		"message": "It was unreachable for about 12 minutes.", "text": "media is responding again\nIt was unreachable for about 12 minutes.",
		"priority": 4.0, "time": float64(f.clock.Unix()),
	} {
		if body[key] != want {
			t.Errorf("%s is %v, want %v", key, body[key], want)
		}
	}

	// A change without a new address keeps the saved one, and its name.
	saved, err := f.Save(t.Context(), "ada", c.ID, Request{Name: "Gotify 2", Kind: Webhook, Enabled: true, Events: []string{Linux}})
	if err != nil || saved.Webhook == nil || saved.Webhook.Host != strings.TrimPrefix(hook.url, "http://") {
		t.Fatalf("saved as %+v, %v", saved.Webhook, err)
	}
	list, _ := f.List(t.Context())
	if list[0].Webhook == nil || list[0].Webhook.Host != saved.Webhook.Host {
		t.Errorf("the list shows %+v", list[0].Webhook)
	}

	for code, want := range map[int]string{302: "doesn't follow", 401: "token may be wrong", 404: "Nothing answers at that address", 500: "(HTTP 500)"} {
		hook.answers(code, "the answer is never shown")
		err := f.Test(t.Context(), c.ID, "ada")
		if !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), want) {
			t.Errorf("code %d: got %v, want %q", code, err, want)
		}
		if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "never shown") {
			t.Errorf("the failure shows too much: %v", err)
		}
	}
}

func TestAWebhookNeverGoesToALinkLocalAddress(t *testing.T) {
	f := newFixture(t)
	// Where clouds keep the keys of a machine.
	c := f.add(t, Request{Name: "Odd", Kind: Webhook, Enabled: true, Events: []string{Linux}, Webhook: "http://169.254.169.254/latest/meta-data/"})
	err := f.Test(t.Context(), c.ID, "ada")
	if !errors.As(err, new(NotSent)) || !strings.Contains(err.Error(), "that address isn't allowed") {
		t.Errorf("got %v", err)
	}
}
