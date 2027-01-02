package alerts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Settings are what all alerts share: the address that they link back to,
// and when the weekly summary is sent.
type Settings struct {
	// Address is where people open IBRAMENU, such as
	// https://ibramenu.example.com:8090. Empty: alerts carry no link.
	Address string `json:"address"`
	// SummaryDay is the day of the week of the summary, 0 for Sunday, and
	// SummaryTime its time of day, such as "08:00".
	SummaryDay  int    `json:"summaryDay"`
	SummaryTime string `json:"summaryTime"`
	// Zone is the time zone of that time, such as "Australia/Sydney".
	// Empty means that nobody chose one yet, and UTC is used.
	Zone string `json:"zone"`
}

// settingsName is the row of the settings table that holds them.
const settingsName = "alerts"

var usualSettings = Settings{SummaryDay: 1, SummaryTime: "08:00"}

// cleanAddress reads the address of IBRAMENU that a person typed, or that
// their browser reported. Empty stays empty.
func cleanAddress(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", nil
	}
	u, err := url.Parse(typed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
		strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || len(typed) > 300 {
		return "", Invalid{"Enter the address you open IBRAMENU at, such as https://ibramenu.example.com:8090, without a page after it."}
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// minuteOf reads a time of day such as "08:00".
func minuteOf(text string) (int, bool) {
	at, err := time.Parse("15:04", text)
	if err != nil {
		return 0, false
	}
	return at.Hour()*60 + at.Minute(), true
}

func (in *Settings) check() error {
	address, err := cleanAddress(in.Address)
	if err != nil {
		return err
	}
	in.Address = address
	if in.SummaryDay < 0 || in.SummaryDay > 6 {
		return Invalid{"Choose a day of the week for the summary."}
	}
	if _, ok := minuteOf(in.SummaryTime); !ok {
		return Invalid{"Enter the time of the summary as hours and minutes, such as 08:00."}
	}
	if in.Zone != "" {
		if _, err := time.LoadLocation(in.Zone); err != nil || len(in.Zone) > 64 || in.Zone == "Local" {
			return Invalid{"That time zone isn't known. It looks like Australia/Sydney or Europe/London."}
		}
	}
	return nil
}

// Settings returns the saved settings, or the usual ones.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var text string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE name = ?", settingsName).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return usualSettings, nil
	}
	if err != nil {
		return Settings{}, err
	}
	saved := usualSettings
	if json.Unmarshal([]byte(text), &saved) != nil || saved.check() != nil {
		return usualSettings, nil
	}
	return saved, nil
}

func (s *Service) writeSettings(ctx context.Context, in Settings) error {
	text, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO settings (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value", settingsName, string(text))
	return err
}

var dayNames = [...]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// SaveSettings changes the settings.
func (s *Service) SaveSettings(ctx context.Context, user string, in Settings) (Settings, error) {
	if err := in.check(); err != nil {
		return Settings{}, err
	}
	if err := s.writeSettings(ctx, in); err != nil {
		return Settings{}, err
	}
	link := "no link"
	if in.Address != "" {
		link = "links to " + in.Address
	}
	zone := in.Zone
	if zone == "" {
		zone = "UTC"
	}
	s.audit(ctx, user, "change alert settings", "IBRAMENU", fmt.Sprintf("ok: %s, summary on %s at %s %s", link, dayNames[in.SummaryDay], in.SummaryTime, zone))
	return in, nil
}

// Remember fills in what nobody has set yet, from what the browser of the
// person who adds a channel reports: the address it opened IBRAMENU at, and
// its time zone. What is set already stays, and what isn't valid is left out.
func (s *Service) Remember(ctx context.Context, address, zone string) {
	saved, err := s.Settings(ctx)
	if err != nil {
		return
	}
	changed := false
	if saved.Address == "" {
		if address, err := cleanAddress(address); err == nil && address != "" {
			saved.Address, changed = address, true
		}
	}
	if saved.Zone == "" && zone != "" {
		try := saved
		if try.Zone = zone; try.check() == nil {
			saved.Zone, changed = zone, true
		}
	}
	if changed {
		s.writeSettings(ctx, saved)
	}
}

// pages is where an alert of each kind links to.
var pages = map[string]string{
	Backup: "/proxmox", Proxmox: "/proxmox", Guest: "/proxmox",
	Backup + "/" + OwnBackup: "/backup",
	Linux:                    "/linux",
	Check:                    "/maintenance", Patch: "/maintenance",
	Disk: "/", Version: "/", Summary: "/",
	Certificate: "/alerts", "test": "/alerts",
	SignIn: "/activity",
	App:    "/apps",
}

// linkFor returns the address of the page that says more about an alert of
// a kind, or nothing if IBRAMENU doesn't know its own address.
func (s *Service) linkFor(ctx context.Context, kind string) string {
	saved, err := s.Settings(ctx)
	if err != nil || saved.Address == "" {
		return ""
	}
	return saved.Address + pages[kind]
}
