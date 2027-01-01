package hosts

import (
	"slices"
	"strings"
	"testing"
)

// A recipe that opens a port must say what it is like at its first start,
// so that a new app can't be left out of the warning about public addresses.
func TestEveryPublishedAppSaysHowItStarts(t *testing.T) {
	kinds := []string{StartOpen, StartSetup, StartPassword, StartSignUp, StartOwn}
	known := map[string]bool{}
	for _, app := range Catalogue() {
		known[app.ID] = true
		start, listed := firstStart[app.ID]
		switch {
		case app.Published && !listed:
			t.Errorf("%s opens a port: add it to firstStart in firstrun.go, with StartOwn if it has its own sign-in from the start", app.ID)
		case !app.Published && listed:
			t.Errorf("%s opens no port, so it doesn't belong in firstStart", app.ID)
		case !slices.Contains(kinds, start):
			t.Errorf("%s: %q isn't a way to start", app.ID, start)
		}
		if app.Start != StartOwn && app.FirstRun == "" {
			t.Errorf("%s has nothing to show at install", app.ID)
		}
	}
	for _, list := range [][]string{upgradeOnly, notesSayStart} {
		for _, id := range list {
			if !known[id] {
				t.Errorf("%s isn't in the catalogue", id)
			}
		}
	}
	for id := range firstStart {
		if !known[id] {
			t.Errorf("firstStart: %s isn't in the catalogue", id)
		}
	}
	for id := range firstRunNotes {
		if !known[id] {
			t.Errorf("firstRunNotes: %s isn't in the catalogue", id)
		}
	}
}

func TestFirstRunNotes(t *testing.T) {
	for id, want := range map[string]string{
		"calibre-web":    "admin123",                      // the recipe's own note, once
		"sonarr":         "becomes its administrator",     // made from how it starts
		"home-assistant": "becomes its administrator",     // how it starts, then the recipe's note
		"portainer":      "within five minutes",           // kept here until the recipe says it
		"code-server":    "/opt/appdata/code-server/.env", // where the generated password is
		"ollama":         "Ollama has no password",        // the recipe's own note
		"tdarr":          "Tdarr has no sign-in",          // how it starts
		"vaultwarden":    "turn sign-ups off",
	} {
		app, _ := catalogueApp(id)
		if !strings.Contains(app.FirstRun, want) {
			t.Errorf("%s: %q doesn't say %q", id, app.FirstRun, want)
		}
	}
	if app, _ := catalogueApp("home-assistant"); !strings.Contains(app.FirstRun, "add-on store") {
		t.Errorf("Home Assistant lost its recipe's note: %q", app.FirstRun)
	}
	if app, _ := catalogueApp("calibre-web"); strings.Count(app.FirstRun, "admin123") != 1 || strings.Contains(app.FirstRun, "anyone can look up") {
		t.Errorf("Calibre-Web says its password twice: %q", app.FirstRun)
	}
	// Notes that are only about a newer version are not shown at install.
	for _, id := range upgradeOnly {
		if app, _ := catalogueApp(id); strings.Contains(app.FirstRun, app.UpgradeNotes) {
			t.Errorf("%s shows its upgrade notes at install: %q", id, app.FirstRun)
		}
	}
	// An app with no port and no notes says nothing.
	if app, _ := catalogueApp("unpackerr"); app.FirstRun != "" || app.Published || app.Start != "" {
		t.Errorf("Unpackerr: %+v", app)
	}
	if app, _ := catalogueApp("plex"); !app.Published {
		t.Error("Plex uses the server's network, so it counts as published")
	}
}
