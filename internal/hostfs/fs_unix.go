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

// TryLock lets a bounded replica refresh skip a busy network writer.
func TryLock(file *os.File) (bool, error) {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		return false, nil
	}
	return err == nil, err
}

func OpenSnapshot(path string) (*os.File, error) { return os.Open(path) }

func SingleLink(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

func Replace(from, to string) error { return os.Rename(from, to) }

func SyncDir(path string) error {
	if Throwaway() {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return syscall.Fsync(int(dir.Fd()))
}

// Writable reports whether this process may create entries in the existing
// directory dir, asking the kernel (access(2)) without writing anything.
func Writable(dir string) bool {
	return syscall.Access(dir, 0x2) == nil // W_OK
}

func Owner(path string) (int, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Uid), true
}
