package catalogue

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io/fs"
	"path"
)

// Fingerprint names the exact content of one recipe: its app.yaml and its
// compose.yaml. IBRAMENU shows a person a recipe and sends the fingerprint
// with their choice. The agent installs only if its own copy has the same
// one, so what is installed is what was agreed to.
func Fingerprint(apps fs.FS, id string) (string, error) {
	hash := sha256.New()
	for _, name := range []string{"app.yaml", "compose.yaml"} {
		data, err := fs.ReadFile(apps, path.Join(id, name))
		if err != nil {
			return "", err
		}
		// The length goes first, so that moving text from one file to the
		// other gives another fingerprint.
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(data)))
		hash.Write(length[:])
		hash.Write(data)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Compose returns the compose.yaml of one recipe.
func Compose(apps fs.FS, id string) ([]byte, error) {
	return fs.ReadFile(apps, path.Join(id, "compose.yaml"))
}

// IDs lists the recipes in apps.
func IDs(apps fs.FS) []string {
	entries, err := fs.ReadDir(apps, ".")
	if err != nil {
		return nil
	}
	var ids []string
	for _, entry := range entries {
		if entry.IsDir() {
			ids = append(ids, entry.Name())
		}
	}
	return ids
}
