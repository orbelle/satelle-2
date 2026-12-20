//go:build unix

package driver

import (
	"os"
	"syscall"
)

func singleLink(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return !ok || st.Nlink <= 1
}
