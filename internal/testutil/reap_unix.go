//go:build unix

package testutil

import (
	"os/exec"
	"syscall"
)

func ownGroup() int { return syscall.Getpgrp() }

func killGroup(pgid int) { _ = syscall.Kill(-pgid, syscall.SIGKILL) }

func killProcess(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) }

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
