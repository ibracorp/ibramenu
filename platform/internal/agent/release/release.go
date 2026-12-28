// Package release signs agent programs and checks the signature before an
// agent replaces itself.
//
// The key that signs releases belongs to the project and is kept away from
// every IBRAMENU server. Its public half is built into the agent. So an
// IBRAMENU server, even one that an attacker controls, can only hand an
// agent a program that the project released, and never an older one.
package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// PublicKeys is the list of keys whose releases this program accepts:
// base64, separated by commas. It is set when the program is built. A
// program that was built without one never updates itself.
var PublicKeys = ""

// MaxProgram is the largest agent program that is accepted, in bytes.
const MaxProgram = 64 << 20

// Manifest says which program a signature is for.
type Manifest struct {
	Version string `json:"version"`
	Arch    string `json:"arch"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// signed is the file that goes with a released program.
type signed struct {
	// Manifest is the exact text that was signed.
	Manifest  string `json:"manifest"`
	Signature string `json:"signature"`
}

// prefix keeps a signature from being taken for one over anything else.
const prefix = "ibramenu-agent release v1\n"

// PrivatePrefix starts a private key in its written form. The two halves of
// a key are both 32 bytes, so without it nothing tells them apart, and the
// private half could be put where the public half belongs without anyone
// noticing.
const PrivatePrefix = "PRIVATE-ibramenu-release-key:"

// NewKey makes a signing key. It returns the private key, which starts with
// PrivatePrefix, and the public key as base64.
func NewKey() (private, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return PrivatePrefix + base64.StdEncoding.EncodeToString(priv.Seed()), base64.StdEncoding.EncodeToString(pub), nil
}

// PrivateKey reads a private key as NewKey returns it. A key from before
// the prefix existed is read too.
func PrivateKey(text string) (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimSpace(text), PrivatePrefix))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("this is not a release key")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// Public returns the public half of a key, as base64.
func Public(key ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

// Trusted reads a list of public keys as PublicKeys holds it.
func Trusted(list string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	for _, text := range strings.Split(list, ",") {
		if text = strings.TrimSpace(text); text == "" {
			continue
		}
		if strings.HasPrefix(text, PrivatePrefix) {
			return nil, errors.New("this is a PRIVATE release key where a public one belongs. Take it out at once, and if it was ever pushed or sent anywhere, make a new key")
		}
		raw, err := base64.StdEncoding.DecodeString(text)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, errors.New("a release key that was built in cannot be read")
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	return keys, nil
}

// Sign returns the signature file for a program.
func Sign(key ed25519.PrivateKey, version, arch string, program []byte) ([]byte, error) {
	if _, err := parseVersion(version); err != nil {
		return nil, err
	}
	if arch == "" || len(program) == 0 || len(program) > MaxProgram {
		return nil, errors.New("a release needs a kind of processor and a program")
	}
	sum := sha256.Sum256(program)
	manifest, err := json.Marshal(Manifest{Version: version, Arch: arch, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(program))})
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(signed{
		Manifest:  string(manifest),
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(prefix+string(manifest)))),
	})
	return append(out, '\n'), err
}

// ReadManifest returns what a signature file says, without checking it.
// Use it only to show a version, never to decide.
func ReadManifest(signature []byte) (Manifest, error) {
	var file signed
	var manifest Manifest
	if err := json.Unmarshal(signature, &file); err != nil {
		return manifest, errors.New("the signature file cannot be read")
	}
	if err := json.Unmarshal([]byte(file.Manifest), &manifest); err != nil {
		return manifest, errors.New("the signature file cannot be read")
	}
	return manifest, nil
}

// Verify checks that program is a release for this kind of processor, signed
// by one of the trusted keys, and newer than the version that runs now.
func Verify(signature, program []byte, trusted []ed25519.PublicKey, current, arch string) (Manifest, error) {
	if len(trusted) == 0 {
		return Manifest{}, errors.New("this agent was built without a release key, so it does not update itself")
	}
	var file signed
	if err := json.Unmarshal(signature, &file); err != nil {
		return Manifest{}, errors.New("the signature file cannot be read")
	}
	sig, err := base64.StdEncoding.DecodeString(file.Signature)
	if err != nil {
		return Manifest{}, errors.New("the signature file cannot be read")
	}
	ok := false
	for _, key := range trusted {
		if ed25519.Verify(key, []byte(prefix+file.Manifest), sig) {
			ok = true
			break
		}
	}
	if !ok {
		return Manifest{}, errors.New("the program is not signed by the project's release key")
	}
	// Only now is the manifest worth reading.
	var manifest Manifest
	if err := json.Unmarshal([]byte(file.Manifest), &manifest); err != nil {
		return Manifest{}, errors.New("the signed manifest cannot be read")
	}
	sum := sha256.Sum256(program)
	if manifest.Size != int64(len(program)) || manifest.SHA256 != hex.EncodeToString(sum[:]) {
		return Manifest{}, errors.New("the program is not the one that was signed")
	}
	if manifest.Arch != arch {
		return Manifest{}, fmt.Errorf("the program is for %s, and this host is %s", manifest.Arch, arch)
	}
	newer, err := Newer(manifest.Version, current)
	if err != nil {
		return Manifest{}, err
	}
	if !newer {
		return Manifest{}, fmt.Errorf("version %s is not newer than %s, which runs now. The agent never goes back to an older version", manifest.Version, current)
	}
	return manifest, nil
}

// Newer reports whether version a is newer than version b.
//
// A preview such as "3.0.0-preview.2" comes before the version it is named
// after, and after the previews with a smaller number. Any other suffix,
// such as "-dev", does not count.
func Newer(a, b string) (bool, error) {
	x, err := parseVersion(a)
	if err != nil {
		return false, err
	}
	y, err := parseVersion(b)
	if err != nil {
		return false, err
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i], nil
		}
	}
	return false, nil
}

// notPreview is where a version that is not a preview stands among the
// previews of the same number: after all of them.
const notPreview = 1 << 30

// parseVersion returns the three numbers of a version, and then the number
// of the preview.
func parseVersion(text string) ([4]int, error) {
	out := [4]int{0, 0, 0, notPreview}
	bad := fmt.Errorf("%q is not a version such as 3.0.1 or 3.0.1-preview.2", text)
	core, suffix, _ := strings.Cut(text, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, bad
	}
	if number, preview := strings.CutPrefix(suffix, "preview."); preview {
		parts = append(parts, number)
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || len(part) > 6 || strconv.Itoa(n) != part || i == 3 && n == 0 {
			return out, bad
		}
		out[i] = n
	}
	return out, nil
}

// SaveKey writes a new private key to a file that only its owner can read.
// It never replaces a file.
func SaveKey(path, private string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(private + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
