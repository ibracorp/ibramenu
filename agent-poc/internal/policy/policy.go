// Package policy reads the file on a host that says how much IBRAMENU may do
// there. Only root on that host can change it. Nothing the server sends can.
package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/ibracorp/ibramenu/agent-poc/internal/ops"
)

// Policy is the content of the policy file.
type Policy struct {
	// Level is read-only, maintenance or full.
	Level string `json:"level"`
	// Services lists the systemd services that may be restarted.
	Services []string `json:"services"`
	// Docker switches Docker management on.
	Docker bool `json:"docker"`
	// SelfUpdate lets the agent install signed releases of itself.
	SelfUpdate bool `json:"self_update"`
}

// Default applies when there is no policy file: look, never touch.
var Default = Policy{Level: "read-only"}

// Load reads the policy. With strict set it refuses a file that someone
// other than root could have changed.
func Load(path string, strict bool) (Policy, ops.Level, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default, ops.ReadOnly, nil
	}
	if err != nil {
		return Policy{}, 0, err
	}
	if strict {
		info, err := os.Stat(path)
		if err != nil {
			return Policy{}, 0, err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return Policy{}, 0, fmt.Errorf("%s must belong to root and be writable only by root", path)
		}
	}
	var p Policy
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Policy{}, 0, fmt.Errorf("%s: %w", path, err)
	}
	level, err := ops.ParseLevel(p.Level)
	if err != nil {
		return Policy{}, 0, fmt.Errorf("%s: %w", path, err)
	}
	return p, level, nil
}

// Save writes a policy file.
func Save(path string, p Policy) error {
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}
