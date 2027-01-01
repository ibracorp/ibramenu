package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const passphrase = "a backup password"

// install makes an installation with one user, and returns its database.
func install(t *testing.T, name string) (Paths, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	paths := Paths{DataDir: dir, KeyFile: filepath.Join(dir, "secret.key")}
	db, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := secrets.Load(paths.KeyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users (name, password_hash, created_at) VALUES (?, 'x', 1)", name); err != nil {
		t.Fatal(err)
	}
	return paths, db
}

func backupOf(t *testing.T, paths Paths, db *sql.DB) []byte {
	t.Helper()
	file, err := Create(t.Context(), db, paths, "3.0.0-test", passphrase)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func userOf(t *testing.T, dir string) string {
	t.Helper()
	db, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err := db.QueryRow("SELECT name FROM users").Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestBackupAndRestoreIntoAnotherInstallation(t *testing.T) {
	old, oldDB := install(t, "Ada")
	for name, content := range map[string]string{"certificate.pem": testCert, "key.pem": testKey} {
		os.MkdirAll(filepath.Join(old.DataDir, "https"), 0o700)
		if err := os.WriteFile(filepath.Join(old.DataDir, "https", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file := backupOf(t, old, oldDB)
	if entries, _ := os.ReadDir(old.DataDir); len(entries) != 5 { // database, its two helpers, key, https
		t.Errorf("the backup left something behind in the data folder: %v", entries)
	}
	if bytes.Contains(file, []byte("SQLite")) || bytes.Contains(file, []byte(strings.TrimSpace(read(t, old.KeyFile)))) {
		t.Error("the backup can be read without its password")
	}

	// The other installation keeps its key outside the data folder.
	fresh, freshDB := install(t, "Grace")
	fresh.KeyFile = filepath.Join(t.TempDir(), "key")
	if err := os.Rename(filepath.Join(fresh.DataDir, "secret.key"), fresh.KeyFile); err != nil {
		t.Fatal(err)
	}
	freshKey := read(t, fresh.KeyFile)

	manifest, err := Stage(bytes.NewReader(file), passphrase, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Version != "3.0.0-test" || manifest.Schema != store.Migrations() {
		t.Errorf("manifest = %+v", manifest)
	}
	if !Pending(fresh) {
		t.Error("no restore is waiting")
	}
	// Until the restart, the running installation is as it was.
	if read(t, fresh.KeyFile) != freshKey {
		t.Error("the key changed before the restart")
	}
	freshDB.Close()

	if restored, err := ApplyPending(fresh); err != nil || !restored {
		t.Fatalf("ApplyPending = %v, %v", restored, err)
	}
	if got := userOf(t, fresh.DataDir); got != "Ada" {
		t.Errorf("user after the restore = %q, want Ada", got)
	}
	if read(t, fresh.KeyFile) != read(t, old.KeyFile) {
		t.Error("the key was not restored")
	}
	if read(t, filepath.Join(fresh.DataDir, "https", "certificate.pem")) != testCert {
		t.Error("the certificate was not restored")
	}
	if info, err := os.Stat(fresh.KeyFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the restored key can be read by others: %v %v", info, err)
	}
	// What was there before is kept.
	previous := filepath.Join(fresh.DataDir, "before-restore")
	if read(t, filepath.Join(previous, "secret.key")) != freshKey {
		t.Error("the previous key was not kept")
	}
	if _, err := os.Stat(filepath.Join(previous, "ibramenu.db")); err != nil {
		t.Error("the previous database was not kept")
	}
	if Pending(fresh) {
		t.Error("the restore is still waiting")
	}
	// Until the sessions of the backup are ended, a start still counts as one after a restore.
	if restored, err := ApplyPending(fresh); err != nil || !restored {
		t.Errorf("ApplyPending before Finish = %v, %v", restored, err)
	}
	if err := Finish(fresh); err != nil {
		t.Fatal(err)
	}
	// The next start has nothing to do.
	if restored, err := ApplyPending(fresh); err != nil || restored {
		t.Errorf("ApplyPending after Finish = %v, %v", restored, err)
	}
	if got := userOf(t, fresh.DataDir); got != "Ada" {
		t.Errorf("user after the second start = %q", got)
	}
}

func TestApplyCarriesOnAfterAnInterruption(t *testing.T) {
	old, oldDB := install(t, "Ada")
	file := backupOf(t, old, oldDB)
	fresh, freshDB := install(t, "Grace")
	freshKey := read(t, fresh.KeyFile)
	if _, err := Stage(bytes.NewReader(file), passphrase, fresh); err != nil {
		t.Fatal(err)
	}
	if err := By(fresh, "Grace"); err != nil {
		t.Fatal(err)
	}
	freshDB.Close()

	// As if the start stopped right after the key was moved.
	pending := filepath.Join(fresh.DataDir, "restore-pending")
	previous := filepath.Join(fresh.DataDir, "before-restore")
	os.MkdirAll(filepath.Join(previous, "https"), 0o700)
	os.WriteFile(filepath.Join(pending, "started"), nil, 0o600)
	os.Rename(fresh.KeyFile, filepath.Join(previous, "secret.key"))
	os.Rename(filepath.Join(pending, "secret.key"), fresh.KeyFile)

	if restored, err := ApplyPending(fresh); err != nil || !restored {
		t.Fatalf("ApplyPending = %v, %v", restored, err)
	}
	if got := userOf(t, fresh.DataDir); got != "Ada" {
		t.Errorf("user = %q, want Ada", got)
	}
	// Who asked for it is still known, also at a start after this one.
	if got := RestoredBy(fresh); got != "Grace" {
		t.Errorf("RestoredBy = %q, want Grace", got)
	}
	if restored, err := ApplyPending(fresh); err != nil || !restored || RestoredBy(fresh) != "Grace" {
		t.Errorf("at the next start: ApplyPending = %v, %v, RestoredBy = %q", restored, err, RestoredBy(fresh))
	}
	if err := Finish(fresh); err != nil || RestoredBy(fresh) != "" {
		t.Errorf("after Finish: %v, RestoredBy = %q", err, RestoredBy(fresh))
	}
	if read(t, fresh.KeyFile) != read(t, old.KeyFile) || read(t, filepath.Join(previous, "secret.key")) != freshKey {
		t.Error("the keys are not where they belong")
	}
}

func TestStageRefuses(t *testing.T) {
	paths, db := install(t, "Ada")
	good := backupOf(t, paths, db)

	// pack makes a backup file out of parts, to try what Create never writes.
	pack := func(parts ...[2]string) []byte {
		var out bytes.Buffer
		sealed, err := seal(&out, passphrase)
		if err != nil {
			t.Fatal(err)
		}
		zipped := gzip.NewWriter(sealed)
		archive := tar.NewWriter(zipped)
		for _, part := range parts {
			if err := addBytes(archive, part[0], []byte(part[1])); err != nil {
				t.Fatal(err)
			}
		}
		archive.Close()
		zipped.Close()
		sealed.Close()
		return out.Bytes()
	}
	copyPath := filepath.Join(t.TempDir(), "copy.db")
	if _, err := db.Exec("VACUUM INTO ?", copyPath); err != nil {
		t.Fatal(err)
	}
	database := read(t, copyPath)
	key := read(t, paths.KeyFile)
	manifest := fmt.Sprintf(`{"format":1,"schema":%d}`, store.Migrations())
	flipped := bytes.Clone(good)
	flipped[len(flipped)/2] ^= 1

	for _, tt := range []struct {
		name       string
		file       []byte
		passphrase string
		want       error
	}{
		{"another kind of file", []byte(strings.Repeat("PK\x03\x04 not a backup ", 10)), passphrase, ErrNotABackup},
		{"an empty file", nil, passphrase, ErrNotABackup},
		{"a wrong password", good, "another password", ErrWrongPassphrase},
		// A small backup is one piece, so damage looks the same as a wrong password.
		{"a file that was cut off", good[:len(good)-40], passphrase, ErrWrongPassphrase},
		{"a file with a changed byte", flipped, passphrase, ErrWrongPassphrase},
		{"a file with something added", append(bytes.Clone(good), 0, 0, 0, 0), passphrase, ErrDamaged},
		{"a backup from a newer version", pack([2]string{"manifest.json", `{"format":1,"schema":9999}`}, [2]string{"ibramenu.db", database}, [2]string{"secret.key", key}), passphrase, ErrNewer},
		{"a backup in a newer format", pack([2]string{"manifest.json", `{"format":2}`}), passphrase, ErrNewer},
		{"a backup with a file it should not have", pack([2]string{"manifest.json", manifest}, [2]string{"../evil", "x"}), passphrase, ErrDamaged},
		{"a backup without a key", pack([2]string{"manifest.json", manifest}, [2]string{"ibramenu.db", database}), passphrase, ErrDamaged},
		{"a backup with a broken key", pack([2]string{"manifest.json", manifest}, [2]string{"ibramenu.db", database}, [2]string{"secret.key", "short"}), passphrase, ErrDamaged},
		{"a backup with a broken database", pack([2]string{"manifest.json", manifest}, [2]string{"ibramenu.db", "not a database"}, [2]string{"secret.key", key}), passphrase, ErrDamaged},
		{"a backup without a manifest", pack([2]string{"ibramenu.db", database}, [2]string{"secret.key", key}), passphrase, ErrDamaged},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Stage(bytes.NewReader(tt.file), tt.passphrase, paths); !errors.Is(err, tt.want) {
				t.Errorf("Stage = %v, want %v", err, tt.want)
			}
			if Pending(paths) {
				t.Error("a refused file is waiting to be restored")
			}
			if left, _ := filepath.Glob(filepath.Join(paths.DataDir, "restore-*")); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
	// The same parts in the right shape are accepted, so the cases above fail for their own reason.
	if _, err := Stage(bytes.NewReader(pack([2]string{"manifest.json", manifest}, [2]string{"ibramenu.db", database}, [2]string{"secret.key", key})), passphrase, paths); err != nil {
		t.Errorf("a complete backup was refused: %v", err)
	}
}

func TestShortPassphraseIsRefused(t *testing.T) {
	paths, db := install(t, "Ada")
	if _, err := Create(t.Context(), db, paths, "x", "too short"); !errors.Is(err, ErrPassphrase) {
		t.Errorf("Create = %v, want ErrPassphrase", err)
	}
}

func TestSealInPieces(t *testing.T) {
	for _, size := range []int{0, 1, pieceSize - 1, pieceSize, pieceSize + 1, 3*pieceSize + 7} {
		content := bytes.Repeat([]byte{7}, size)
		var out bytes.Buffer
		w, err := seal(&out, passphrase)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(content[:size/2])
		w.Write(content[size/2:])
		w.Close()
		r, err := open(&out, passphrase)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, content) {
			t.Errorf("size %d: read %d bytes, %v", size, len(got), err)
		}
	}
}

func TestSealNoticesAMissingEnd(t *testing.T) {
	var out bytes.Buffer
	w, err := seal(&out, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(make([]byte, 2*pieceSize))
	w.Close()
	// Without the last piece, the file ends exactly where a piece ends.
	whole := out.Bytes()
	r, err := open(bytes.NewReader(whole[:headerSize+4+pieceSize+16]), passphrase)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); !errors.Is(err, ErrDamaged) || len(got) != pieceSize {
		t.Errorf("read %d bytes, %v, want ErrDamaged after the first piece", len(got), err)
	}
	// Two pieces the other way round.
	swapped := bytes.Clone(whole[:headerSize])
	second := whole[headerSize+4+pieceSize+16:]
	swapped = append(swapped, second...)
	swapped = append(swapped, whole[headerSize:headerSize+4+pieceSize+16]...)
	if r, err = open(bytes.NewReader(swapped), passphrase); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(r); err == nil {
		t.Error("pieces in the wrong order were accepted")
	}
}

// A certificate that is only used in these tests.
const testCert = `-----BEGIN CERTIFICATE-----
MIIBhzCCAS2gAwIBAgIUMusuqBonK7GEdMqECTCdwjTN8EMwCgYIKoZIzj0EAwIw
GDEWMBQGA1UEAwwNaWJyYW1lbnUudGVzdDAgFw0yNjEyMjkwNzA3NDZaGA8yMTI2
MTIwNTA3MDc0NlowGDEWMBQGA1UEAwwNaWJyYW1lbnUudGVzdDBZMBMGByqGSM49
AgEGCCqGSM49AwEHA0IABBn0Duhw88Uxf1DMsGuehLUbhC+xj/XbYg0yWyw47ND7
GiNQN3Q0jBJgRTtfRkI+oiCUIw9vYCO+5CWWD4EhBKWjUzBRMB0GA1UdDgQWBBTD
EF9L02aD4Xo630rcK4Fx89PmDDAfBgNVHSMEGDAWgBTDEF9L02aD4Xo630rcK4Fx
89PmDDAPBgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0gAMEUCIAUpURoRCI6S
TPPfBpTa6/N230KQGLgtfq6h/MppHWh2AiEA7kDah77RyfZ6pLwjjUI6RGo6cPv7
s0BK2BsORfLbDnk=
-----END CERTIFICATE-----
`

const testKey = `-----BEGIN PRIVATE KEY-----
MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQgMxc3gahXw3f1LuvQ
ULUaov3kL70unmrf4Y0uJo9nlpOhRANCAAQZ9A7ocPPFMX9QzLBrnoS1G4QvsY/1
22INMlssOOzQ+xojUDd0NIwSYEU7X0ZCPqIglCMPb2AjvuQllg+BIQSl
-----END PRIVATE KEY-----
`
