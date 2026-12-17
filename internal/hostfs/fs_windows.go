package hostfs

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// A synchronous, exclusive byte-range lock may extend beyond EOF. Every
// writer locks byte zero of the same file until its handle is closed.
func Lock(file *os.File) error {
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

func TryLock(file *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err == windows.ERROR_LOCK_VIOLATION {
		return false, nil
	}
	return err == nil, err
}

func SingleLink(path string, _ os.FileInfo) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}

// Ordinary os.Open prevents replacement of a snapshot while a reader is
// decoding it. Share deletion so readers can finish on the old file.
func OpenSnapshot(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// The source is a flushed, closed temporary file in the target directory.
func Replace(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		// On NTFS an open destination can require POSIX rename semantics.
		// Go's Root.Rename requests those without deleting the old state first.
		if (err == windows.ERROR_ACCESS_DENIED || err == windows.ERROR_SHARING_VIOLATION) && filepath.Dir(from) == filepath.Dir(to) {
			root, openErr := os.OpenRoot(filepath.Dir(to))
			if openErr != nil {
				return openErr
			}
			defer root.Close()
			return root.Rename(filepath.Base(from), filepath.Base(to))
		}
		return &os.LinkError{Op: "replace", Old: from, New: to, Err: err}
	}
	return nil
}

// Windows does not support fsync on a directory handle. State replacement
// requests write-through above; there is no equivalent for links/unlinks.
func SyncDir(string) error { return nil }

// Writable reports whether dir is an existing directory this process may
// create entries in. Windows has no access(2): an existing directory whose
// read-only attribute is clear counts (ACLs are not evaluated).
func Writable(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm()&0o200 != 0
}

func Owner(string) (int, bool) { return 0, false }
