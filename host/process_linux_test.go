package host

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestNothingIsDoneForACallerWhoseProcessCannotBeRead(t *testing.T) {
	was := statOf
	t.Cleanup(func() { statOf = was })
	root := t.TempDir()
	statOf = filepath.Join(root, "%d")
	_, err := (&Factory{Root: root}).Caller(t.Context(), "answer")
	holds(t, err, "who asks for this cannot be told")
	write(t, filepath.Join(root, strconv.Itoa(os.Getpid())), "1 (satelle) S")
	_, err = (&Factory{Root: root}).Caller(t.Context(), "answer")
	holds(t, err, "its stat is cut off")
}
