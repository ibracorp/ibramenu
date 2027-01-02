package catalogue

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Problem is one thing wrong with a recipe, worded for the person who wrote it.
type Problem struct {
	File    string // for example "apps/sonarr/app.yaml"
	Field   string // for example "inputs.WEB_PORT", or empty
	Message string
}

func (p Problem) String() string {
	if p.Field == "" {
		return p.File + ": " + p.Message
	}
	return p.File + ": " + p.Field + ": " + p.Message
}

// Categories are the sections of the catalogue.
var Categories = []string{
	"media", "downloads", "networking", "security", "monitoring", "productivity",
	"databases", "development", "home-automation", "infrastructure", "games", "other",
}

// Architectures are the processor types a recipe can say it supports.
var Architectures = []string{"amd64", "arm64"}

// InputTypes are the kinds of setting a recipe can ask for.
var InputTypes = []string{"port", "path", "text", "password", "url", "number", "boolean", "choice"}

// AccessTypes are the kinds of special access a recipe can ask for. The value
// says whether the access needs a "value", such as the name of a device.
var AccessTypes = map[string]bool{
	"docker-socket": false, // control of Docker on the server, which equals root
	"host-network":  false, // uses the server's network directly
	"privileged":    false, // almost no separation from the server
	"capability":    true,  // an extra kernel permission, for example NET_ADMIN
	"device":        true,  // a device of the server, for example /dev/dri
	"host-path":     true,  // a fixed file or folder of the server, for example /etc/localtime
}

// Starts are the ways an app can be at its first start, for first_run.start.
var Starts = []string{
	"open",     // no sign-in: whoever reaches it can use it
	"setup",    // the first visitor creates the administrator or runs the setup
	"password", // it starts with a password that everyone can look up
	"signup",   // every visitor can create an account
	"own",      // it has its own sign-in from the start, or is made to face the internet
}

// BuiltIns are values IBRAMENU fills in for every app. The text is the value
// used when a recipe is tried out without IBRAMENU.
var BuiltIns = map[string]string{
	"TZ":             "UTC",       // time zone of the server
	"PUID":           "1000",      // user that owns the app's files
	"PGID":           "1000",      // group that owns the app's files
	"HOST_ADDRESS":   "127.0.0.1", // address people reach the server at
	"SHARED_NETWORK": "ibranet",   // Docker network shared with reverse proxies
	"BIND_ADDRESS":   "",          // address of the server the app's ports listen on; empty for all of them
}

// builtInNames lists BuiltIns in the order they are written to the .env file.
var builtInNames = []string{"TZ", "PUID", "PGID", "HOST_ADDRESS", "SHARED_NETWORK", "BIND_ADDRESS"}

func isBuiltIn(name string) bool {
	_, ok := BuiltIns[name]
	return ok
}

var (
	recipeID  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	reference = regexp.MustCompile(`\$\{([^}]*)\}`)
	// fileReference finds ${NAME} in a settings file. A second dollar sign in
	// front keeps it as it is. Other dollar signs, as in "$host", are left alone.
	fileReference = regexp.MustCompile(`(\$?)\$\{([A-Z][A-Z0-9_]*)\}`)
)

type checker struct {
	file     string
	problems []Problem
}

func (c *checker) add(field, format string, args ...any) {
	c.problems = append(c.problems, Problem{File: c.file, Field: field, Message: fmt.Sprintf(format, args...)})
}

