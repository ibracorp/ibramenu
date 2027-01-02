package apps

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ibracorp/ibramenu/platform/catalogue"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

var (
	tzRE      = regexp.MustCompile(`^[A-Za-z0-9_+-]{1,40}(/[A-Za-z0-9_+-]{1,40}){0,2}$`)
	idRE      = regexp.MustCompile(`^[0-9]{1,9}$`)
	addressRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]{0,251}[A-Za-z0-9])?$`)
	// bindRE is an IPv4 or IPv6 address, or nothing for every address.
	bindRE    = regexp.MustCompile(`^([0-9]{1,3}(\.[0-9]{1,3}){3}|[0-9A-Fa-f:]{2,39})?$`)
	networkRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	projectRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,100}$`)
)

// builtIns are the values that every app gets, with the rule for each.
var builtIns = map[string]*regexp.Regexp{
	"TZ": tzRE, "PUID": idRE, "PGID": idRE, "HOST_ADDRESS": addressRE, "SHARED_NETWORK": networkRE, "BIND_ADDRESS": bindRE,
}

// work is everything that a change to one app needs, worked out before
// anything is touched.
type work struct {
	req      ops.AppRequest
	recipe   *catalogue.Recipe
	print    string
	runs     string // what the recipe runs, its words left out
	compose  []byte
	rec      *record // what the agent saved about the app, or nil
	folder   string  // the app's folder, as the host names it
	settings []catalogue.Setting
	// from says where each setting's value comes from.
	from map[string]string
	// oldProject and oldCompose describe the install of IBRAMENU 2.
	oldProject string
	oldCompose []byte
	plan       ops.AppPlan
	// point is true for an update to a newer version, which saves a
	// restore point first. places are the storage folders it copies.
	point  bool
	places []pointData
}

func (w *work) value(name string) string {
	for _, s := range w.settings {
		if s.Name == name {
			return s.Value
		}
	}
	return ""
}

func (w *work) check(state, format string, args ...any) {
	w.plan.Checks = append(w.plan.Checks, ops.AppCheck{State: state, Text: fmt.Sprintf(format, args...)})
	if state == ops.CheckStop {
		w.plan.OK = false
	}
}

// oldFile is what is read from a Compose file of IBRAMENU 2. It is read as
// data and never handed to Docker by this code, except to put a failed
// take-over back as it was.
type oldFile struct {
	Name     string `yaml:"name"`
	Services map[string]struct {
		Image         string    `yaml:"image"`
		ContainerName string    `yaml:"container_name"`
		Environment   yaml.Node `yaml:"environment"`
		Volumes       []any     `yaml:"volumes"`
	} `yaml:"services"`
	Networks map[string]struct {
		Name     string `yaml:"name"`
		External any    `yaml:"external"`
	} `yaml:"networks"`
}

// sharedNetwork returns the network that the old Compose file joins and
// did not make itself: the one that IBRAMENU 2 shared with a reverse proxy.
func (f oldFile) sharedNetwork() string {
	names := make([]string, 0, len(f.Networks))
	for name := range f.Networks {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		network := f.Networks[name]
		if external, _ := network.External.(bool); !external {
			continue
		}
		if network.Name != "" {
			name = network.Name
		}
		if networkRE.MatchString(name) {
			return name
		}
	}
	return ""
}

var reference = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:?[-?+][^}]*)?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// expand fills the values of a .env file into text of a Compose file, as
// Docker Compose would: ${NAME}, $NAME, and ${NAME:?message} or
// ${NAME:-default}, of which only the name is used.
func expand(text string, values map[string]string) string {
	return reference.ReplaceAllStringFunc(text, func(found string) string {
		parts := reference.FindStringSubmatch(found)
		if parts[1] != "" {
			return values[parts[1]]
		}
		return values[parts[3]]
	})
}

func (f oldFile) environment(name string) (string, bool) {
	for _, service := range sortedServices(f) {
		node := f.Services[service].Environment
		switch node.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(node.Content); i += 2 {
				if node.Content[i].Value == name {
					return node.Content[i+1].Value, true
				}
			}
		case yaml.SequenceNode:
			for _, item := range node.Content {
				if key, value, ok := strings.Cut(item.Value, "="); ok && key == name {
					return value, true
				}
			}
		}
	}
	return "", false
}

