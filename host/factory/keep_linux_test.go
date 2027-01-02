package factory_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	findsChildren = "SATELLE_TEST_FINDS_CHILDREN"
	listsNone     = "SATELLE_TEST_LISTS_NO_CHILDREN"
	sharesIt      = "shares-memory"
	sharesBelow   = 400 << 20
)

var listsOfKernel = factory.ChildLists

func init() {
	if os.Getenv(listsNone) != "" {
		factory.ChildLists = "/proc/%s/task/*/no-children"
	}
	if len(os.Args) > 2 && os.Args[1] == sharesIt {
		if err := sharesMemory(os.Args[2], os.Args[3:]); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(3)
	}
	if os.Getenv(findsChildren) != "" {
		if err := findsItsChildren(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

func bytesRead(process string) (before, after int, err error) {
	data, err := os.ReadFile("/proc/" + process + "/io")
	if err == nil {
		_, err = fmt.Sscanf(string(data), "rchar: %d", &before)
	}
	return before, before + len(data), err
}

func findsItsChildren() error {
	runtime.LockOSThread()
	var started []int
	listed := 0
	for range 20 {
		cmd := exec.Command("sleep", "300")
		if err := cmd.Start(); err != nil {
			return err
		}
		defer cmd.Wait()
		defer cmd.Process.Kill()
		started = append(started, cmd.Process.Pid)
		listed += len(fmt.Sprintf("%d ", cmd.Process.Pid))
	}
	_, before, err := bytesRead("thread-self")
	if err != nil {
		return err
	}
	found := factory.Below(0)
	after, _, err := bytesRead("thread-self")
	if err != nil {
		return err
	}
	slices.Sort(started)
	slices.Sort(found)
	if !slices.Equal(started, found) {
		return fmt.Errorf("it started %v and finds %v", started, found)
	}
	if read := after - before; read != listed {
		return fmt.Errorf("it read %d bytes, and the list of its children has %d", read, listed)
	}
	return nil
}

func TestAKeeperFindsItsChildrenWithoutReadingAnyProcess(t *testing.T) {
	testutil.Beside(t)
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), findsChildren+"=1")
	if said, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, said)
	}
}

func TestAProgramRunsAndWhatItLeftIsEndedWhereTheKernelListsNoChildren(t *testing.T) {
	testutil.Beside(t)
	at := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), factory.Patience)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], factory.Keeping, filepath.Join(at, "script-x"+factory.ByKeeper), "leave", filepath.Join(at, "left"))
	cmd.Env = append(os.Environ(), listsNone+"=1")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Errorf("the keeper does not end as the program did: %v", err)
	}
	if left := hosttest.PidsIn(t, filepath.Join(at, "left")); len(left) != 4 || !hosttest.AllDead(left) {
		t.Errorf("something that the program left is not dead: %v", left)
	}
}

func seemsAbove() (seems bool, each string, err error) {
	pids, sum := append(factory.AllBelow(), os.Getpid()), int64(0)
	for _, pid := range pids {
		of, err := factory.Figures(factory.StatusOf(pid), factory.Resident...)
		sum += factory.BytesIn(of)
		each += fmt.Sprintf("\nprocess %d: %d bytes", pid, factory.BytesIn(of))
		if err != nil {
			each += ", " + err.Error()
		}
	}
	if taken := factory.TakenBy(pids, sharesBelow); taken > sharesBelow {
		return false, each, fmt.Errorf("%d bytes are counted, and that is above %d%s", taken, sharesBelow, each)
	}
	return sum > sharesBelow, fmt.Sprintf("%d bytes together, with a limit of %d%s", sum, sharesBelow, each), nil
}

func sharesAbove() error {
	seems, each, err := seemsAbove()
	if err == nil && !seems {
		err = fmt.Errorf("what each process has is not above the limit: %s", each)
	}
	return err
}

func keeperLooks(times int) error {
	_, before, err := bytesRead("self")
	if err != nil {
		return err
	}
	if err := sharesAbove(); err != nil {
		return err
	}
	after, _, err := bytesRead("self")
	if err != nil {
		return err
	}
	keeper := strconv.Itoa(os.Getppid())
	began, _, err := bytesRead(keeper)
	for now := began; err == nil && now-began < times*(after-before); now, _, err = bytesRead(keeper) {
		time.Sleep(factory.Between)
	}
	if err != nil {
		return err
	}
	return sharesAbove()
}