// checkApp checks everything that app.yaml says by itself.
func checkApp(r *Recipe, folder, file string) []Problem {
	c := &checker{file: file}

	if r.Format != FormatVersion {
		c.add("recipe", "must be %d, the format version these checks know", FormatVersion)
	}
	if !recipeID.MatchString(r.ID) {
		c.add("id", "use lower-case letters, digits and single dashes, for example \"uptime-kuma\"")
	} else if r.ID != folder {
		c.add("id", "must be the same as the folder name, %q", folder)
	}
	if strings.TrimSpace(r.Name) == "" {
		c.add("name", "is missing")
	}
	if n := len(strings.TrimSpace(r.Summary)); n == 0 || n > 100 {
		c.add("summary", "write one line of at most 100 characters that says what the app is for")
	}
	if !contains(Categories, r.Category) {
		c.add("category", "must be one of: %s", strings.Join(Categories, ", "))
	}
	if !isWebAddress(r.Website) || !strings.HasPrefix(r.Website, "https://") {
		c.add("website", "give the app's own website, starting with https://")
	}
	if len(r.Maintainers) == 0 {
		c.add("maintainers", "name at least one person who looks after this recipe")
	}
	if len(r.Architectures) == 0 {
		c.add("architectures", "list the processor types the image exists for: %s", strings.Join(Architectures, ", "))
	}
	for _, arch := range r.Architectures {
		if !contains(Architectures, arch) {
			c.add("architectures", "%q is not known. Use: %s", arch, strings.Join(Architectures, ", "))
		}
	}
	if r.Requires.MemoryMB < 0 {
		c.add("requires.memory_mb", "cannot be negative")
	}

	names := map[string]string{}
	claim := func(field, name, kind string) {
		switch {
		case !variableName.MatchString(name):
			c.add(field, "names use capital letters, digits and underscores, for example WEB_PORT")
		case isBuiltIn(name):
			c.add(field, "%s is filled in by IBRAMENU, so a recipe cannot define it", name)
		case names[name] != "":
			c.add(field, "%s is already used as %s", name, names[name])
		default:
			names[name] = kind
		}
	}

	known := map[string]bool{}
	for name := range BuiltIns {
		known[name] = true
	}
	for _, in := range r.Inputs {
		field := "inputs." + in.Name
		claim(field, in.Name, "an input")
		c.checkInput(field, in, known)
		known[in.Name] = true
	}
	for _, s := range r.Secrets {
		field := "secrets." + s.Name
		claim(field, s.Name, "a secret")
		if s.Length < 16 || s.Length > 128 {
			c.add(field, "length must be between 16 and 128")
		}
		if s.Characters != "" && s.Characters != "letters-and-digits" && s.Characters != "hex" {
			c.add(field, "characters must be letters-and-digits or hex")
		}
	}
	volumes := map[string]bool{}
	for _, s := range r.Storage {
		field := "storage." + s.Name
		claim(field, s.Name, "storage")
		if s.Backup == nil {
			c.add(field, "say whether this belongs in a backup: backup: true or backup: false")
		}
		switch {
		case (s.Folder == "") == (s.Volume == ""):
			c.add(field, "give either folder or volume")
		case s.Folder != "":
			if !strings.HasPrefix(s.Folder, "./") || len(s.Folder) < 3 || strings.Contains(s.Folder, "..") || strings.HasSuffix(s.Folder, "/") {
				c.add(field, "folder is a place inside the app's own folder, for example ./config")
			}
		default:
			if !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`).MatchString(s.Volume) {
				c.add(field, "volume is the name of a volume in compose.yaml, in lower-case letters")
			} else if volumes[s.Volume] {
				c.add(field, "volume %q is listed twice", s.Volume)
			}
			volumes[s.Volume] = true
		}
	}

	for i, account := range r.Requires.Accounts {
		if len(strings.TrimSpace(account)) < 10 {
			c.add(fmt.Sprintf("requires.accounts[%d]", i), "say in a few words what the person needs, for example \"A domain name managed by Cloudflare\"")
		}
	}

	seenFiles := map[string]bool{}
	for i, f := range r.Files {
		field := fmt.Sprintf("files[%d]", i)
		folder := false
		for _, s := range r.Storage {
			folder = folder || (s.Name == f.Storage && s.Folder != "")
		}
		if !folder {
			c.add(field, "storage must name a folder listed under storage, for example CONFIG_DIR")
		}
		switch {
		case f.Path == "" || strings.HasPrefix(f.Path, "/") || strings.HasSuffix(f.Path, "/") || strings.Contains(f.Path, ".."):
			c.add(field, "path is the file's place inside that folder, for example settings.yml")
		case strings.Contains(f.Path, "custom-cont-init.d") || strings.Contains(f.Path, "custom-services.d") || strings.HasSuffix(f.Path, ".sh"):
			c.add(field, "this path would be run as a script. Recipes hold no scripts")
		case seenFiles[f.Storage+"/"+f.Path]:
			c.add(field, "is listed twice")
		}
		seenFiles[f.Storage+"/"+f.Path] = true
		switch {
		case strings.TrimSpace(f.Content) == "":
			c.add(field, "content is missing")
		case len(f.Content) > 16*1024:
			c.add(field, "content is larger than 16 KB. A recipe carries a starting point, not data")
		case strings.HasPrefix(f.Content, "#!"):
			c.add(field, "content is a script. Recipes hold no scripts")
		}
		for _, match := range fileReference.FindAllStringSubmatch(f.Content, -1) {
			if match[1] != "" {
				continue // "$${NAME}" stands for a real "${NAME}"
			}
			if kind := names[match[2]]; kind != "an input" && kind != "a secret" && !isBuiltIn(match[2]) {
				c.add(field, "content uses ${%s}, which is not an input, a secret or one of IBRAMENU's own values. Write $${%s} if the app itself reads it", match[2], match[2])
			}
		}
	}

	if r.Web != nil {
		c.checkPortAndPath("web", r, r.Web.Port, r.Web.Path)
	}
	if r.Health == nil {
		c.add("health", "is missing. Say which port and path answer when the app works")
	} else if r.Health.Running {
		if r.Health.Port != "" || r.Health.Path != "" || r.Web != nil {
			c.add("health", "running: true is for an app without a web address. An app with one names its port and path")
		}
	} else {
		c.checkPortAndPath("health", r, r.Health.Port, r.Health.Path)
		if r.Health.StartSeconds < 0 || r.Health.StartSeconds > 600 {
			c.add("health.start_seconds", "must be between 0 and 600")
		}
	}

	seenAccess := map[string]bool{}
	for i, a := range r.Access {
		field := fmt.Sprintf("access[%d]", i)
		needsValue, ok := AccessTypes[a.Type]
		switch {
		case !ok:
			c.add(field, "type %q is not known", a.Type)
		case needsValue && a.Value == "":
			c.add(field, "%s needs a value that says which one", a.Type)
		case !needsValue && a.Value != "":
			c.add(field, "%s takes no value", a.Type)
		}
		if len(strings.TrimSpace(a.Reason)) < 10 {
			c.add(field, "give a reason. People read it before they install the app")
		}
		if seenAccess[a.Type+" "+a.Value] {
			c.add(field, "is listed twice")
		}
		seenAccess[a.Type+" "+a.Value] = true
	}

	if r.FirstRun.Start != "" && !contains(Starts, r.FirstRun.Start) {
		c.add("first_run.start", "must be one of: %s", strings.Join(Starts, ", "))
	}
	if notes := strings.TrimSpace(r.FirstRun.Notes); notes != "" && len(notes) < 20 || len(notes) > 600 {
		c.add("first_run.notes", "say in one to three sentences, at most 600 characters, what to do straight after installing")
	}
	if r.Upgrade.Manual && strings.TrimSpace(r.Upgrade.Notes) == "" {
		c.add("upgrade.manual", "an app that is updated by hand needs upgrade.notes that say what to read or do first")
	}
	if r.Upgrade.BackupFirst == nil {
		c.add("upgrade.backup_first", "say whether to back up the app's storage before an upgrade: true or false")
	}

	if r.Legacy != nil {
		c.checkLegacy(r, names)
	}
	return c.problems
}

func (c *checker) checkInput(field string, in Input, known map[string]bool) {
	if !contains(InputTypes, in.Type) {
		c.add(field, "type must be one of: %s", strings.Join(InputTypes, ", "))
		return
	}
	if strings.TrimSpace(in.Label) == "" {
		c.add(field, "label is missing. It is the name people see on the install form")
	}
	if (in.Type == "choice") != (len(in.Choices) > 0) {
		c.add(field, "choices belong to type choice, and that type needs them")
	}
	if in.Type == "password" && in.Default != nil {
		c.add(field, "a password has no default. The person types it, and IBRAMENU keeps it private")
		return
	}
	if in.Default == nil {
		return // The person installing must fill it in.
	}
	value := *in.Default
	refers := false
	for _, match := range reference.FindAllStringSubmatch(value, -1) {
		refers = true
		if !known[match[1]] {
			c.add(field, "default uses ${%s}, which must be an input listed earlier or one of IBRAMENU's own values", match[1])
		}
	}
	if strings.Contains(reference.ReplaceAllString(value, ""), "$") {
		c.add(field, "default may only use the form ${NAME}")
	}
	if refers {
		if in.Type != "text" && in.Type != "url" {
			c.add(field, "only text and url defaults can be built from other values")
		}
		return
	}
	if message := checkValue(in, value); message != "" {
		c.add(field, "default %s", message)
	}
}

// checkValue says what is wrong with a value for an input, or "" if nothing is.
func checkValue(in Input, value string) string {
	if strings.ContainsAny(value, "\n\r") {
		return "must be one line"
	}
	switch in.Type {
	case "port":
		if n, err := strconv.Atoi(value); err != nil || n < 1 || n > 65535 {
			return "must be a port number from 1 to 65535"
		}
	case "path":
		if !strings.HasPrefix(value, "/") || strings.Contains(value, "..") {
			return "must be a full path, for example /mnt/media"
		}
	case "url":
		if !isWebAddress(value) {
			return "must be an address that starts with http:// or https://"
		}
	case "number":
		if _, err := strconv.Atoi(value); err != nil {
			return "must be a whole number"
		}
	case "boolean":
		if value != "true" && value != "false" {
			return "must be true or false"
		}
	case "choice":
		if !contains(in.Choices, value) {
			return "must be one of: " + strings.Join(in.Choices, ", ")
		}
	}
	return ""
}

func (c *checker) checkPortAndPath(field string, r *Recipe, port, path string) {
	if number, err := strconv.Atoi(port); err == nil {
		// Only an app on the server's own network has a port nobody can change.
		if !r.usesHostNetwork() {
			c.add(field+".port", "must name an input of type port, for example WEB_PORT. A fixed number is only for an app with host-network access")
		} else if number < 1 || number > 65535 {
			c.add(field+".port", "must be a port number from 1 to 65535")
		}
	} else if in := r.input(port); in == nil || in.Type != "port" {
		c.add(field+".port", "must name an input of type port, for example WEB_PORT")
	}
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " $") {
		c.add(field+".path", "must start with /, for example / or /ping")
	}
}

func (c *checker) checkLegacy(r *Recipe, names map[string]string) {
	l := r.Legacy
	if !strings.HasPrefix(l.Folder, "/opt/appdata/") || strings.Contains(l.Folder, "..") || len(l.Folder) <= len("/opt/appdata/") {
		c.add("legacy.folder", "is the folder IBRAMENU 2 installed the app in, for example /opt/appdata/%s", r.ID)
	}
	for _, s := range r.Storage {
		if _, ok := l.Storage[s.Name]; !ok {
			c.add("legacy.storage", "say where IBRAMENU 2 kept %s, so that its data is found", s.Name)
		}
	}
	for name, place := range l.Storage {
		field := "legacy.storage." + name
		var storage *Storage
		for i := range r.Storage {
			if r.Storage[i].Name == name {
				storage = &r.Storage[i]
			}
		}
		switch {
		case storage == nil:
			c.add(field, "is not listed under storage")
		case storage.Volume != "":
			if place != storage.Volume {
				c.add(field, "a volume keeps its name, so write %q", storage.Volume)
			}
		case place != "." && !strings.HasPrefix(place, "./") && !strings.HasPrefix(place, "/"):
			c.add(field, "use . for the app's folder itself, ./name for a folder inside it, or a full path")
		case strings.Contains(place, ".."):
			c.add(field, "cannot contain ..")
		}
	}
	for name, from := range l.Values {
		field := "legacy.values." + name
		if kind := names[name]; kind != "an input" && kind != "a secret" {
			c.add(field, "is not an input or a secret of this recipe")
		}
		given := 0
		for _, place := range []string{from.Env, from.ComposeEnv, from.ImageTag} {
			if place != "" {
				given++
			}
		}
		if given != 1 {
			c.add(field, "give one of: env, a name in the old .env file; compose_env, a name under environment in the old compose.yaml; image_tag, a service in the old compose.yaml")
		}
	}
	for _, s := range r.Secrets {
		if _, ok := l.Values[s.Name]; !ok {
			c.add("legacy.values", "say where IBRAMENU 2 saved %s. A new secret would lock the app out of its own data", s.Name)
		}
	}
}

func isWebAddress(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
