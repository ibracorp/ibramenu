package catalogue

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// serviceSettings are the Compose settings a recipe may use for a service.
// Anything else is refused, so that a recipe cannot quietly get more access to
// the server than it declares. Add to this list when an app has a real need.
var serviceSettings = []string{
	"image", "container_name", "hostname", "command", "entrypoint", "environment",
	"ports", "expose", "volumes", "tmpfs", "networks", "network_mode", "depends_on",
	"restart", "healthcheck", "labels", "user", "working_dir", "init", "read_only",
	"shm_size", "stop_grace_period", "cap_add", "cap_drop", "devices", "privileged",
}

var (
	publishedPort = regexp.MustCompile(`^\$\{BIND_ADDRESS\}:\$\{([A-Z][A-Z0-9_]*)\}:(\d+|\$\{([A-Z][A-Z0-9_]*)\})(/(tcp|udp))?$`)
	wholeVariable = regexp.MustCompile(`^\$\{([A-Z][A-Z0-9_]*)\}$`)
	volumeName    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

const dockerSocket = "/var/run/docker.sock"

// checkCompose checks compose.yaml against what app.yaml declares.
func checkCompose(r *Recipe, data []byte, file string) []Problem {
	c := &checker{file: file}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		c.add("", "cannot be read as YAML: %v", err)
		return c.problems
	}
	for _, key := range sortedKeys(doc) {
		if !contains([]string{"name", "services", "networks", "volumes"}, key) {
			c.add(key, "is not allowed in a recipe. Use only name, services, networks and volumes")
		}
	}
	if doc["name"] != r.ID {
		c.add("name", "must be %q, the recipe's id, so that the app keeps its identity wherever its folder is", r.ID)
	}

	// Which names may appear as ${NAME}, and which were seen.
	kinds := map[string]string{}
	for name := range BuiltIns {
		kinds[name] = "builtin"
	}
	for _, in := range r.Inputs {
		kinds[in.Name] = in.Type
	}
	for _, s := range r.Secrets {
		kinds[s.Name] = "secret"
	}
	declaredVolumes := map[string]bool{}
	for _, s := range r.Storage {
		if s.Folder != "" {
			kinds[s.Name] = "folder"
		} else {
			declaredVolumes[s.Volume] = true
		}
	}
	used := map[string]bool{}
	c.checkVariables("", doc, kinds, used)

	usedAccess := map[string]bool{}
	need := func(field, kind, value, what string) {
		usedAccess[kind+" "+value] = true
		for _, a := range r.Access {
			if a.Type == kind && a.Value == value {
				return
			}
		}
		entry := "type: " + kind
		if value != "" {
			entry += ", value: " + value
		}
		c.add(field, "%s. That must be declared in app.yaml under access, as { %s, reason: ... }", what, entry)
	}

	services, _ := doc["services"].(map[string]any)
	if len(services) == 0 {
		c.add("services", "is missing or empty")
	}
	published := map[string]bool{}
	usedVolumes := map[string]bool{}
	for _, name := range sortedKeys(services) {
		field := "services." + name
		service, ok := services[name].(map[string]any)
		if !ok {
			c.add(field, "needs settings below it")
			continue
		}
		for _, key := range sortedKeys(service) {
			if !contains(serviceSettings, key) {
				c.add(field+"."+key, "is not allowed in a recipe. See the README for the settings that are")
			}
		}
		c.checkImage(field+".image", service["image"])
		if cn, _ := service["container_name"].(string); cn != r.ID && !strings.HasPrefix(cn, r.ID+"-") {
			c.add(field+".container_name", "must be %q or start with %q, so that apps cannot clash", r.ID, r.ID+"-")
		}
		if restart, _ := service["restart"].(string); restart != "unless-stopped" && restart != "always" {
			c.add(field+".restart", "must be unless-stopped or always, so that the app returns after a reboot")
		}
		if service["privileged"] == true {
			need(field+".privileged", "privileged", "", "The app runs privileged")
		} else if service["privileged"] != nil && service["privileged"] != false {
			c.add(field+".privileged", "must be true or false")
		}
		if mode, set := service["network_mode"]; set {
			if mode == "host" {
				need(field+".network_mode", "host-network", "", "The app uses the server's network directly")
			} else {
				c.add(field+".network_mode", "only host is supported")
			}
		}
		for _, capability := range stringList(c, field+".cap_add", service["cap_add"]) {
			need(field+".cap_add", "capability", capability, "The app gets the extra capability "+capability)
		}
		for _, device := range stringList(c, field+".devices", service["devices"]) {
			source := strings.SplitN(device, ":", 2)[0]
			need(field+".devices", "device", source, "The app uses the device "+source)
		}
		for _, port := range stringList(c, field+".ports", service["ports"]) {
			match := publishedPort.FindStringSubmatch(port)
			if match == nil || kinds[match[1]] != "port" || match[3] != "" && match[3] != match[1] {
				c.add(field+".ports", "%q: write \"${BIND_ADDRESS}:${NAME}:1234\", where NAME is an input of type port, so that people can change the port and choose the address it listens on. For an app that must know its own port, \"${BIND_ADDRESS}:${NAME}:${NAME}\"", port)
				continue
			}
			published[match[1]] = true
		}
		for _, volume := range stringList(c, field+".volumes", service["volumes"]) {
			parts := strings.Split(volume, ":")
			if len(parts) < 2 || len(parts) > 3 || !strings.HasPrefix(parts[1], "/") {
				c.add(field+".volumes", "%q: write source:/path/in/container, with :ro at the end for read-only", volume)
				continue
			}
			source := parts[0]
			if match := wholeVariable.FindStringSubmatch(source); match != nil {
				if kind := kinds[match[1]]; kind != "folder" && kind != "path" {
					c.add(field+".volumes", "%q: ${%s} must be a folder under storage or an input of type path", volume, match[1])
				}
				continue
			}
			// A path written the long way round, such as /var/run/../run or
			// //run, would pass the checks below under another name.
			if strings.HasPrefix(source, "/") && !strings.Contains(source, "$") && path.Clean(source) != source {
				c.add(field+".volumes", "%q: write the path of the server in its plain form, %s", volume, path.Clean(source))
				continue
			}
			switch {
			case contains([]string{"/", "/var", "/var/run", "/run"}, strings.TrimSuffix(source, "/")) || source == "/":
				c.add(field+".volumes", "%q: this gives the app far more of the server than an app needs", volume)
			case source == dockerSocket || source == "/run/docker.sock":
				need(field+".volumes", "docker-socket", "", "The app can control Docker on the server")
			case strings.HasPrefix(source, "/") && !strings.Contains(source, "$"):
				need(field+".volumes", "host-path", source, "The app uses "+source+" of the server")
			case volumeName.MatchString(source):
				usedVolumes[source] = true
				if !declaredVolumes[source] {
					c.add(field+".volumes", "volume %q must be listed in app.yaml under storage", source)
				}
			default:
				c.add(field+".volumes", "%q: the source must be ${NAME} for a folder under storage or a path input, or a volume listed under storage", volume)
			}
		}
	}

	topVolumes, _ := doc["volumes"].(map[string]any)
	for _, name := range sortedKeys(topVolumes) {
		if topVolumes[name] != nil {
			c.add("volumes."+name, "takes no settings in a recipe")
		}
		if !usedVolumes[name] {
			c.add("volumes."+name, "is not used by a service")
		}
	}
	for name := range usedVolumes {
		if _, ok := topVolumes[name]; !ok && declaredVolumes[name] {
			c.add("volumes", "%q is used by a service but not listed here", name)
		}
	}
	for name := range declaredVolumes {
		if !usedVolumes[name] {
			c.problems = append(c.problems, Problem{File: "app.yaml", Field: "storage", Message: fmt.Sprintf("volume %q is not used in compose.yaml", name)})
		}
	}

	networks, _ := doc["networks"].(map[string]any)
	for _, name := range sortedKeys(networks) {
		settings, _ := networks[name].(map[string]any)
		if networks[name] == nil {
			continue // a network of the app's own
		}
		if len(settings) != 2 || settings["external"] != true || settings["name"] != "${SHARED_NETWORK}" {
			c.add("networks."+name, "must be empty, for a network of the app's own, or exactly { name: \"${SHARED_NETWORK}\", external: true }")
		}
	}

	// Everything app.yaml declares must really be used, so that the install form
	// and the access warning say what is true.
	app := func(field, format string, args ...any) {
		c.problems = append(c.problems, Problem{File: "app.yaml", Field: field, Message: fmt.Sprintf(format, args...)})
	}
	// A settings file under files can use a value too.
	inFiles := map[string]bool{}
	for _, f := range r.Files {
		for _, match := range fileReference.FindAllStringSubmatch(f.Content, -1) {
			if match[1] == "" {
				inFiles[match[2]] = true
			}
		}
	}
	for _, in := range r.Inputs {
		if !used[in.Name] && !inFiles[in.Name] && !c.usedByDefault(r, in.Name) {
			app("inputs."+in.Name, "is not used in compose.yaml or in a file")
		}
	}
	for _, s := range r.Secrets {
		if !used[s.Name] && !inFiles[s.Name] {
			app("secrets."+s.Name, "is not used in compose.yaml or in a file")
		}
	}
	for _, s := range r.Storage {
		if s.Folder != "" && !used[s.Name] {
			app("storage."+s.Name, "is not used in compose.yaml")
		}
	}
	for i, a := range r.Access {
		if _, known := AccessTypes[a.Type]; known && !usedAccess[a.Type+" "+a.Value] {
			app(fmt.Sprintf("access[%d]", i), "compose.yaml does not use this access, so do not ask for it")
		}
	}
	if r.Web != nil && kinds[r.Web.Port] == "port" && !published[r.Web.Port] {
		app("web.port", "compose.yaml does not publish ${%s}", r.Web.Port)
	}
	switch opens := len(published) > 0 || r.usesHostNetwork(); {
	case opens && r.FirstRun.Start == "":
		app("first_run.start", "the app opens a port, so say what a visitor finds before it is set up: %s", strings.Join(Starts, ", "))
	case !opens && r.FirstRun.Start != "":
		app("first_run.start", "the app opens no port, so leave this out")
	}
	if r.Health != nil && kinds[r.Health.Port] == "port" && !published[r.Health.Port] {
		app("health.port", "compose.yaml does not publish ${%s}", r.Health.Port)
	}

	for i := range c.problems {
		if c.problems[i].File == "app.yaml" {
			c.problems[i].File = strings.TrimSuffix(file, "compose.yaml") + "app.yaml"
		}
	}
	return c.problems
}

