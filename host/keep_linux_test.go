package host

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

const (
	findsChildren = "SATELLE_TEST_FINDS_CHILDREN"
	listsNone     = "SATELLE_TEST_LISTS_NO_CHILDREN"
)

func init() {
	if os.Getenv(listsNone) != "" {
		childLists = "/proc/self/task/*/no-children"
	}
	if os.Getenv(findsChildren) != "" {
		if err := findsItsChildren(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

func bytesRead() (before, after int, err error) {
	data, err := os.ReadFile("/proc/thread-self/io")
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
	_, before, err := bytesRead()
	if err != nil {
		return err
	}
	found := below(0)
	after, _, err := bytesRead()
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
	t.Parallel()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), findsChildren+"=1")
	if said, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v: %s", err, said)
	}
}

func TestAProgramRunsAndWhatItLeftIsEndedWhereTheKernelListsNoChildren(t *testing.T) {
	t.Parallel()
	at := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], Keeping, filepath.Join(at, "script-x"+byKeeper), "leave", filepath.Join(at, "left"))
	cmd.Env = append(os.Environ(), listsNone+"=1")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Errorf("the keeper does not end as the program did: %v", err)
	}
	if left := pidsIn(t, filepath.Join(at, "left")); len(left) != 4 || !allDead(left) {
		t.Errorf("something that the program left is not dead: %v", left)
	}
}
