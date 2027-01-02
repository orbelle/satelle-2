package factory

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func Ancestors(of int) ([]int, error) {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,pgid=").Output()
	if err != nil {
		return nil, fmt.Errorf("the processes of this machine cannot be read: %w", err)
	}
	type entry struct{ parent, group int }
	table := map[int]entry{}
	for line := range strings.Lines(string(out)) {
		if v := strings.Fields(line); len(v) == 3 {
			pid, _ := strconv.Atoi(v[0])
			parent, _ := strconv.Atoi(v[1])
			group, _ := strconv.Atoi(v[2])
			table[pid] = entry{parent, group}
		}
	}
	if _, ok := table[of]; !ok {
		return nil, errors.New("ps does not list this process")
	}
	var ids []int
	for at := of; at > 1 && len(ids) < 1000; at = table[at].parent {
		ids = append(ids, at, table[at].group)
	}
	return ids, nil
}
