package driver

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
)

type member struct {
	pid     int
	command string
}

func sessionMembers(group int) ([]member, bool) {
	if group <= 0 {
		return nil, false
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, false
	}
	var out []member
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		lp, rp := bytes.IndexByte(stat, '('), bytes.LastIndexByte(stat, ')')
		if lp < 0 || rp < lp {
			continue
		}
		fields := strings.Fields(string(stat[rp+1:]))
		if len(fields) < 4 || fields[0] == "Z" || fields[0] == "X" {
			continue
		}
		pgrp, _ := strconv.Atoi(fields[2])
		sid, _ := strconv.Atoi(fields[3])
		if pgrp == group || sid == group {
			out = append(out, member{pid: pid, command: string(stat[lp+1 : rp])})
		}
	}
	return out, true
}

func reapSession(ctx context.Context, group int) (state, []string) {
	seen := map[int]string{}
	var order []int
	signal := func(sig syscall.Signal) {
		members, _ := sessionMembers(group)
		for _, m := range members {
			if _, ok := seen[m.pid]; !ok {
				seen[m.pid] = m.command
				order = append(order, m.pid)
			}
		}
		_ = syscall.Kill(-group, sig)
		for _, m := range members {
			_ = syscall.Kill(m.pid, sig)
		}
	}
	get := func() state {
		members, known := sessionMembers(group)
		switch {
		case !known:
			return groupState(group)
		case len(members) > 0:
			return live
		}
		return absent
	}
	ended := func() []string {
		var names []string
		for _, pid := range order {
			names = append(names, seen[pid])
		}
		return names
	}
	if s := get(); s != live {
		return s, nil
	}
	signal(syscall.SIGTERM)
	if s := settle(ctx, get); s != live {
		return s, ended()
	}
	signal(syscall.SIGKILL)
	return settle(ctx, get), ended()
}
