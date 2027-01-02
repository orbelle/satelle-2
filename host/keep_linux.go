package host

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var childLists = "/proc/self/task/*/children"

func adopt() error { return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }

func itself() (string, error) { return "/proc/self/exe", nil }

func below(int) (pids []int) {
	lists, _ := filepath.Glob(childLists)
	if len(lists) == 0 {
		return amongAll()
	}
	for _, list := range lists {
		data, _ := os.ReadFile(list)
		for word := range strings.FieldsSeq(string(data)) {
			if pid, err := strconv.Atoi(word); err == nil {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}

func amongAll() (pids []int) {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, stat := range stats {
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(stat)))
		if err != nil {
			continue
		}
		if parent, _, err := above(pid); err == nil && parent == os.Getpid() {
			pids = append(pids, pid)
		}
	}
	return pids
}
