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
	child := raiseStory(t, f, "bob", factory.StoryFile{Title: "the follow-up", FollowUpOf: parent})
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
