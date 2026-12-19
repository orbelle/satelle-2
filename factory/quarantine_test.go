package factory

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func quarantineLedger(t *testing.T) (*Factory, string) {
	t.Helper()
	f := ownedLedger(t)
	flow := storyFlow("sample", "sto")
	flow.Stations[flow.Start] = kernel.Station{Gates: []string{"unit"}, Next: "done", Failure: flow.Start, Rounds: 3}
	p := process(flow)
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Builtin: "fields", Mode: kernel.Enforce, Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob([]byte("both outputs"))
	if err != nil {
		t.Fatal(err)
	}
	return f, sum
}

func recordUnit(t *testing.T, f *Factory, sum, id string, findings ...Finding) *State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	results := []CheckResult{{Kind: "check", Gate: "unit", Mode: kernel.Enforce, Result: "pass", Policy: revA, Output: sum,
		GateDigest: BlobDigest([]byte("unit")), Base: "b", Revision: "r", Findings: findings}}
	if err := f.RecordChecks(s, id, results); err != nil {
		t.Fatal(err)
	}
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	return s
}

func raiseSample(t *testing.T, f *Factory, title string) string {
	t.Helper()
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return story.ID
}

func fixStories(s *State) []*Item {
	var out []*Item
	for _, it := range s.Items {
		if it.Fields["origin"] == OriginQuarantine {
			out = append(out, it)
		}
	}
	return out
}

func gateFindings(t *testing.T, s *State, id string) []Finding {
	t.Helper()
	var last []Finding
	for _, e := range s.Events {
		if e.Operation == OpGateResult && e.Subject == id {
			var r CheckResult
			if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
				t.Fatal(err)
			}
			last = r.Findings
		}
	}
	return last
}

func quarantined(test string) Finding {
	return Finding{ID: "unit:quarantine", Location: "m/b", Test: test, Quarantined: true,
		Text: test + " failed here and on the base\nhere: broken on main\nbase: broken on main"}
}

func TestAC1AQuarantinedTestRaisesOneFixStoryAndSpendsNoRound(t *testing.T) {
	f, sum := quarantineLedger(t)
	id := raiseSample(t, f, "changes package a")
	s := recordUnit(t, f, sum, id, quarantined("TestBroken"))
	if it := s.Items[id]; !it.Done || len(it.Rejections) != 0 || it.Hold != nil {
		t.Fatalf("AC1: the story spent a round or held: %+v", it)
	}
	fixes := fixStories(s)
	if len(fixes) != 1 {
		t.Fatalf("AC1: want one fix story, got %d", len(fixes))
	}
	fix := fixes[0]
	if fix.Member != "self" || fix.Workflow != "sample" || fix.Done || fix.Source != "quarantine m/b TestBroken" {
		t.Fatalf("AC1: fix story %+v", fix)
	}
	if got := s.Quarantined("self"); len(got) != 1 || got[0] != (Quarantine{Package: "m/b", Test: "TestBroken", Fix: fix.ID}) {
		t.Fatalf("AC1: quarantine %+v", got)
	}
	recorded := gateFindings(t, s, id)
	if len(recorded) != 1 || !recorded[0].Quarantined || recorded[0].Fix != fix.ID || recorded[0].Text != quarantined("TestBroken").Text {
		t.Fatalf("AC1: the gate result records the quarantine with both outputs: %+v", recorded)
	}
	events := 0
	for _, e := range s.Events {
		if e.Operation != OpQuarantine {
			continue
		}
		events++
		var ev struct{ Story, Package, Test, Output string }
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		if e.Subject != id || ev.Story != fix.ID || ev.Package != "m/b" || ev.Test != "TestBroken" || ev.Output != sum {
			t.Fatalf("AC1: quarantine event %+v", e)
		}
	}
	if events != 1 {
		t.Fatalf("AC1: want one quarantine event, got %d", events)
	}
}

func TestAC2AQuarantinedTestFailingAgainRaisesNoSecondFixStory(t *testing.T) {
	f, sum := quarantineLedger(t)
	recordUnit(t, f, sum, raiseSample(t, f, "first"), quarantined("TestBroken"))
	for i, finding := range []Finding{quarantined("TestBroken"), {ID: "unit:quarantined", Location: "m/b", Test: "TestBroken", Quarantined: true}} {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		fix := s.Quarantined("self")[0].Fix
		if finding.ID == "unit:quarantined" {
			finding.Fix = fix
		}
		id := raiseSample(t, f, fmt.Sprintf("another %d", i))
		s = recordUnit(t, f, sum, id, finding)
		if it := s.Items[id]; !it.Done || len(it.Rejections) != 0 {
			t.Fatalf("AC2: the story was charged: %+v", it)
		}
		if n := len(fixStories(s)); n != 1 {
			t.Fatalf("AC2: want one fix story, got %d", n)
		}
		if recorded := gateFindings(t, s, id); len(recorded) != 1 || recorded[0].Fix != fix {
			t.Fatalf("AC2: findings %+v", recorded)
		}
	}
}

func TestAC4ALandedFixStoryEndsTheQuarantine(t *testing.T) {
	f, sum := quarantineLedger(t)
	s := recordUnit(t, f, sum, raiseSample(t, f, "first"), quarantined("TestBroken"))
	fix := fixStories(s)[0]
	if fix.Station == "" {
		if _, err := f.ConfirmStory("bob", fix.ID); err != nil {
			t.Fatal(err)
		}
	}
	s = recordUnit(t, f, sum, fix.ID)
	if !s.Items[fix.ID].Done {
		t.Fatalf("AC4: the fix story did not land: %+v", s.Items[fix.ID])
	}
	if got := s.Quarantined("self"); len(got) != 0 {
		t.Fatalf("AC4: the test is still quarantined: %+v", got)
	}
	s = recordUnit(t, f, sum, raiseSample(t, f, "after the fix"), quarantined("TestBroken"))
	if n := len(fixStories(s)); n != 2 {
		t.Fatalf("AC4: a test failing again after its fix landed is quarantined anew; fix stories %d", n)
	}
}
