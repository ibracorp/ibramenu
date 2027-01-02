package ops

import (
	"fmt"
	"regexp"
	"strings"
)

// Names of the operations on apps from the catalogue.
//
// The catalogue is built into the agent. A request names an app and gives
// the values a person chose, and nothing else: no Compose file, no image
// and no command ever comes from IBRAMENU. The agent writes the Compose file
// from its own copy of the recipe, so the most that IBRAMENU can ask for is
// an app that the project published, with the access its recipe declares.
const (
	// AppsList says which apps from the catalogue are on this host, and
	// which apps IBRAMENU 2 installed there.
	AppsList = "apps.list"
	// AppsLook says whether each installed app works right now: whether
	// its containers run, and whether it answers where its recipe says.
	// Nothing leaves the host and nothing is changed.
	AppsLook = "apps.look"
	// AppsPlan checks a change and says what it would do. Nothing changes.
	AppsPlan = "apps.plan"
	// AppsProgress says how far the change that is under way has come.
	AppsProgress = "apps.progress"

	// AppsApply installs an app, updates it, or takes over an install of
	// IBRAMENU 2.
	AppsApply = "apps.apply"
	// AppsRemove removes an app's containers, and its data only if asked.
	AppsRemove = "apps.remove"
	// AppsUndo puts an app back to a restore point: the version, the
	// settings and the data it had before an update.
	AppsUndo = "apps.undo"
	// AppsPointRemove deletes one restore point of an app.
	AppsPointRemove = "apps.point.remove"
)

func init() {
	for _, op := range []string{AppsList, AppsLook, AppsPlan, AppsProgress} {
		Catalogue[op] = Spec{Area: Docker, Min: ReadOnly}
	}
	for _, op := range []string{AppsApply, AppsRemove, AppsUndo, AppsPointRemove} {
		Catalogue[op] = Spec{Area: Docker, Min: Manage}
	}
}

// What a change to an app does.
const (
	AppInstall = "install" // a new install, or again after a failed or removed one
	AppUpdate  = "update"  // move to the agent's recipe, or change settings
	AppAdopt   = "adopt"   // take over an install of IBRAMENU 2, data left in place
)

// States of an app on a host.
const (
	AppInstalled = "installed"
	AppFailed    = "failed"    // the last install did not finish. Nothing was removed.
	AppRemoved   = "removed"   // containers removed, data and passwords kept
	AppVersion2  = "version-2" // installed by IBRAMENU 2 and not taken over
)

