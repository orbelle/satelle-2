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

func isWell(t *testing.T, s factory.Start, want string, well bool) {
	t.Helper()
	if phase, is := s.Well(); phase != want || is != well {
		t.Errorf("it is %q and well %v, and not %q and %v", phase, is, want, well)
	}
}

func TestEachStepOfTheStartHasItsPhaseAndKeepsItsFaultToItself(t *testing.T) {
	hosttest.AtHome(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	s := factory.Start{Root: t.TempDir()}
	hosttest.Must(t, s.Forget())
	isWell(t, s, factory.SigningIn, true)
	for step, phase := range map[string]string{factory.StepSignIn: "signing in", factory.StepBring: "cloning", factory.StepJoin: "joining", factory.StepEquip: "installing"} {
		hosttest.Must(t, factory.Starting{Step: step, Fault: "https://git.example/factory.git refused the-secret"}.Keep())
		isWell(t, s, phase, true)
	}
	hosttest.Must(t, os.MkdirAll(filepath.Dir(s.PulseFile()), 0o755))
	hosttest.Must(t, factory.Pulse{Out: true}.Keep(s.PulseFile()))
	hosttest.Must(t, factory.Starting{Step: factory.StepBring}.Keep())
	isWell(t, s, "cloning", true)
	hosttest.Must(t, s.Forget())
	isWell(t, s, "signing in", true)
}

func TestAWorkerWhoseServeStandsStillIsNotWell(t *testing.T) {
	testutil.Beside(t)
	s := factory.Start{Root: t.TempDir()}
	hosttest.Must(t, os.MkdirAll(filepath.Dir(s.PulseFile()), 0o755))
	for ago, want := range map[time.Duration]string{9 * time.Minute: "working", 11 * time.Minute: "standing still"} {
		hosttest.Must(t, factory.Pulse{}.Keep(s.PulseFile()))
		then := time.Now().Add(-ago)
		hosttest.Must(t, os.Chtimes(s.PulseFile(), then, then))
		isWell(t, s, want, want == "working")
	}
}
