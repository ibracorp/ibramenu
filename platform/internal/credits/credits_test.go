// Package credits keeps the licences of what IBRAMENU is built with beside
// the programs. Most of those parts ask that their licence goes wherever a
// copy of them goes, so the texts are inside the server (it serves them at
// /third-party-licenses.txt) and inside the agent.
//
// The files are checked in, and this test builds them again from the parts
// that are really in each program and compares. After adding, removing or
// updating a part, write them again with:
//
//	go test ./internal/credits -update
package credits

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the licence files again")

// platform is the folder of the Go module, seen from this folder.
const platform = "../.."

const (
	serverFile = platform + "/web/public/third-party-licenses.txt"
	agentFile  = platform + "/cmd/ibramenu-agent/third-party-licenses.txt"
	// The project's own licence, so that every copy of the server has it.
	ownLicence     = platform + "/../LICENSE"
	ownLicenceCopy = platform + "/web/public/license.txt"
)

// licenceFile matches the files in which a part states its terms and names its authors.
var licenceFile = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice|patents|authors)([-._].*)?$`)

// part is one thing that is built into a program.
type part struct {
	name string
	dir  string
}

func TestTheLicenceFilesFitWhatIsBuiltIn(t *testing.T) {
	goParts := func(command string) []part {
		parts := []part{{"Go, its standard library and runtime (go.dev)", goEnv(t, "GOROOT")}}
		return append(parts, modules(t, command)...)
	}

	agent := document(t,
		"The licences of what the IBRAMENU agent is built with",
		"The agent itself is free software under the GNU General Public License, version 3 or\n"+
			"(at your option) any later version: https://www.gnu.org/licenses/gpl-3.0.txt",
		goParts("./cmd/ibramenu-agent"), "")
	compare(t, agentFile, agent)

	if _, err := os.Stat(platform + "/web/node_modules"); err != nil {
		if *update {
			t.Fatal("the packages of the web interface are missing: run `make web/node_modules` first")
		}
		t.Skip("the packages of the web interface are not installed, so only the agent's file was checked: run `make web/node_modules`")
	}
	parts := append(goParts("./cmd/ibramenu"), webParts(t)...)
	server := document(t,
		"The licences of what IBRAMENU is built with",
		"IBRAMENU itself is free software under the GNU General Public License, version 3 or\n"+
			"(at your option) any later version. Its text is beside this file, in license.txt.\n"+
			"The names and logos of IBRAMENU and IBRACORP are not part of that licence:\n"+
			"https://github.com/ibracorp/ibramenu/blob/main/TRADEMARKS.md",
		parts,
		"The container image also holds the list of certificate authorities that Mozilla\n"+
			"publishes, as packaged by Alpine Linux (ca-certificates). It is under the Mozilla\n"+
			"Public License 2.0: https://www.mozilla.org/MPL/2.0/\n"+
			"Its source: https://gitlab.alpinelinux.org/alpine/ca-certificates\n")
	compare(t, serverFile, server)

	own, err := os.ReadFile(ownLicence)
	if err != nil {
		t.Fatal(err)
	}
	compare(t, ownLicenceCopy, own)
}

// compare checks a file that is checked in, or writes it with -update.
func compare(t *testing.T, path string, want []byte) {
	t.Helper()
	if *update {
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	have, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v\nWrite it with: go test ./internal/credits -update", err)
	}
	if !bytes.Equal(have, want) {
		t.Errorf("%s no longer fits the parts that are built in.\nWrite it again with: go test ./internal/credits -update", filepath.Base(path))
	}
}

func goEnv(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("go", "env", name).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// modules returns the Go modules that end up in a program built for Linux,
// which is not always what go.mod lists.
func modules(t *testing.T, command string) []part {
	t.Helper()
	seen := map[string]string{}
	for _, arch := range []string{"amd64", "arm64"} {
		list := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Dir}}{{end}}{{end}}", command)
		list.Dir = platform
		list.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
		out, err := list.Output()
		if err != nil {
			t.Fatalf("go list %s: %v", command, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if name, dir, ok := strings.Cut(line, "\t"); ok {
				seen[name] = dir
			}
		}
	}
	var parts []part
	for name, dir := range seen {
		parts = append(parts, part{name, dir})
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].name < parts[j].name })
	return parts
}

// webParts returns the packages that are inside the built web interface:
// everything the lock file does not mark as a tool for building or testing.
func webParts(t *testing.T) []part {
	t.Helper()
	text, err := os.ReadFile(platform + "/web/package-lock.json")
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Packages map[string]struct {
			Dev bool `json:"dev"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(text, &lock); err != nil {
		t.Fatal(err)
	}
	var parts []part
	for path, pkg := range lock.Packages {
		if path == "" || pkg.Dev {
			continue
		}
		name := path[strings.LastIndex(path, "node_modules/")+len("node_modules/"):]
		parts = append(parts, part{name + " (npm)", platform + "/web/" + path})
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].name < parts[j].name })
	return parts
}

