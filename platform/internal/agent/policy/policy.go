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
	return nil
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
