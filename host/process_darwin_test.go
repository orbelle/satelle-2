package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNothingIsDoneForACallerThatPsDoesNotTell(t *testing.T) {
	bin := t.TempDir()
	ps := filepath.Join(bin, "ps")
	write(t, ps, "#!/bin/sh\nexit 1\n")
	must(t, os.Chmod(ps, 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	_, err := (&Factory{Root: bin}).Caller(t.Context(), "answer")
	holds(t, err, "who asks for this cannot be told")
	write(t, ps, "#!/bin/sh\necho '1 0 1'\n")
	_, err = (&Factory{Root: bin}).Caller(t.Context(), "answer")
	holds(t, err, "ps does not list this process")
}
