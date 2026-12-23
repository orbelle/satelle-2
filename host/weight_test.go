package host

import "testing"

func TestGiveWayIsRefusedOutsideLinux(t *testing.T) {
	dir := home(t)
	for _, way := range []string{GiveWayOn, GiveWayOff} {
		did, err := install(t.Context(), launchd{}, false, way)
		holds(t, err, "for Linux only")
		if path, _, _ := (launchd{}).define(t.Context(), ""); len(did) != 0 || exists(path) || calls(dir) != "" {
			t.Errorf("a refused %s did %v:\n%s", way, did, calls(dir))
		}
	}
}
