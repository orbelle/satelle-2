package host

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func adopt() error {
	if _, err := os.Stat("/proc/thread-self/children"); err != nil {
		return err
	}
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

func itself() (string, error) { return "/proc/self/exe", nil }

func below(int) (pids []int) {
	threads, _ := filepath.Glob("/proc/self/task/*/children")
	for _, thread := range threads {
		data, _ := os.ReadFile(thread)
		for word := range strings.FieldsSeq(string(data)) {
			if pid, err := strconv.Atoi(word); err == nil {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}
