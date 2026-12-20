package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

// guardDir holds the systemctl and loginctl every test finds first on PATH
// unless it puts its own fake ahead: they refuse, so no test reaches the
// real user manager (AC10, as satelle 1.x's internal/cli guard).
var guardDir string

const actChild = "SATELLE_TEST_ACT_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(actChild) == "1" {
		os.Exit(runAsSatelle())
	}
	if dir := os.Getenv(serveStandIn); dir != "" {
		os.Exit(runStandInServe(dir))
	}
	os.Exit(runGuarded(m))
}

func runAsSatelle() int {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "satelle:", err)
		return 1
	}
	return 0
}

func runGuarded(m *testing.M) int {
	if err := testutil.DisableGitFsync(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	os.Unsetenv("XDG_RUNTIME_DIR")
	os.Unsetenv("DBUS_SESSION_BUS_ADDRESS")
	for _, marker := range agentSessionMarkers {
		os.Unsetenv(marker)
	}
	dir, err := os.MkdirTemp("", "satelle-guard-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{"systemctl", "loginctl"} {
		script := "#!/bin/sh\necho \"" + name + " is refused in tests: put a fake " + name + " on PATH\" >&2\nexit 97\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	guardDir = dir
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return testutil.Main(m)
}
