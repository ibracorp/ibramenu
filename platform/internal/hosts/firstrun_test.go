package hosts

import (
	"strings"
	"testing"
)

// Every app that opens a port says something at install, unless it has its
// own sign-in from the start. The catalogue's checks make a recipe that
// opens a port say how it starts, so a new app can't be left out of the
// warning about public addresses.
func TestEveryPublishedAppSaysHowItStarts(t *testing.T) {
	for _, app := range Catalogue() {
		switch {
		case !app.Published && app.Start != "":
			t.Errorf("%s opens no port, but says it starts as %q", app.ID, app.Start)
		case app.Start != StartOwn && app.FirstRun == "":
			t.Errorf("%s has nothing to show at install", app.ID)
		case strings.Contains(app.FirstRun, "\n") || strings.Contains(app.FirstRun, "  "):
			t.Errorf("%s: the first steps aren't one line: %q", app.ID, app.FirstRun)
		}
	}
}

func TestFirstRunNotes(t *testing.T) {
	for id, want := range map[string]string{
		"calibre-web":    "admin123",                                         // the recipe's own note
		"sonarr":         "becomes its administrator",                        // made from how it starts
		"home-assistant": "add-on store",                                     // how it starts, then what to know
		"portainer":      "within five minutes",                              //
		"code-server":    "sudo grep PASSWORD /opt/appdata/code-server/.env", // how to read the generated password
		"ollama":         "Ollama has no password",                           //
		"tdarr":          "Tdarr has no sign-in",                             //
		"vaultwarden":    "sudo grep ADMIN_TOKEN",                            //
		"qbittorrent":    "port for incoming connections",                    //
	} {
		app, _ := catalogueApp(id)
		if !strings.Contains(app.FirstRun, want) {
			t.Errorf("%s: %q doesn't say %q", id, app.FirstRun, want)
		}
	}
	// Notes about a newer version are not shown at install, and first steps
	// are not shown before an update.
	for _, app := range Catalogue() {
		if app.UpgradeNotes != "" && strings.Contains(app.FirstRun, app.UpgradeNotes) {
			t.Errorf("%s shows its upgrade notes at install: %q", app.ID, app.FirstRun)
		}
		if strings.Contains(app.UpgradeNotes, "straight after installing") {
			t.Errorf("%s: its upgrade notes are about the first start: %q", app.ID, app.UpgradeNotes)
		}
		if app.UpdateByHand && app.UpgradeNotes == "" {
			t.Errorf("%s is updated by hand, with nothing to read first", app.ID)
		}
	}
	// An app with no port and no notes says nothing.
	if app, _ := catalogueApp("unpackerr"); app.FirstRun != "" || app.Published || app.Start != "" || app.Binds {
		t.Errorf("Unpackerr: %+v", app)
	}
	// Plex uses the server's network: anyone can reach it, and there is no
	// port of its own to put on one address.
	if app, _ := catalogueApp("plex"); !app.Published || app.Binds {
		t.Errorf("Plex: published %v, binds %v", app.Published, app.Binds)
	}
	if app, _ := catalogueApp("sonarr"); !app.Binds {
		t.Error("Sonarr publishes a port, so its address can be chosen")
	}
}

// A schedule only leaves an app to a person when its recipe says so. Notes
// alone, which most recipes once had for the first start, don't.
func TestOnlyMarkedAppsAreUpdatedByHand(t *testing.T) {
	var byHand []string
	for _, app := range Catalogue() {
		if app.UpdateByHand {
			byHand = append(byHand, app.ID)
		}
	}
	if got := strings.Join(byHand, " "); got != "authentik immich nextcloud" {
		t.Errorf("updated by hand: %s", got)
	}
}
