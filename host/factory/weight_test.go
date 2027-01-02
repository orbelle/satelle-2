package factory_test

import (
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestGiveWayIsRefusedOutsideLinux(t *testing.T) {
	dir := hosttest.Home(t)
	for _, way := range []string{factory.GiveWayOn, factory.GiveWayOff} {
		did, err := factory.InstallOn(t.Context(), factory.Launchd{}, false, way)
		hosttest.Holds(t, err, "for Linux only")
		if path, _, _ := (factory.Launchd{}).Define(t.Context(), ""); len(did) != 0 || factory.Exists(path) || hosttest.Calls(dir) != "" {
			t.Errorf("a refused %s did %v:\n%s", way, did, hosttest.Calls(dir))
		}
	}
}
