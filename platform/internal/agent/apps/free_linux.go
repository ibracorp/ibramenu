package apps

import "syscall"

// freeBytes returns the space that root can still use in the file system
// of a folder, or -1 if it cannot be told.
func freeBytes(dir string) int64 {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return -1
	}
	return int64(stat.Bfree) * int64(stat.Bsize)
}
