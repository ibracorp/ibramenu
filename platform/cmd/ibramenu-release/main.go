// Command ibramenu-release makes the project's release key and signs agent
// programs with it. It is for whoever publishes IBRAMENU, and is not part of
// an installed IBRAMENU: the key must never be on an IBRAMENU server.
//
//	ibramenu-release keygen KEYFILE            makes a key, prints its public half
//	ibramenu-release public KEYFILE            prints the public half again
//	ibramenu-release sign KEYFILE VERSION ARCH PROGRAM   writes PROGRAM.sig
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

const usage = "use: ibramenu-release keygen KEYFILE | public KEYFILE | sign KEYFILE VERSION ARCH PROGRAM"

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	switch {
	case len(args) == 2 && args[0] == "keygen":
		private, public, err := release.NewKey()
		must(err)
		must(release.SaveKey(args[1], private))
		fmt.Println(public)
	case len(args) == 2 && args[0] == "public":
		fmt.Println(release.Public(readKey(args[1])))
	case len(args) == 5 && args[0] == "sign":
		program, err := os.ReadFile(args[4])
		must(err)
		signature, err := release.Sign(readKey(args[1]), args[2], args[3], program)
		must(err)
		must(os.WriteFile(args[4]+".sig", signature, 0o644))
	default:
		log.Fatal(usage)
	}
}

func readKey(path string) []byte {
	raw, err := os.ReadFile(path)
	must(err)
	key, err := release.PrivateKey(string(raw))
	must(err)
	return key
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
