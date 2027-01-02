// Package policy reads the file on a host that says how much IBRAMENU may do
// there. Only root on that host can change it. Nothing the server sends can.
package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// Path is where the policy is kept on a host.
const Path = "/etc/ibramenu-agent/policy.json"

// Policy is the content of the policy file: one level for each area.
type Policy struct {
	System   string `json:"system"`
	Services string `json:"services"`
	Docker   string `json:"docker"`

	// AppAccess lists the special access that apps from the catalogue may
	// have on this host, by the names a recipe uses: "docker-socket",
	// "host-network", "privileged", "capability", "device" and "host-path",
	// or one of the last three with its value, such as "device:/dev/dri".
	// Left out, apps that need special access cannot be installed.
	AppAccess []string `json:"app_access,omitempty"`
	// AppFolders lists the folders that an app may be pointed at, such as a
	// media library. Left out, DefaultAppFolders applies.
	AppFolders []string `json:"app_folders,omitempty"`
}

// AccessTypes are the kinds of special access that a recipe can ask for.
var AccessTypes = []string{"docker-socket", "host-network", "privileged", "capability", "device", "host-path"}

// DefaultAppFolders are where an app may be pointed when the policy does not
// say: the usual places for data that is not part of the system.
var DefaultAppFolders = []string{"/mnt", "/media", "/srv"}

// Folders returns the folders that apps may be pointed at.
func (p Policy) Folders() []string {
	if p.AppFolders == nil {
		return DefaultAppFolders
	}
	return p.AppFolders
}

// AllowsAccess reports whether apps may have one kind of special access.
func (p Policy) AllowsAccess(kind, value string) bool {
	for _, allowed := range p.AppAccess {
		if allowed == kind || value != "" && allowed == kind+":"+value {
			return true
		}
	}
	return false
}

// checkApps checks the two lists about apps.
func (p Policy) checkApps() error {
	for _, access := range p.AppAccess {
		kind, _, _ := strings.Cut(access, ":")
		if !slices.Contains(AccessTypes, kind) {
			return fmt.Errorf("app_access: %q is not a kind of access. Use %s", access, strings.Join(AccessTypes, ", "))
		}
	}
	for _, folder := range p.AppFolders {
		if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || folder == "/" {
			return fmt.Errorf("app_folders: %q must be a full path without \"..\" or a slash at its end, and not /", folder)
		}
	}
	return nil
}

// Default applies when there is no policy file: look, never touch.
var Default = Policy{System: "read-only", Services: "read-only", Docker: "read-only"}

// Check reports whether every level in the policy has a known name.
func (p Policy) Check() error {
	for _, area := range ops.Areas {
		if _, err := ops.ParseLevel(p.name(area)); err != nil {
			return fmt.Errorf("%s: %w", area, err)
		}
	}
	return p.checkApps()
}

func (p Policy) name(area ops.Area) string {
	switch area {
	case ops.System:
		return p.System
	case ops.Services:
		return p.Services
	case ops.Docker:
		return p.Docker
	}
	return ""
}

// Level returns what the policy allows in an area. An area that the policy
// does not name is off.
func (p Policy) Level(area ops.Area) ops.Level {
	level, err := ops.ParseLevel(p.name(area))
	if err != nil {
		return ops.Off
	}
	return level
}

// Limits returns the policy in the form that is sent to the server.
func (p Policy) Limits() ops.Limits {
	return ops.Limits{
		System:   p.Level(ops.System).String(),
		Services: p.Level(ops.Services).String(),
		Docker:   p.Level(ops.Docker).String(),
	}
}

// Load reads the policy. With strict set it refuses a file that someone
// other than root could have changed.
func Load(path string, strict bool) (Policy, error) {
	// Opened once, so that the file that is checked is the file that is read.
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default, nil
	}
	if err != nil {
		return Policy{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Policy{}, err
	}
	if strict {
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || info.Mode().Perm()&0o022 != 0 || !info.Mode().IsRegular() {
			return Policy{}, fmt.Errorf("%s must belong to root and be writable only by root", path)
		}
	}
	if info.Size() > 64<<10 {
		return Policy{}, fmt.Errorf("%s is too large to be a policy", path)
	}
	raw, err := io.ReadAll(io.LimitReader(file, 64<<10))
	if err != nil {
		return Policy{}, err
	}
	// A level that is left out is off, not the default.
	var p Policy
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Policy{}, fmt.Errorf("%s: %w", path, err)
	}
	for _, area := range ops.Areas {
		if p.name(area) == "" {
			continue
		}
		if _, err := ops.ParseLevel(p.name(area)); err != nil {
			return Policy{}, fmt.Errorf("%s: %s: %w", path, area, err)
		}
	}
	if err := p.checkApps(); err != nil {
		return Policy{}, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}

// Save writes a policy file that everyone on the host may read and only its
// owner may change.
func Save(path string, p Policy) error {
	if err := p.Check(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

// Change returns the policy with the changes that a person typed, such as
// "docker=manage" or "app-access=docker-socket,host-network". An empty
// value for one of the two lists about apps takes the list out, and "+="
// adds to a list instead of replacing it. The result has been checked.
func Change(p Policy, changes []string) (Policy, error) {
	if len(changes) == 0 {
		return Policy{}, errors.New("say what to change, such as docker=manage")
	}
	list := func(value string) []string {
		if value == "" {
			return nil
		}
		return strings.Split(value, ",")
	}
	for _, change := range changes {
		name, value, ok := strings.Cut(change, "=")
		if !ok {
			return Policy{}, fmt.Errorf("%q must look like docker=manage", change)
		}
		switch name {
		case "system":
			p.System = value
		case "services":
			p.Services = value
		case "docker":
			p.Docker = value
		case "app-access":
			p.AppAccess = list(value)
		case "app-folders":
			p.AppFolders = list(value)
		case "app-access+", "app-folders+":
			// "app-access+=docker-socket" adds to the list that is there.
			have := &p.AppAccess
			if name == "app-folders+" {
				have = &p.AppFolders
				if *have == nil {
					*have = slices.Clone(DefaultAppFolders)
				}
			}
			for _, one := range list(value) {
				if !slices.Contains(*have, one) {
					*have = append(*have, one)
				}
			}
		default:
			return Policy{}, fmt.Errorf("%q is not something a policy has. Use system, services, docker, app-access or app-folders", name)
		}
	}
	if err := p.Check(); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// Replace writes a policy in place of the one at path, in one step, so
// that the agent never reads half a file.
func Replace(path string, p Policy) error {
	tmp := path + ".new"
	os.Remove(tmp)
	if err := Save(tmp, p); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
