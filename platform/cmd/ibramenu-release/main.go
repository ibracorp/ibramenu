// Command ibramenu-release makes the project's release key, signs agent
// programs with it, and checks those signatures when a release is built. It
// is for whoever publishes IBRAMENU, and is not part of an installed
// IBRAMENU: the key must never be on an IBRAMENU server, and never on GitHub.
//
//	ibramenu-release keygen KEYFILE            makes a key, prints its public half
//	ibramenu-release keygen - PUBLICFILE       makes a key, writes its public half to PUBLICFILE
//	                                           and prints the private half, which it does not save
//	ibramenu-release spare PUBLICFILE          makes a second key, adds its public half to PUBLICFILE
//	                                           and prints the private half, which it does not save
//	ibramenu-release public KEYFILE            prints the public half again
//	ibramenu-release sign KEYFILE VERSION ARCH PROGRAM   writes PROGRAM.sig
//	ibramenu-release attach PUBLICFILE SIGDIR VERSION AGENTDIR
//
// Where a KEYFILE is "-", the private key is read from the environment
// variable IBRAMENU_RELEASE_KEY, so that it never has to be in a file.
//
// attach is the part that needs no private key. For each agent program in
// AGENTDIR it checks the signature in SIGDIR against the public keys in
// PUBLICFILE, and copies it beside the program. It fails when a signature is
// missing, was made with another key, or is for another program or version.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/ibracorp/ibramenu/platform/internal/agent/release"
)

const usage = `use: ibramenu-release keygen KEYFILE | keygen - PUBLICFILE | spare PUBLICFILE | public KEYFILE |
     sign KEYFILE VERSION ARCH PROGRAM | attach PUBLICFILE SIGDIR VERSION AGENTDIR`

// KeyVariable holds the private key when it is not read from a file.
const KeyVariable = "IBRAMENU_RELEASE_KEY"

// architectures are the kinds of processor that an agent is released for.
var architectures = []string{"amd64", "arm64"}

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	switch {
	case len(args) == 3 && args[0] == "keygen" && args[1] == "-":
		must(projectKey(args[2]))
	case len(args) == 2 && args[0] == "keygen" && args[1] != "-":
		private, public, err := release.NewKey()
		must(err)
		must(release.SaveKey(args[1], private))
		fmt.Println(public)
	case len(args) == 2 && args[0] == "spare":
		must(spareKey(args[1]))
	case len(args) == 2 && args[0] == "public":
		fmt.Println(release.Public(readKey(args[1])))
	case len(args) == 5 && args[0] == "sign":
		program, err := os.ReadFile(args[4])
		must(err)
		signature, err := release.Sign(readKey(args[1]), args[2], args[3], program)
		must(err)
		must(os.WriteFile(args[4]+".sig", signature, 0o644))
	case len(args) == 5 && args[0] == "attach":
		must(attach(args[1], args[2], args[3], args[4]))
	default:
		log.Fatal(usage)
	}
}

func readKey(path string) []byte {
	var text string
	if path == "-" {
		if text = os.Getenv(KeyVariable); text == "" {
			log.Fatalf("%s is empty", KeyVariable)
		}
	} else {
		raw, err := os.ReadFile(path)
		must(err)
		text = string(raw)
	}
	key, err := release.PrivateKey(text)
	must(err)
	return key
}

