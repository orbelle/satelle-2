package store_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func (s stage) copies(t *testing.T) map[string]cloud.Copy {
	t.Helper()
	all, err := s.server.Copies(t.Context())
	must(t, err)
	found := map[string]cloud.Copy{}
	for _, c := range all {
		found[c.ID] = c
	}
	return found
}

func linesOf(start time.Time, from, to int) (lines []cloud.Line) {
	for n := from; n <= to; n++ {
		lines = append(lines, cloud.Line{At: start.Add(time.Duration(n/10) * time.Millisecond), N: int64(n), Text: fmt.Sprintf("line %d of %s", n, start.Format(time.TimeOnly))})
	}
	return lines
}

func TestTheNewestLinesOfEachCopyAreKeptAndNoneTwice(t *testing.T) {
	t.Parallel()
	s := open(t)
	tell := func(id string, lines []cloud.Line) {
		t.Helper()
		must(t, s.hub.Tell(t.Context(), cloud.Copy{Health: cloud.Health{Name: cloud.HubName, Version: "1.2.3", Database: true, Schema: 7}, ID: id, Figures: "figures of " + id, Lines: lines}))
	}
	holds := func(id string, want []cloud.Line) {
		t.Helper()
		got := s.copies(t)[id]
		if !slices.EqualFunc(got.Lines, want, func(a, b cloud.Line) bool { return a.At.Equal(b.At) && a.N == b.N && a.Text == b.Text }) {
			t.Errorf("%s holds %d lines and not the %d that are its newest: %+v", id, len(got.Lines), len(want), got.Lines)
		}
		if got.Version != "1.2.3" || !got.Database || got.Schema != 7 || got.Figures != "figures of "+id {
			t.Errorf("%s is read as %+v %q", id, got.Health, got.Figures)
		}
	}
	first := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	again := first.Add(time.Hour)
	others := linesOf(first, 1, 3)
	tell("two", others)
	tell("one", linesOf(first, 1, 300))
	tell("one", linesOf(first, 201, 700))
	holds("one", linesOf(first, 201, 700))
	tell("one", linesOf(again, 1, 20))
	tell("one", nil)
	holds("one", append(linesOf(first, 221, 700), linesOf(again, 1, 20)...))
	holds("two", others)
}

func TestACopyThatIsNotHeardForAMinuteIsSilentAndTheOthersAreNot(t *testing.T) {
	t.Parallel()
	s := open(t)
	tell := func(id string) {
		t.Helper()
		must(t, s.hub.Tell(t.Context(), cloud.Copy{Health: cloud.Health{Name: cloud.HubName}, ID: id, Lines: linesOf(time.Now(), 1, 1)}))
	}
	for _, id := range []string{"late", "lost", "gone"} {
		tell(id)
	}
	before := s.copies(t)["lost"].Heard
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.copies SET heard = heard - CASE copy WHEN 'late' THEN interval '50 seconds' WHEN 'lost' THEN interval '61 seconds' ELSE interval '8 days' END")
	all := s.copies(t)
	if late, lost := all["late"], all["lost"]; late.Silent || !lost.Silent || !lost.Heard.Equal(before.Add(-61*time.Second)) || len(lost.Lines) != 1 {
		t.Errorf("after 50 seconds a copy is %+v, and after 61 it is %+v", late, lost)
	}
	tell("lost")
	all = s.copies(t)
	if all["lost"].Silent {
		t.Error("a copy that is heard again is still silent")
	}
	if _, there := all["gone"]; there {
		t.Error("a copy that was not heard for 8 days is still there")
	}
}
