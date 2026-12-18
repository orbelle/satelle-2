package driver

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC4TheDriverRecordsOneEventWhenAStoryPassesAFlowLimit(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now()
	f.Clock = func() time.Time { return clock }
	p := reconcileProcess(3)
	p.Flow = &kernel.FlowSettings{Limits: &kernel.FlowLimits{Wait: map[string]string{"code": "1h"}}}
	applyProcess(t, f, p, revA)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Slow one", Body: "## Intent\nwait\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	clock = time.Now()
	var log strings.Builder
	d := &Driver{Factory: f, Control: t.TempDir(), Log: &log}
	sweep := func() []factory.FlowBreach {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		d.recordFlowLimits(s)
		if s, err = f.Snapshot(); err != nil {
			t.Fatal(err)
		}
		return s.FlowLimitEvents()
	}
	clock = clock.Add(59 * time.Minute)
	if got := sweep(); len(got) != 0 {
		t.Fatalf("AC4: a wait under the limit recorded %+v", got)
	}
	clock = clock.Add(31 * time.Minute)
	got := sweep()
	if len(got) != 1 {
		t.Fatalf("AC4: one wait past the limit recorded %+v", got)
	}
	b := got[0]
	if b.Item != r.ID || b.Limit != factory.LimitWait || b.Station != "code" || b.Measured != "1h30m" || b.Allowed != "1h" || b.MeasuredSeconds < 5400 || b.MeasuredSeconds > 5460 {
		t.Fatalf("AC4: the event names %+v", b)
	}
	if !strings.Contains(log.String(), r.ID+" passed its wait at code limit: 1h30m against 1h") {
		t.Fatalf("AC4: the driver log %q", log.String())
	}
	clock = clock.Add(time.Hour)
	if again := sweep(); len(again) != 1 {
		t.Fatalf("AC4: the same wait was recorded again: %+v", again)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range s.ItemEvents(r.ID) {
		if e.Operation == factory.OpFlowLimit {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("AC4: %d flow.limit events for one passed limit", n)
	}
	fr := frame.Build(s, frame.Settings{Now: clock})
	if len(fr.FlowLimits) != 1 || fr.FlowLimits[0].Item != r.ID {
		t.Fatalf("AC4: the frame's flow limits %+v", fr.FlowLimits)
	}
}
