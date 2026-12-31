package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// More kinds of channel: a push notification through ntfy, a message from a
// Telegram bot, and a web address that takes the alert as JSON.
const (
	Ntfy     = "ntfy"
	Telegram = "telegram"
	Webhook  = "webhook"
)

// NtfySettings say which ntfy server a channel publishes to. The topic and
// the access token are kept with the secrets.
type NtfySettings struct {
	// Server is the address of the ntfy server, such as https://ntfy.sh.
	Server string `json:"server"`
}

// TelegramSettings say which chat a bot writes to. The bot's token is kept
// with the secrets.
type TelegramSettings struct {
	// Chat is the chat's number, or the @name of a public channel.
	Chat string `json:"chat"`
}

// WebhookSettings say where a webhook goes, without the rest of its
// address, which may hold a token.
type WebhookSettings struct {
	Host string `json:"host"`
}

// ntfyPublic is the ntfy server that most people use.
const ntfyPublic = "https://ntfy.sh"

// telegramAPI is where Telegram's bots are reached. Tests change it.
var telegramAPI = "https://api.telegram.org"

var (
	ntfyTopic     = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)
	telegramToken = regexp.MustCompile(`^[0-9]{5,20}:[-_A-Za-z0-9]{30,80}$`)
	telegramChat  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

// ntfySecret is what is saved encrypted for an ntfy channel.
type ntfySecret struct {
	Topic string `json:"topic"`
	Token string `json:"token,omitempty"`
}

// openClient reaches the addresses that people enter themselves: their own
// ntfy server, Home Assistant, Gotify. Those are often on the home network,
// so private addresses are allowed. Link-local ones are not: nothing that
// takes alerts lives there, but the metadata service of a cloud does.
func openClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()) {
				return errors.New("that address isn't allowed")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 20 * time.Second,
		// The address was checked as the person typed it. A redirect could
		// lead the alert, and an access token, somewhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			// No proxy from the environment: a proxy would be handed the
			// address, and the address can be the secret.
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			MaxIdleConns:          4,
			IdleConnTimeout:       time.Minute,
		},
	}
}

// cleanNtfyServer reads the address of an ntfy server that a person typed.
// Empty means the public one.
func cleanNtfyServer(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return ntfyPublic, nil
	}
	wrong := Invalid{"Enter the address of the ntfy server, such as https://ntfy.sh or http://192.168.1.20:8080, without the topic."}
	u, err := url.Parse(typed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || len(typed) > 300 {
		return "", wrong
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// cleanWebhookURL reads the address of a webhook that a person pasted, and
// returns it with the part of it that may be shown.
func cleanWebhookURL(typed string) (address, host string, err error) {
	typed = strings.TrimSpace(typed)
	u, err := url.Parse(typed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.Fragment != "" || len(typed) > 1000 ||
		strings.ContainsAny(typed, " \t\r\n") {
		return "", "", Invalid{"Enter the full address the alert is posted to, starting with https:// or http://"}
	}
	if u.User != nil {
		return "", "", Invalid{"Leave the user name and password out of the address. A token in the address is fine."}
	}
	if slices.Contains(discordHosts, strings.ToLower(u.Hostname())) {
		return "", "", Invalid{"That's a Discord webhook. Add it as a Discord channel instead, so the alert looks right there."}
	}
	return u.String(), strings.ToLower(u.Host), nil
}

// post sends body as JSON and returns the answer's code and the start of
// its text. who names the other side in a failure, such as "the ntfy server".
func post(ctx context.Context, client *http.Client, address string, header map[string]string, body any, who string) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, NotSent{"The saved address of " + who + " isn't valid. Enter it again."}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "IBRAMENU")
	for name, value := range header {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		// The error names the address, and the address can hold a secret.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return 0, nil, NotSent{upper(who) + " didn't answer in time."}
		}
		return 0, nil, NotSent{"Couldn't reach " + who + ". Check that the IBRAMENU server can reach it. (" + clean(err.Error(), 150) + ")"}
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(response.Body, 16<<10))
	io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	return response.StatusCode, text, nil
}