func sharesMemory(pids string, then []string) error {
	const shared, own = 64 << 20, 224 << 20
	if pids == "" {
		if _, err := unix.Mmap(3, 0, shared, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED|unix.MAP_POPULATE); err != nil {
			return err
		}
		fmt.Println("it has it")
		_, err := os.Stdin.Read(make([]byte, 1))
		return err
	}
	if err := unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(unix.SIGKILL), 0, 0, 0); err != nil {
		return err
	}
	if _, err := unix.Mmap(-1, 0, own, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANON|unix.MAP_POPULATE); err != nil {
		return err
	}
	long := slices.Repeat([]string{strings.Repeat("x", 100000)}, 15)
	ends := make(chan error, 5)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for range 4 {
		go func() {
			var err error
			for err == nil && ctx.Err() == nil {
				err = exec.Command("true", long...).Run()
			}
			ends <- err
		}()
	}
	go func() {
		var err error
		for grown := 0; err == nil && ctx.Err() == nil; grown++ {
			if grown < 1<<20 {
				_, err = unix.MmapPtr(-1, 0, nil, uintptr(os.Getpagesize()), unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
			}
			time.Sleep(50 * time.Microsecond)
		}
		ends <- err
	}()
	lists := factory.ChildLists
	factory.ChildLists = listsOfKernel
	for seen := 0; seen < 50 && len(ends) == 0; {
		seems, _, err := seemsAbove()
		if err != nil {
			return err
		}
		if seems {
			seen++
		}
	}
	factory.ChildLists = lists
	cancel()
	for range 5 {
		if err := <-ends; err != nil {
			return err
		}
	}
	debug.FreeOSMemory()
	fd, err := unix.MemfdCreate("shared", unix.MFD_CLOEXEC)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), "shared")
	if err := file.Truncate(shared); err != nil {
		return err
	}
	started := fmt.Sprintln(os.Getpid())
	var sharing []*exec.Cmd
	defer func() { runtime.KeepAlive(sharing) }()
	for range 4 {
		cmd := exec.Command(os.Args[0], sharesIt, "")
		cmd.ExtraFiles = []*os.File{file}
		if _, err := cmd.StdinPipe(); err != nil {
			return err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		if _, err := out.Read(make([]byte, 1)); err != nil {
			return err
		}
		sharing = append(sharing, cmd)
		started += fmt.Sprintln(cmd.Process.Pid)
	}
	if err := os.WriteFile(pids, []byte(started), 0o644); err != nil {
		return err
	}
	if err := keeperLooks(5); err != nil {
		return err
	}
	fmt.Println("all of it")
	if len(then) != 0 {
		return exec.Command("setsid", then...).Run()
	}
	return nil
}

func TestARunIsEndedForWhatItsProcessesTakeTogetherAndNotForWhatTheyShare(t *testing.T) {
	testutil.Beside(t)
	ps, err := exec.LookPath("ps")
	hosttest.Must(t, err)
	for lists, then := range map[string][]string{
		"":  nil,
		"1": {"sh", "-c", `echo $$ >> "$0"; { head -c 300M /dev/zero; sleep 300; } | tail > /dev/null`},
	} {
		at := t.TempDir()
		testutil.Reap(t, at)
		hosttest.Write(t, filepath.Join(at, "ps"), "#!/bin/sh\nmkdir \"$0-has-answered\" || exec sleep 300\nexec "+ps+" \"$@\"\n")
		hosttest.Must(t, os.Chmod(filepath.Join(at, "ps"), 0o755))
		pids, kept := filepath.Join(at, "pids"), filepath.Join(at, "script-x"+factory.ByKeeper)
		if then != nil {
			then = append(then, pids)
		}
		cmd := exec.Command(os.Args[0], append([]string{factory.Keeping, fmt.Sprintf("%s%d", factory.OfMemory, sharesBelow), kept, os.Args[0], sharesIt, pids}, then...)...)
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool {
			return strings.HasPrefix(e, "XDG_RUNTIME_DIR=") || strings.HasPrefix(e, "DBUS_")
		}), listsNone+"="+lists, "PATH="+at+":"+os.Getenv("PATH"))
		p := testutil.Start(t, cmd)
		testutil.Await(t, fmt.Sprintf("the run with %v ends", then), p.Ended, p.Said)
		err, said := p.Wait(), p.Said()
		code, spent, started := 3, int64(0), 5
		if then != nil {
			code, spent, started = factory.Signals+9, sharesBelow, 6
		}
		if got := cmd.ProcessState.ExitCode(); got != code || factory.SpentIn(kept) != spent || said != "all of it\n" {
			t.Errorf("with %v it ends with %d and not %d (%v), spent %d and said %q", then, got, code, err, factory.SpentIn(kept), said)
		}
		ran := hosttest.PidsIn(t, pids)
		if len(ran) != started {
			t.Errorf("with %v it started %v, and not %d processes", then, ran, started)
		}
		if !hosttest.AllDead(ran) {
			t.Errorf("with %v something is not dead: %v", then, ran)
		}
	}
}
