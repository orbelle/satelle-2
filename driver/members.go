package driver

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

type member struct {
	pid     int
	command string
}

type procEntry struct {
	member
	state     string
	pgrp, sid int
}

func readProc(pid int) (procEntry, error) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return procEntry{}, err
	}
	lp, rp := bytes.IndexByte(stat, '('), bytes.LastIndexByte(stat, ')')
	if lp < 0 || rp < lp {
		return procEntry{}, errUnreadableStat
	}
	fields := strings.Fields(string(stat[rp+1:]))
	if len(fields) < 4 {
		return procEntry{}, errUnreadableStat
	}
	pgrp, _ := strconv.Atoi(fields[2])
	sid, _ := strconv.Atoi(fields[3])
	return procEntry{member: member{pid: pid, command: string(stat[lp+1 : rp])}, state: fields[0], pgrp: pgrp, sid: sid}, nil
}

var errUnreadableStat = errors.New("unreadable /proc stat")

func (e procEntry) gone() bool { return e.state == "Z" || e.state == "X" }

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
		p, err := readProc(pid)
		if err != nil || p.gone() {
			continue
		}
		if p.pgrp == group || p.sid == group {
			out = append(out, p.member)
		}
	}
	return out, true
}

func sessionState(group int) state {
	members, known := sessionMembers(group)
	switch {
	case !known:
		return groupState(group)
	case len(members) > 0:
		return live
	}
	return absent
}

func leaderState(group int) state {
	if group <= 0 {
		return unknown
	}
	p, err := readProc(group)
	switch {
	case err == nil && (p.gone() || (p.pgrp != group && p.sid != group)):
		return absent
	case err == nil:
		return live
	case errors.Is(err, fs.ErrNotExist) && procMounted():
		return absent
	}
	return groupState(group)
}

func procMounted() bool {
	_, err := os.Stat("/proc/self/stat")
	return err == nil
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
	get := func() state { return sessionState(group) }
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
