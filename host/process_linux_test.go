package host

import (
	"path/filepath"
	"testing"
)

func TestNothingIsDoneForACallerWhoseProcessCannotBeRead(t *testing.T) {
	was := statOf
	t.Cleanup(func() { statOf = was })
	root := t.TempDir()
	for _, text := range []string{"", "1 (satelle) S"} {
		file := filepath.Join(root, "stat")
		if text != "" {
			write(t, file, text)
		}
		statOf = file + "%.0d"
		_, err := (&Factory{Root: root}).Caller(t.Context(), "answer")
		holds(t, err, "who asks for this cannot be told")
	}
}
