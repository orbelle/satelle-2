//go:build linux || darwin

// Package hostfs isolates the single-host ledger's OS-specific operations.
package hostfs

import (
	"os"
	"syscall"
)

// Lock holds the stable lock file until the caller closes it.
func Lock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
}

func OpenSnapshot(path string) (*os.File, error) { return os.Open(path) }

func Replace(from, to string) error { return os.Rename(from, to) }

func SyncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return syscall.Fsync(int(dir.Fd()))
}
