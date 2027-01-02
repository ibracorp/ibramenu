package hosts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/ibracorp/ibramenu/platform/catalogue"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// Actions that change the apps of a Linux server.
const (
	AppInstall    = "app-install"
	AppUpdate     = "app-update"
	AppAdopt      = "app-adopt"
	AppRemove     = "app-remove"
	AppRemoveData = "app-remove-data"
	AppUndo       = "app-undo"
	AppPointGone  = "app-point-remove"
)

func init() {
	for action, words := range map[string]string{
		AppInstall: "install app", AppUpdate: "update app", AppAdopt: "take over app of IBRAMENU 2",
		AppRemove: "remove app", AppRemoveData: "remove app and delete its data",
		AppUndo: "undo app update", AppPointGone: "delete app restore point",
	} {
		actionWords[action] = words
	}
}

// These errors are written for the person.
var (
	errApp     = Refused{"That app isn't in the catalogue."}
	errMode    = Refused{"Choose install, update or take over."}
	errRecipe  = Refused{"The app's recipe has changed since this page was loaded. Reload the page and review what the app needs before you continue."}
	errValues  = Refused{"One of the settings isn't valid. A value must be a single line of up to 2000 characters."}
	errPoint   = Refused{"That restore point no longer exists."}
	errNoUndo  = Refused{"The agent on this server is older than this IBRAMENU and can't undo app updates yet. Update the agent first."}
	errNoAgent = Refused{"The agent on this server is older than this IBRAMENU and doesn't support the app catalogue. Update the agent first."}
)

// sealedPrefix marks a saved request that is encrypted, because it can
// hold a password that the person typed for an app.
const (
	sealedPrefix  = "sealed:"
	requestSecret = "linux job request"
)

// CatalogueInput is one setting of an app that the person can choose.
type CatalogueInput struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
	// Default is empty for a setting that must be filled in, and for one
	// whose default the server works out, which Computed says.
	Default  string   `json:"default,omitempty"`
	Computed bool     `json:"computed,omitempty"`
	Required bool     `json:"required,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Advanced bool     `json:"advanced,omitempty"`
}

// CatalogueStorage is one place where an app keeps data.
type CatalogueStorage struct {
	Label  string `json:"label"`
	Where  string `json:"where"` // a folder inside the app's folder, or "Docker volume …"
	Backup bool   `json:"backup"`
}

// CatalogueAccess is special access that an app needs, with the reason.
type CatalogueAccess struct {
	Type   string `json:"type"`
	Value  string `json:"value,omitempty"`
	Reason string `json:"reason"`
}

// CatalogueApp is one app of the catalogue, as the person sees it before
// installing.
type CatalogueApp struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Summary       string   `json:"summary"`
	Description   string   `json:"description,omitempty"`
	Category      string   `json:"category"`
	Website       string   `json:"website,omitempty"`
	Maintainers   []string `json:"maintainers"`
	Credits       []string `json:"credits,omitempty"`
	Architectures []string `json:"architectures"`
	MemoryMB      int      `json:"memoryMb,omitempty"`
	Needs         []string `json:"needs,omitempty"` // apps that must be installed first
	// Recipe names the exact content of the recipe. It goes back with an
	// install, so that what is installed is what was shown here.
	Recipe string `json:"recipe"`
	// Runs names what the recipe runs, its words left out. An installed
	// app has an update when it was installed from a recipe that ran
	// something else.
	Runs    string             `json:"-"`
	Images  []string           `json:"images"`
	Inputs  []CatalogueInput   `json:"inputs"`
	Secrets []string           `json:"secrets,omitempty"` // what the passwords it creates are for
	Storage []CatalogueStorage `json:"storage"`
	Access  []CatalogueAccess  `json:"access"`
	HasWeb  bool               `json:"hasWeb"`
	WebPath string             `json:"webPath,omitempty"`
	// Published is true if the app opens a port on the server, on every
	// address the server has. Start says what someone who reaches a new
	// install finds: "open" (no sign-in), "setup" (the first visitor becomes
	// the administrator), "password" (a password anyone can look up),
	// "signup" (anyone can create an account), or nothing.
	Published bool   `json:"published,omitempty"`
	Start     string `json:"start,omitempty"`
	// Binds is true if the app publishes ports of its own, so that the
	// person can choose which address of the server they listen on.
	Binds bool `json:"binds,omitempty"`
	// FirstRun is what to know straight after installing, shown at install.
	FirstRun string `json:"firstRun,omitempty"`
	// BackupFirst and UpgradeNotes are shown before an update. UpdateByHand
	// is true for an app whose updates a schedule leaves to a person.
	BackupFirst  bool   `json:"backupFirst,omitempty"`
	UpgradeNotes string `json:"upgradeNotes,omitempty"`
	UpdateByHand bool   `json:"updateByHand,omitempty"`
	// Version2 is true if IBRAMENU 2 had this app, so that an existing
	// install can be taken over. Version2Notes is what to know before.
	Version2      bool   `json:"version2,omitempty"`
	Version2Notes string `json:"version2Notes,omitempty"`
	// Accounts is what the person must have outside their own server, such
	// as a domain name. Conflicts names the apps it cannot be beside.
	Accounts  []string `json:"accounts,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
	// Untested is true for a recipe that nobody has started yet.
	Untested bool `json:"untested,omitempty"`
}

