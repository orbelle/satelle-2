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

func TestMixedWaitRefusesOnlyOnCompletion(t *testing.T) {
	f := ownedLedger(t)
	flow := storyFlow("sample", "sto")
	flow.Stations[flow.Start] = kernel.Station{Gates: []string{"a", "b"}, Next: "done", Failure: flow.Start, Rounds: 2}
	p := process(flow)
	field := kernel.Gate{Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "intent", Op: "present"}}}
	p.Gates = map[string]kernel.Gate{"a": field, "b": field}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := f.NewStory("bob", StoryFile{Title: "one"})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	results := []CheckResult{
		{Kind: "check", Gate: "a", Result: "reject", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("a"))},
		{Kind: "check", Gate: "b", Result: "wait", Cause: "queue", Policy: revA, Output: sum, GateDigest: BlobDigest([]byte("b"))},
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var firstWait string
	for attempt := 1; attempt <= 4; attempt++ {
		want := 0
		if attempt == 4 {
			results[1].Result, results[1].Cause = "pass", ""
			want = 1
		}
		if err := f.RecordChecks(s, story.ID, results); err != nil {
			t.Fatal(err)
		}
		s, err = f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		runs, refusals := 0, 0
		for _, e := range s.Events {
			switch e.Operation {
			case OpGateResult:
				runs++
			case OpWouldRefuse:
				refusals++
				if !strings.Contains(e.Evidence, `"round":1`) || !strings.Contains(e.Evidence, `"gate":"a"`) {
					t.Fatal(e)
				}
			}
		}
		it := s.Items[story.ID]
		if attempt == 1 {
			firstWait = s.Events[len(s.Events)-1].At
		}
		if want == 0 && (it.CheckWait == nil || it.CheckWait.Since.Format(time.RFC3339Nano) != firstWait) {
			t.Fatalf("wait window changed: %+v, first event at %s", it.CheckWait, firstWait)
		}
		if runs != attempt*2 || refusals != want || it.Rejections[flow.Start] != want || it.Done != (want == 1) {
			t.Fatalf("attempt %d: runs=%d refusals=%d item=%+v", attempt, runs, refusals, it)
		}
	}
}
