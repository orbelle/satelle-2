package hosttest

import (
	"os"
	"path/filepath"
	"testing"
)

func Home(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "a home")
	Must(t, os.MkdirAll(dir, 0o755))
	t.Setenv("HOME", dir)
	t.Setenv("STAGE", dir)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("XDG_CONFIG_HOME", "")
	return dir
}

func Calls(dir string) string {
	data, _ := os.ReadFile(filepath.Join(dir, "system", "calls"))
	return string(data)
}
