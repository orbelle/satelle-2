//go:build linux || darwin

package gate

import (
	"os"
	"os/exec"
	"syscall"
)

func tryLock(f *os.File) (bool, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		return false, nil
	}
	return err == nil, err
}

func commandGroup(cmd *exec.Cmd) {
	// Terminate the check's children too, not just the shell waiting for them.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// Even a successful shell can leave children holding files or output pipes.
func finishGroup(cmd *exec.Cmd) { _ = cmd.Cancel() }