// neverStarted lists the recipes that have passed the format's checks but
// were never started, because that takes a real domain or an account. Take an
// app off this list once someone has confirmed that it works.
var neverStarted = []string{"traefik", "swag", "cloudflared"}

var (
	catalogueOnce sync.Once
	catalogueApps []CatalogueApp
)

// Catalogue returns the apps that are built into this IBRAMENU.
func Catalogue() []CatalogueApp {
	catalogueOnce.Do(func() {
		apps := catalogue.Apps()
		for _, id := range catalogue.IDs(apps) {
			r, problems := catalogue.Load(apps, id)
			print, err := catalogue.Fingerprint(apps, id)
			runs, runsErr := catalogue.RunFingerprint(apps, id)
			if r == nil || len(problems) > 0 || err != nil || runsErr != nil {
				continue // the catalogue's own checks keep this from happening
			}
			app := CatalogueApp{
				ID: r.ID, Name: r.Name, Summary: r.Summary, Description: strings.TrimSpace(r.Description), Category: r.Category, Website: r.Website,
				Maintainers: r.Maintainers, Credits: r.Credits, Architectures: r.Architectures, MemoryMB: r.Requires.MemoryMB, Needs: r.Requires.Apps,
				Recipe: print, Runs: runs, Images: []string{}, Inputs: []CatalogueInput{}, Storage: []CatalogueStorage{}, Access: []CatalogueAccess{},
				UpgradeNotes: strings.TrimSpace(r.Upgrade.Notes), BackupFirst: r.Upgrade.BackupFirst != nil && *r.Upgrade.BackupFirst,
				UpdateByHand: r.Upgrade.Manual,
			}
			app.Accounts, app.Untested = r.Requires.Accounts, slices.Contains(neverStarted, r.ID)
			for _, other := range r.Conflicts {
				if rival, _ := catalogue.Load(apps, other); rival != nil {
					app.Conflicts = append(app.Conflicts, rival.Name)
				}
			}
			for _, in := range r.Inputs {
				input := CatalogueInput{Name: in.Name, Type: in.Type, Label: in.Label, Help: strings.TrimSpace(in.Help), Choices: in.Choices, Advanced: in.Advanced}
				switch {
				case in.Default == nil:
					input.Required = true
				case strings.Contains(*in.Default, "${"):
					input.Computed = true
				default:
					input.Default = *in.Default
				}
				app.Inputs = append(app.Inputs, input)
			}
			for _, s := range r.Secrets {
				app.Secrets = append(app.Secrets, s.Label)
			}
			for _, s := range r.Storage {
				where := s.Folder
				if where == "" {
					where = "Docker volume " + s.Volume
				}
				app.Storage = append(app.Storage, CatalogueStorage{Label: s.Label, Where: where, Backup: s.Backup != nil && *s.Backup})
			}
			for _, a := range r.Access {
				app.Access = append(app.Access, CatalogueAccess{Type: a.Type, Value: a.Value, Reason: strings.TrimSpace(a.Reason)})
			}
			if r.Web != nil {
				app.HasWeb, app.WebPath = true, r.Web.Path
			}
			if r.Legacy != nil {
				app.Version2, app.Version2Notes = true, strings.TrimSpace(r.Legacy.Notes)
			}
			if compose, err := catalogue.Compose(apps, id); err == nil {
				var file struct {
					Services map[string]struct {
						Image       string `yaml:"image"`
						Ports       []any  `yaml:"ports"`
						NetworkMode string `yaml:"network_mode"`
					} `yaml:"services"`
				}
				if yaml.Unmarshal(compose, &file) == nil {
					for _, service := range file.Services {
						app.Images = append(app.Images, service.Image)
						app.Published = app.Published || len(service.Ports) > 0 || service.NetworkMode == "host"
						app.Binds = app.Binds || len(service.Ports) > 0
					}
					sort.Strings(app.Images)
				}
			}
			if app.Published && r.FirstRun.Start != "own" {
				app.Start = r.FirstRun.Start
			}
			app.FirstRun = firstRun(app.Name, app.Start, strings.Join(strings.Fields(r.FirstRun.Notes), " "))
			catalogueApps = append(catalogueApps, app)
		}
	})
	return catalogueApps
}

