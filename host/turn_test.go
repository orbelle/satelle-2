package host

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestACommandWaitsInTheFactoryWhenTheFolderOfTheUserCannotBeUsed(t *testing.T) {
	w := newKept(t)
	file := filepath.Join(t.TempDir(), "in the way")
	write(t, file, "x")
	t.Setenv("XDG_CONFIG_HOME", file)
	done, err := w.takesTurn(t.Context())
	must(t, err)
	ctx, end := context.WithTimeout(t.Context(), time.Second)
	defer end()
	if _, err := Read(w.Root, &Opener{Form: "mine", Ends: ctx}); !errors.Is(err, ErrEnded) {
		t.Errorf("while another command has the turn, it gets %v", err)
	}
	done()
	w.readsLikeTheLedger("mine")
}
