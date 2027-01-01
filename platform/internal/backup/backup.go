// Package backup saves everything IBRAMENU keeps into one encrypted file, and
// brings an installation back from such a file.
//
// The file holds the database, the key that encrypts saved secrets, and the
// HTTPS certificate that IBRAMENU made for itself. Whoever can open it can
// reach every connected server, so the whole file is encrypted with a
// password that the person chooses, and is useless without it.
//
// A restore happens in two steps, so that a running IBRAMENU never has its
// database swapped underneath it. Stage checks the file and puts its contents
// in a folder beside the data. ApplyPending moves them into place at the next
// start, before anything is opened, and keeps what was there before.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/ibracorp/ibramenu/platform/internal/store"
)

const (
	// MinPassphrase and MaxPassphrase are the length of a backup password, in characters.
	MinPassphrase = 12
	MaxPassphrase = 256

	// MaxSize is the largest backup file that a restore reads.
	MaxSize = 2 << 30

	databaseName = "ibramenu.db"
	keyName      = "secret.key"
	certName     = "https/certificate.pem"
	certKeyName  = "https/key.pem"
	manifestName = "manifest.json"

	pendingDir   = "restore-pending"
	previousDir  = "before-restore"
	startedName  = "started"
	restoredName = "restored"
	// byName holds the name of who asked for the restore. The restored
	// data doesn't know it, and gets a line in its audit log from it.
	byName = "restored-by"
)

// These errors are written for the person.
var (
	ErrPassphrase = fmt.Errorf("The backup password must be %d to %d characters.", MinPassphrase, MaxPassphrase)
	ErrNewer      = errors.New("That backup was made by a newer version of IBRAMENU. Update IBRAMENU first, then restore it.")
	ErrTooLarge   = errors.New("That backup is too large to restore from here.")
)

// ForPerson says whether an error explains itself to the person.
func ForPerson(err error) bool {
	for _, known := range []error{ErrPassphrase, ErrNewer, ErrTooLarge, ErrNotABackup, ErrWrongPassphrase, ErrDamaged} {
		if errors.Is(err, known) {
			return true
		}
	}
	return errors.As(err, new(Invalid))
}

// Paths says where an installation keeps its data.
type Paths struct {
	// DataDir is the data folder.
	DataDir string
	// KeyFile is the key that encrypts saved secrets. It may be outside the data folder.
	KeyFile string
}

func (p Paths) target(name string) string {
	if name == keyName {
		return p.KeyFile
	}
	return filepath.Join(p.DataDir, filepath.FromSlash(name))
}

// Manifest describes a backup. It is the first thing in the file.
type Manifest struct {
	// Format is 1.
	Format int `json:"format"`
	// Version is the IBRAMENU that made the backup.
	Version string `json:"version"`
	// Created is a Unix time.
	Created int64 `json:"created"`
	// Schema is how many database updates the backup has had.
	Schema int `json:"schema"`
}

// CheckPassphrase says whether a backup password is long enough.
func CheckPassphrase(passphrase string) error {
	if n := utf8.RuneCountInString(passphrase); n < MinPassphrase || n > MaxPassphrase {
		return ErrPassphrase
	}
	return nil
}

// Create writes a backup of the running installation to a new file in the
// data folder and returns it, opened at its start. The caller closes and
// removes it. The database is copied in one consistent state while IBRAMENU
// keeps working.
func Create(ctx context.Context, db *sql.DB, paths Paths, version, passphrase string) (*os.File, error) {
	if err := CheckPassphrase(passphrase); err != nil {
		return nil, err
	}
	work, err := os.MkdirTemp(paths.DataDir, "backup-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)

	copyPath, err := filepath.Abs(filepath.Join(work, databaseName))
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", copyPath); err != nil {
		return nil, fmt.Errorf("copy the database: %w", err)
	}
	var schema int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		return nil, err
	}
	manifest, err := json.Marshal(Manifest{Format: 1, Version: version, Created: time.Now().Unix(), Schema: schema})
	if err != nil {
		return nil, err
	}

	// The work folder is removed when this returns, so the file is gone from
	// the disk as soon as the caller closes it.
	out, err := os.CreateTemp(work, "file-*")
	if err != nil {
		return nil, err
	}
	sealed, err := seal(out, passphrase)
	if err != nil {
		out.Close()
		return nil, err
	}
	packed := gzip.NewWriter(sealed)
	archive := tar.NewWriter(packed)
	err = addBytes(archive, manifestName, manifest)
	if err == nil {
		err = addFile(archive, databaseName, copyPath, true)
	}
	if err == nil {
		err = addFile(archive, keyName, paths.KeyFile, true)
	}
	// The certificate that IBRAMENU made, if it made one. A certificate of
	// the owner's own lives elsewhere and is theirs to keep.
	if err == nil {
		err = addFile(archive, certName, paths.target(certName), false)
	}
	if err == nil {
		err = addFile(archive, certKeyName, paths.target(certKeyName), false)
	}
	for _, step := range []func() error{archive.Close, packed.Close, sealed.Close} {
		if err == nil {
			err = step()
		}
	}
	if err == nil {
		_, err = out.Seek(0, io.SeekStart)
	}
	if err != nil {
		out.Close()
		return nil, err
	}
	return out, nil
}

