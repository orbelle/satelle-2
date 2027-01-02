package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestATemporaryFolderIsOnADiskWhenTheOneOfTheServiceIsInMemory(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newSmall(t)
		memory, err := os.MkdirTemp(sharedMemory, "")
		must(t, err)
		t.Cleanup(func() { os.RemoveAll(memory) })
		t.Setenv("TMPDIR", memory)
		place := filepath.Dir(filepath.Dir(w.temporaryOfAStep("sto_disk")))
		if place == memory || liesInMemory(place) || !liesInMemory(memory) {
			t.Errorf("the folder is in %s", place)
		}
	})
}
