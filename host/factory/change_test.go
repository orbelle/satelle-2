package factory_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAProgramThatIsStillHeldOpenIsAskedAgain(t *testing.T) {
	testutil.Beside(t)
	path := hosttest.Installed(t, "satelle 2.9.2")
	open, err := os.OpenFile(path, os.O_WRONLY, 0)
	hosttest.Must(t, err)
	defer open.Close()
	time.AfterFunc(5*factory.Between, func() { open.Close() })
	if said, err := factory.VersionOf(t.Context(), path); said != "satelle 2.9.2" || err != nil {
		t.Errorf("it says %q, %v", said, err)
	}
}

func TestAProgramThatAnswersLateIsTaken(t *testing.T) {
	testutil.Beside(t)
	for name, script := range map[string]string{
		"it says its version late":       "sleep 3\necho satelle 2.9.2\n",
		"a child of it holds its output": "sleep 0.5 &\necho satelle 2.9.2\n",
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			program := filepath.Join(t.TempDir(), "satelle")
			hosttest.Write(t, program, "#!/bin/sh\n"+script)
			hosttest.Must(t, os.Chmod(program, 0o755))
			if said, err := factory.VersionOf(t.Context(), program); err != nil || said != "satelle 2.9.2" {
				t.Errorf("AC1: it says %q, %v", said, err)
			}
		})
	}
}