var (
	appIDRE       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,60}$`)
	pointIDRE     = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}(-[0-9]{1,3})?$`)
	fingerprintRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
	valueNameRE   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,60}$`)
)

// ValidApp reports whether text is the ID of a recipe.
func ValidApp(text string) bool { return appIDRE.MatchString(text) }

// ValidFingerprint reports whether text names the content of a recipe.
func ValidFingerprint(text string) bool { return fingerprintRE.MatchString(text) }

// ValidPoint reports whether text is the ID of a restore point.
func ValidPoint(text string) bool { return pointIDRE.MatchString(text) }

// Limits on the values of one request.
const (
	MaxValues      = 100
	MaxValueLength = 2000
)

// AppRequest asks for a change to one app, or for the plan of one.
type AppRequest struct {
	App string `json:"app"`
	// Recipe names the exact content of the recipe that the person saw,
	// with the access it asks for. The agent refuses if its own copy is not
	// the same, so nobody agrees to one thing and gets another.
	Recipe string `json:"recipe"`
	Mode   string `json:"mode"`
	// Values are the settings the person chose, by the names of the
	// recipe's inputs. Passwords that IBRAMENU creates are not among them:
	// the agent makes those on the host and they never leave it.
	Values map[string]string `json:"values,omitempty"`
	// SkipData updates to a newer version without copying the app's data
	// first. The update is quicker and needs no free space, but it can only
	// be undone if the newer version left the data as it was.
	SkipData bool `json:"skipData,omitempty"`
}

func (p AppRequest) Validate() error {
	if !ValidApp(p.App) {
		return fmt.Errorf("%q is not the ID of an app", p.App)
	}
	if !ValidFingerprint(p.Recipe) {
		return fmt.Errorf("the request does not say which recipe was agreed to")
	}
	if p.Mode != AppInstall && p.Mode != AppUpdate && p.Mode != AppAdopt {
		return fmt.Errorf("%q is not install, update or adopt", p.Mode)
	}
	if len(p.Values) > MaxValues {
		return fmt.Errorf("at most %d values can be set", MaxValues)
	}
	for name, value := range p.Values {
		if !valueNameRE.MatchString(name) {
			return fmt.Errorf("%q is not the name of a setting", name)
		}
		if len(value) > MaxValueLength || strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			return fmt.Errorf("the value of %s is too long or has characters that cannot be typed", name)
		}
	}
	return nil
}

// AppRemoveRequest removes one app from a host.
type AppRemoveRequest struct {
	App string `json:"app"`
	// DeleteData also deletes the app's own folder and volumes. Without
	// it they stay, with the app's passwords, so that it can be installed
	// again as it was. Folders that the person pointed the app at, such as
	// a media library, are never deleted.
	DeleteData bool `json:"deleteData"`
}

func (p AppRemoveRequest) Validate() error {
	if !ValidApp(p.App) {
		return fmt.Errorf("%q is not the ID of an app", p.App)
	}
	return nil
}

// AppUndoRequest puts an app back to one of its restore points.
type AppUndoRequest struct {
	App   string `json:"app"`
	Point string `json:"point"`
}

func (p AppUndoRequest) Validate() error {
	if !ValidApp(p.App) {
		return fmt.Errorf("%q is not the ID of an app", p.App)
	}
	if !ValidPoint(p.Point) {
		return fmt.Errorf("%q is not the ID of a restore point", p.Point)
	}
	return nil
}

// AppPointRemoveRequest deletes one restore point of an app.
type AppPointRemoveRequest struct {
	App   string `json:"app"`
	Point string `json:"point"`
}

func (p AppPointRemoveRequest) Validate() error { return AppUndoRequest(p).Validate() }

// Why a restore point was saved.
const (
	PointUpdate = "update" // before an update to a newer version
	PointUndo   = "undo"   // before an undo, so that the undo can be undone
)

// AppPoint is one restore point of an app: its Compose file, its settings
// and a copy of its data, as they were at one moment. The agent keeps them
// where only root can reach them.
type AppPoint struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	Reason    string `json:"reason"`
	// Images are the images the app ran from at that moment.
	Images []string `json:"images,omitempty"`
	// Data is true if the app's data was copied. Without it, only the
	// version and the settings can be put back.
	Data bool `json:"data"`
	// Bytes is the space the restore point takes on the host.
	Bytes int64 `json:"bytes"`
}

// Results of one check of a plan.
const (
	CheckOK   = "ok"
	CheckWarn = "warning" // the person should know, and may go on
	CheckStop = "stop"    // the change will not be made
)

// AppCheck is one thing a plan looked at.
type AppCheck struct {
	State string `json:"state"`
	Text  string `json:"text"`
}

// AppValue is one setting as a plan would write it. Passwords are named and
// never shown.
type AppValue struct {
	Name   string `json:"name"`
	Value  string `json:"value,omitempty"`
	Secret bool   `json:"secret,omitempty"`
	// From says where the value comes from: "chosen", "default", "kept"
	// (from the app as it is now), "version-2" or "new" (a password that
	// will be created).
	From string `json:"from"`
}

// AppPlan is the answer to apps.plan.
type AppPlan struct {
	App  string `json:"app"`
	Mode string `json:"mode"`
	// OK is false if a check says stop.
	OK     bool       `json:"ok"`
	Checks []AppCheck `json:"checks"`
	// Folder is where the app's files are or will be.
	Folder string     `json:"folder"`
	Values []AppValue `json:"values"`
	// Steps says in words what the change will do, in order.
	Steps []string `json:"steps"`
	// Images lists the images now and after, for an update or a take-over,
	// such as "postgres:15 -> postgres:16".
	Images []string `json:"images,omitempty"`
	// Mounts lists the folders that the app of IBRAMENU 2 uses now, so the
	// person can compare them with the settings above.
	Mounts []string `json:"mounts,omitempty"`
	// Addresses lists the addresses this host has, for the choice of which
	// one the app's ports listen on (the value BIND_ADDRESS).
	Addresses []string `json:"addresses,omitempty"`
}

// App is one app on a host.
type App struct {
	ID string `json:"id"`
	// State is one of the App… states above.
	State  string `json:"state"`
	Folder string `json:"folder"`
	// Recipe names the recipe it was installed from. Empty for version 2.
	Recipe string `json:"recipe,omitempty"`
	// Runs names what that recipe runs, its words left out. The app has an
	// update when the recipe of today runs something else. Empty for an app
	// that an older agent installed from a recipe this agent no longer has.
	Runs string `json:"runs,omitempty"`
	// Detail says what went wrong, for a failed install.
	Detail string `json:"detail,omitempty"`
	// ChangedAt is when it was last installed or changed, as Unix time.
	ChangedAt int64 `json:"changedAt,omitempty"`
	// Containers and Running count its containers.
	Containers int `json:"containers"`
	Running    int `json:"running"`
	// WebPort is where its web interface listens, if it has one.
	WebPort int `json:"webPort,omitempty"`
	// Values are the settings it runs with. Passwords are left out.
	Values map[string]string `json:"values,omitempty"`
	// Points are its restore points, newest first.
	Points []AppPoint `json:"points,omitempty"`
}

// AppHealth is how one installed app is doing right now.
type AppHealth struct {
	ID string `json:"id"`
	// Containers and Running count its containers.
	Containers int `json:"containers"`
	Running    int `json:"running"`
	// Address is where its recipe says it answers, on the host itself, and
	// Code what it answered there: 0 for no answer. Both are empty for an
	// app whose recipe only asks for running containers, and for one whose
	// containers don't all run.
	Address string `json:"address,omitempty"`
	Code    int    `json:"code,omitempty"`
}

// Well reports whether the app works as far as the host can tell.
func (h AppHealth) Well() bool {
	return h.Containers > 0 && h.Running == h.Containers && (h.Address == "" || h.Code >= 200 && h.Code < 400)
}

// AppLook is the answer to apps.look: the apps that are installed.
type AppLook struct {
	Apps []AppHealth `json:"apps"`
}

// AppList is the answer to apps.list.
type AppList struct {
	Apps []App `json:"apps"`
	// Catalogue names the content of every recipe that is built into this
	// agent, by app ID.
	Catalogue map[string]string `json:"catalogue"`
	// Access and Folders say what this host's policy allows apps.
	Access  []string `json:"access"`
	Folders []string `json:"folders"`
}

// States of one step of a change.
const (
	StepWaiting = "waiting"
	StepRunning = "running"
	StepOK      = "ok"
	StepFailed  = "failed"
	StepSkipped = "skipped"
)

// AppStep is one step of a change to an app.
type AppStep struct {
	Name  string `json:"name"`
	State string `json:"state"`
	// Output is what the step said or what the programs printed.
	Output string `json:"output,omitempty"`
}

// AppProgress is the answer to apps.progress: the change that is under way
// on this host, or the last one that ended.
type AppProgress struct {
	App  string `json:"app,omitempty"`
	Mode string `json:"mode,omitempty"` // install, update, adopt, remove, undo or point-remove
	// Running is true until the change has ended.
	Running   bool      `json:"running"`
	Steps     []AppStep `json:"steps"`
	StartedAt int64     `json:"startedAt,omitempty"`
}
