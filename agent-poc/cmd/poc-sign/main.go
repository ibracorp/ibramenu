// poc-sign plays the part of the project's release process in tests.
//
//	poc-sign keygen DIR                       writes release.key and release.pub
//	poc-sign sign KEYFILE BINARY VERSION DIR  writes DIR/VERSION/{binary,manifest.json,manifest.sig}
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/ibracorp/ibramenu/agent-poc/internal/trust"
	"github.com/ibracorp/ibramenu/agent-poc/internal/update"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "keygen" {
		key, err := trust.NewKey()
		check(err)
		check(trust.SaveKey(filepath.Join(os.Args[2], "release.key"), key))
		pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
		check(os.WriteFile(filepath.Join(os.Args[2], "release.pub"), []byte(pub), 0o644))
		return
	}
	if len(os.Args) == 6 && os.Args[1] == "sign" {
		key, err := trust.LoadKey(os.Args[2])
		check(err)
		file, err := os.ReadFile(os.Args[3])
		check(err)
		sum := sha256.Sum256(file)
		manifest, err := json.Marshal(update.Manifest{
			Version: os.Args[4], SHA256: hex.EncodeToString(sum[:]),
			OS: runtime.GOOS, Arch: runtime.GOARCH,
		})
		check(err)
		dir := filepath.Join(os.Args[5], os.Args[4])
		check(os.MkdirAll(dir, 0o755))
		check(os.WriteFile(filepath.Join(dir, "binary"), file, 0o644))
		check(os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o644))
		check(os.WriteFile(filepath.Join(dir, "manifest.sig"), ed25519.Sign(key, manifest), 0o644))
		return
	}
	log.Fatal("use: poc-sign keygen DIR | poc-sign sign KEYFILE BINARY VERSION DIR")
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
