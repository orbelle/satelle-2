package agentcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// AC8: the registry and the non-live checks build for macOS and vet for
// Windows (they hold no process-group or shell code), and docs/PLATFORMS.md
// says what differs from 1.x by OS.
func TestPlatforms(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-builds")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go toolchain on PATH")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		goos string
		args []string
	}{
		{"darwin", []string{"build", "-o", os.DevNull, "./..."}},
		{"windows", []string{"vet", "./agentcheck"}},
	} {
		cmd := exec.Command(goBin, c.args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOOS="+c.goos, "GOARCH=amd64", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("AC8: GOOS=%s go %s: %v\n%s", c.goos, strings.Join(c.args, " "), err, out)
		}
	}
	doc, err := os.ReadFile(filepath.Join(root, "docs", "PLATFORMS.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"satelle doctor --agents [--live]", "Supported now", "to be proven on a Mac",
		"PATHEXT", "`.exe`, `.cmd`", "killed only the process", "no `/bin/sh` session gate", "never installs"} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("AC8: docs/PLATFORMS.md lacks %q", want)
		}
	}
}
