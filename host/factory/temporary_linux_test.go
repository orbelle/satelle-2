package factory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestATemporaryFolderIsOnADiskWhenTheOneOfTheServiceIsInMemory(t *testing.T) {
	w := hosttest.NewSmall(t)
	memory, err := os.MkdirTemp(factory.SharedMemory, "")
	hosttest.Must(t, err)
	t.Cleanup(func() { os.RemoveAll(memory) })
	t.Setenv("TMPDIR", memory)
	place := filepath.Dir(filepath.Dir(w.TemporaryOfAStep("sto_disk")))
	if place == memory || factory.LiesInMemory(place) || !factory.LiesInMemory(memory) {
		t.Errorf("the folder is in %s", place)
	}
}