// upper starts a sentence with a name such as "the ntfy server".
func upper(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func ok(code int) bool { return code >= 200 && code < 300 }

func sendNtfy(ctx context.Context, client *http.Client, server string, secret ntfySecret, m message) error {
	// A phone shows the title in bold and the message under it.
	text := strings.Join(m.Lines, "\n")
	title := m.Title
	if text == "" {
		text, title = m.Title, "IBRAMENU"
	}
	priority, tag := 3, "information_source"
	switch m.Level {
	case Problem:
		priority, tag = 4, "warning"
	case Recovered:
		tag = "white_check_mark"
	}
	body := map[string]any{"topic": secret.Topic, "title": clean(title, 250), "message": cutText(text, 3500), "priority": priority, "tags": []string{tag}}
	if m.Link != "" {
		body["click"] = m.Link
	}
	header := map[string]string{}
	if secret.Token != "" {
		header["Authorization"] = "Bearer " + secret.Token
	}
	code, _, err := post(ctx, client, server+"/", header, body, "the ntfy server")
	switch {
	case err != nil:
		return err
	case ok(code):
		return nil
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		if secret.Token == "" {
			return NotSent{"The ntfy server needs an access token for this topic. Add one to this channel."}
		}
		return NotSent{"The ntfy server refused the access token, or the token may not publish to this topic."}
	case code == http.StatusTooManyRequests:
		return NotSent{"The ntfy server is receiving too many messages from here right now."}
	case code == http.StatusNotFound || code == http.StatusMethodNotAllowed:
		return NotSent{"That address doesn't answer like an ntfy server. Check the server address."}
	default:
		return NotSent{fmt.Sprintf("The ntfy server refused the message (HTTP %d).", code)}
	}
}

// telegramAnswer is how Telegram answers every call.
type telegramAnswer struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
}

// telegramProblem says in words why Telegram refused a call.
func telegramProblem(code int, text []byte) error {
	var answer telegramAnswer
	json.Unmarshal(text, &answer)
	said := strings.ToLower(answer.Description)
	switch {
	case code == http.StatusUnauthorized || code == http.StatusNotFound:
		return NotSent{"Telegram doesn't know this bot token. Copy it again from @BotFather."}
	case strings.Contains(said, "chat not found"):
		return NotSent{"Telegram can't find that chat. Send your bot a message first, then check the chat ID."}
	case code == http.StatusForbidden:
		return NotSent{"The bot isn't allowed to write to that chat. Send the bot a message first, or add it to the group."}
	case code == http.StatusTooManyRequests:
		return NotSent{"Telegram is receiving too many messages from this bot right now."}
	case code == http.StatusConflict:
		return NotSent{"Another program is reading this bot's messages. Use a bot of its own for IBRAMENU, or enter the chat ID by hand."}
	case answer.Description != "":
		return NotSent{"Telegram refused: " + clean(answer.Description, 150)}
	default:
		return NotSent{fmt.Sprintf("Telegram refused the message (HTTP %d).", code)}
	}
}

func sendTelegram(ctx context.Context, client *http.Client, token, chat string, m message) error {
	mark := "🔴"
	switch m.Level {
	case Recovered:
		mark = "🟢"
	case Notice, testLevel:
		mark = "🔵"
	}
	lines := make([]string, len(m.Lines))
	for i, line := range m.Lines {
		lines[i] = "• " + line
	}
	// Cut before the signs are escaped, so that no escape is cut in half.
	text := mark + " <b>" + html.EscapeString(clean(m.Title, 250)) + "</b>"
	if len(lines) > 0 {
		text += "\n" + html.EscapeString(cutText(strings.Join(lines, "\n"), 3000))
	}
	if m.Link != "" {
		text += "\n<a href=\"" + html.EscapeString(m.Link) + "\">Open IBRAMENU</a>"
	}
	code, answer, err := post(ctx, client, telegramAPI+"/bot"+token+"/sendMessage", nil, map[string]any{
		"chat_id": chat, "text": text, "parse_mode": "HTML", "link_preview_options": map[string]any{"is_disabled": true},
	}, "Telegram")
	if err != nil {
		return err
	}
	if ok(code) {
		return nil
	}
	return telegramProblem(code, answer)
}

