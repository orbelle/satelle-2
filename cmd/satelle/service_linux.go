//go:build linux

package main

import (
	"errors"
	"fmt"
	"os/exec"
)

// userManager says why there is no systemd user manager to install into:
// no systemctl, or systemctl --user show-environment fails.
func userManager() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl is not on PATH")
	}
	if out, err := systemctl("show-environment"); err != nil {
		return fmt.Errorf("systemctl --user show-environment failed (%v): %s", err, out)
	}
	return nil
}