func sortedServices(f oldFile) []string {
	names := make([]string, 0, len(f.Services))
	for name := range f.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// imageTag returns the version of the image that a service uses.
func imageTag(image string) (string, bool) {
	image, _, _ = strings.Cut(image, "@")
	colon := strings.LastIndex(image, ":")
	if colon < 0 || strings.Contains(image[colon:], "/") {
		return "", false
	}
	return image[colon+1:], true
}

// images lists the images of a Compose file, with its values filled in.
func images(compose []byte, values map[string]string) []string {
	var file oldFile
	if yaml.Unmarshal(compose, &file) != nil {
		return nil
	}
	var list []string
	for _, service := range sortedServices(file) {
		image := expand(file.Services[service].Image, values)
		if image != "" {
			list = append(list, image)
		}
	}
	return list
}

func containerNames(compose []byte) []string {
	var file oldFile
	if yaml.Unmarshal(compose, &file) != nil {
		return nil
	}
	var names []string
	for _, service := range sortedServices(file) {
		if name := file.Services[service].ContainerName; name != "" {
			names = append(names, name)
		}
	}
	return names
}

// prepare works out a change and checks it. It reads and never writes.
func (m *Manager) prepare(ctx context.Context, req ops.AppRequest, pol policy.Policy) (*work, error) {
	recipe, print, compose, err := m.recipe(req.App)
	if err != nil {
		return nil, err
	}
	if print != req.Recipe {
		return nil, fmt.Errorf("this agent's %s recipe doesn't match the one you reviewed. The agent and IBRAMENU are on different versions: update the older one", recipe.Name)
	}
	rec, err := m.load(req.App)
	if err != nil {
		return nil, err
	}
	w := &work{req: req, recipe: recipe, print: print, runs: m.runs(req.App), compose: compose, rec: rec, from: map[string]string{},
		plan: ops.AppPlan{App: req.App, Mode: req.Mode, OK: true, Checks: []ops.AppCheck{}, Values: []ops.AppValue{}, Steps: []string{}}}

	// Which change fits the state the app is in.
	legacy := m.isLegacy(recipe)
	w.folder = filepath.Join(AppsDir, recipe.ID)
	switch req.Mode {
	case ops.AppInstall:
		switch {
		case rec != nil && rec.State == ops.AppInstalled:
			return nil, fmt.Errorf("%s is already installed on this host", recipe.Name)
		case rec != nil:
			w.folder = rec.Folder // again, where it was
		case legacy:
			return nil, fmt.Errorf("IBRAMENU 2 installed %s on this host, in %s. Take it over instead, so its data is kept", recipe.Name, recipe.Legacy.Folder)
		}
	case ops.AppUpdate:
		if rec == nil || rec.State != ops.AppInstalled {
			return nil, fmt.Errorf("%s isn't installed on this host, so it can't be updated", recipe.Name)
		}
		w.folder = rec.Folder
	case ops.AppAdopt:
		if rec != nil {
			return nil, fmt.Errorf("IBRAMENU already manages %s on this host", recipe.Name)
		}
		if !legacy {
			return nil, fmt.Errorf("there's no %s installed by IBRAMENU 2 on this host", recipe.Name)
		}
		w.folder = recipe.Legacy.Folder
	}
	w.plan.Folder = w.folder

	given, err := m.given(w)
	if err != nil {
		return nil, err
	}
	if w.settings, err = recipe.Settings(given); err != nil {
		return nil, err
	}
	for _, s := range w.settings {
		value := ops.AppValue{Name: s.Name, Value: s.Value, Secret: s.Secret, From: w.from[s.Name]}
		if value.From == "" {
			value.From = "default"
			if s.Secret {
				value.From = "new"
			}
		}
		if s.Secret {
			value.Value = ""
		}
		w.plan.Values = append(w.plan.Values, value)
	}
	if _, err := catalogue.EnvFile(w.settings); err != nil {
		return nil, err
	}

	m.checkHost(ctx, w)
	m.checkAccess(w, pol)
	m.checkFolders(w, pol)
	m.checkBind(w)
	m.checkPorts(w)
	m.checkOthers(ctx, w)
	m.checkConflicts(ctx, w)
	m.checkPoint(ctx, w)
	m.describe(w)
	return w, nil
}

// given collects the values that the recipe's defaults must not replace:
// what the app runs with now, then what the person chose.
func (m *Manager) given(w *work) (map[string]string, error) {
	recipe := w.recipe
	given := map[string]string{}
	keep := func(name, value, from string) {
		given[name], w.from[name] = value, from
	}
	names := map[string]bool{}
	secret := map[string]bool{}
	for _, in := range recipe.Inputs {
		names[in.Name] = true
	}
	for _, s := range recipe.Secrets {
		names[s.Name], secret[s.Name] = true, true
	}
	storage := map[string]bool{}
	for _, s := range recipe.Storage {
		if s.Folder != "" {
			names[s.Name], storage[s.Name] = true, true
		}
	}

	// What the host says about itself.
	given["TZ"], given["HOST_ADDRESS"] = m.TimeZone(), m.HostAddress()

	switch {
	case w.rec != nil:
		// The app as the agent last wrote it, passwords included.
		for name, value := range readEnv(filepath.Join(m.stateDir(recipe.ID), ".env")) {
			if names[name] || builtIns[name] != nil {
				keep(name, value, "kept")
			}
		}
	case w.req.Mode == ops.AppAdopt:
		if err := m.givenByVersion2(w, keep); err != nil {
			return nil, err
		}
	}

	for name, value := range w.req.Values {
		switch {
		case secret[name] || storage[name]:
			// The agent makes passwords and places storage. A request
			// that tries to set them is not trusted with anything.
			return nil, fmt.Errorf("%s isn't a setting you can change", name)
		case builtIns[name] != nil, names[name]:
			if given[name] != value || w.from[name] == "" {
				keep(name, value, "chosen")
			}
		default:
			return nil, fmt.Errorf("%s has no setting named %s", recipe.Name, name)
		}
	}
	for name, rule := range builtIns {
		if value, ok := given[name]; ok && !rule.MatchString(value) {
			return nil, fmt.Errorf("%q isn't a valid value for %s", value, name)
		}
	}
	return given, nil
}

// givenByVersion2 reads the values of an install of IBRAMENU 2 from its
// files, as the recipe's legacy part says where they are.
func (m *Manager) givenByVersion2(w *work, keep func(name, value, from string)) error {
	legacy := w.recipe.Legacy
	folder := m.path(legacy.Folder)
	raw, err := os.ReadFile(filepath.Join(folder, "compose.yaml"))
	if err != nil || len(raw) > 1<<20 {
		return fmt.Errorf("couldn't read the IBRAMENU 2 Compose file in %s", legacy.Folder)
	}
	w.oldCompose = raw
	var old oldFile
	if err := yaml.Unmarshal(raw, &old); err != nil {
		return fmt.Errorf("couldn't parse the IBRAMENU 2 Compose file in %s, so the app was left alone", legacy.Folder)
	}
	env := readEnv(filepath.Join(folder, ".env"))
	// IBRAMENU 2 kept these for all apps together.
	shared := readEnv(m.path(filepath.Join(AppsDir, ".id.env")))
	for name, value := range readEnv(m.path(filepath.Join(AppsDir, ".timezone.env"))) {
		shared[name] = value
	}
	for _, name := range []string{"PUID", "PGID", "TZ"} {
		if value := shared[name]; value != "" && builtIns[name].MatchString(value) {
			keep(name, value, "version-2")
		}
	}
	for name, where := range legacy.Values {
		var value string
		var found bool
		switch {
		case where.Env != "":
			value, found = env[where.Env]
		case where.ComposeEnv != "":
			value, found = old.environment(where.ComposeEnv)
			value = expand(value, env)
		case where.ImageTag != "":
			if service, ok := old.Services[where.ImageTag]; ok {
				value, found = imageTag(expand(service.Image, env))
			}
		}
		if found && value != "" {
			keep(name, value, "version-2")
			continue
		}
		for _, s := range w.recipe.Secrets {
			if s.Name == name {
				return fmt.Errorf("couldn't find the %s from the IBRAMENU 2 install, and a new one would lock the app out of its own data. Nothing was changed", strings.ToLower(s.Label))
			}
		}
	}
	// The network that the app shares with a reverse proxy stays the same.
	if network := old.sharedNetwork(); network != "" {
		keep("SHARED_NETWORK", network, "version-2")
	}
	// The data stays where IBRAMENU 2 put it.
	for name, place := range legacy.Storage {
		keep(name, place, "version-2")
	}

	// For the person to compare with the settings.
	for _, service := range sortedServices(old) {
		for _, volume := range old.Services[service].Volumes {
			if text, ok := volume.(string); ok && len(w.plan.Mounts) < 40 {
				w.plan.Mounts = append(w.plan.Mounts, expand(text, env))
			}
		}
	}
	w.oldProject = old.Name
	if !projectRE.MatchString(w.oldProject) {
		w.oldProject = strings.ToLower(filepath.Base(legacy.Folder))
	}
	oldValues := map[string]string{}
	for name, value := range env {
		oldValues[name] = value
	}
	w.plan.Images = images(raw, oldValues) // describe pairs them with the new ones
	return nil
}

func (m *Manager) checkHost(ctx context.Context, w *work) {
	r := w.recipe
	if len(r.Architectures) > 0 && m.Arch != "" && !slices.Contains(r.Architectures, m.Arch) {
		w.check(ops.CheckStop, "%s has no image for this host's CPU architecture (%s).", r.Name, m.Arch)
	}
	if need, have := r.Requires.MemoryMB, m.MemoryMB(); need > 0 && have > 0 && have < need {
		w.check(ops.CheckWarn, "%s recommends %d MB of memory, but this host only has %d MB.", r.Name, need, have)
	}
	var out strings.Builder
	if err := m.Run(ctx, &out, "compose", "version", "--short"); err != nil {
		w.check(ops.CheckStop, "This host needs Docker with the Compose plugin, but \"docker compose\" isn't working there.")
	} else {
		w.check(ops.CheckOK, "Docker Compose %s is installed.", strings.TrimSpace(out.String()))
	}
	for _, needed := range r.Requires.Apps {
		if rec, _ := m.load(needed); rec == nil || rec.State != ops.AppInstalled {
			w.check(ops.CheckStop, "%s needs %s, which isn't installed on this host.", r.Name, needed)
		}
	}
}

func (m *Manager) checkAccess(w *work, pol policy.Policy) {
	for _, access := range w.recipe.Access {
		name := access.Type
		if access.Value != "" {
			name += ":" + access.Value
		}
		if pol.AllowsAccess(access.Type, access.Value) {
			w.check(ops.CheckOK, "This host allows apps %q access.", name)
			continue
		}
		w.check(ops.CheckStop, "%s needs %q access, which this host doesn't allow for apps. To allow it, add %q to \"app_access\" in %s on that host, as root.",
			w.recipe.Name, name, name, policy.Path)
	}
}

// inside reports whether path is one of the folders or below one.
func inside(path string, folders []string) bool {
	for _, folder := range folders {
		if path == folder || strings.HasPrefix(path, folder+"/") {
			return true
		}
	}
	return false
}

// checkFolders checks every folder that the person pointed the app at.
// An app must not be handed a folder of the system: what it can write
// there, it could use to take the host.
func (m *Manager) checkFolders(w *work, pol policy.Policy) {
	allowed := append([]string{AppsDir}, pol.Folders()...)
	for _, in := range w.recipe.Inputs {
		if in.Type != "path" {
			continue
		}
		value := w.value(in.Name)
		clean := filepath.Clean(value)
		if !filepath.IsAbs(value) || !inside(clean, allowed) {
			w.check(ops.CheckStop, "%s: %s isn't in a folder this host allows apps to use (%s). To allow another, add it to \"app_folders\" in %s on that host, as root.",
				in.Label, value, strings.Join(allowed, ", "), policy.Path)
			continue
		}
		// Where the path really leads, links followed. For a folder that
		// does not exist yet, where the deepest folder above it leads.
		exists := clean
		for {
			if _, err := os.Lstat(m.path(exists)); err == nil || exists == "/" {
				break
			}
			exists = filepath.Dir(exists)
		}
		real, err := filepath.EvalSymlinks(m.path(exists))
		if err != nil {
			w.check(ops.CheckStop, "%s: couldn't read %s.", in.Label, value)
			continue
		}
		if m.Root != "" {
			root, _ := filepath.EvalSymlinks(m.Root)
			real = "/" + strings.TrimPrefix(strings.TrimPrefix(real, root), "/")
		}
		// Above the allowed folders nothing is a link worth following:
		// "/mnt/media" may be new below an existing "/mnt" or "/".
		if !inside(real, allowed) && !slices.ContainsFunc(allowed, func(a string) bool { return real == "/" || strings.HasPrefix(a, real+"/") }) {
			w.check(ops.CheckStop, "%s: %s points to %s, which isn't in a folder this host allows apps to use.", in.Label, value, real)
			continue
		}
		if exists != clean {
			w.check(ops.CheckWarn, "%s: %s doesn't exist yet. It will be created.", in.Label, value)
		} else if info, err := os.Stat(m.path(clean)); err != nil || !info.IsDir() {
			w.check(ops.CheckStop, "%s: %s isn't a folder.", in.Label, value)
		}
	}

	// The app's own folder.
	info, err := os.Lstat(m.path(w.folder))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil || !info.IsDir():
		w.check(ops.CheckStop, "%s already exists and isn't a folder.", w.folder)
	case w.rec == nil && w.req.Mode == ops.AppInstall:
		if entries, err := os.ReadDir(m.path(w.folder)); err != nil || len(entries) > 0 {
			w.check(ops.CheckStop, "%s already contains files that IBRAMENU didn't create. Nothing will be overwritten: move or empty the folder, then try again.", w.folder)
		}
	}
}

