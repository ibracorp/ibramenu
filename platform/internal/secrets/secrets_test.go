package secrets

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSealAndOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.key")
	box, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the key file has mode %o, want 600", info.Mode().Perm())
	}
	sealed := box.Seal("my token", "proxmox:one")
	if bytes.Contains(sealed, []byte("my token")) {
		t.Error("the secret is readable")
	}
	if bytes.Equal(sealed, box.Seal("my token", "proxmox:one")) {
		t.Error("the same secret is encrypted the same way twice")
	}

	again, err := Load(path) // as after a restart
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Open(sealed, "proxmox:one"); err != nil || got != "my token" {
		t.Errorf("got %q, error %v", got, err)
	}
	if _, err := again.Open(sealed, "proxmox:two"); err == nil {
		t.Error("a secret can be read for another purpose")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := again.Open(sealed, "proxmox:one"); err == nil {
		t.Error("a changed secret is accepted")
	}
	if _, err := again.Open(nil, "proxmox:one"); err == nil {
		t.Error("an empty secret is accepted")
	}

	other, err := Load(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(box.Seal("my token", "x"), "x"); err == nil {
		t.Error("a secret can be read with another key")
	}
}

func TestBadKeyFiles(t *testing.T) {
	dir := t.TempDir()
	for name, file := range map[string]struct {
		text string
		mode os.FileMode
	}{
		"readable by others": {"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=\n", 0o644},
		"too short":          {"c2hvcnQ=\n", 0o600},
		"empty":              {"", 0o600},
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(file.text), file.mode); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%s: the key file is accepted", name)
		}
		if text, _ := os.ReadFile(path); string(text) != file.text {
			t.Errorf("%s: the key file was replaced", name)
		}
	}
}
