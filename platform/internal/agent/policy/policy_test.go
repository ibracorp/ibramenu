package policy

import (
	"os"
	"path/filepath"
	"slices"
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

func TestChange(t *testing.T) {
	p, err := Change(Default, []string{"docker=manage", "app-access=docker-socket,device:/dev/dri", "app-folders=/mnt,/tank"})
	if err != nil || p.Docker != "manage" || p.System != "read-only" || len(p.AppAccess) != 2 || p.AppFolders[1] != "/tank" {
		t.Fatalf("got %+v %v", p, err)
	}
	if p, err = Change(p, []string{"app-access=", "services=off"}); err != nil || p.AppAccess != nil || p.Services != "off" || p.Docker != "manage" {
		t.Fatalf("got %+v %v", p, err)
	}
	if p, err = Change(p, []string{"app-access+=host-network,host-network", "app-access+=device:/dev/dri", "app-folders+=/tank"}); err != nil ||
		!slices.Equal(p.AppAccess, []string{"host-network", "device:/dev/dri"}) || !slices.Equal(p.AppFolders, []string{"/mnt", "/tank"}) {
		t.Fatalf("got %+v %v", p, err)
	}
	if fresh, err := Change(Default, []string{"app-folders+=/tank"}); err != nil || !slices.Equal(fresh.AppFolders, []string{"/mnt", "/media", "/srv", "/tank"}) {
		t.Fatalf("got %+v %v", fresh, err)
	}
	for _, bad := range [][]string{nil, {"docker"}, {"docker=root"}, {"shell=manage"}, {"app-access=everything"}, {"app-folders=/"}, {"docker=manage", "system="}} {
		if _, err := Change(Default, bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Replace(path, p); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path, false); err != nil || got.Docker != "manage" || got.Services != "off" {
		t.Errorf("read back %+v %v", got, err)
	}
	if _, err := os.Stat(path + ".new"); err == nil {
		t.Error("the new file was left behind")
	}
}
