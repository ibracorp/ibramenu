package hosts

import "sync"

// Bundle is a group of apps that go well together, to choose them in one go.
// It only names apps: each one is still installed from its own recipe.
type Bundle struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Summary string   `json:"summary"`
	Apps    []string `json:"apps"`
}

// bundles lists the groups, with the IDs of their recipes. An ID that this
// catalogue does not have is left out, so a bundle can name an app before
// its recipe arrives. To change a bundle, change it here: nothing on a Linux
// server depends on it.
var bundles = []Bundle{
	{"media", "Media server", "Watch your films and series, and let them find and download themselves.",
		[]string{"jellyfin", "sonarr", "radarr", "prowlarr", "flaresolverr", "bazarr", "qbittorrent", "seerr"}},
	{"library", "Books and music", "Comics, e-books, audiobooks and your music collection.",
		[]string{"komga", "kavita", "audiobookshelf", "navidrome", "lidarr"}},
	{"cloud", "Personal cloud", "Your files, photos, documents and passwords on your own server.",
		[]string{"nextcloud", "immich", "paperless-ngx", "syncthing", "vaultwarden"}},
	{"home", "Home and household", "Smart home, recipes and the household budget.",
		[]string{"home-assistant", "mealie", "actual-budget"}},
	{"ai", "AI on your own server", "Run language models at home, with a chat page in front.",
		[]string{"ollama", "open-webui"}},
	{"essentials", "Dashboard and monitoring", "A start page, uptime checks, notifications and a view of your containers.",
		[]string{"homarr", "uptime-kuma", "ntfy", "dozzle", "portainer"}},
}

var (
	bundlesOnce  sync.Once
	knownBundles []Bundle
)

// Bundles returns the groups of apps that this IBRAMENU offers. A group
// needs at least two apps of this catalogue.
func Bundles() []Bundle {
	bundlesOnce.Do(func() {
		knownBundles = []Bundle{}
		for _, bundle := range bundles {
			apps := []string{}
			for _, id := range bundle.Apps {
				if _, ok := catalogueApp(id); ok {
					apps = append(apps, id)
				}
			}
			if len(apps) >= 2 {
				bundle.Apps = apps
				knownBundles = append(knownBundles, bundle)
			}
		}
	})
	return knownBundles
}
