package host

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	Keeping  = "keep"
	byKeeper = ".kept"
	unkept   = 75
	signals  = 128
)

type keeper struct {
	program int
	code    int
	over    bool
}

func Keep(args []string) int {
	ending, children := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(ending, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	signal.Notify(children, syscall.SIGCHLD)
	err := adopt()
	if err == nil {
		err = register(args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "it cannot be registered:", err)
		return unkept
	}
	if len(ending) != 0 {
		return signals + int(syscall.SIGTERM)
	}
	cmd := exec.Command("/bin/sh", append([]string{"-c", `exec "$@"`, "sh"}, args[1:]...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if strings.HasPrefix(filepath.Base(args[0]), ofAgent+"-") {
		runtime.LockOSThread()
		Apart()
	}
	if err = cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "it cannot be started:", err)
		return unkept
	}
	k := &keeper{program: cmd.Process.Pid, code: signals + int(syscall.SIGKILL)}
	for k.reap() && !k.over {
		select {
		case <-ending:
			k.over = true
		case <-children:
		}
	}
	for {
		may := k.sweep()
		if !k.reap() || !may {
			return k.code
		}
		time.Sleep(between)
	}
}

func register(file string) error {
	began := beganAt(os.Getpid())
	if began == "" {
		return errors.New("when this process began cannot be read")
	}
	if err := os.WriteFile(file+".part", fmt.Appendf(nil, "%d\n%s\n", os.Getpid(), began), 0o600); err != nil {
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
			k.over, k.code = true, status.ExitStatus()
			if status.Signaled() {
				k.code = signals + int(status.Signal())
			}
		}
	}
}

func (k *keeper) sweep() (may bool) {
	pids := below(k.program)
	may = len(pids) == 0
	for _, pid := range pids {
		may = !errors.Is(syscall.Kill(pid, syscall.SIGKILL), syscall.EPERM) || may
	}
	return may
}

func isKept(file string) bool { return strings.HasSuffix(strings.TrimSuffix(file, ".part"), byKeeper) }
