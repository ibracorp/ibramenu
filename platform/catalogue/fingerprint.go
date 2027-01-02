package catalogue

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"path"

	"go.yaml.in/yaml/v3"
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

// RunFingerprint names what one recipe runs: its Compose file and the parts
// of app.yaml that decide what is written to the server. Words for people
// (names, labels, help, reasons, notes, credits), comments and the layout of
// the two files are left out, and so is what only matters before an install
// (architectures, memory, apps it needs or cannot be beside, and how
// IBRAMENU 2 installed it).
//
// An installed app has an update when this differs from the one it was
// installed from. So a recipe that is only reworded offers no update, and
// nobody's app is stopped for a corrected typo.
func RunFingerprint(apps fs.FS, id string) (string, error) {
	data, err := fs.ReadFile(apps, path.Join(id, "app.yaml"))
	if err != nil {
		return "", err
	}
	var r Recipe
	if err := yaml.Unmarshal(data, &r); err != nil {
		return "", err
	}
	raw, err := fs.ReadFile(apps, path.Join(id, "compose.yaml"))
	if err != nil {
		return "", err
	}
	var compose any
	if err := yaml.Unmarshal(raw, &compose); err != nil {
		return "", err
	}

	type input struct {
		Name, Type string
		Default    *string
		Choices    []string
	}
	type secret struct {
		Name, Characters string
		Length           int
	}
	type storage struct {
		Name, Folder, Volume string
		Backup               bool
	}
	type access struct{ Type, Value string }
	runs := struct {
		Format  int
		ID      string
		Inputs  []input
		Secrets []secret
		Storage []storage
		Files   []File
		Web     *Web
		Health  *Health
		Access  []access
		Compose any
	}{Format: r.Format, ID: r.ID, Files: r.Files, Web: r.Web, Health: r.Health, Compose: compose}
	for _, in := range r.Inputs {
		runs.Inputs = append(runs.Inputs, input{in.Name, in.Type, in.Default, in.Choices})
	}
	for _, s := range r.Secrets {
		runs.Secrets = append(runs.Secrets, secret{s.Name, s.Characters, s.Length})
	}
	for _, s := range r.Storage {
		runs.Storage = append(runs.Storage, storage{s.Name, s.Folder, s.Volume, s.Backup != nil && *s.Backup})
	}
	for _, a := range r.Access {
		runs.Access = append(runs.Access, access{a.Type, a.Value})
	}
	// encoding/json writes the names of a map in order, so the same
	// content always gives the same bytes.
	plain, err := json.Marshal(runs)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(plain)
	return hex.EncodeToString(sum[:]), nil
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
