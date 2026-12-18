package frame

import (
	"reflect"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAFollowUpNamesItsParentAndItsParentsStateAC3(t *testing.T) {
	f, _ := listFactory(t)
	parent := raiseStory(t, f, "bob", factory.StoryFile{Title: "the parent"})
	child := raiseFollowUp(t, f, parent)
	x := &Index{}
	x.Sync(snapshot(t, f), time.Now())
	rowOf := func() Row {
		t.Helper()
		p, err := x.List(Query{State: Unconfirmed}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Rows) != 1 || p.Rows[0].ID != child {
			t.Fatalf("AC3: story list --state unconfirmed lists %+v, want %s", p.Rows, child)
		}
		return p.Rows[0]
	}
	want := &Parent{ID: parent, Title: "the parent", State: Queued}
	if got := rowOf().FollowUpOf; !reflect.DeepEqual(got, want) {
		t.Fatalf("AC3: the list row names %+v, want %+v", got, want)
	}
	if err := f.Park("bob", parent, "parked parent"); err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, f)
	x.Sync(s, time.Now())
	want.State = Parked
	if got := rowOf().FollowUpOf; !reflect.DeepEqual(got, want) {
		t.Fatalf("AC3: after the parent was parked the indexed row names %+v, want %+v", got, want)
	}
	v, err := ItemOf(s, child, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(v.FollowUpOf, want) {
		t.Fatalf("AC3: satelle show reads %+v, want %+v", v.FollowUpOf, want)
	}
	if line := ParentLine(v.FollowUpOf); line != parent+" (parked) the parent" {
		t.Fatalf("AC3: %q", line)
	}
	if v, _ := ItemOf(s, parent, time.Now(), nil); v.FollowUpOf != nil {
		t.Fatalf("AC3: the parent names a parent %+v", v.FollowUpOf)
	}
}

func TestAFollowUpRowFollowsItsParentsLeaseExpiryAC3(t *testing.T) {
	f, _ := listFactory(t)
	parent := raiseStory(t, f, "bob", factory.StoryFile{Title: "the parent"})
	child := raiseFollowUp(t, f, parent)
	if _, err := f.Claim("dave", factory.Claim{Item: parent, Interactive: true}); err != nil {
		t.Fatal(err)
	}
	s := snapshot(t, f)
	until := time.UnixMilli(s.Items[parent].Lease.Until)
	before := until.Add(-time.Second)
	x := &Index{}
	x.Sync(s, before)
	parentState := func(now time.Time) string {
		t.Helper()
		p, err := x.List(Query{State: Unconfirmed}, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Rows) != 1 || p.Rows[0].ID != child || p.Rows[0].FollowUpOf == nil {
			t.Fatalf("AC3: story list --state unconfirmed lists %+v, want %s naming its parent", p.Rows, child)
		}
		return p.Rows[0].FollowUpOf.State
	}
	if got := parentState(before); got != Running {
		t.Fatalf("AC3: while the parent's lease is live the row names it %q, want %s", got, Running)
	}
	if got := parentState(until.Add(time.Second)); got != Queued {
		t.Fatalf("AC3: after the parent's lease expired the row names it %q, want %s", got, Queued)
	}
}

func raiseFollowUp(t *testing.T, f *factory.Factory, parent string) string {
	t.Helper()
	r, err := f.NewStory("bob", factory.StoryFile{Title: "the follow-up", FollowUpOf: parent})
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}
