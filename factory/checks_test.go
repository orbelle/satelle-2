package factory

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestCheckCommitRevalidatesInputsAndBoundsWait(t *testing.T) {
	f := ownedLedger(t)
	flow := storyFlow("sample", "sto")
	flow.Stations[flow.Start] = kernel.Station{Gates: []string{"probe"}, Next: "done"}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"probe": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := f.NewStory("bob", StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() *State {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []CheckResult{{Kind: "check", Gate: "probe", Result: "pass", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("probe"))}}
	before := snapshot()
	if _, err := f.ApplyPolicy("bob", "", source(p, revB, nil)); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordChecks(before, story.ID, results); !errors.Is(err, errChanged) {
		t.Fatal("accepted stale policy", err)
	}
	before = snapshot()
	results[0].Policy = revB
	results[0].Result, results[0].Cause = "wait", "busy"
	if _, err := f.NewStory("bob", StoryFile{Title: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordChecks(before, story.ID, results); err != nil {
		t.Fatal("unrelated work invalidated check", err)
	}
	if err := f.RecordChecks(before, story.ID, results); !errors.Is(err, errChanged) {
		t.Fatal("accepted late result", err)
	}
	if err := f.update(func(s *State) error {
		s.Items[story.ID].CheckWait.Since = time.Now().UTC().Add(-7 * time.Hour)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordChecks(snapshot(), story.ID, results); err != nil {
		t.Fatal(err)
	}
	s := snapshot()
	it := s.Items[story.ID]
	if !it.Done || it.Hold != nil || it.CheckWait != nil || len(it.Rejections) > 0 {
		t.Fatal(it)
	}
	e := s.Events[len(s.Events)-2]
	if e.Operation != OpWouldRefuse || !strings.Contains(e.Evidence, `"cause":"infrastructure"`) || !strings.Contains(e.Evidence, `"action":"hold"`) {
		t.Fatal(e)
	}
}
