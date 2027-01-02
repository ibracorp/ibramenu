package catalogue

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// The recipes that ship with the program must pass their own checks.
func TestBuiltInRecipesPass(t *testing.T) {
	recipes, problems := LoadAll(Apps())
	for _, p := range problems {
		t.Error(p)
	}
	if len(recipes) == 0 {
		t.Fatal("no recipes found")
	}
}

// changed returns a catalogue with one built-in recipe, after replacing text
// in one of its files.
func changed(t *testing.T, id, file, old, new string) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	for _, name := range []string{"app.yaml", "compose.yaml"} {
		data, err := fs.ReadFile(Apps(), id+"/"+name)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if name == file {
			if !strings.Contains(text, old) {
				t.Fatalf("%s/%s does not contain %q", id, file, old)
			}
			text = strings.Replace(text, old, new, 1)
		}
		out[id+"/"+name] = &fstest.MapFile{Data: []byte(text)}
	}
	return out
}

func TestMistakesAreFound(t *testing.T) {
	tests := []struct {
		name, id, file, old, new string
		want                     string // part of the problem that must be reported
	}{
		// What a recipe may never do without saying so.
		{"docker socket not declared", "sonarr", "compose.yaml", `"${MEDIA_PATH}:/media"`, `"${MEDIA_PATH}:/media"` + "\n      - \"/var/run/docker.sock:/var/run/docker.sock\"", "type: docker-socket"},
		{"docker socket by its other name", "sonarr", "compose.yaml", `"${MEDIA_PATH}:/media"`, `"${MEDIA_PATH}:/media"` + "\n      - \"/run/docker.sock:/var/run/docker.sock\"", "type: docker-socket"},
		{"docker socket the long way round", "sonarr", "compose.yaml", `"${MEDIA_PATH}:/media"`, `"${MEDIA_PATH}:/media"` + "\n      - \"/var/run/../run/docker.sock:/var/run/docker.sock\"", "in its plain form, /var/run/docker.sock"},
		{"docker socket with a doubled slash", "sonarr", "compose.yaml", `"${MEDIA_PATH}:/media"`, `"${MEDIA_PATH}:/media"` + "\n      - \"//var/run/docker.sock:/var/run/docker.sock\"", "in its plain form"},
		{"whole server the long way round", "sonarr", "compose.yaml", `"${MEDIA_PATH}:/media"`, `"${MEDIA_PATH}:/media"` + "\n      - \"/var/..:/host\"", "in its plain form, /"},
		{"whole server mounted", "sonarr", "compose.yaml", `"${MEDIA_PATH}:/media"`, `"${MEDIA_PATH}:/media"` + "\n      - \"/:/host\"", "far more of the server"},
		{"fixed server path", "sonarr", "compose.yaml", `"${MEDIA_PATH}:/media"`, `"/etc:/media"`, "type: host-path, value: /etc"},
		{"folder outside storage", "sonarr", "compose.yaml", `"${CONFIG_DIR}:/config"`, `"./config:/config"`, "the source must be ${NAME}"},
		{"privileged", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    privileged: true", "type: privileged"},
		{"host network", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    network_mode: host", "type: host-network"},
		{"extra permission", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    cap_add: [NET_ADMIN]", "type: capability, value: NET_ADMIN"},
		{"device", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    devices: [\"/dev/dri:/dev/dri\"]", "type: device, value: /dev/dri"},
		{"AppArmor switched off", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    security_opt: [\"apparmor:unconfined\"]", "security_opt: is not allowed"},
		{"shares the server's processes", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    pid: host", "pid: is not allowed"},
		{"builds its own image", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    build: .", "build: is not allowed"},
		{"reads another file", "sonarr", "compose.yaml", "restart: unless-stopped", "restart: unless-stopped\n    env_file: /opt/appdata/.id.env", "env_file: is not allowed"},
		{"includes another file", "sonarr", "compose.yaml", "name: sonarr", "name: sonarr\ninclude: [other.yaml]", "include: is not allowed"},
		{"access asked for but not used", "dozzle", "compose.yaml", "\n    volumes:\n      - \"/var/run/docker.sock:/var/run/docker.sock:ro\"", "", "does not use this access"},
		{"access without a reason", "dozzle", "app.yaml", "    reason: Dozzle reads the logs of the other containers through Docker.", "    reason: ''", "give a reason"},

		// What keeps installs repeatable.
		{"latest image", "sonarr", "compose.yaml", "sonarr:4.0.20", "sonarr:latest", "instead of latest"},
		{"image without version", "sonarr", "compose.yaml", "sonarr:4.0.20", "sonarr", "needs a version"},
		{"fixed port", "sonarr", "compose.yaml", `"${BIND_ADDRESS}:${WEB_PORT}:8989"`, `"8989:8989"`, "input of type port"},
		{"port on every address, always", "sonarr", "compose.yaml", `"${BIND_ADDRESS}:${WEB_PORT}:8989"`, `"${WEB_PORT}:8989"`, "choose the address it listens on"},
		{"port on a fixed address", "sonarr", "compose.yaml", `"${BIND_ADDRESS}:${WEB_PORT}:8989"`, `"0.0.0.0:${WEB_PORT}:8989"`, "choose the address it listens on"},
		{"another port inside the container", "qbittorrent", "compose.yaml", `${TORRENT_PORT}:${TORRENT_PORT}/udp`, `${TORRENT_PORT}:${WEB_PORT}/udp`, "must know its own port"},
		{"takes the listening address as an input", "sonarr", "app.yaml", "inputs:", "inputs:\n  BIND_ADDRESS:\n    type: text\n    label: Address\n    default: x", "filled in by IBRAMENU"},
		{"unknown value", "sonarr", "compose.yaml", "TZ: ${TZ}", "TZ: ${TIMEZONE}", "${TIMEZONE} is not declared"},
		{"default inside compose", "sonarr", "compose.yaml", "TZ: ${TZ}", "TZ: ${TZ:-UTC}", "Defaults belong in app.yaml"},
		{"other project name", "sonarr", "compose.yaml", "name: sonarr", "name: tv", `must be "sonarr"`},
		{"container name of another app", "sonarr", "compose.yaml", "container_name: sonarr", "container_name: radarr", "so that apps cannot clash"},
		{"no restart", "sonarr", "compose.yaml", "    restart: unless-stopped\n", "", "returns after a reboot"},
		{"private network settings", "sonarr", "compose.yaml", `name: "${SHARED_NETWORK}"`, "name: other", "must be empty"},
		{"volume not listed", "sonarr", "compose.yaml", `"${CONFIG_DIR}:/config"`, `"${CONFIG_DIR}:/config"` + "\n      - \"cache:/cache\"", `volume "cache" must be listed`},

		// What app.yaml must say.
		{"unknown setting", "sonarr", "app.yaml", "category: media", "category: media\nscript: install.sh", `"script" is not a known setting`},
		{"unknown input setting", "sonarr", "app.yaml", "    label: Media folder", "    label: Media folder\n    run: rm -rf /", `unknown setting "run"`},
		{"wrong format version", "sonarr", "app.yaml", "recipe: 1", "recipe: 2", "must be 1"},
		{"id differs from folder", "sonarr", "app.yaml", "id: sonarr", "id: sonar", "same as the folder name"},
		{"unknown category", "sonarr", "app.yaml", "category: media", "category: tv", "must be one of"},
		{"no maintainer", "sonarr", "app.yaml", "maintainers: [Sycotix]", "maintainers: []", "at least one person"},
		{"bad port", "sonarr", "app.yaml", "default: 8989", "default: 99999", "port number"},
		{"relative path", "sonarr", "app.yaml", "default: /mnt/media", "default: media", "full path"},
		{"input not used", "sonarr", "app.yaml", "inputs:", "inputs:\n  EXTRA:\n    type: text\n    label: Extra\n    default: x", "is not used in compose.yaml"},
		{"takes one of IBRAMENU's names", "sonarr", "app.yaml", "inputs:", "inputs:\n  TZ:\n    type: text\n    label: Zone\n    default: x", "filled in by IBRAMENU"},
		{"storage outside the app folder", "sonarr", "app.yaml", "folder: ./config", "folder: /etc", "inside the app's own folder"},
		{"no backup decision", "sonarr", "app.yaml", "    backup: true\n", "", "belongs in a backup"},
		{"file outside storage", "komf", "app.yaml", "  - storage: CONFIG_DIR", "  - storage: ELSEWHERE", "must name a folder listed under storage"},
		{"file path climbs out", "komf", "app.yaml", "    path: application.yml", "    path: ../../etc/cron.d/job", "inside that folder"},
		{"file is a start-up script", "komf", "app.yaml", "    path: application.yml", "    path: custom-cont-init.d/run", "would be run as a script"},
		{"file content is a script", "komf", "app.yaml", "      komga:\n", "      #!/bin/sh\n", "content is a script"},
		{"no health check", "dozzle", "app.yaml", "health:\n  port: WEB_PORT\n  path: /healthcheck\n", "", "health: is missing"},
		{"health on unknown port", "sonarr", "app.yaml", "health:\n  port: WEB_PORT", "health:\n  port: OTHER", "input of type port"},
		{"fixed port on an app with its own network", "sonarr", "app.yaml", "health:\n  port: WEB_PORT", "health:\n  port: 8989", "only for an app with host-network access"},
		{"fixed port out of range", "plex", "app.yaml", "health:\n  port: 32400", "health:\n  port: 99999", "port number from 1 to 65535"},
		{"only running, but has a web address", "dozzle", "app.yaml", "health:\n  port: WEB_PORT\n  path: /healthcheck", "health:\n  running: true", "for an app without a web address"},
		{"password with a default", "sonarr", "app.yaml", "inputs:", "inputs:\n  API_KEY:\n    type: password\n    label: Key\n    default: hunter2", "a password has no default"},
		{"short secret", "linkwarden", "app.yaml", "length: 48", "length: 8", "between 16 and 128"},
		{"default from a later input", "linkwarden", "app.yaml", "${HOST_ADDRESS}:${WEB_PORT}", "${HOST_ADDRESS}:${POSTGRES_VERSION}", "listed earlier"},
		{"default from a secret", "linkwarden", "app.yaml", "${HOST_ADDRESS}:${WEB_PORT}", "${HOST_ADDRESS}:${WEB_PORT}/${NEXTAUTH_SECRET}", "listed earlier"},

		// What people are told after installing and before updating.
		{"opens a port without saying how it starts", "sonarr", "app.yaml", "first_run:\n  start: setup\n", "", "say what a visitor finds"},
		{"unknown way to start", "sonarr", "app.yaml", "start: setup", "start: wizard", "must be one of: open, setup, password, signup, own"},
		{"no port, but a way to start", "unpackerr", "app.yaml", "upgrade:", "first_run:\n  start: open\nupgrade:", "opens no port"},
		{"first steps of two words", "sonarr", "app.yaml", "start: setup", "start: setup\n  notes: Open it.", "what to do straight after installing"},
		{"updated by hand without a reason", "sonarr", "app.yaml", "backup_first: true", "backup_first: true\n  manual: true", "needs upgrade.notes"},

		// Values in settings files, accounts and apps that exclude each other.
		{"file uses an unknown value", "swag", "app.yaml", "dns_cloudflare_api_token = ${CLOUDFLARE_API_TOKEN}", "dns_cloudflare_api_token = ${CLOUDFLARE_API_TOKEN} ${NOPE}", "content uses ${NOPE}"},
		{"account not described", "swag", "app.yaml", "    - A domain name managed by Cloudflare\n", "    - Domain\n", "requires.accounts"},
		{"conflict with an unknown app", "swag", "app.yaml", "conflicts: [npm, traefik]", "conflicts: [npm, nothere]", "nothere"},

		// What makes taking over a 2.x install safe.
		{"old data not located", "sonarr", "app.yaml", "    CONFIG_DIR: . # version 2 kept the settings in the app's folder itself\n", "    {}\n", "where IBRAMENU 2 kept CONFIG_DIR"},
		{"old secret not located", "linkwarden", "app.yaml", "    POSTGRES_PASSWORD: { env: POSTGRES_PASSWORD }\n", "", "where IBRAMENU 2 saved POSTGRES_PASSWORD"},
		{"old value in two places", "vaultwarden", "app.yaml", "{ compose_env: ADMIN_TOKEN }", "{ compose_env: ADMIN_TOKEN, env: TOKEN }", "give one of"},
		{"old folder elsewhere", "sonarr", "app.yaml", "folder: /opt/appdata/sonarr", "folder: /etc", "legacy.folder"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, problems := LoadAll(changed(t, test.id, test.file, test.old, test.new))
			var all []string
			for _, p := range problems {
				all = append(all, p.String())
				if strings.Contains(p.String(), test.want) {
					return
				}
			}
			t.Errorf("want a problem with %q, got:\n%s", test.want, strings.Join(all, "\n"))
		})
	}
}

func TestScriptsAreRefused(t *testing.T) {
	apps := changed(t, "sonarr", "app.yaml", "id: sonarr", "id: sonarr")
	apps["sonarr/install.sh"] = &fstest.MapFile{Data: []byte("#!/bin/bash\n")}
	_, problems := LoadAll(apps)
	if len(problems) != 1 || !strings.Contains(problems[0].String(), "Scripts and other files are not allowed") {
		t.Errorf("got %v", problems)
	}
}

func TestPrepare(t *testing.T) {
	recipe, problems := Load(Apps(), "komf")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	settings, err := recipe.Settings(recipe.TestValues())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := recipe.Prepare(dir, []byte("name: komf\n"), settings); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, ".env"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf(".env: %v, %v. Only its owner may read it", info, err)
	}
	file := filepath.Join(dir, "config", "application.yml")
	if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), "eventListener") {
		t.Errorf("settings file: %q, %v", data, err)
	}

	// Setting the app up again keeps a file that someone changed.
	if err := os.WriteFile(file, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := recipe.Prepare(dir, []byte("name: komf\n"), settings); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "mine" {
		t.Errorf("a changed settings file was replaced: %q", data)
	}
}

func TestTwoAppsCannotShareADefaultPort(t *testing.T) {
	apps := changed(t, "sonarr", "app.yaml", "default: 8989", "default: 9999")
	for name, file := range changed(t, "dozzle", "app.yaml", "id: dozzle", "id: dozzle") {
		apps[name] = file
	}
	_, problems := LoadAll(apps)
	if len(problems) != 1 || !strings.Contains(problems[0].String(), "port 9999 is already the default of dozzle") {
		t.Errorf("got %v", problems)
	}
}

func TestAppsThatExcludeEachOtherMayShareAPort(t *testing.T) {
	// Traefik, SWAG and Nginx Proxy Manager all default to ports 80 and 443,
	// which TestBuiltInRecipesPass accepts because each lists the others.
	apps := changed(t, "traefik", "app.yaml", "conflicts: [npm, swag]", "conflicts: []")
	for name, file := range changed(t, "npm", "app.yaml", "conflicts: [traefik, swag]", "conflicts: []") {
		apps[name] = file
	}
	_, problems := LoadAll(apps)
	if len(problems) == 0 {
		t.Fatal("Traefik and Nginx Proxy Manager share ports without excluding each other, and no problem was found")
	}
	for _, p := range problems {
		if !strings.Contains(p.String(), "under conflicts") {
			t.Errorf("unexpected problem: %v", p)
		}
	}
}

func TestPrepareFillsInSettingsFiles(t *testing.T) {
	recipe, problems := Load(Apps(), "swag")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	values := recipe.TestValues()
	values["CLOUDFLARE_API_TOKEN"] = "token-for-the-test"
	settings, err := recipe.Settings(values)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := recipe.Prepare(dir, []byte("name: swag\n"), settings); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config", "dns-conf", "cloudflare.ini")
	data, err := os.ReadFile(file)
	if err != nil || strings.TrimSpace(string(data)) != "dns_cloudflare_api_token = token-for-the-test" {
		t.Errorf("settings file: %q, %v", data, err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("a file that holds a token must be readable by its owner only: %v, %v", info, err)
	}
}

func TestSettings(t *testing.T) {
	recipe, problems := Load(Apps(), "linkwarden")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	settings, err := recipe.Settings(map[string]string{"HOST_ADDRESS": "192.0.2.10", "WEB_PORT": "8100"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range settings {
		got[s.Name] = s.Value
		if s.Secret != (s.Name == "POSTGRES_PASSWORD" || s.Name == "NEXTAUTH_SECRET") {
			t.Errorf("%s: secret is %v", s.Name, s.Secret)
		}
	}
	if got["AUTH_URL"] != "http://192.0.2.10:8100/api/v1/auth" {
		t.Errorf("AUTH_URL = %q", got["AUTH_URL"])
	}
	if got["DATABASE_DIR"] != "./pgdata" || got["POSTGRES_VERSION"] != "16" {
		t.Errorf("defaults not used: %v", got)
	}
	if len(got["POSTGRES_PASSWORD"]) != 48 || strings.Trim(got["POSTGRES_PASSWORD"], "0123456789abcdef") != "" {
		t.Errorf("POSTGRES_PASSWORD = %q", got["POSTGRES_PASSWORD"])
	}

	// A second run makes new secrets, unless the old ones are passed in.
	again, _ := recipe.Settings(map[string]string{"POSTGRES_PASSWORD": got["POSTGRES_PASSWORD"]})
	for _, s := range again {
		if s.Name == "POSTGRES_PASSWORD" && s.Value != got["POSTGRES_PASSWORD"] {
			t.Error("a given secret was replaced")
		}
		if s.Name == "NEXTAUTH_SECRET" && s.Value == got["NEXTAUTH_SECRET"] {
			t.Error("two runs made the same secret")
		}
	}

	// A typed password is required, private, and made up only for tests.
	apps := changed(t, "sonarr", "app.yaml", "inputs:", "inputs:\n  API_KEY:\n    type: password\n    label: Key")
	apps["sonarr/compose.yaml"].Data = []byte(strings.Replace(string(apps["sonarr/compose.yaml"].Data), "TZ: ${TZ}", "TZ: ${TZ}\n      API_KEY: ${API_KEY}", 1))
	withPassword, problems := Load(apps, "sonarr")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if _, err := withPassword.Settings(nil); err == nil {
		t.Error("a missing password was accepted")
	}
	typed, err := withPassword.Settings(withPassword.TestValues())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range typed {
		if s.Name == "API_KEY" {
			found = s.Secret && s.Value != ""
		}
	}
	if !found {
		t.Errorf("API_KEY is missing or not private: %+v", typed)
	}

	if port := recipe.PortValue("WEB_PORT", settings); port != "8100" {
		t.Errorf("PortValue of an input = %q", port)
	}
	if port := recipe.PortValue("32400", settings); port != "32400" {
		t.Errorf("PortValue of a fixed port = %q", port)
	}

	if _, err := recipe.Settings(map[string]string{"WEB_PORT": "0"}); err == nil {
		t.Error("port 0 was accepted")
	}
	if _, err := EnvFile([]Setting{{Name: "A", Value: "it's"}}); err == nil {
		t.Error("a quote was accepted")
	}
	if text, _ := EnvFile([]Setting{{Name: "A", Value: "two words"}, {Name: "B", Value: "/mnt/media"}}); text != "A='two words'\nB=/mnt/media\n" {
		t.Errorf("EnvFile = %q", text)
	}
}

// What an app runs decides whether there is an update. Words don't.
func TestRunFingerprint(t *testing.T) {
	print := func(apps fs.FS) (whole, runs string) {
		t.Helper()
		whole, err := Fingerprint(apps, "qbittorrent")
		if err != nil {
			t.Fatal(err)
		}
		if runs, err = RunFingerprint(apps, "qbittorrent"); err != nil {
			t.Fatal(err)
		}
		return whole, runs
	}
	whole, runs := print(Apps())
	if whole == runs || len(runs) != 64 {
		t.Fatalf("fingerprints %s and %s", whole, runs)
	}
	for _, change := range []struct{ name, file, old, new string }{
		{"the summary", "app.yaml", "summary: Downloads torrents", "summary: Fetches torrents"},
		{"a label", "app.yaml", "label: Web interface port", "label: Port of the web interface"},
		{"help", "app.yaml", "help: The folder on the server", "help: A folder on the server"},
		{"first steps", "app.yaml", "start: own", "start: setup"},
		{"architectures", "app.yaml", "architectures: [amd64, arm64]", "architectures: [amd64]"},
		{"a comment and the layout", "app.yaml", "inputs:", "# What people choose.\n\ninputs:"},
		{"a comment in the Compose file", "compose.yaml", "services:", "# One container.\nservices:"},
	} {
		other, same := print(changed(t, "qbittorrent", change.file, change.old, change.new))
		if other == whole || same != runs {
			t.Errorf("%s: the whole fingerprint changed: %v, what runs changed: %v", change.name, other != whole, same != runs)
		}
	}
	for _, change := range []struct{ name, file, old, new string }{
		{"the image", "compose.yaml", "qbittorrent:release-", "qbittorrent:next-"},
		{"a default", "app.yaml", "default: 6881", "default: 6882"},
		{"the health check", "app.yaml", "start_seconds: 90", "start_seconds: 120"},
		{"a storage folder", "app.yaml", "folder: ./config", "folder: ./settings"},
		{"a port", "compose.yaml", ":8080\"", ":8081\""},
	} {
		if _, other := print(changed(t, "qbittorrent", change.file, change.old, change.new)); other == runs {
			t.Errorf("%s changed, and what runs is said to be the same", change.name)
		}
	}
}

// An empty address publishes a port on every address, as a recipe without
// one did, so an app that is updated to this form is not made again.
func TestBindAddressIsWritten(t *testing.T) {
	recipe, problems := Load(Apps(), "sonarr")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	usual, err := recipe.Settings(nil)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := EnvFile(usual); !strings.Contains(text, "\nBIND_ADDRESS=\n") {
		t.Errorf("the usual .env file: %q", text)
	}
	chosen, err := recipe.Settings(map[string]string{"BIND_ADDRESS": "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := EnvFile(chosen); !strings.Contains(text, "\nBIND_ADDRESS=127.0.0.1\n") {
		t.Errorf("the .env file: %q", text)
	}
	compose, _ := Compose(Apps(), "sonarr")
	if !PublishesPorts(compose) {
		t.Error("Sonarr publishes a port")
	}
	if compose, _ := Compose(Apps(), "plex"); PublishesPorts(compose) {
		t.Error("Plex uses the server's network and publishes no port of its own")
	}
}
