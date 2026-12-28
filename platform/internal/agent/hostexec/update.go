package hostexec

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

// Names of the two files that the network half leaves for an update.
const (
	IncomingProgram   = "agent"
	IncomingSignature = "agent.sig"
)

// Updater is what the root half needs to replace the agent with a newer
// release. The root half never fetches anything itself: the network half
// leaves the program and its signature in Incoming, and nothing in there is
// trusted until the signature has been checked.
type Updater struct {
	// Incoming is the folder of the network half.
	Incoming string
	// Staged is where a checked program is put, in a folder of root.
	Staged string
	// Trusted are the project's release keys that were built in.
	Trusted []ed25519.PublicKey
	// Arch is this host's kind of processor, such as "amd64".
	Arch string
	// Try is called a moment after the answer was given. It tries the
	// staged program and goes back to the running one if that fails.
	Try func(release.Manifest)
	// Delay is how long the answer gets to reach the server before Try.
	Delay time.Duration
}

// readIncoming reads a file that an unprivileged user wrote. It follows no
// link, takes only an ordinary file, and reads no more than max bytes.
func readIncoming(path string, max int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > max {
		return nil, errors.New("it is not an ordinary file of a sensible size")
	}
	raw, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, errors.New("it is too large")
	}
	return raw, nil
}

func (e *Executor) agentUpdate() ops.Result {
	u := e.Update
	if u == nil {
		return refused("this agent can't update itself the way it's currently running")
	}
	program, err := readIncoming(filepath.Join(u.Incoming, IncomingProgram), release.MaxProgram)
	if err != nil {
		return failed(fmt.Errorf("the new program could not be read: %w", err))
	}
	signature, err := readIncoming(filepath.Join(u.Incoming, IncomingSignature), 64<<10)
	if err != nil {
		return failed(fmt.Errorf("the signature of the new program could not be read: %w", err))
	}
	// From here on only the bytes in memory count, not the files.
	manifest, err := release.Verify(signature, program, u.Trusted, e.Version, u.Arch)
	if err != nil {
		return refused("%v", err)
	}
	// Written under a new name in root's folder and then moved, so that a
	// half-written program is never tried.
	tmp := u.Staged + ".tmp"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, program, 0o755); err != nil {
		return failed(fmt.Errorf("the new program could not be saved: %w", err))
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		os.Remove(tmp)
		return failed(err)
	}
	if err := os.Rename(tmp, u.Staged); err != nil {
		os.Remove(tmp)
		return failed(err)
	}
	if u.Try != nil {
		time.AfterFunc(u.Delay, func() { u.Try(manifest) })
	}
	return done(ops.Outcome{Output: fmt.Sprintf(
		"Version %s is signed by the project's release key and is newer than %s.\nThe agent is trying it now, and will roll back to %s if the new version can't reach IBRAMENU.\n",
		manifest.Version, e.Version, e.Version)})
}
