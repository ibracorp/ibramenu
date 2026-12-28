// Package update checks a new agent release before it may replace the
// running one.
//
// The check uses the project's release key, which is built into the agent.
// The IBRAMENU server only passes the files along, so a server that has been
// taken over cannot hand out its own program.
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Manifest describes one release file. The release key signs these bytes.
type Manifest struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// Verify accepts a release only if the manifest is signed by the release
// key, the file matches it, it is built for this machine, and it is newer
// than the running version.
func Verify(releaseKey ed25519.PublicKey, manifest, signature, file []byte, current, goos, goarch string) (Manifest, error) {
	var m Manifest
	if len(releaseKey) != ed25519.PublicKeySize {
		return m, fmt.Errorf("this agent has no release key, so it cannot update itself")
	}
	if !ed25519.Verify(releaseKey, manifest, signature) {
		return m, fmt.Errorf("the release is not signed by the project's release key")
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return m, fmt.Errorf("release manifest: %w", err)
	}
	sum := sha256.Sum256(file)
	if hex.EncodeToString(sum[:]) != m.SHA256 {
		return m, fmt.Errorf("the downloaded file does not match the signed release")
	}
	if m.OS != goos || m.Arch != goarch {
		return m, fmt.Errorf("the release is for %s/%s, not for this machine", m.OS, m.Arch)
	}
	newer, err := Newer(m.Version, current)
	if err != nil {
		return m, err
	}
	if !newer {
		return m, fmt.Errorf("version %s is not newer than the running %s", m.Version, current)
	}
	return m, nil
}

// Newer reports whether version a is higher than b. Both look like 1.2.3.
func Newer(a, b string) (bool, error) {
	pa, err := parse(a)
	if err != nil {
		return false, err
	}
	pb, err := parse(b)
	if err != nil {
		return false, err
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i], nil
		}
	}
	return false, nil
}

func parse(v string) ([3]int, error) {
	var out [3]int
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("version %q does not look like 1.2.3", v)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, fmt.Errorf("version %q does not look like 1.2.3", v)
		}
		out[i] = n
	}
	return out, nil
}
