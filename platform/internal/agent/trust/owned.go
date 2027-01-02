package trust

import (
	"crypto/rand"
	"os"
	"syscall"
)

// The agent's state folder belongs to the unprivileged network half. When
// root writes there, a network half that was taken over could put a link
// in root's way and have root write to, or hand over, any file of the
// host. So root never follows a link in that folder.

// WriteOwned puts data at path for the user uid, as root would for the
// network half. The file is made under a name that nobody can guess, given
// away through the open file and never by its name, and then moved into
// place, so that it is never half there.
func WriteOwned(path string, data []byte, uid, gid int) error {
	tmp := path + "." + rand.Text() + ".new"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Chown(uid, gid)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		// Moving a name never follows a link at either end.
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// GiveFile hands the file at path to the user uid. It refuses a link, and
// anything but a plain file with one name: a second name could be a file
// from elsewhere on the host.
func GiveFile(path string, uid, gid int) error {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !info.Mode().IsRegular() || ok && stat.Nlink != 1 {
		return &os.PathError{Op: "give", Path: path, Err: syscall.EPERM}
	}
	return file.Chown(uid, gid)
}

// ReadPlain reads the file at path without following a link there.
func ReadPlain(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, &os.PathError{Op: "read", Path: path, Err: syscall.EINVAL}
	}
	data := make([]byte, 1<<20)
	n, err := file.Read(data)
	if err != nil && n == 0 {
		return nil, err
	}
	return data[:n], nil
}
