//go:build !linux

package main

import (
	"fmt"
	"runtime"
)

// userManager: satelle service installs systemd user units, on Linux only
// so far (macOS launch agents: service-05).
func userManager() error {
	return fmt.Errorf("satelle service installs systemd user units, on Linux only; %s is not supported yet", runtime.GOOS)
}
