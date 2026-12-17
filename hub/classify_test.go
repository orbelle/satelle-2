package hub

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// sto_dc54c163 AC7: the hub command classify names a would_refuse of the
// observation log by its observation ID (as its item, with no event); one
// naming a chain sequence behaves as before.
func TestClassifyCommandByObservationID(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Observe(factory.OpWouldRefuse, "sess-1", map[string]any{"harness": "claude", "rule": "no-lease"}, false); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	lines, err := s.ObservationLines()
	if err != nil || len(lines) != 1 {
		t.Fatalf("%+v %v", lines, err)
	}
	if _, err := (Command{Op: factory.OpClassify, Item: "obs_none", Evidence: "fp"}).Apply(*f, "bob"); err == nil {
		t.Fatal("classified a missing observation")
	}
	if _, err := (Command{Op: factory.OpClassify, Item: lines[0].ID, Evidence: "fp"}).Apply(*f, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := (Command{Op: factory.OpClassify, Event: 1, Evidence: "fp"}).Apply(*f, "bob"); err == nil || !strings.Contains(err.Error(), "not a would_refuse") {
		t.Fatalf("a chain sequence is checked as before: %v", err)
	}
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var c factory.Classification
	for _, e := range s.Events {
		if e.Operation == factory.OpClassify {
			if err := json.Unmarshal([]byte(e.Evidence), &c); err != nil {
				t.Fatal(err)
			}
		}
	}
	if c.Observation != lines[0].ID || c.Hash != lines[0].Hash || c.Class != "fp" {
		t.Fatalf("classification: %+v", c)
	}
}

func TestAC4StoryDoneCarriesTheClosedItemInItsResult(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "boot", Origin: factory.OriginBootstrap, Source: "stories/boot.md"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Command{Op: "story.done", Item: r.ID, Revision: "abc1234"}.Apply(*f, "bob")
	if err != nil || res.Item == nil || res.Item.Source != "stories/boot.md" || !res.Item.Done {
		t.Fatalf("AC4: story.done result %+v, %v", res.Item, err)
	}
}
