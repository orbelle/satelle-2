package factory

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var ChildLists = "/proc/%s/task/*/children"

func adopt() error { return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) }

func itself() (string, error) { return "/proc/self/exe", nil }

func Below(int) []int {
	if pids, listed := childrenOf("self"); listed {
		return pids
	}
	return byParent()[os.Getpid()]
}

func childrenOf(process string) (pids []int, listed bool) {
	lists, _ := filepath.Glob(fmt.Sprintf(ChildLists, process))
	for _, list := range lists {
		data, _ := os.ReadFile(list)
		for word := range strings.FieldsSeq(string(data)) {
			if pid, err := strconv.Atoi(word); err == nil {
				pids = append(pids, pid)
			}
		}
	}
	return pids, len(lists) != 0
}

func byParent() map[int][]int {
	all := map[int][]int{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, stat := range stats {
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(stat)))
		if err != nil {
			continue
		}
		if parent, _, err := above(pid); err == nil {
			all[parent] = append(all[parent], pid)
		}
	}
	return all
}

func AllBelow() (pids []int) {
	next, listed := childrenOf("self")
	of := func(pid int) []int {
		children, _ := childrenOf(strconv.Itoa(pid))
		return children
	}
	if !listed {
		all := byParent()
		next = all[os.Getpid()]
		of = func(pid int) []int { return all[pid] }
	}
	seen := map[int]bool{}
	for len(next) != 0 {
		pid := next[0]
		next = next[1:]
		if !seen[pid] {
			seen[pid] = true
			pids = append(pids, pid)
			next = append(next, of(pid)...)
		}
	}
	return pids
}
