package factory_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestNothingIsDoneForACallerWhoseProcessCannotBeRead(t *testing.T) {
	was := factory.StatOf
	t.Cleanup(func() { factory.StatOf = was })
	root := t.TempDir()
	factory.StatOf = filepath.Join(root, "%d")
	_, err := (&factory.Factory{Root: root}).Caller(t.Context(), "answer")
	hosttest.Holds(t, err, "who asks for this cannot be told")
	hosttest.Write(t, filepath.Join(root, strconv.Itoa(os.Getpid())), "1 (satelle) S")
	_, err = (&factory.Factory{Root: root}).Caller(t.Context(), "answer")
	hosttest.Holds(t, err, "its stat is cut off")
}
