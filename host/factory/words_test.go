package factory_test

import (
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAWordWhoseScriptIsNotThereIsRefused(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "offers.toml"), "[offers]\ntag = \"needs\"\nscripts = { kiln = \"has-kiln\" }\n")
	refused := func(want string) {
		t.Helper()
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, want)
	}
	refused(`offers.toml: offers.scripts.kiln names script "has-kiln", and scripts/ does not hold it`)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "has-kiln"), hosttest.KilnIsThere)
	refused(`offers.toml: offers.scripts.kiln names script "has-kiln", which is not executable`)
}