// usedByDefault reports whether another input builds its default from name.
func (c *checker) usedByDefault(r *Recipe, name string) bool {
	for _, in := range r.Inputs {
		if in.Default != nil && strings.Contains(*in.Default, "${"+name+"}") {
			return true
		}
	}
	return false
}

func (c *checker) checkImage(field string, value any) {
	image, _ := value.(string)
	if image == "" {
		c.add(field, "is missing")
		return
	}
	if strings.Contains(image, "@sha256:") {
		return
	}
	name := image[strings.LastIndex(image, "/")+1:]
	colon := strings.LastIndex(name, ":")
	if colon < 0 || colon == len(name)-1 {
		c.add(field, "%q needs a version after the name, for example :4.0.20", image)
	} else if name[colon+1:] == "latest" {
		c.add(field, "%q: give a version instead of latest, so that everyone installs what was tested", image)
	}
}

// checkVariables looks at every text in the file. Only ${NAME} is allowed,
// with a name app.yaml declares; "$$" stands for a real dollar sign.
func (c *checker) checkVariables(field string, value any, kinds map[string]string, used map[string]bool) {
	switch v := value.(type) {
	case map[string]any:
		for _, key := range sortedKeys(v) {
			c.checkVariables(strings.TrimPrefix(field+"."+key, "."), v[key], kinds, used)
		}
	case []any:
		for _, item := range v {
			c.checkVariables(field, item, kinds, used)
		}
	case string:
		rest := strings.ReplaceAll(v, "$$", "")
		for _, match := range reference.FindAllStringSubmatch(rest, -1) {
			if !variableName.MatchString(match[1]) {
				c.add(field, "${%s}: only the form ${NAME} is supported. Defaults belong in app.yaml", match[1])
			} else if kinds[match[1]] == "" {
				c.add(field, "${%s} is not declared in app.yaml as an input, a secret or storage", match[1])
			}
			used[match[1]] = true
		}
		if strings.Contains(reference.ReplaceAllString(rest, ""), "$") {
			c.add(field, "%q: only the form ${NAME} is supported. Write $$ for a real dollar sign", v)
		}
	}
}

// stringList reads a Compose list in its short, one-line-per-entry form.
func stringList(c *checker, field string, value any) []string {
	if value == nil {
		return nil
	}
	list, ok := value.([]any)
	if !ok {
		c.add(field, "must be a list")
		return nil
	}
	var out []string
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			c.add(field, "write each entry as one line of text in quotes, the short form")
			continue
		}
		out = append(out, text)
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
