// Package testutil supplies platform-native disposable paths for real I/O tests.
package testutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TempDir retains testing's automatic cleanup, but uses the real location of
// a system temp directory (e.g. macOS /var -> /private/var). Never relax
// the production rule against symlinked forge and adoption bindings. Every
// process that names the directory is stopped before it is removed (Reap).
func TempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	Reap(t, dir)
	return dir
}

func DropLeftFolders(t testing.TB, dir string) {
	t.Cleanup(func() {
		links, _ := filepath.Glob(filepath.Join(dir, "*", ".satelle", "runtime", "temporary", "*"))
		for _, link := range links {
			if left, err := os.Readlink(link); err == nil {
				os.RemoveAll(left)
			}
		}
	})
}

func Executable(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}