func addBytes(archive *tar.Writer, name string, content []byte) error {
	if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := archive.Write(content)
	return err
}

func addFile(archive *tar.Writer, name, path string, required bool) error {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) && !required {
		return nil
	} else if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: info.Size(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.CopyN(archive, file, info.Size())
	return err
}

// The most that each part of a backup may hold once it is unpacked.
var limits = map[string]int64{
	manifestName: 4 << 10,
	databaseName: 8 << 30,
	keyName:      1 << 10,
	certName:     64 << 10,
	certKeyName:  64 << 10,
}

// staging lets one restore be prepared at a time.
var staging sync.Mutex

// Stage reads a backup, checks it, and leaves its contents ready for
// ApplyPending. Nothing that IBRAMENU uses is touched: a file that is wrong
// in any way changes nothing.
func Stage(from io.Reader, passphrase string, paths Paths) (Manifest, error) {
	staging.Lock()
	defer staging.Unlock()

	plain, err := open(from, passphrase)
	if err != nil {
		return Manifest{}, err
	}
	incoming, err := os.MkdirTemp(paths.DataDir, "restore-incoming-*")
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(incoming)

	manifest, err := unpack(plain, incoming)
	if err != nil {
		return Manifest{}, err
	}
	if err := check(manifest, incoming); err != nil {
		return Manifest{}, err
	}
	pending := filepath.Join(paths.DataDir, pendingDir)
	if err := os.RemoveAll(pending); err != nil {
		return Manifest{}, err
	}
	if err := os.Rename(incoming, pending); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

// unpack writes the parts of a backup into dir. Only the parts that a backup
// is known to have are accepted, each once, and none larger than its limit.
func unpack(plain io.Reader, dir string) (Manifest, error) {
	unzipped, err := gzip.NewReader(plain)
	if err != nil {
		return Manifest{}, readProblem(err)
	}
	archive := tar.NewReader(unzipped)
	var manifest Manifest
	seen := map[string]bool{}
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			return Manifest{}, readProblem(err)
		}
		limit, known := limits[header.Name]
		if !known || seen[header.Name] || header.Typeflag != tar.TypeReg || header.Size > limit {
			return Manifest{}, ErrDamaged
		}
		// The manifest comes first, so a backup from a newer version is
		// refused before its database is read.
		if (header.Name == manifestName) != (len(seen) == 0) {
			return Manifest{}, ErrDamaged
		}
		seen[header.Name] = true
		if header.Name == manifestName {
			content, err := io.ReadAll(io.LimitReader(archive, limit))
			if err != nil {
				return Manifest{}, readProblem(err)
			}
			if err := json.Unmarshal(content, &manifest); err != nil || manifest.Format != 1 {
				return Manifest{}, ErrNewer
			}
			if manifest.Schema > store.Migrations() {
				return Manifest{}, ErrNewer
			}
			continue
		}
		path := filepath.Join(dir, filepath.FromSlash(header.Name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return Manifest{}, err
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return Manifest{}, err
		}
		_, err = io.Copy(file, io.LimitReader(archive, header.Size))
		if err == nil {
			err = file.Sync()
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return Manifest{}, readProblem(err)
		}
	}
	// The end of the encrypted file must have been reached, or it was cut off.
	if _, err := io.Copy(io.Discard, plain); err != nil {
		return Manifest{}, readProblem(err)
	}
	if !seen[databaseName] || !seen[keyName] || seen[certName] != seen[certKeyName] {
		return Manifest{}, ErrDamaged
	}
	return manifest, nil
}

// readProblem keeps the errors that are written for the person, and calls
// everything else that goes wrong while reading a damaged file.
func readProblem(err error) error {
	if ForPerson(err) {
		return err
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return ErrTooLarge
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) || errors.Is(err, syscall.ENOSPC) {
		return err // the disk, not the file
	}
	return ErrDamaged
}

// check makes sure that IBRAMENU could start from the unpacked parts.
func check(manifest Manifest, dir string) error {
	text, err := os.ReadFile(filepath.Join(dir, keyName))
	if err != nil {
		return err
	}
	if key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(text))); err != nil || len(key) != 32 {
		return ErrDamaged
	}
	certPath := filepath.Join(dir, filepath.FromSlash(certName))
	if _, err := os.Stat(certPath); err == nil {
		if _, err := tls.LoadX509KeyPair(certPath, filepath.Join(dir, filepath.FromSlash(certKeyName))); err != nil {
			return ErrDamaged
		}
	}

	path, err := filepath.Abs(filepath.Join(dir, databaseName))
	if err != nil {
		return err
	}
	// Read only, and nothing is written beside it.
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{"mode": {"ro"}, "immutable": {"1"}}.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var schema, users int
	var state string
	if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return ErrDamaged
	}
	if schema > store.Migrations() {
		return ErrNewer
	}
	if schema < 1 || schema != manifest.Schema {
		return ErrDamaged
	}
	if err := db.QueryRow("PRAGMA quick_check").Scan(&state); err != nil || state != "ok" {
		return ErrDamaged
	}
	// Without an account nobody could sign in afterwards.
	if err := db.QueryRow("SELECT count(*) FROM users").Scan(&users); err != nil || users == 0 {
		return ErrDamaged
	}
	return nil
}

