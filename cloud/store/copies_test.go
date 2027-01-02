package store_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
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
	took := 1.5
	tell := func(id string, lines []cloud.Line) {
		t.Helper()
		must(t, s.hub.Tell(t.Context(), cloud.Copy{Vitals: cloud.Vitals{Started: lifeFrom, DatabaseMS: &took, Errors: []cloud.Errors{{Route: "tell", Shows: "status 500", Count: 2}}}, Health: cloud.Health{Name: cloud.HubName, Version: "1.2.3", Database: true, Schema: 7}, ID: id, Figures: "figures of " + id, Lines: lines}))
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
	tell := func(by interface {
		Tell(context.Context, cloud.Copy) error
	}, id string) {
		t.Helper()
		must(t, by.Tell(t.Context(), cloud.Copy{Health: cloud.Health{Name: cloud.HubName}, ID: id, Lines: linesOf(time.Now(), 1, 1)}))
	}
	for _, id := range []string{"late", "lost", "gone"} {
		tell(s.hub, id)
	}
	before := s.copies(t)["lost"].Heard
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.copies SET heard = heard - CASE copy WHEN 'late' THEN interval '50 seconds' WHEN 'lost' THEN interval '61 seconds' ELSE interval '8 days' END")
	all := s.copies(t)
	if late, lost := all["late"], all["lost"]; late.Silent || !lost.Silent || !lost.Heard.Equal(before.Add(-61*time.Second)) || len(lost.Lines) != 1 {
		t.Errorf("after 50 seconds a copy is %+v, and after 61 it is %+v", late, lost)
	}
	tell(s.server, "lost")
	all = s.copies(t)
	if all["lost"].Silent {
		t.Error("a copy that is heard again is still silent")
	}
	if _, there := all["gone"]; there {
		t.Error("a copy that was not heard for 8 days is still there")
	}
}

func TestACopyOfTheReleaseBeforeIsGivenWithoutWhatItDoesNotTell(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, session := s.ann(t)
	s.holds(t, s.hub, s.host(t, account), ledgerOf(t, 1, 0))
	in := s.access(t, session)
	given := func() map[string]cloud.CopyStands {
		t.Helper()
		a, err := s.server.Services(t.Context(), in)
		must(t, err)
		found := map[string]cloud.CopyStands{}
		for _, c := range a.Copies {
			found[c.Machine] = c
		}
		if len(found) != len(a.Copies) {
			t.Errorf("a copy is given twice: %+v", a.Copies)
		}
		return found
	}
	const before = `INSERT INTO cloud.copies AS c (name, copy, heard, health, figures) VALUES ('satelle-hub', '%[1]s', clock_timestamp(), '{"name":"satelle-hub","version":"1.0.0","commit":"old","machine":"%[1]s","database":true,"schema":7}', '')
		ON CONFLICT (name, copy) DO UPDATE SET heard = excluded.heard, health = excluded.health, figures = excluded.figures`
	took := 1.5
	now := cloud.Vitals{Started: lifeFrom, DatabaseMS: &took, Errors: []cloud.Errors{{Route: "GET /v1/head", Shows: "SQLSTATE 57014", Count: 3}}}
	tells := func(id string) {
		t.Helper()
		must(t, s.hub.Tell(t.Context(), cloud.Copy{Health: cloud.Health{Name: cloud.HubName, Version: "2.0.0", Commit: "new", Machine: id, Database: true}, Vitals: now, ID: id}))
	}
	is := func(when string, c cloud.CopyStands, version, commit string, want cloud.Vitals) {
		t.Helper()
		if c.Name != cloud.HubName || c.Version != version || c.Commit != commit || !c.Database || c.Silent || c.Heard.IsZero() || !reflect.DeepEqual(c.Vitals, want) {
			t.Errorf("%s the copy is given as %+v", when, c)
		}
	}
	cloudtest.Exec(t, s.Owner, fmt.Sprintf(before, "one"))
	tells("two")
	all := given()
	is("of the release before", all["one"], "1.0.0", "old", cloud.Vitals{})
	is("of this release", all["two"], "2.0.0", "new", now)
	cloudtest.Exec(t, s.Owner, fmt.Sprintf(before, "two"))
	tells("one")
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.copies SET heard = heard - interval '10 seconds'")
	all = given()
	is("after it went back", all["two"], "1.0.0", "old", cloud.Vitals{})
	is("after it was updated", all["one"], "2.0.0", "new", now)
	if _, err := s.server.Services(t.Context(), store.Access{}); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("without a factory the answer is %v", err)
	}
}
