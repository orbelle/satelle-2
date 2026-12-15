package integration

import (
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/gate"
)

// TestMain isolates the integration suite from the user's per-host gate lock
// (D1) so running the suite while a real gate holds ~/.cache/satelle/gate.lock
// never deadlocks.
func TestMain(m *testing.M) {
	lockDir, err := os.MkdirTemp("", "satelle-integration-lock-")
	if err != nil {
		panic(err)
	}
	os.Setenv(gate.LockDirEnv, lockDir)
	code := m.Run()
	os.RemoveAll(lockDir)
	os.Exit(code)
}
