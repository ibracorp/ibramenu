package hosts

import (
	"slices"
	"strings"
)

// What an app is like the first time it starts: who can use it before
// anyone has set it up, and what to do straight after installing it.
//
// These facts belong in each recipe. They are kept here for now, because a
// recipe is built into the agents and is part of the recipe's fingerprint:
// a change to one only reaches a server with a new, signed agent. Move
// them into app.yaml with the next agent release.

// What someone who reaches a new app finds, before its owner has set it up.
const (
	// StartOpen is an app without a sign-in: whoever reaches it can use it.
	StartOpen = "open"
	// StartSetup is an app whose first visitor creates the administrator
	// account, or runs the first-time setup.
	StartSetup = "setup"
	// StartPassword is an app that starts with a password everyone can look up.
	StartPassword = "password"
	// StartSignUp is an app where every visitor can create an account.
	StartSignUp = "signup"
	// StartOwn is an app that has its own sign-in from the first start, or
	// that is made to face the internet. Nothing is said about it.
	StartOwn = ""
)

// firstStart says what each app that publishes a port is like at its first
// start. An app that publishes a port must be listed here, also when there
// is nothing to say (StartOwn), so that a new recipe can't be forgotten: a
// test compares the list with the catalogue.
//
// The entries follow each app's own guide and the recipe's settings. None
// was tried for this list, so where a guide and an app disagree, the app is
// right and the entry is to be corrected.
var firstStart = map[string]string{
	"actual-budget":   StartSetup,    // the first visitor sets the server's password
	"audiobookshelf":  StartSetup,    // the first visitor creates the root user
	"authentik":       StartSetup,    // /if/flow/initial-setup/ sets the password of akadmin
	"bazarr":          StartOpen,     // no sign-in until one is chosen under Settings
	"calibre-web":     StartPassword, // admin / admin123
	"changedetection": StartOpen,     // no password until one is set
	"clamav":          StartOpen,     // the scanner port takes files from anyone
	"code-server":     StartOwn,      // asks for the password generated on the server
	"dozzle":          StartOpen,     // no sign-in, and it shows every container's log
	"emby":            StartSetup,    // first-time wizard
	"flaresolverr":    StartOpen,     // no sign-in at all
	"freshrss":        StartSetup,    // first-time install page
	"gitea":           StartSetup,    // install page, then the first account is the administrator
	"grafana":         StartPassword, // admin / admin
	"homarr":          StartSetup,    // onboarding creates the first administrator
	"home-assistant":  StartSetup,    // onboarding creates the owner
	"homepage":        StartOpen,     // no sign-in at all
	"immich":          StartSetup,    // the first account is the administrator
	"jellyfin":        StartSetup,    // first-time wizard
	"kavita":          StartSetup,    // the first account is the administrator
	"komf":            StartOpen,     // its API has no sign-in
	"komga":           StartSetup,    // the first visitor creates the administrator
	"lidarr":          StartSetup,    // the first visitor chooses the sign-in
	"linkwarden":      StartSignUp,   // registration is open
	"mealie":          StartPassword, // built-in starting account until the first-time setup
	"metube":          StartOpen,     // no sign-in at all
	"navidrome":       StartSetup,    // the first visitor creates the administrator
	"nextcloud":       StartSetup,    // the first visitor creates the administrator
	"npm":             StartSetup,    // the first visitor creates the administrator
	"ntfy":            StartOpen,     // anyone can read and send until users are added
	"ollama":          StartOpen,     // its API has no sign-in
	"ombi":            StartSetup,    // first-time wizard
	"open-webui":      StartSetup,    // the first account is the administrator
	"paperless-ngx":   StartSetup,    // the first account is created in the browser
	"plex":            StartOwn,      // must be claimed with a Plex account
	"portainer":       StartSetup,    // the first visitor creates the administrator
	"prowlarr":        StartSetup,    // the first visitor chooses the sign-in
	"qbittorrent":     StartOwn,      // a temporary password, printed in the log
	"radarr":          StartSetup,
	"radarr4k":        StartSetup,
	"sabnzbd":         StartSetup, // first-time wizard, no password until one is set
	"searxng":         StartOpen,  // a search page for whoever reaches it
	"seerr":           StartSetup, // first-time setup
	"sonarr":          StartSetup,
	"sonarr4k":        StartSetup,
	"stirling-pdf":    StartOpen,   // no sign-in unless it is turned on
	"swag":            StartOwn,    // a reverse proxy, made to face the internet
	"syncthing":       StartOpen,   // no password until one is set
	"tautulli":        StartSetup,  // first-time wizard
	"tdarr":           StartOpen,   // no sign-in unless it is turned on
	"traefik":         StartOwn,    // a reverse proxy, made to face the internet
	"uptime-kuma":     StartSetup,  // the first visitor creates the administrator
	"vaultwarden":     StartSignUp, // anyone can create an account until sign-ups are turned off
	"wizarr":          StartSetup,  // the first visitor creates the administrator
}

