package factory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	runSlice  = "satelle.slice"
	evenSlice = "app-satelle.slice"
)

func ownGroup() (string, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		if group, is := strings.CutPrefix(line, "0::"); is {
			return strings.TrimSpace(group), nil
		}
	}
	return "", errors.New("this machine has no cgroup v2")
}

func confine(ctx context.Context, limit int64) (*confined, error) {
	ctx, cancel := context.WithTimeout(ctx, Answering)
	defer cancel()
	if _, err := ownGroup(); err != nil {
		return nil, err
	}
	off, err := givesNoWay(ctx)
	if err != nil {
		return nil, err
	}
	slice := evenSlice
	if !off {
		slice = runSlice
		if _, err := ofSystem(ctx, "systemctl", "--user", "set-property", "--runtime", slice, "CPUWeight="+lowWeight, "IOWeight="+lowWeight); err != nil {
			return nil, err
		}
	}
	scope, err := asksForScope(ctx, "satelle-run-", slice, "Delegate", "b", "true")
	if err != nil {
		return nil, err
	}
	group := ""
	for filepath.Base(group) != scope {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("systemd did not move this process: %w", ctx.Err())
		}
		Wait(ctx, Between)
		if group, err = ownGroup(); err != nil {
			return nil, err
		}
	}
	return confinedIn(filepath.Join(CgroupDir, group), limit)
}

func confinedIn(dir string, limit int64) (*confined, error) {
	keeper, run := filepath.Join(dir, "keeper"), filepath.Join(dir, "run")
	if err := errors.Join(os.Mkdir(keeper, 0o755), os.Mkdir(run, 0o755)); err != nil {
		return nil, err
	}
	for _, set := range [][2]string{
		{filepath.Join(keeper, "cgroup.procs"), strconv.Itoa(os.Getpid())},
		{filepath.Join(dir, "cgroup.subtree_control"), "+memory"},
		{filepath.Join(run, "memory.max"), strconv.FormatInt(limit, 10)},
		{filepath.Join(run, "memory.swap.max"), "0"},
		{filepath.Join(run, "memory.oom.group"), "1"},
	} {
		if err := setGroup(set[0], set[1]); err != nil {
			return nil, err
		}
	}
	at, err := unix.Open(run, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return &confined{
		enter: func(attr *syscall.SysProcAttr) { attr.UseCgroupFD, attr.CgroupFD = true, at },
		spent: func() bool {
			return hasSeen(filepath.Join(run, "memory.events.local"), "oom") && hasSeen(filepath.Join(run, "memory.events"), "oom_kill")
		},
	}, nil
}

func setGroup(file, value string) error {
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(value)
	return errors.Join(err, f.Close())
}

func hasSeen(file, event string) bool {
	data, _ := os.ReadFile(file)
	for line := range strings.Lines(string(data)) {
		if name, n, _ := strings.Cut(strings.TrimSpace(line), " "); name == event {
			return n != "0"
		}
	}
	return false
}
