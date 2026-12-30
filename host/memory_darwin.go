package host

import "golang.org/x/sys/unix"

var liesInMemory = func(dir string) bool {
	var s unix.Statfs_t
	return unix.Statfs(dir, &s) == nil && unix.ByteSliceToString(s.Fstypename[:]) == "tmpfs"
}