// checkBind looks at the address that the app's ports listen on. It must be
// one this host has: Docker can't open a port on another, and the app
// would fail at its start.
func (m *Manager) checkBind(w *work) {
	if catalogue.PublishesPorts(w.compose) {
		w.plan.Addresses = m.addresses()
	}
	bind := w.value("BIND_ADDRESS")
	if bind == "" {
		return
	}
	ip := net.ParseIP(bind)
	switch {
	case !catalogue.PublishesPorts(w.compose):
		w.check(ops.CheckStop, "%s opens no port of its own, so there is no address to choose for it.", w.recipe.Name)
	case ip == nil || ip.IsUnspecified():
		w.check(ops.CheckStop, "%q isn't an address an app can listen on. Choose one of this host's addresses, or leave it empty for all of them.", bind)
	case ip.IsLoopback():
		w.check(ops.CheckWarn, "%s will only answer on this host itself (%s). To open it from another device, put a reverse proxy or a tunnel on this host in front of it.", w.recipe.Name, bind)
	case !slices.ContainsFunc(w.plan.Addresses, func(have string) bool { return net.ParseIP(have).Equal(ip) }):
		w.check(ops.CheckStop, "This host has no address %s, so the app couldn't start there. Its addresses are: %s.", bind, strings.Join(w.plan.Addresses, ", "))
	default:
		w.check(ops.CheckOK, "%s will only answer on %s, not on this host's other addresses.", w.recipe.Name, bind)
	}
}

