package integration

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (x *driverFixture) pressure(t *testing.T, dir, cpu string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "cpu"), "some avg10=1.00 avg60="+cpu+" avg300=1.00 total=100\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n")
	writeFile(t, filepath.Join(x.project, "host.local.toml"), "[driver]\npressure_dir = \""+dir+"\"\npressure = { cpu = 30.0 }\n")
}

func gateResultsAfter(s *factory.State, from int, id, station string) int {
	n := 0
	for _, e := range s.Events[from:] {
		if e.Subject == id && e.Station == station && e.Operation == factory.OpGateResult {
			n++
		}
	}
	return n
}

func TestAC1AC2AHostAboveItsPressureLimitStartsNoNewSessionWhileItsGatesStillRun(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	a := x.story(t, "first", "")
	x.until(t, 6, func(s *factory.State) bool { return claimsOf(s, a) > 0 })
	s := snapshotOf(t, x.project)
	if s.Items[a].Station != "code" && s.Items[a].Station != "unit" {
		t.Fatalf("the first story is at %s, not yet through unit", s.Items[a].Station)
	}
	dir := testutil.TempDir(t)
	x.pressure(t, dir, "50.00")
	from := len(s.Events)
	b := x.story(t, "second", "")

	s, log := x.until(t, 6, atJudge(a))
	log += x.serve(t)
	s = snapshotOf(t, x.project)
	if n := gateResultsAfter(s, from, a, "unit"); n == 0 {
		t.Fatalf("AC2: no unit gate ran for %s while the host was above its pressure limit\n%s", a, log)
	}
	if n := claimsOf(s, b); n != 0 {
		t.Fatalf("AC1: %s was claimed %d time(s) while the host was above its pressure limit\n%s", b, n, log)
	}
	if want := "starts no new performer session: cpu pressure some avg60 50.00 is above its limit 30"; !strings.Contains(log, want) {
		t.Fatalf("AC1: serve does not log %q:\n%s", want, log)
	}

	x.pressure(t, dir, "5.00")
	x.until(t, 4, func(s *factory.State) bool { return claimsOf(s, b) > 0 })
}
