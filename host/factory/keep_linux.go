package factory

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func adopt() error { return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }

func itself() (string, error) { return "/proc/self/exe", nil }

func below(int) (pids []int) {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	own := strconv.Itoa(os.Getpid())
	for _, stat := range stats {
		data, _ := os.ReadFile(stat)
		said := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
		if len(said) < 2 || said[1] != own {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(stat))); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}