// upgradeOnly lists the apps whose "upgrade.notes" in the recipe are about
// moving to a newer version and say nothing to someone who installs the app
// for the first time. Every other recipe's notes are shown at install too:
// most of them are about the first start and were only ever shown before
// an update.
var upgradeOnly = []string{"authentik", "immich", "uptime-kuma", "wizarr"}

// firstRunNotes are what to do straight after installing an app whose
// recipe doesn't say. They win over the words made from firstStart.
var firstRunNotes = map[string]string{
	"code-server": "Code Server asks for a password that was generated on the server. It's the line PASSWORD in the file .env in the app's folder there, by default /opt/appdata/code-server/.env, which only root can read.",
	"dozzle":      "Dozzle has no sign-in and shows the logs of every container on the server, which can hold passwords. Turn on its sign-in, or keep its port to people you trust.",
	"portainer":   "The first person to open Portainer creates its administrator account, and Portainer controls Docker on the server. Open it within five minutes of installing: after that it locks itself until its container is restarted.",
	"qbittorrent": "Until you set your own password, qBittorrent makes a temporary one for the user admin at each start and prints it in its log. Read it under Docker on the Linux servers page, in the logs of the qbittorrent container.",
	"sabnzbd":     "The first person to open SABnzbd runs its setup wizard, and it has no password until you set one under Config, General.",
	"vaultwarden": "Anyone who can reach Vaultwarden can create an account until you turn sign-ups off on its admin page at /admin. The password for that page was generated on the server: it's the line ADMIN_TOKEN in the file .env in the app's folder there, by default /opt/appdata/vaultwarden/.env, which only root can read.",
}

// notesSayStart lists the apps whose recipe notes already say what the app
// is like at its first start, so that it isn't said twice.
var notesSayStart = []string{"calibre-web", "changedetection", "gitea", "grafana", "kavita", "mealie", "nextcloud", "ntfy", "ollama", "open-webui", "paperless-ngx", "syncthing"}

// firstRun returns what to know straight after installing an app: what it
// is like at its first start, and the recipe's own notes where they aren't
// only about moving to a newer version.
func firstRun(id, name, start, recipeNotes string) string {
	if note := firstRunNotes[id]; note != "" {
		return note
	}
	if slices.Contains(upgradeOnly, id) {
		recipeNotes = ""
	}
	if recipeNotes != "" && slices.Contains(notesSayStart, id) {
		return recipeNotes
	}
	var words string
	switch start {
	case StartOpen:
		words = name + " has no sign-in, so anyone who can reach it can use it."
	case StartSetup:
		words = "The first person to open " + name + " sets it up and becomes its administrator, so open it straight after installing."
	case StartPassword:
		words = name + " starts with a password that anyone can look up. Sign in and change it straight after installing."
	case StartSignUp:
		words = "Anyone who can reach " + name + " can create an account until you turn sign-ups off."
	}
	return strings.TrimSpace(words + " " + recipeNotes)
}
