package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ibracorp/ibramenu/platform/internal/alerts"
)

// latestAlerts is how many alerts the Alerts page lists.
const latestAlerts = 30

// listAlerts answers with everything the Alerts page shows: the channels
// and the latest alerts with where each went. It never includes a webhook
// address or a password.
func (s *server) listAlerts(w http.ResponseWriter, r *http.Request) {
	channels, err := s.alerts.List(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	recent, err := s.alerts.Recent(r.Context(), latestAlerts)
	if err != nil {
		writeError(w, r, err)
		return
	}
	settings, err := s.alerts.Settings(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": channels, "alerts": recent, "settings": settings})
}

// alertChannelID reads the channel's number from the address.
func alertChannelID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, alerts.ErrNotFound
	}
	return id, nil
}

// saveAlertChannel adds a channel, or changes the one that the address names.
func (s *server) saveAlertChannel(w http.ResponseWriter, r *http.Request) {
	var id int64
	if r.PathValue("id") != "" {
		var err error
		if id, err = alertChannelID(r); err != nil {
			writeError(w, r, err)
			return
		}
	}
	var in struct {
		Name    string   `json:"name"`
		Kind    string   `json:"kind"`
		Enabled bool     `json:"enabled"`
		Events  []string `json:"events"`
		// For Discord and for a webhook. Left empty, a saved one is kept.
		Webhook string `json:"webhook"`
		// For email. An empty password keeps a saved one.
		Email    *alerts.EmailSettings `json:"email"`
		Password string                `json:"password"`
		// For ntfy. An empty topic keeps the saved topic and access token.
		Ntfy  *alerts.NtfySettings `json:"ntfy"`
		Topic string               `json:"topic"`
		// The access token of an ntfy topic, or the token of a Telegram bot.
		Token    string                   `json:"token"`
		Telegram *alerts.TelegramSettings `json:"telegram"`
		// Zone is the time zone of the person's browser, for the weekly
		// summary, until someone chooses one.
		Zone string `json:"zone"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	saved, err := s.alerts.Save(r.Context(), signedInUser(r).Name, id, alerts.Request{Name: in.Name, Kind: in.Kind, Enabled: in.Enabled,
		Events: in.Events, Webhook: in.Webhook, Email: in.Email, Password: in.Password,
		Ntfy: in.Ntfy, Topic: in.Topic, Token: in.Token, Telegram: in.Telegram})
	if err != nil {
		writeError(w, r, err)
		return
	}
	// The browser's own address is where alerts link back to, until
	// someone enters another.
	s.alerts.Remember(r.Context(), r.Header.Get("Origin"), in.Zone)
	writeJSON(w, http.StatusOK, saved)
}

// saveAlertSettings changes the address that alerts link back to and the
// time of the weekly summary.
func (s *server) saveAlertSettings(w http.ResponseWriter, r *http.Request) {
	var in alerts.Settings
	if !readJSON(w, r, &in) {
		return
	}
	saved, err := s.alerts.SaveSettings(r.Context(), signedInUser(r).Name, in)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// sendSummaryNow sends the weekly summary right away, to try it.
func (s *server) sendSummaryNow(w http.ResponseWriter, r *http.Request) {
	if err := s.alerts.SummaryNow(r.Context(), signedInUser(r).Name); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *server) removeAlertChannel(w http.ResponseWriter, r *http.Request) {
	id, err := alertChannelID(r)
	if err == nil {
		err = s.alerts.Remove(r.Context(), id, signedInUser(r).Name)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// testAlertChannel sends a test message to a channel and waits for the
// result, so that the page can say why it failed.
func (s *server) testAlertChannel(w http.ResponseWriter, r *http.Request) {
	id, err := alertChannelID(r)
	if err == nil {
		err = s.alerts.Test(r.Context(), id, signedInUser(r).Name)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// telegramChats lists the chats that wrote to a Telegram bot lately, so
// that the person can pick one instead of looking up its number.
func (s *server) telegramChats(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	chats, err := s.alerts.TelegramChats(r.Context(), in.Token)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
}

// alertProblem answers a request that the alerts refused. It reports false
// for an error that is not theirs.
func alertProblem(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, alerts.ErrNotFound):
		writeJSON(w, http.StatusNotFound, problem{err.Error()})
	case errors.Is(err, alerts.ErrTooMany):
		writeJSON(w, http.StatusConflict, problem{err.Error()})
	case errors.As(err, new(alerts.NotSent)):
		writeJSON(w, http.StatusBadGateway, problem{err.Error()})
	case alerts.ForPerson(err):
		writeJSON(w, http.StatusUnprocessableEntity, problem{err.Error()})
	default:
		return false
	}
	return true
}
