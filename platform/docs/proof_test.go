package docs

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// What is proven is kept in proof.yaml, and the page proven.md is written
// from it:
//
//	go test ./docs -run Proven -update
var update = flag.Bool("update", false, "write docs/proven.md again from docs/proof.yaml")

type proof struct {
	Areas []struct {
		Name     string `yaml:"name"`
		Features []struct {
			Name   string   `yaml:"name"`
			Guide  string   `yaml:"guide"`
			Checks []string `yaml:"checks"`
			Real   struct {
				Result  string `yaml:"result"`
				Version string `yaml:"version"`
				Date    string `yaml:"date"`
				Note    string `yaml:"note"`
			} `yaml:"real"`
		} `yaml:"features"`
	} `yaml:"areas"`
}

// checkWords is what the page says for each kind of automatic check, in the
// order they are shown.
var checkWords = []struct{ key, words string }{
	{"proxmox", "A real Proxmox VE"},
	{"docker", "Real Docker"},
	{"systemd", "Real systemd"},
	{"browsers", "Real browser engines"},
	{"tests", "Tests with stand-ins"},
}

// newestRelease is the newest version with a heading in the changelog.
func newestRelease(t *testing.T) string {
	t.Helper()
	for _, line := range prose(t, "../CHANGELOG.md") {
		if m := regexp.MustCompile(`^## (3\.[0-9]+\.[0-9]+(?:-preview\.[1-9][0-9]*)?)\s*$`).FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	t.Fatal("CHANGELOG.md names no released version")
	return ""
}

// provenPage writes the page from the file.
func provenPage(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("proof.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file proof
	decoder := yaml.NewDecoder(strings.NewReader(string(raw)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		t.Fatalf("proof.yaml: %v", err)
	}
	newest := newestRelease(t)
	version := regexp.MustCompile(`^3\.[0-9]+\.[0-9]+(-preview\.[1-9][0-9]*)?$`)

	var tables strings.Builder
	total, proven, older := 0, 0, 0
	seen := map[string]bool{}
	for _, area := range file.Areas {
		if area.Name == "" || len(area.Features) == 0 {
			t.Fatalf("proof.yaml: an area needs a name and at least one feature")
		}
		fmt.Fprintf(&tables, "\n## %s\n\n| Feature | Checked with every change | On real machines | Proven |\n|---|---|---|---|\n", area.Name)
		for _, feature := range area.Features {
			where := "proof.yaml, \"" + feature.Name + "\""
			if feature.Name == "" || seen[feature.Name] {
				t.Fatalf("%s: every feature needs a name of its own", where)
			}
			seen[feature.Name] = true
			if strings.ContainsAny(feature.Name+feature.Real.Note, "|\n") {
				t.Fatalf("%s: no | and no line break in a name or a note", where)
			}
			if feature.Guide == "" {
				t.Fatalf("%s: guide must name the page that explains it", where)
			}
			total++

			var checks []string
			realProxmox := false
			for _, known := range checkWords {
				for _, check := range feature.Checks {
					if check == known.key {
						checks = append(checks, known.words)
						realProxmox = realProxmox || check == "proxmox"
					}
				}
			}
			if len(checks) != len(feature.Checks) {
				t.Fatalf("%s: checks %v holds a word that is not known, or one twice", where, feature.Checks)
			}
			checked := "Nothing"
			if len(checks) > 0 {
				for i := 1; i < len(checks); i++ {
					checks[i] = strings.ToLower(checks[i][:1]) + checks[i][1:]
				}
				checked = strings.Join(checks, ", ")
			}

			real := feature.Real
			when := ""
			if real.Result == "none" {
				if real.Version != "" || real.Date != "" {
					t.Fatalf("%s: \"none\" has no version and no date", where)
				}
			} else {
				if !version.MatchString(real.Version) {
					t.Fatalf("%s: version %q is not a version of IBRAMENU 3", where, real.Version)
				}
				day, err := time.Parse("2006-01-02", real.Date)
				if err != nil {
					t.Fatalf("%s: date %q must be written like 2027-01-01", where, real.Date)
				}
				when = fmt.Sprintf("%s, %s", real.Version, day.Format("2 January 2006"))
			}
			var tried string
			switch real.Result {
			case "worked":
				tried = "Worked on " + when + "."
			case "run":
				tried = "Gone through on " + when + ". No fault was reported, and nobody wrote down that it passed."
			case "fixed":
				tried = "A fault was found on " + when + " and fixed. The fix has not been tried there."
			case "none":
				tried = "Not tried."
			default:
				t.Fatalf("%s: result must be worked, run, fixed or none, not %q", where, real.Result)
			}
			if real.Note != "" {
				tried += " " + real.Note
			}

			verdict := "No"
			switch {
			case realProxmox, real.Result == "worked" && real.Version == newest:
				verdict = "**Yes**"
				proven++
			case real.Result == "worked":
				verdict = "On " + real.Version
				older++
			}
			fmt.Fprintf(&tables, "| [%s](%s) | %s | %s | %s |\n", feature.Name, feature.Guide, checked, tried, verdict)
		}
	}

	return fmt.Sprintf(`# What is proven

<!-- This page is written from proof.yaml by "go test ./docs -run Proven -update". Change that file, not this page. -->

IBRAMENU changes real servers, so this page says plainly how far each feature has been tried.
It is the only place in the guide that does. Of the %d features below, **%d are proven on the
newest release, %s**, and %d more were proven on an older one and not tried again since.

- **Checked with every change** is what runs by itself before anything is merged. "Tests with
  stand-ins" means that Proxmox, Docker or the outside service was played by a program of the
  project's own. Every real-server fault so far was something a stand-in did not know, which is
  why that column alone proves nothing here.
- **On real machines** is what a person did on real hardware, and said. So far that is one
  server with Proxmox VE 9, its guests, and phones. "Gone through" means that a test was done
  and nothing was reported: that is not counted as a pass.
- **Proven** is "Yes" when it worked on real machines on the newest release, or when the checks
  run it against a real Proxmox VE. "On" with a version means that it worked there once and
  has not been tried since. Anything else is "No", however many tests it has.

A "No" does not mean that it is broken. It means: try it first on a guest or a server that does
not matter. [What it does not do yet](limits.md) lists what is missing altogether. Did you try
something from this page? [Tell us](troubleshooting.md#report-a-problem), with the version at the
foot of the page: that is how a row changes.
%s`, total, proven, newest, older, tables.String())
}

// TestProvenPageIsWrittenFromTheFile keeps the page and the file the same.
func TestProvenPageIsWrittenFromTheFile(t *testing.T) {
	want := provenPage(t)
	if *update {
		if err := os.WriteFile("proven.md", []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile("proven.md")
	if err != nil || string(got) != want {
		t.Fatal("docs/proven.md is not what docs/proof.yaml says. Change proof.yaml, then run: go test ./docs -run Proven -update")
	}
}

// handKept finds a sentence that says what was or wasn't tried on real
// machines. Such sentences used to be kept by hand in three places, which
// disagreed with each other.
var handKept = regexp.MustCompile(`(?i)tried on (a |the |that |real )|(only|not|never) (been )?(run|tried) (in|against|on) (the tests|a stand-in|stand-ins|real)|full test on a real|tried on real`)

// TestOnlyOnePageSaysWhatWasTried fails when another page of the guide says
// it by hand. It belongs in proof.yaml, and the page can link to proven.md.
func TestOnlyOnePageSaysWhatWasTried(t *testing.T) {
	for _, page := range pages(t) {
		// The README at the top of the repository is kept on the main branch.
		if !strings.HasPrefix(page, "platform/") || strings.HasPrefix(page, "platform/release/") || strings.HasPrefix(page, "platform/catalogue/") {
			continue
		}
		if page == "platform/docs/proven.md" || page == "platform/CHANGELOG.md" || page == "platform/docs/develop.md" || page == "platform/CLAUDE.md" {
			continue
		}
		page = repository + "/" + page
		text := strings.Join(prose(t, page), " ")
		text = regexp.MustCompile(`\s+`).ReplaceAllString(text, " ")
		for _, found := range handKept.FindAllStringIndex(text, -1) {
			from, to := max(found[0]-60, 0), min(found[1]+60, len(text))
			t.Errorf("%s says by hand what was tried: \"...%s...\". Put it in docs/proof.yaml and link to proven.md", page, text[from:to])
		}
	}
}
