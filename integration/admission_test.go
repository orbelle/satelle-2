package integration

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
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

// sto_69e4c958 AC3: above its pressure limit a host also holds new gate
// runs (no other host can run them here), naming the wait on the item for
// satelle status; under it again the gates run and new sessions start.
func TestAC1AC2AHostAboveItsPressureLimitStartsNoNewSessionAndHoldsNewGateRuns(t *testing.T) {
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

	const held = "is over its pressure limit (cpu 30): new gate runs wait until it is under it"
	s, log := x.until(t, 6, func(s *factory.State) bool {
		w := s.Items[a].CheckWait
		return w != nil && strings.Contains(w.Reason(), held)
	})
	log += x.serve(t)
	s = snapshotOf(t, x.project)
	if n := gateResultsAfter(s, from, a, "unit"); n != 0 {
		t.Fatalf("AC3: %d unit gate result(s) for %s while the host was above its pressure limit\n%s", n, a, log)
	}
	if n := claimsOf(s, b); n != 0 {
		t.Fatalf("AC1: %s was claimed %d time(s) while the host was above its pressure limit\n%s", b, n, log)
	}
	if want := "starts no new performer session: cpu pressure some avg60 50.00 is above its limit 30"; !strings.Contains(log, want) {
		t.Fatalf("AC1: serve does not log %q:\n%s", want, log)
	}

	x.pressure(t, dir, "5.00")
	x.until(t, 6, atJudge(a))
	x.until(t, 4, func(s *factory.State) bool { return claimsOf(s, b) > 0 })
}

func TestAC3OneSweepWithThreeFreeSlotsStartsOnlyTheSessionsTheBufferAllows(t *testing.T) {
	t.Parallel()
	j := hostLimitHub(t, 3)
	a := j.leased(j.machine(t, "machine-a"))
	writeFile(t, filepath.Join(a.dir, ".satelle", policy.HostFile), "[driver]\nbuffers = { unit = 1 }\n")
	a.sweep(t, t.Context())
	var stories []string
	for i := range 3 {
		stories = append(stories, j.x.story(t, fmt.Sprintf("bound for unit %d", i), "await"))
	}
	defer func() {
		for _, id := range stories {
			writeFile(t, filepath.Join(j.x.agentDir, "go-"+id), "")
		}
		a.d.Wait()
	}()
	j.sweepUntil(t, a, "the three stories at code", func(s *factory.State) bool {
		for _, id := range stories {
			if s.Items[id].Station != "code" {
				return false
			}
		}
		return true
	})
	for range 3 {
		a.sweep(t, t.Context())
	}
	s := j.state(t)
	claimed, waiting := 0, 0
	for _, id := range stories {
		it := s.Items[id]
		claimed += claimsOf(s, id)
		if w := it.CheckWait; it.Lease == nil && w != nil && strings.Contains(w.Cause, "the work bound for unit is 1 of its buffer 1 (0 waiting for it, 1 in sessions upstream of it)") {
			waiting++
		}
	}
	if claimed != 1 || waiting != 2 {
		t.Fatalf("AC3: %d session(s) started and %d story(ies) wait on the buffer, want 1 and 2\n%s", claimed, waiting, a.log.String())
	}
}

func TestAC7AHostAbovePressureWithNoQueuedStoryReportsItselfNotReady(t *testing.T) {
	t.Parallel()
	j := hostLimitHub(t, 3)
	a := j.leased(j.machine(t, "machine-a"))
	dir := testutil.TempDir(t)
	writeFile(t, filepath.Join(dir, "cpu"), "some avg10=1.00 avg60=50.00 avg300=1.00 total=100\n")
	writeFile(t, filepath.Join(a.dir, ".satelle", policy.HostFile), "[driver]\npressure_dir = \""+dir+"\"\npressure = { cpu = 30.0 }\n")
	s := j.sweepUntil(t, a, "machine A's host report", func(s *factory.State) bool { return len(s.Hosts(j.now().UnixMilli())) == 1 })
	h := s.Hosts(j.now().UnixMilli())[0]
	if h.Ready || h.Admission == nil || h.Admission.Holding == "" {
		t.Fatalf("AC7: machine A above its pressure limit reports %+v, want not ready and holding\n%s", h, a.log.String())
	}
}
