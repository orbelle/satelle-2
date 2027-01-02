package factory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	Keeping  = "keep"
	ByKeeper = ".kept"
	unkept   = 75
	Signals  = 128
)

type keeper struct {
	program int
	code    int
	over    bool
	killed  bool
}

func Keep(args []string) int {
	limit := int64(0)
	if text, is := strings.CutPrefix(args[0], OfMemory); is {
		limit, _ = strconv.ParseInt(text, 10, 64)
		args = args[1:]
	}
	if args[0] == onlyTries {
		return tries(limit)
	}
	ending, children := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(ending, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	signal.Notify(children, syscall.SIGCHLD)
	err := adopt()
	if err == nil {
		err = Register(args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "it cannot be registered:", err)
		return unkept
	}
	var held *confined
	if limit != 0 {
		if held, err = confine(context.Background(), limit); err != nil {
			held, _ = counting(limit)
		}
	}
	if len(ending) != 0 {
		return Signals + int(syscall.SIGTERM)
	}
	if strings.HasPrefix(filepath.Base(args[0]), OfAgent+"-") {
		runtime.LockOSThread()
		Apart()
	}
	cmd, err := begins(args[1:], held)
	if err != nil && held != nil && held.watch == nil {
		held, _ = counting(limit)
		cmd, err = begins(args[1:], held)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "it cannot be started:", err)
		return unkept
	}
	if held != nil && held.watch != nil {
		go held.watch()
	}
	k := &keeper{program: cmd.Process.Pid, code: Signals + int(syscall.SIGKILL)}
	stopped := false
	for k.reap() && !k.over {
		select {
		case <-ending:
			k.over, stopped = true, true
		case <-children:
		}
	}
	if k.killed && held != nil && !stopped && len(ending) == 0 && held.spent() {
		if err := spends(args[0], limit); err != nil {
			fmt.Fprintln(os.Stderr, "that its limit of memory ended it cannot be registered:", err)
		}
	}
	for {
		may := k.sweep()
		if !k.reap() || !may {
			return k.code
		}
		time.Sleep(Between)
	}
}

func begins(args []string, held *confined) (*exec.Cmd, error) {
	cmd := exec.Command("/bin/sh", append([]string{"-c", `exec "$@"`, "sh"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if held != nil {
		held.enter(cmd.SysProcAttr)
	}
	return cmd, cmd.Start()
}

func tries(limit int64) int {
	held, err := confine(context.Background(), limit)
	if err == nil {
		var cmd *exec.Cmd
		if cmd, err = begins([]string{"true"}, held); err == nil {
			err = cmd.Wait()
		}
	}
	if err != nil {
		_, also := counting(limit)
		if also == nil {
			return 0
		}
		if !errors.Is(err, also) {
			err = fmt.Errorf("%w; %w", err, also)
		}
		fmt.Fprintln(os.Stderr, err)
		return unkept
	}
	return 0
}

func Register(file string) error {
	began := BeganAt(os.Getpid())
	if began == "" {
		return errors.New("when this process began cannot be read")
	}
	return replaces(file, fmt.Sprintf("%d\n%s\n", os.Getpid(), began))
}

func spends(file string, limit int64) error {
	registered, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return replaces(file, string(registered)+fmt.Sprintln(limit))
}

func replaces(file, text string) error {
	if err := WriteFile(file+".part", text); err != nil {
		return err
	}
	return os.Rename(file+".part", file)
}

func (k *keeper) reap() (left bool) {
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil)
		switch {
		case errors.Is(err, syscall.EINTR):
		case err != nil:
			return false
		case pid == 0:
			return true
		case pid == k.program:
			k.over, k.code, k.killed = true, status.ExitStatus(), status.Signal() == syscall.SIGKILL
			if status.Signaled() {
				k.code = Signals + int(status.Signal())
			}
		}
	}
}

func (k *keeper) sweep() (may bool) {
	pids := Below(k.program)
	may = len(pids) == 0
	for _, pid := range pids {
		may = !errors.Is(syscall.Kill(pid, syscall.SIGKILL), syscall.EPERM) || may
	}
	return may
}

func isKept(file string) bool { return strings.HasSuffix(strings.TrimSuffix(file, ".part"), ByKeeper) }
