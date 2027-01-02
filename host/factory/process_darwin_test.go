package factory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestNothingIsDoneForACallerThatPsDoesNotTell(t *testing.T) {
	bin := t.TempDir()
	ps := filepath.Join(bin, "ps")
	hosttest.Write(t, ps, "#!/bin/sh\nexit 1\n")
	hosttest.Must(t, os.Chmod(ps, 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	_, err := (&factory.Factory{Root: bin}).Caller(t.Context(), "answer")
	hosttest.Holds(t, err, "who asks for this cannot be told")
	hosttest.Write(t, ps, "#!/bin/sh\necho '1 0 1'\n")
	_, err = (&factory.Factory{Root: bin}).Caller(t.Context(), "answer")
	hosttest.Holds(t, err, "ps does not list this process")
}
