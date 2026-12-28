package policy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppSettings(t *testing.T) {
	dir := t.TempDir()
	load := func(text string) (Policy, error) {
		path := filepath.Join(dir, "policy.json")
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return Load(path, false)
	}
	// Left out: no special access, and the usual folders.
	p, err := load(`{"docker":"manage"}`)
	if err != nil || p.AllowsAccess("docker-socket", "") || len(p.Folders()) != len(DefaultAppFolders) {
		t.Errorf("%v %+v", err, p)
	}
	p, err = load(`{"docker":"manage","app_access":["docker-socket","device:/dev/dri"],"app_folders":[]}`)
	if err != nil || !p.AllowsAccess("docker-socket", "") || !p.AllowsAccess("device", "/dev/dri") ||
		p.AllowsAccess("device", "/dev/sda") || p.AllowsAccess("privileged", "") || len(p.Folders()) != 0 {
		t.Errorf("%v %+v", err, p)
	}
	for _, bad := range []string{
		`{"docker":"manage","app_access":["everything"]}`,
		`{"docker":"manage","app_folders":["/"]}`,
		`{"docker":"manage","app_folders":["mnt"]}`,
		`{"docker":"manage","app_folders":["/mnt/../etc"]}`,
	} {
		if _, err := load(bad); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
}
