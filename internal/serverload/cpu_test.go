package serverload

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

const baseline = "v2.2.220"

func sixteenth() Limits {
	l := Production
	l.CPUs = 1.0 / 16
	l.Events, l.Stories, l.StateBytes, l.SeedBytes = 51_600, 854, 3<<20, 8<<20
	l.Accepted, l.Pins = 200, 7_000
	l.Run = 2 * time.Minute
	l.Refused = 200
	return l
}

func TestAC4SteadyCPUUnderASixteenthIsAtMostHalfOfTheBaselinesAndARefusedBurstAddsNoSealTime(t *testing.T) {
	was := sixteenth()
	was.Fold, was.Refused = hub.FoldChanges, 0
	old, logs, err := MeasureCPU(t.Context(), t.TempDir(), baseline, was)
	if err != nil {
		t.Fatalf("AC4: %s: %v\n%s", baseline, err, logs)
	}
	now := sixteenth()
	now.Profile = true
	head, logs, err := MeasureCPU(t.Context(), t.TempDir(), "", now)
	if err != nil {
		t.Fatalf("AC4: HEAD: %v\n%s", err, logs)
	}
	t.Logf("AC4: steady CPU under 1/16: %s %.4f of a CPU (%s over %s), HEAD %.4f (%s over %s); %d refused commands took %s",
		baseline, old.Share, old.Steady, old.Run.Round(time.Second), head.Share, head.Steady, head.Run.Round(time.Second), head.Refused, head.Burst)
	switch {
	case old.Share <= 0 || head.Share <= 0:
		t.Fatalf("AC4: the steady CPU read %v and %v", old.Share, head.Share)
	case head.Share > old.Share/2:
		t.Fatalf("AC4: HEAD's steady CPU %.4f is over half of %s's %.4f", head.Share, baseline, old.Share)
	case head.Refused != now.Refused || !head.Profiled:
		t.Fatalf("AC4: the burst refused %d of %d commands, profiled %v", head.Refused, now.Refused, head.Profiled)
	case !strings.Contains(head.Top, "TagStory"):
		t.Fatalf("AC4: the profile does not hold the burst's commands:\n%s", head.Top)
	case head.Sealed:
		t.Fatalf("AC4: the refused burst spent time in checkSeal2:\n%s", head.Top)
	}
}
