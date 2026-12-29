package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAProgramThatItsUserCannotChangeIsNamed(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can change every program")
	}
	const theirs = "/bin/sh"
	holds(t, hides(theirs), theirs+": operation not permitted")
	own := filepath.Join(t.TempDir(), "own")
	write(t, own, "a program")
	must(t, os.Chmod(own, 0o750))
	must(t, hides(own))
	if about, err := os.Stat(own); err != nil || about.Mode() != 0o750 {
		t.Errorf("its mode is %v, %v", about.Mode(), err)
	}
}