func (m *Manager) checkPorts(w *work) {
	// Ports that the app holds itself as it runs now.
	held := map[string]bool{}
	if w.rec != nil {
		kept := readEnv(filepath.Join(m.stateDir(w.recipe.ID), ".env"))
		for _, in := range w.recipe.Inputs {
			if in.Type == "port" {
				held[kept[in.Name]] = true
			}
		}
	}
	seen := map[string]string{}
	test := func(name, label, value string) {
		port, err := strconv.Atoi(value)
		if err != nil {
			return
		}
		if other := seen[value]; other != "" {
			w.check(ops.CheckStop, "%s and %s can't both use port %d.", other, label, port)
			return
		}
		seen[value] = label
		// A port that this app's own containers hold now is not in the way.
		if held[value] || w.from[name] == "version-2" {
			return
		}
		if !m.PortFree(w.value("BIND_ADDRESS"), port) {
			w.check(ops.CheckStop, "%s: port %d is already in use on this host. Choose another.", label, port)
		}
	}
	for _, in := range w.recipe.Inputs {
		if in.Type == "port" {
			test(in.Name, in.Label, w.value(in.Name))
		}
	}
	// An app on the host's own network has a port that nobody can change.
	if web := w.recipe.Web; web != nil && w.rec == nil && w.req.Mode == ops.AppInstall {
		if _, err := strconv.Atoi(web.Port); err == nil {
			test("", "Web interface", web.Port)
		}
	}
}

