package host_test

import (
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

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