// projectKey makes the project's release key. The public half goes into a
// file, so that nobody has to copy it by hand and can pick the wrong line.
// The private half is only shown.
func projectKey(publicFile string) error {
	if _, err := os.Stat(publicFile); err == nil {
		return fmt.Errorf("%s exists already, so the project has a release key. Nothing was made. To replace a key, see \"When something goes wrong\" in release/README.md", publicFile)
	}
	private, public, err := release.NewKey()
	if err != nil {
		return err
	}
	file, err := os.OpenFile(publicFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(public + "\n"); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Printf(`The PRIVATE key is the one line below. Copy the whole line into your password
manager now. It is not saved anywhere, and it cannot be shown again.

%s

Never put that line in a file, on GitHub or in a chat.

The public half is saved in %s. That file is not a secret, and is
the only thing that goes to GitHub.
`, private, publicFile)
	return nil
}

// spareKey makes a second release key and adds its public half to the
// file, below the first. Agents that are built from then on accept a
// release signed with either key. So if the first key is ever lost or
// leaked, the next release is signed with the spare, and no server has to
// be visited. The private half is only shown.
func spareKey(publicFile string) error {
	raw, err := os.ReadFile(publicFile)
	if err != nil {
		return fmt.Errorf("the project has no release key yet, so there is nothing to keep a spare for: %w", err)
	}
	have, err := release.Trusted(publicKeys(string(raw)))
	if err != nil {
		return fmt.Errorf("%s: %w", publicFile, err)
	}
	if len(have) != 1 {
		return fmt.Errorf("%s holds %d keys, and a spare is added to exactly one. Nothing was made", publicFile, len(have))
	}
	private, public, err := release.NewKey()
	if err != nil {
		return err
	}
	text := string(raw)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += "# The spare key. Its private half is kept apart from the first key's.\n" + public + "\n"
	// Written beside the file and moved, so that the first key is never lost halfway.
	tmp := publicFile + ".new"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, publicFile); err != nil {
		os.Remove(tmp)
		return err
	}
	fmt.Printf(`The PRIVATE half of the spare key is the one line below. Copy the whole line
now. It is not saved anywhere, and it cannot be shown again.

%s

Keep it somewhere else than the first key: a spare that is lost or stolen
together with the first one is no spare. Never put that line in a file, on
GitHub or in a chat.

Its public half was added to %s, below the first. That file is
not a secret, and is the only thing that goes to GitHub.
`, private, publicFile)
	return nil
}

// attach checks the signature of every agent program of a release, and puts
// it beside the program.
func attach(publicFile, sigDir, version, agentDir string) error {
	raw, err := os.ReadFile(publicFile)
	if err != nil {
		return fmt.Errorf("the project has no release key yet: %w", err)
	}
	trusted, err := release.Trusted(publicKeys(string(raw)))
	if err != nil {
		return err
	}
	if len(trusted) == 0 {
		return fmt.Errorf("%s holds no release key", publicFile)
	}
	for _, arch := range architectures {
		name := "ibramenu-agent-linux-" + arch
		program, err := os.ReadFile(filepath.Join(agentDir, name))
		if err != nil {
			return err
		}
		signature, err := os.ReadFile(filepath.Join(sigDir, version, name+".sig"))
		if err != nil {
			return fmt.Errorf("version %s is not signed for %s: %w", version, arch, err)
		}
		// Every version is newer than 0.0.0, so only the key, the program
		// and the kind of processor are checked here.
		manifest, err := release.Verify(signature, program, trusted, "0.0.0", arch)
		if err != nil {
			return fmt.Errorf("%s: %w. The program that was built here must be exactly the one that was signed: the same code, version and release key", name, err)
		}
		if manifest.Version != version {
			return fmt.Errorf("%s: the signature is for version %s, not %s", name, manifest.Version, version)
		}
		if err := os.WriteFile(filepath.Join(agentDir, name+".sig"), signature, 0o644); err != nil {
			return err
		}
		fmt.Printf("%s %s  sha256 %s  signed\n", name, manifest.Version, manifest.SHA256)
	}
	return nil
}

// publicKeys turns the file with public keys, one on a line, into the list
// that is built into an agent. Lines that start with # are notes.
func publicKeys(file string) string {
	var keys []string
	for _, line := range strings.Split(file, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			keys = append(keys, line)
		}
	}
	return strings.Join(keys, ",")
}

func must(err error) {
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			log.Fatalf("%v. A key is never replaced: choose another file", err)
		}
		log.Fatal(err)
	}
}