// Pending says whether a restore waits for the next start.
func Pending(paths Paths) bool {
	_, err := os.Stat(filepath.Join(paths.DataDir, pendingDir, databaseName))
	return err == nil
}

// ApplyPending moves a staged restore into place. It must run before the
// database, the key file or the certificate are opened. What was in place is
// kept in the folder "before-restore" of the data folder, until the next
// restore replaces it. A start that is interrupted half-way carries on at the
// next start.
//
// It answers true until Finish is called, so that what has to follow a
// restore is not lost when the start is interrupted.
func ApplyPending(paths Paths) (bool, error) {
	// What a backup or an upload left behind when IBRAMENU stopped in the middle.
	for _, pattern := range []string{"backup-*", "restore-incoming-*"} {
		leftovers, _ := filepath.Glob(filepath.Join(paths.DataDir, pattern))
		for _, leftover := range leftovers {
			if err := os.RemoveAll(leftover); err != nil {
				return false, err
			}
		}
	}
	pending := filepath.Join(paths.DataDir, pendingDir)
	if _, err := os.Stat(filepath.Join(pending, databaseName)); errors.Is(err, fs.ErrNotExist) {
		// Nothing complete is waiting. Clear what an interrupted upload or a
		// finished restore left behind.
		if err := os.RemoveAll(pending); err != nil {
			return false, err
		}
		// Still true if the start after a restore was interrupted before Finish.
		_, err = os.Stat(filepath.Join(paths.DataDir, restoredName))
		return err == nil, nil
	} else if err != nil {
		return false, err
	}
	previous := filepath.Join(paths.DataDir, previousDir)
	started := filepath.Join(pending, startedName)
	if _, err := os.Stat(started); errors.Is(err, fs.ErrNotExist) {
		// A fresh restore: the data of the restore before it can go.
		if err := os.RemoveAll(previous); err != nil {
			return false, err
		}
		if err := os.MkdirAll(filepath.Join(previous, "https"), 0o700); err != nil {
			return false, err
		}
		if err := os.WriteFile(started, nil, 0o600); err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}

	// The note of who asked travels on in the file that says a restore
	// was made, because the folder it waits in is removed below.
	by, _ := os.ReadFile(filepath.Join(pending, byName))
	if err := os.WriteFile(filepath.Join(paths.DataDir, restoredName), by, 0o600); err != nil {
		return false, err
	}
	// The key goes first and the database last: the database is what says
	// that a restore is still waiting.
	for _, name := range []string{keyName, certName, certKeyName, databaseName} {
		from := filepath.Join(pending, filepath.FromSlash(name))
		if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
			continue // not in this backup, or moved before an interruption
		} else if err != nil {
			return false, err
		}
		target := paths.target(name)
		kept := filepath.Join(previous, filepath.FromSlash(name))
		olds := []string{""}
		if name == databaseName {
			// What SQLite keeps beside the database belongs to the old one.
			olds = []string{"", "-wal", "-shm"}
		}
		for _, suffix := range olds {
			if err := move(target+suffix, kept+suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, fmt.Errorf("set the current %s aside: %w", name, err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return false, err
		}
		if err := move(from, target); err != nil {
			return false, fmt.Errorf("put the restored %s in place: %w", name, err)
		}
	}
	return true, os.RemoveAll(pending)
}

// By notes who asked for the restore that Stage has just prepared.
func By(paths Paths, name string) error {
	return os.WriteFile(filepath.Join(paths.DataDir, pendingDir, byName), []byte(name), 0o600)
}

// RestoredBy returns who asked for the restore that ApplyPending has put
// in place, or "" if that isn't known. It must be read before Finish.
func RestoredBy(paths Paths) string {
	name, err := os.ReadFile(filepath.Join(paths.DataDir, restoredName))
	if err != nil || len(name) > 256 {
		return ""
	}
	return string(name)
}

// Finish records that everything that follows a restore is done.
func Finish(paths Paths) error {
	err := os.Remove(filepath.Join(paths.DataDir, restoredName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// move renames a file, or copies it when the two places are on different disks.
func move(from, to string) error {
	err := os.Rename(from, to)
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	temporary := to + ".restore"
	out, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temporary, to)
	}
	if err != nil {
		os.Remove(temporary)
		return err
	}
	return os.Remove(from)
}