// viteOwnLicence is the start of Vite's licence file. Vite builds the web
// interface and leaves a few lines of its own in it. The rest of that file
// is about parts of Vite that stay on the computer that builds.
func viteOwnLicence(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile(platform + "/web/node_modules/vite/LICENSE.md")
	if err != nil {
		t.Fatal(err)
	}
	own, _, found := strings.Cut(string(text), "# Licenses of bundled dependencies")
	if !found {
		t.Fatal("Vite's licence file has a new layout: look at what part of it is Vite's own")
	}
	return own
}

func document(t *testing.T, title, own string, parts []part, after string) []byte {
	t.Helper()
	var b strings.Builder
	b.WriteString(title + "\n" + strings.Repeat("=", len(title)) + "\n\n" + own + "\n\n")
	b.WriteString("It is built with the parts below. Each one is followed by the licence and the\nnotices that its authors ask to be passed on with it.\n\n")
	texts := make([]string, len(parts))
	for i, p := range parts {
		b.WriteString("  - " + p.name + "\n")
		texts[i] = licences(t, p)
	}
	web := len(parts) > 0 && strings.HasSuffix(parts[len(parts)-1].name, "(npm)")
	if web {
		b.WriteString("  - vite (npm), which builds the web interface and leaves a few lines of its own in it\n")
	}
	for i, p := range parts {
		section(&b, p.name, texts[i])
	}
	if web {
		section(&b, "vite (npm)", clean(viteOwnLicence(t)))
	}
	if after != "" {
		b.WriteString("\n" + strings.Repeat("-", 78) + "\n\n" + after)
	}
	return []byte(b.String())
}

func section(b *strings.Builder, name, text string) {
	b.WriteString("\n" + strings.Repeat("-", 78) + "\n" + name + "\n" + strings.Repeat("-", 78) + "\n\n" + text)
}

// licences returns every licence file at the top of a part's folder.
func licences(t *testing.T, p part) string {
	t.Helper()
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		t.Fatalf("%s: %v", p.name, err)
	}
	var names []string
	hasLicence := false
	for _, entry := range entries {
		if entry.IsDir() || !licenceFile.MatchString(entry.Name()) {
			continue
		}
		names = append(names, entry.Name())
		upper := strings.ToUpper(entry.Name())
		hasLicence = hasLicence || strings.HasPrefix(upper, "LICEN") || strings.HasPrefix(upper, "COPYING")
	}
	if !hasLicence {
		t.Fatalf("%s has no licence file in %s: find out its licence before it goes into IBRAMENU", p.name, p.dir)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		text, err := os.ReadFile(filepath.Join(p.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if len(names) > 1 {
			b.WriteString("[" + name + "]\n\n")
		}
		b.WriteString(clean(string(text)) + "\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// clean makes a text the same on every computer: Unix line ends, and no
// spaces at the end of a line or empty lines around it.
func clean(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n") + "\n"
}
