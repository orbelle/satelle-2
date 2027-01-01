package hosttest

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func PidsIn(t *testing.T, file string) (pids []int) {
	t.Helper()
	for word := range strings.FieldsSeq(Read(t, filepath.Dir(file), filepath.Base(file))) {
		pid, err := strconv.Atoi(word)
		Must(t, err)
		pids = append(pids, pid)
	}
	if len(pids) == 0 {
		t.Fatalf("%s names no program", file)
	}
	t.Cleanup(func() {
		for _, pid := range pids {
			if !Dead(pid) {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return pids
}

func AllDead(pids []int) bool {
	return !slices.ContainsFunc(pids, func(pid int) bool { return !Dead(pid) })
}