// checkOthers looks for containers of other projects that have the names
// this app's containers need.
func (m *Manager) checkOthers(ctx context.Context, w *work) {
	containers, err := m.Containers(ctx)
	if err != nil {
		w.check(ops.CheckStop, "The Docker service on this host isn't responding: %v.", err)
		return
	}
	names := containerNames(w.compose)
	for _, c := range containers {
		if w.req.Mode == ops.AppAdopt && c.Dir == w.recipe.Legacy.Folder {
			// The containers of IBRAMENU 2 say which project they are.
			if projectRE.MatchString(c.Project) {
				w.oldProject = c.Project
			}
			continue
		}
		if c.Project == w.recipe.ID {
			continue
		}
		if slices.Contains(names, c.Name) {
			w.check(ops.CheckStop, "A container named %s already exists on this host and isn't part of this app. Remove or rename it first.", c.Name)
		}
	}
}

// checkConflicts stops an app that cannot be on a host together with one
// that is already there, such as two that answer on the web ports.
func (m *Manager) checkConflicts(ctx context.Context, w *work) {
	list, err := m.List(ctx, policy.Policy{})
	if err != nil {
		return
	}
	for _, other := range list.Apps {
		if other.ID == w.recipe.ID || other.State == ops.AppRemoved {
			continue
		}
		theirs, _, _, err := m.recipe(other.ID)
		if err != nil {
			continue
		}
		if slices.Contains(w.recipe.Conflicts, other.ID) || slices.Contains(theirs.Conflicts, w.recipe.ID) {
			w.check(ops.CheckStop, "%s can't run on the same host as %s, which is in %s. Remove that one first.", w.recipe.Name, theirs.Name, other.Folder)
		}
	}
}

