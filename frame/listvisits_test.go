package frame

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func move(s *factory.State, op, id, station string, at time.Time) {
	seq := uint64(len(s.Events)) + 1
	s.Events = append(s.Events, factory.Event{Sequence: seq, At: at.Format(time.RFC3339Nano), Actor: "satelle", Operation: op,
		Subject: id, Station: station, Evidence: "{}", Hash: fmt.Sprintf("sha256:%064d", seq)})
	s.Sequence = seq
}

func reworked(s *factory.State, id string, at time.Time) {
	move(s, factory.OpAdvance, id, "code", at)
	move(s, factory.OpReturn, id, "code", at.Add(time.Second))
	it := s.Items[id]
	it.Station, it.Rejections = "code", map[string]int{"code": 1}
}

func TestProgressIsOnePillPerStationWithVisitsAndRejectionsAC3(t *testing.T) {
	f, c := listFactory(t)
	id := raiseStory(t, f, "bob", factory.StoryFile{Title: "Reworked"})
	other := raiseStory(t, f, "bob", factory.StoryFile{Title: "Untouched"})
	s := snapshot(t, f)
	x := &Index{}
	x.Sync(s, time.Now())
	next := *s
	next.Events = append([]factory.Event{}, s.Events...)
	next.Items = map[string]*factory.Item{}
	for k, v := range s.Items {
		cp := *v
		next.Items[k] = &cp
	}
	reworked(&next, id, c.now())
	x.Sync(&next, time.Now())
	if x.Builds() != 1 || x.Updates() != 1 {
		t.Fatalf("AC3: the visits were not taken from the appended events: builds %d updates %d", x.Builds(), x.Updates())
	}
	got, err := x.List(Query{Sort: SortID}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want, err := List(&next, Query{Sort: SortID}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Rows, want.Rows) {
		t.Fatalf("AC3: the updated index and a fresh one disagree:\n%+v\n%+v", got.Rows, want.Rows)
	}
	visits := map[string][]Visit{}
	for _, r := range got.Rows {
		visits[r.ID] = r.Visits
	}
	wantVisits := []Visit{{Station: "backlog", Visits: 1}, {Station: "code", Visits: 2, Rejections: 1, Current: true}}
	if !reflect.DeepEqual(visits[id], wantVisits) {
		t.Errorf("AC3: the reworked story's pills are %+v, want %+v", visits[id], wantVisits)
	}
	if !reflect.DeepEqual(visits[other], []Visit{{Station: "backlog", Visits: 1, Current: true}}) {
		t.Errorf("AC3: the untouched story's pills are %+v", visits[other])
	}
}

const listedStories = 2000

func twoThousandStories(t *testing.T) (*factory.State, time.Time) {
	t.Helper()
	f, c := listFactory(t)
	seed := raiseStory(t, f, "bob", factory.StoryFile{Title: "seed", Tags: []string{"web"}})
	s := snapshot(t, f)
	at := c.now()
	for i := range listedStories {
		id := fmt.Sprintf("sto_%08x", i)
		it := *s.Items[seed]
		it.ID = id
		s.Items[id] = &it
		move(s, "story.new", id, "", at)
		move(s, "item.place", id, "backlog", at)
		reworked(s, id, at)
	}
	return s, at
}

func firstListOfTwoThousand(t *testing.T, x *Index, s *factory.State) {
	t.Helper()
	x.Sync(s, time.Now())
	p, err := x.List(Query{Limit: DefaultLimit}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != listedStories+1 || len(p.Rows) != DefaultLimit || len(p.Rows[0].Visits) != 2 {
		t.Fatalf("AC6: listed %d of %d, visits %+v", len(p.Rows), p.Total, p.Rows[0].Visits)
	}
}

func listAfterOneEvent(t *testing.T, x *Index, s *factory.State, at time.Time) {
	t.Helper()
	move(s, factory.OpReturn, "sto_00000000", "code", at.Add(time.Minute))
	x.Sync(s, time.Now())
	if _, err := x.List(Query{Tags: []string{"web"}, Limit: DefaultLimit}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestListOfTwoThousandStoriesReadsAfterOneEventWithoutARebuildAC6(t *testing.T) {
	s, at := twoThousandStories(t)
	x := &Index{}
	firstListOfTwoThousand(t, x, s)
	listAfterOneEvent(t, x, s, at)
	if x.Builds() != 1 {
		t.Errorf("AC6: a read after one event rebuilt the index: %d builds", x.Builds())
	}
}
