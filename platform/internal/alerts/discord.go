package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// discordHosts are the only places a webhook address may point to, so that
// IBRAMENU cannot be made to post to another computer on the network.
var discordHosts = []string{"discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com"}

// Colours of the stripe beside a message in Discord.
const (
	red   = 0xE01212
	green = 0x15803D
	grey  = 0x8A7F8D
	blue  = 0x2563EB
)

// cleanWebhook reads the webhook address that a person pasted.
func cleanWebhook(typed string) (string, error) {
	wrong := Invalid{"That isn't a Discord webhook URL. It starts with https://discord.com/api/webhooks/"}
	u, err := url.Parse(strings.TrimSpace(typed))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !slices.Contains(discordHosts, strings.ToLower(u.Hostname())) {
		return "", wrong
	}
	// The address ends with the webhook's number and its secret.
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "api" || parts[1] != "webhooks" || parts[2] == "" || parts[3] == "" || len(typed) > 400 {
		return "", wrong
	}
	for _, part := range parts[2:] {
		for _, r := range part {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return "", wrong
			}
		}
	}
	return "https://" + strings.ToLower(u.Hostname()) + "/api/webhooks/" + parts[2] + "/" + parts[3], nil
}

func discordClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		// A redirect could send the message, and with it the names of
		// servers, somewhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// plain keeps Discord from reading a name as formatting or as a link.
var plain = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`, "#", `\#`)

func sendDiscord(ctx context.Context, client *http.Client, webhook string, m message) error {
	colour := red
	switch m.Level {
	case Recovered:
		colour = green
	case testLevel:
		colour = grey
	case Notice:
		colour = blue
	}
	lines := make([]string, len(m.Lines))
	for i, line := range m.Lines {
		lines[i] = "• " + plain.Replace(line)
	}
	embed := map[string]any{
		"title":       clean(plain.Replace(m.Title), 250),
		"description": cutText(strings.Join(lines, "\n"), 3900),
		"color":       colour,
	}
	if m.Link != "" {
		// Makes the title a link to the page in IBRAMENU.
		embed["url"] = m.Link
	}
	body, err := json.Marshal(map[string]any{
		"username": "IBRAMENU",
		// A server called "@everyone" must not ping the whole Discord server.
		"allowed_mentions": map[string]any{"parse": []string{}},
		"embeds":           []map[string]any{embed},
	})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		// The error names the address, and the address is the secret.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return NotSent{"Discord didn't answer in time."}
		}
		return NotSent{"Couldn't reach Discord. Check that the IBRAMENU server can reach the internet. (" + clean(err.Error(), 150) + ")"}
	}
	defer response.Body.Close()
	io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		return nil
	case response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusUnauthorized:
		return NotSent{"Discord doesn't know this webhook. It may have been deleted: create a new one in Discord and paste its URL here."}
	case response.StatusCode == http.StatusTooManyRequests:
		return NotSent{"Discord is receiving too many messages from this webhook right now."}
	default:
		return NotSent{fmt.Sprintf("Discord refused the message (HTTP %d).", response.StatusCode)}
	}
}

// cutText shortens text of several lines to max characters.
func cutText(text string, max int) string {
	if runes := []rune(text); len(runes) > max {
		return string(runes[:max-1]) + "…"
	}
	return text
}