// describe says in words what the change will do.
func (m *Manager) describe(w *work) {
	values := map[string]string{}
	for _, s := range w.settings {
		values[s.Name] = s.Value
	}
	after := images(w.compose, values)
	say := func(format string, args ...any) { w.plan.Steps = append(w.plan.Steps, fmt.Sprintf(format, args...)) }
	health := "Wait for the app to respond"
	if h := w.recipe.Health; h != nil && h.Running {
		health = "Check that its containers keep running"
	}
	switch w.req.Mode {
	case ops.AppInstall:
		say("Write the app's files to %s", w.folder)
		say("Download %s", strings.Join(after, ", "))
		say("Start the app")
		say("%s", health)
		say("If something fails, everything is left in place for you to inspect. Nothing is deleted.")
	case ops.AppUpdate:
		kept := readEnv(filepath.Join(m.stateDir(w.recipe.ID), ".env"))
		w.plan.Images = changes(images(readFile(filepath.Join(m.stateDir(w.recipe.ID), "compose.yaml")), kept), after)
		say("Back up the app's current files")
		say("Write the new files to %s", w.folder)
		say("Download %s", strings.Join(after, ", "))
		switch {
		case w.point && len(w.places) > 0:
			say("Stop the app and save a restore point: the current version, its settings and a copy of its data. The app is down while the copy is made")
		case w.point:
			say("Save a restore point: the current version and its settings")
		}
		say("Recreate the app's containers. Its data stays where it is")
		say("%s", health)
		switch {
		case w.point && len(w.places) > 0:
			say("If it doesn't work, the current version, settings and data are restored and the app is started again.")
			say("If it works but you're not happy with it, you can undo the update from the Apps page. The two newest restore points of each app are kept.")
		case w.point:
			say("If it doesn't work, the current files are restored and the app is started from them. Data that the newer version has already changed isn't changed back.")
		default:
			say("If it doesn't work, the current files are restored and the app is started from them.")
		}
	case ops.AppAdopt:
		w.plan.Images = changes(w.plan.Images, after)
		say("Back up the IBRAMENU 2 files, where only root can read them")
		say("Write the new compose.yaml and .env to %s, pointing at the same data", w.folder)
		say("Download %s", strings.Join(after, ", "))
		say("Stop and remove the IBRAMENU 2 containers. The data in %s isn't moved, copied or deleted", w.folder)
		say("Start the app")
		say("%s", health)
		say("If it doesn't work, the IBRAMENU 2 files are restored and its containers are started again.")
	}
	if len(w.plan.Checks) == 0 {
		w.check(ops.CheckOK, "Ready to go.")
	}
}

func readFile(name string) []byte {
	raw, _ := os.ReadFile(name)
	return raw
}

// changes pairs the images before and after, such as "a:1 -> a:2".
func changes(before, after []string) []string {
	var list []string
	for _, image := range after {
		name, _, _ := strings.Cut(image, ":")
		old := ""
		for _, b := range before {
			if n, _, _ := strings.Cut(b, ":"); n == name || strings.HasSuffix(n, "/"+name) || strings.HasSuffix(name, "/"+n) {
				old = b
			}
		}
		switch {
		case old == "":
			list = append(list, "new: "+image)
		case old == image:
			list = append(list, image+" (no change)")
		default:
			list = append(list, old+" -> "+image)
		}
	}
	return list
}

// Plan checks a change and says what it would do.
func (m *Manager) Plan(ctx context.Context, req ops.AppRequest, pol policy.Policy) (ops.AppPlan, error) {
	w, err := m.prepare(ctx, req, pol)
	if err != nil {
		return ops.AppPlan{}, err
	}
	return w.plan, nil
}
