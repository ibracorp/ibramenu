//go:build !linux

package apps

// freeBytes cannot tell on this system. The agent only runs on Linux.
func freeBytes(string) int64 { return -1 }