// Chat is a Telegram chat that a bot could write to.
type Chat struct {
	// ID is what goes into the channel as its chat ID.
	ID string `json:"id"`
	// Name is the person's or the group's name.
	Name string `json:"name"`
}

// TelegramChats lists the chats that wrote to a bot lately, so that nobody
// has to look up a chat's number by hand. It changes nothing at Telegram.
func (s *Service) TelegramChats(ctx context.Context, token string) ([]Chat, error) {
	token = strings.TrimSpace(token)
	if !telegramToken.MatchString(token) {
		return nil, Invalid{"That isn't a bot token. It looks like 123456789:AAE… and comes from @BotFather."}
	}
	ctx, cancel := context.WithTimeout(ctx, sendTime)
	defer cancel()
	code, text, err := post(ctx, s.http, telegramAPI+"/bot"+token+"/getUpdates", nil,
		map[string]any{"limit": 100, "timeout": 0, "allowed_updates": []string{"message", "channel_post", "my_chat_member"}}, "Telegram")
	if err != nil {
		return nil, err
	}
	if !ok(code) {
		return nil, telegramProblem(code, text)
	}
	type chat struct {
		ID        json.Number `json:"id"`
		Title     string      `json:"title"`
		FirstName string      `json:"first_name"`
		LastName  string      `json:"last_name"`
		Username  string      `json:"username"`
	}
	type from struct {
		Chat chat `json:"chat"`
	}
	var answer telegramAnswer
	var updates []struct {
		Message      *from `json:"message"`
		ChannelPost  *from `json:"channel_post"`
		MyChatMember *from `json:"my_chat_member"`
	}
	if err := json.Unmarshal(text, &answer); err != nil || !answer.OK || json.Unmarshal(answer.Result, &updates) != nil {
		return nil, NotSent{"Telegram's answer couldn't be read. Enter the chat ID by hand."}
	}
	list := []Chat{}
	for _, update := range updates {
		for _, from := range []*from{update.Message, update.ChannelPost, update.MyChatMember} {
			if from == nil || !telegramChat.MatchString(from.Chat.ID.String()) {
				continue
			}
			name := from.Chat.Title
			if name == "" {
				name = strings.TrimSpace(from.Chat.FirstName + " " + from.Chat.LastName)
			}
			if name == "" {
				name = from.Chat.Username
			}
			found := Chat{ID: from.Chat.ID.String(), Name: clean(name, 80)}
			if !slices.ContainsFunc(list, func(c Chat) bool { return c.ID == found.ID }) {
				list = append(list, found)
			}
		}
	}
	return list, nil
}

func sendWebhook(ctx context.Context, client *http.Client, address string, m message, now time.Time) error {
	lines := m.Lines
	if lines == nil {
		lines = []string{}
	}
	// Gotify counts from 0 to 10, and treats 8 and more as urgent.
	priority := 4
	if m.Level == Problem {
		priority = 8
	}
	text := m.Title
	if len(lines) > 0 {
		text += "\n" + strings.Join(lines, "\n")
	}
	body := map[string]any{
		"source": "IBRAMENU",
		"kind":   m.Kind,
		"level":  m.Level,
		"title":  m.Title,
		"lines":  lines,
		// Gotify and many others read "message", Slack and Mattermost "text".
		"message":  strings.Join(lines, "\n"),
		"text":     text,
		"priority": priority,
		"time":     now.Unix(),
	}
	if m.Link != "" {
		body["link"] = m.Link
	}
	if len(lines) == 0 {
		body["message"] = m.Title
	}
	code, _, err := post(ctx, client, address, nil, body, "the webhook")
	switch {
	case err != nil:
		return err
	case ok(code):
		return nil
	case code >= 300 && code < 400:
		return NotSent{fmt.Sprintf("The webhook sends the alert on to another address (HTTP %d), and IBRAMENU doesn't follow. Enter the final address.", code)}
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return NotSent{fmt.Sprintf("The webhook refused the alert (HTTP %d). Its token may be wrong or missing from the address.", code)}
	case code == http.StatusNotFound:
		return NotSent{"Nothing answers at that address (HTTP 404). Check the webhook's address."}
	default:
		return NotSent{fmt.Sprintf("The webhook refused the alert (HTTP %d).", code)}
	}
}
