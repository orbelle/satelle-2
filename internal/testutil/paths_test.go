package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestExecutablePath(t *testing.T) {
	dir := TempDir(t)
	name := Executable(dir, "tool")
	if filepath.Dir(name) != dir {
		t.Fatal(name)
	}
	if err := os.WriteFile(name, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(name); err != nil {
		t.Fatal(err)
	}
}