// CatalogueEntry returns one app of the catalogue that is built into this
// IBRAMENU.
func CatalogueEntry(id string) (CatalogueApp, bool) { return catalogueApp(id) }

func catalogueApp(id string) (CatalogueApp, bool) {
	for _, app := range Catalogue() {
		if app.ID == id {
			return app, true
		}
	}
	return CatalogueApp{}, false
}

// HostApp is one app on a Linux server.
type HostApp struct {
	ops.App
	Name string `json:"name"`
	// Address is where the app's web interface answers, if it has one.
	Address string `json:"address,omitempty"`
	// Bind is the one address of the server that the app's ports listen on.
	// Empty means every address the server has. Local is true if that
	// address is the server itself, so that no other device can open the app.
	Bind  string `json:"bind,omitempty"`
	Local bool   `json:"local,omitempty"`
	// UpdateReady is true if this IBRAMENU and the server's agent have a
	// recipe that runs something else than the one the app was installed
	// from. A recipe that was only reworded is no update.
	UpdateReady bool `json:"updateReady,omitempty"`
	// UpdateWaits is true if this IBRAMENU has another recipe than the one
	// the app was installed from, and the server's agent does not have that
	// recipe. The update can be installed once both are of the same version.
	UpdateWaits bool `json:"updateWaits,omitempty"`
}

// HostApps is what a Linux server says about its apps.
type HostApps struct {
	Apps []HostApp `json:"apps"`
	// Outdated lists the apps whose recipe in the server's agent is not
	// the one in this IBRAMENU. They can be installed once both are of the
	// same version.
	Outdated []string `json:"outdated"`
	// Access and Folders are what the server's own policy allows apps.
	Access  []string `json:"access"`
	Folders []string `json:"folders"`
}

var hostAddressRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]{0,251}[A-Za-z0-9])?$`)

var appStates = []string{ops.AppInstalled, ops.AppFailed, ops.AppRemoved, ops.AppVersion2}

// AppHealth is how one installed app on a server is doing right now.
type AppHealth struct {
	ID, Name string
	Well     bool
	// Problem says what is wrong, in words for a person. Empty if Well.
	Problem string
}

// AppsLook asks a server how its installed apps are doing right now. An
// agent from before 3.0.0-preview.3 can't say, which is ErrNoLook.
func (s *Service) AppsLook(ctx context.Context, id int64) ([]AppHealth, error) {
	var answer ops.AppLook
	if err := s.askFor(ctx, id, ops.AppsLook, nil, &answer); err != nil {
		if strings.Contains(err.Error(), "not on the list of operations") {
			return nil, ErrNoLook
		}
		return nil, err
	}
	var out []AppHealth
	for _, app := range answer.Apps {
		known, ok := catalogueApp(app.ID)
		if !ok || len(out) == 500 {
			continue
		}
		health := AppHealth{ID: app.ID, Name: known.Name, Well: app.Well()}
		address := clean(app.Address, 200)
		switch {
		case health.Well:
		case app.Containers <= 0:
			health.Problem = "None of its containers exist any more."
		case app.Running < app.Containers && app.Containers == 1:
			health.Problem = "Its container isn't running."
		case app.Running < app.Containers:
			health.Problem = fmt.Sprintf("Only %d of its %d containers are running.", max(app.Running, 0), app.Containers)
		case app.Code == 0:
			health.Problem = fmt.Sprintf("Its containers are running, and nothing answers at %s on the server.", address)
		default:
			health.Problem = fmt.Sprintf("Its containers are running, and %s on the server answers with %d, which isn't a working page.", address, min(max(app.Code, 0), 999))
		}
		out = append(out, health)
	}
	return out, nil
}

// ErrNoLook says that a server's agent is too old to say how its apps are doing.
var ErrNoLook = errors.New("the agent can't look at its apps")

// Apps asks a server which apps it has.
func (s *Service) Apps(ctx context.Context, id int64) (HostApps, error) {
	var answer ops.AppList
	if err := s.askFor(ctx, id, ops.AppsList, nil, &answer); err != nil {
		if strings.Contains(err.Error(), "not on the list of operations") {
			return HostApps{}, errNoAgent
		}
		return HostApps{}, err
	}
	out := HostApps{Apps: []HostApp{}, Outdated: []string{}, Access: cleanList(answer.Access, 100), Folders: cleanList(answer.Folders, 300)}
	for _, known := range Catalogue() {
		if answer.Catalogue[known.ID] != known.Recipe {
			out.Outdated = append(out.Outdated, known.ID)
		}
	}
	for _, app := range answer.Apps {
		known, ok := catalogueApp(app.ID)
		if !ok || !slices.Contains(appStates, app.State) || len(out.Apps) == 500 {
			continue
		}
		item := HostApp{Name: known.Name, App: ops.App{
			ID: app.ID, State: app.State, Folder: clean(app.Folder, 300), Detail: clean(app.Detail, 600), ChangedAt: app.ChangedAt,
			Containers: min(max(app.Containers, 0), 1000), Running: min(max(app.Running, 0), 1000), Values: map[string]string{},
		}}
		if app.WebPort >= 1 && app.WebPort <= 65535 {
			item.WebPort = app.WebPort
		}
		// An app that listens on one address is opened there, and an app
		// that only listens on the server itself has no link.
		if bind := net.ParseIP(app.Values["BIND_ADDRESS"]); bind != nil && known.Binds {
			item.Bind, item.Local = bind.String(), bind.IsLoopback()
		}
		if item.WebPort != 0 && !item.Local {
			at := app.Values["HOST_ADDRESS"]
			if item.Bind != "" {
				at = item.Bind
			}
			// Only an address that is a plain name or number becomes a link.
			if known.HasWeb && hostAddressRE.MatchString(at) {
				if strings.Contains(at, ":") {
					at = "[" + at + "]"
				}
				item.Address = "http://" + at + ":" + strconv.Itoa(app.WebPort) + known.WebPath
			}
		}
		// Only what could be sent back as a setting is passed on.
		for _, in := range known.Inputs {
			if value, ok := app.Values[in.Name]; ok && in.Type != "password" {
				item.Values[in.Name] = clean(value, ops.MaxValueLength)
			}
		}
		for _, point := range app.Points {
			if len(item.Points) == 20 || !ops.ValidPoint(point.ID) || point.Reason != ops.PointUpdate && point.Reason != ops.PointUndo {
				continue
			}
			item.Points = append(item.Points, ops.AppPoint{ID: point.ID, CreatedAt: point.CreatedAt, Reason: point.Reason,
				Images: cleanList(point.Images, 300), Data: point.Data, Bytes: max(point.Bytes, 0)})
		}
		if ops.ValidFingerprint(app.Recipe) {
			item.Recipe = app.Recipe
			installed, current := app.Recipe, known.Recipe
			if ops.ValidFingerprint(app.Runs) {
				// The agent knows what the app's recipe ran, so words don't count.
				installed, current = app.Runs, known.Runs
			}
			item.UpdateReady, item.UpdateWaits = updateState(app.State, installed, current, slices.Contains(out.Outdated, app.ID))
		}
		out.Apps = append(out.Apps, item)
	}
	return out, nil
}

// updateState says whether an app can be updated now, or has an update that
// waits for the server's agent. installed is the recipe the app was
// installed from, known the one in this IBRAMENU, and behind is true if the
// agent's copy of the recipe is not the one in this IBRAMENU.
func updateState(state, installed, known string, behind bool) (ready, waits bool) {
	newer := state == ops.AppInstalled && installed != known
	return newer && !behind, newer && behind
}

func appRequest(app, mode, recipe string, values map[string]string, skipData bool) (ops.AppRequest, CatalogueApp, error) {
	known, ok := catalogueApp(app)
	if !ok {
		return ops.AppRequest{}, known, errApp
	}
	if mode != ops.AppInstall && mode != ops.AppUpdate && mode != ops.AppAdopt {
		return ops.AppRequest{}, known, errMode
	}
	if recipe != known.Recipe {
		return ops.AppRequest{}, known, errRecipe
	}
	// Only an update saves a copy of the data, so only an update can skip it.
	request := ops.AppRequest{App: app, Recipe: known.Recipe, Mode: mode, Values: values, SkipData: skipData && mode == ops.AppUpdate}
	if request.Validate() != nil {
		return ops.AppRequest{}, known, errValues
	}
	return request, known, nil
}

// AppPlan asks a server to check a change to an app and to say what it
// would do. Nothing changes on the server.
func (s *Service) AppPlan(ctx context.Context, id int64, app, mode string, values map[string]string, skipData bool) (ops.AppPlan, error) {
	known, _ := catalogueApp(app)
	request, _, err := appRequest(app, mode, known.Recipe, values, skipData)
	if err != nil {
		return ops.AppPlan{}, err
	}
	var answer ops.AppPlan
	if err := s.askFor(ctx, id, ops.AppsPlan, request, &answer); err != nil {
		if strings.Contains(err.Error(), "not on the list of operations") {
			return ops.AppPlan{}, errNoAgent
		}
		if skipData && strings.Contains(err.Error(), "parameters are not valid") {
			return ops.AppPlan{}, errNoUndo
		}
		return ops.AppPlan{}, err
	}
	plan := ops.AppPlan{App: app, Mode: mode, OK: answer.OK, Folder: clean(answer.Folder, 300),
		Checks: []ops.AppCheck{}, Values: []ops.AppValue{}, Steps: cleanList(answer.Steps, 400), Images: cleanList(answer.Images, 400), Mounts: cleanList(answer.Mounts, 400)}
	for _, address := range answer.Addresses {
		if ip := net.ParseIP(address); ip != nil && len(plan.Addresses) < 50 {
			plan.Addresses = append(plan.Addresses, ip.String())
		}
	}
	for _, check := range answer.Checks {
		if len(plan.Checks) == 50 {
			break
		}
		if check.State != ops.CheckOK && check.State != ops.CheckWarn {
			// Anything else stops, whatever the agent called it.
			check.State, plan.OK = ops.CheckStop, false
		}
		plan.Checks = append(plan.Checks, ops.AppCheck{State: check.State, Text: clean(check.Text, 600)})
	}
	for _, value := range answer.Values {
		if len(plan.Values) == 2*ops.MaxValues {
			break
		}
		item := ops.AppValue{Name: clean(value.Name, 60), Secret: value.Secret, From: clean(value.From, 20)}
		if !value.Secret {
			item.Value = clean(value.Value, ops.MaxValueLength)
		}
		plan.Values = append(plan.Values, item)
	}
	return plan, nil
}

// AppApply asks a server to install an app, update it, or take over an
// install of IBRAMENU 2. recipe is the one the person was shown. skipData
// updates without a copy of the app's data.
func (s *Service) AppApply(ctx context.Context, id int64, user, app, mode, recipe string, values map[string]string, skipData bool) (Job, error) {
	request, known, err := appRequest(app, mode, recipe, values, skipData)
	if err != nil {
		return Job{}, err
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	action := map[string]string{ops.AppInstall: AppInstall, ops.AppUpdate: AppUpdate, ops.AppAdopt: AppAdopt}[mode]
	return s.start(ctx, id, user, action, known.Name, ops.Request{Op: ops.AppsApply, Params: raw})
}

// AppRemove asks a server to remove an app's containers, and its data only
// if deleteData says so.
func (s *Service) AppRemove(ctx context.Context, id int64, user, app string, deleteData bool) (Job, error) {
	known, ok := catalogueApp(app)
	if !ok {
		return Job{}, errApp
	}
	raw, err := json.Marshal(ops.AppRemoveRequest{App: app, DeleteData: deleteData})
	if err != nil {
		return Job{}, err
	}
	action := AppRemove
	if deleteData {
		action = AppRemoveData
	}
	return s.start(ctx, id, user, action, known.Name, ops.Request{Op: ops.AppsRemove, Params: raw})
}

// AppUndo asks a server to put an app back to one of its restore points:
// the version, the settings and the data it had then.
func (s *Service) AppUndo(ctx context.Context, id int64, user, app, point string) (Job, error) {
	return s.pointJob(ctx, id, user, app, point, AppUndo, ops.AppsUndo)
}

// AppPointRemove asks a server to delete one restore point of an app.
func (s *Service) AppPointRemove(ctx context.Context, id int64, user, app, point string) (Job, error) {
	return s.pointJob(ctx, id, user, app, point, AppPointGone, ops.AppsPointRemove)
}

func (s *Service) pointJob(ctx context.Context, id int64, user, app, point, action, op string) (Job, error) {
	known, ok := catalogueApp(app)
	if !ok {
		return Job{}, errApp
	}
	if !ops.ValidPoint(point) {
		return Job{}, errPoint
	}
	// Both requests have the same two fields.
	raw, err := json.Marshal(ops.AppUndoRequest{App: app, Point: point})
	if err != nil {
		return Job{}, err
	}
	return s.start(ctx, id, user, action, known.Name, ops.Request{Op: op, Params: raw})
}

// AppProgress asks a server how far its change to an app has come.
func (s *Service) AppProgress(ctx context.Context, id int64) (ops.AppProgress, error) {
	var answer ops.AppProgress
	if err := s.askFor(ctx, id, ops.AppsProgress, nil, &answer); err != nil {
		return ops.AppProgress{}, err
	}
	out := ops.AppProgress{Running: answer.Running, StartedAt: answer.StartedAt, Steps: []ops.AppStep{}, Mode: clean(answer.Mode, 20)}
	if ops.ValidApp(answer.App) {
		out.App = answer.App
	}
	states := []string{ops.StepWaiting, ops.StepRunning, ops.StepOK, ops.StepFailed, ops.StepSkipped}
	for _, step := range answer.Steps {
		if len(out.Steps) == 20 {
			break
		}
		if !slices.Contains(states, step.State) {
			step.State = ops.StepWaiting
		}
		out.Steps = append(out.Steps, ops.AppStep{Name: clean(step.Name, 100), State: step.State, Output: cleanOutput(step.Output, 64<<10)})
	}
	return out, nil
}

// sealRequest encrypts a request that can hold a password someone typed.
func (s *Service) sealRequest(op string, raw []byte) string {
	if op != ops.AppsApply || s.box == nil {
		return string(raw)
	}
	return sealedPrefix + base64.StdEncoding.EncodeToString(s.box.Seal(string(raw), requestSecret))
}

// openRequest reads a saved request, encrypted or not.
func (s *Service) openRequest(saved string) (string, error) {
	text, sealed := strings.CutPrefix(saved, sealedPrefix)
	if !sealed {
		return saved, nil
	}
	if s.box == nil {
		return "", errors.New("no key")
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return "", err
	}
	return s.box.Open(raw, requestSecret)
}
