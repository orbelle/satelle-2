package host_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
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

func TestAStartedWorkerIsNotWellOnceItsSignInIsRefused(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	person := s.Member(w, false)
	_, err := person.Join(t.Context(), person.Server, "")
	hosttest.Must(t, err)
	at := w.Clone()
	m, b := s.ForWork(at)
	_, err = m.Join(t.Context(), m.Server, "")
	hosttest.Must(t, err)
	at.Starts(factory.Begun{})
	m.ServeNow()
	m.Says("this machine is prime under number")
	start := factory.Start{Root: m.Root}
	m.Until("it is well and works", func() bool { phase, well := start.Well(); return phase == "working" && well })
	hosttest.Revokes(t, b, m.Server)
	m.Until("it is signed out and not well", func() bool { phase, well := start.Well(); return phase == "signed out" && !well })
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
