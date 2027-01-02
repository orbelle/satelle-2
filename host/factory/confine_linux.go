package factory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	runSlice  = "satelle.slice"
	evenSlice = "app-satelle.slice"

	fastest   = 16 << 30
	seldom    = 250 * time.Millisecond
	perSecond = 100
)

var (
	SharesOf = "/proc/%s/smaps_rollup"
	shares   = []string{"Pss_Anon", "Pss_Shmem", "SwapPss"}
	Resident = []string{"RssAnon", "RssShmem", "VmSwap"}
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

func counting(limit int64) (*confined, error) {
	if _, err := Figures(fmt.Sprintf(SharesOf, "self"), shares...); err != nil {
		return nil, err
	}
	var above atomic.Bool
	return &confined{
		enter: func(*syscall.SysProcAttr) {},
		spent: above.Load,
		watch: func() {
			for {
				began := time.Now()
				left := limit - TakenBy(AllBelow(), limit)
				if left < 0 {
					above.Store(true)
				}
				if above.Load() {
					for _, pid := range AllBelow() {
						syscall.Kill(pid, syscall.SIGKILL)
					}
				}
				rest := time.Duration(min(float64(left)/fastest, seldom.Seconds()) * float64(time.Second))
				time.Sleep(max(rest, Between, time.Since(began)))
			}
		},
	}, nil
}

func TakenBy(pids []int, limit int64) (sum int64) {
	for _, pid := range pids {
		of, _ := Figures(StatusOf(pid), Resident...)
		sum += BytesIn(of)
	}
	if sum <= limit {
		return sum
	}
	sum = 0
	for _, pid := range pids {
		if isInItsParent(pid) {
			continue
		}
		of, err := Figures(fmt.Sprintf(SharesOf, strconv.Itoa(pid)), shares...)
		if err != nil {
			of, _ = Figures(StatusOf(pid), Resident...)
		}
		sum += BytesIn(of)
	}
	return sum
}

func BytesIn(kilobytes []int64) (sum int64) {
	for _, n := range kilobytes {
		sum += n << 10
	}
	return sum
}

func StatusOf(pid int) string { return fmt.Sprintf("/proc/%d/status", pid) }

func isInItsParent(pid int) bool {
	parent, _, err := above(pid)
	if err != nil {
		return false
	}
	before, first := Figures(StatusOf(parent), "VmSize")
	own, second := Figures(StatusOf(pid), "VmSize")
	after, third := Figures(StatusOf(parent), "VmSize")
	if errors.Join(first, second, third) != nil {
		return false
	}
	return min(before[0], after[0]) <= own[0] && own[0] <= max(before[0], after[0]) && ageOf(pid) < seldom
}

func ageOf(pid int) time.Duration {
	data, _ := os.ReadFile(fmt.Sprintf(StatOf, pid))
	said := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
	var now unix.Timespec
	if len(said) < 20 || unix.ClockGettime(unix.CLOCK_BOOTTIME, &now) != nil {
		return seldom
	}
	began, err := strconv.ParseInt(said[19], 10, 64)
	if err != nil {
		return seldom
	}
	return time.Duration(now.Nano()) - time.Duration(began)*(time.Second/perSecond)
}

func Figures(file string, names ...string) ([]int64, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	said := map[string]string{}
	for line := range strings.Lines(string(data)) {
		name, value, _ := strings.Cut(line, ":")
		said[name] = value
	}
	found := make([]int64, len(names))
	for i, name := range names {
		value, _, _ := strings.Cut(strings.TrimSpace(said[name]), " ")
		if found[i], err = strconv.ParseInt(value, 10, 64); err != nil {
			return nil, fmt.Errorf("%s has no %s", file, name)
		}
	}
	return found, nil
}
