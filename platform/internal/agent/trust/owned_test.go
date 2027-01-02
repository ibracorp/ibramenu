package trust

import (
	"os"
	"path/filepath"
	"testing"
)

// A link planted in the agent's folder must never make root write to, or
// give away, the file it points at.
func TestRootNeverFollowsALinkInTheAgentsFolder(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "shadow")
	if err := os.WriteFile(victim, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Getuid(), os.Getgid()
	untouched := func(when string) {
		t.Helper()
		if raw, err := os.ReadFile(victim); err != nil || string(raw) != "secret" {
			t.Fatalf("%s: the file outside was changed: %q, %v", when, raw, err)
		}
	}

	// The target itself is a link: it is replaced, not written through.
	path := filepath.Join(dir, "server.json")
	if err := os.Symlink(victim, path); err != nil {
		t.Fatal(err)
	}
	// The name that an older version wrote first is a link too.
	if err := os.Symlink(victim, path+".new"); err != nil {
		t.Fatal(err)
	}
	if err := WriteOwned(path, []byte(`{"url":"https://new"}`), uid, gid); err != nil {
		t.Fatal(err)
	}
	untouched("after writing")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("the new file: %v, %v", info, err)
	}
	if raw, _ := ReadPlain(path); string(raw) != `{"url":"https://new"}` {
		t.Errorf("got %q", raw)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("something was left behind: %v", entries)
	}

	// Giving a file away: not a link, and not a second name of a file from elsewhere.
	link := filepath.Join(dir, "agent.key")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	if err := GiveFile(link, uid, gid); err == nil {
		t.Error("a link was given away")
	}
	if _, err := ReadPlain(link); err == nil {
		t.Error("a link was read")
	}
	os.Remove(link)
	if err := os.Link(victim, link); err == nil {
		if err := GiveFile(link, uid, gid); err == nil {
			t.Error("a second name of another file was given away")
		}
		os.Remove(link)
	}
	if err := os.WriteFile(link, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := GiveFile(link, uid, gid); err != nil {
		t.Errorf("a plain file: %v", err)
	}
	untouched("after giving")
}
