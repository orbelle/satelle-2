//go:build !unix

package testutil

import (
	"os"
	"os/exec"
)

func ownGroup() int { return 0 }

func killGroup(int) {}

func killProcess(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func detach(*exec.Cmd) {}
