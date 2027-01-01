// Package docs checks the guide: every link between its pages, and every
// link from the program into it, must lead to a page and a heading that exist.
package docs

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// repository is the top folder of the repository, seen from this folder.
const repository = "../.."

// onGitHub is how the program and the pages name a file of the v3 branch.
const onGitHub = "https://github.com/ibracorp/ibramenu/blob/v3/"

var (
	link    = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	heading = regexp.MustCompile(`^#{1,6} +(.+?)\s*$`)
	// What GitHub leaves out of a heading when it makes the address of it.
	dropped = regexp.MustCompile("[^\\p{L}\\p{N} _-]")
	inText  = regexp.MustCompile(regexp.QuoteMeta(onGitHub) + `[A-Za-z0-9_./#-]+`)
)

// prose returns the lines of a page that are not inside a block of code.
func prose(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	fence := false
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fence = !fence
			continue
		}
		if !fence {
			out = append(out, line)
		}
	}
	return out
}

// anchors returns the addresses of the headings of a page, as GitHub makes them.
func anchors(t *testing.T, path string) map[string]bool {
	t.Helper()
	found := map[string]bool{}
	for _, line := range prose(t, path) {
		m := heading.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		slug := strings.ReplaceAll(dropped.ReplaceAllString(strings.ToLower(m[1]), ""), " ", "-")
		name := slug
		for n := 1; found[name]; n++ {
			name = slug + "-" + string(rune('0'+n))
		}
		found[name] = true
	}
	return found
}

// check reports a link that leads nowhere. from is the file that holds it,
// and target is a path from the top of the repository, with or without #heading.
func check(t *testing.T, from, target string) {
	t.Helper()
	file, anchor, _ := strings.Cut(target, "#")
	// A space in a name is written as %20.
	if plain, err := url.PathUnescape(file); err == nil {
		file = plain
	}
	file = strings.TrimSuffix(file, "/")
	path := filepath.Join(repository, file)
	info, err := os.Stat(path)
	if err != nil {
		t.Errorf("%s links to %s, which does not exist", from, file)
		return
	}
	if anchor == "" || info.IsDir() {
		return
	}
	if !strings.HasSuffix(file, ".md") {
		return // a line of a file of code, for example
	}
	if !anchors(t, path)[anchor] {
		t.Errorf("%s links to %s#%s, and that page has no such heading", from, file, anchor)
	}
}

// pages are the pages people read, as paths from the top of the repository.
func pages(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, pattern := range []string{"*.md", ".github/*.md", "platform/*.md", "platform/docs/*.md", "platform/release/*.md", "platform/release/signatures/*.md", "platform/catalogue/*.md"} {
		found, err := filepath.Glob(filepath.Join(repository, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range found {
			rel, _ := filepath.Rel(repository, path)
			out = append(out, filepath.ToSlash(rel))
		}
	}
	if len(out) < 20 {
		t.Fatalf("found only %d pages: is the guide still in platform/docs?", len(out))
	}
	return out
}

func TestLinksBetweenPages(t *testing.T) {
	for _, page := range pages(t) {
		for _, line := range prose(t, filepath.Join(repository, page)) {
			for _, m := range link.FindAllStringSubmatch(line, -1) {
				target := m[1]
				switch {
				case strings.HasPrefix(target, onGitHub):
					check(t, page, strings.TrimPrefix(target, onGitHub))
				case strings.Contains(target, "://"), strings.HasPrefix(target, "mailto:"):
					// Another website.
				case strings.HasPrefix(target, "#"):
					check(t, page, page+target)
				default:
					file, anchor, has := strings.Cut(target, "#")
					resolved := filepath.ToSlash(filepath.Join(filepath.Dir(page), file))
					if strings.HasPrefix(resolved, "..") {
						t.Errorf("%s links to %s, which is outside the repository", page, target)
						continue
					}
					if has {
						resolved += "#" + anchor
					}
					check(t, page, resolved)
				}
			}
		}
	}
}

// The web interface, the server's own pages, the installer and the service
// files send people to the guide on GitHub. Those addresses are checked
// against the pages in this branch.
func TestLinksFromTheProgram(t *testing.T) {
	seen := 0
	for _, folder := range []string{"platform/cmd", "platform/internal", "platform/web/src", "platform/packaging", "platform/release"} {
		err := filepath.WalkDir(filepath.Join(repository, folder), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			switch filepath.Ext(path) {
			case ".go", ".ts", ".tsx", ".sh", ".service", ".yaml":
			default:
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(repository, path)
			for _, address := range inText.FindAllString(string(raw), -1) {
				seen++
				check(t, filepath.ToSlash(rel), strings.TrimPrefix(strings.TrimRight(address, "."), onGitHub))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 3 {
		t.Errorf("found only %d links from the program into the guide: has the way they are written changed?", seen)
	}
}

// The Linux servers page shows the command that replaces an agent by hand,
// and test-agent-machine.sh runs the guide's copy on a real machine. This
// keeps the two the same.
func TestTheReplaceCommandOnThePageIsTheGuides(t *testing.T) {
	guide, err := os.ReadFile("linux-servers.md")
	if err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile("../web/src/AgentUpdates.tsx")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(guide), "<!-- replace-agent -->\n```bash\n")
	inGuide, _, closed := strings.Cut(rest, "\n```\n<!-- /replace-agent -->")
	if !found || !closed {
		t.Fatal("linux-servers.md has no command between the replace-agent marks")
	}
	_, rest, found = strings.Cut(string(page), "export const replaceCommand = `")
	onPage, _, closed := strings.Cut(rest, "`;")
	if !found || !closed {
		t.Fatal("AgentUpdates.tsx has no replaceCommand")
	}
	// In the page's source every backslash is written twice.
	if onPage = strings.ReplaceAll(onPage, `\\`, `\`); onPage != inGuide {
		t.Errorf("the page shows:\n%s\n\nthe guide says:\n%s", onPage, inGuide)
	}
}
