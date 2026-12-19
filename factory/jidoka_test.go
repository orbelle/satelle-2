package factory

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func jidokaPolicy() kernel.Process {
	delivery := storyFlow("delivery", "sto")
	correction := kernel.Flow{Name: "correction", Kind: "story", Prefix: "sto", Version: 1, Start: "propose",
		Stations: map[string]kernel.Station{"propose": {Next: "done"}, "done": {Terminal: true}}}
	p := process(delivery, correction)
	// Both workflows carry kind story. Ordinary stories name delivery.
	self := p.Members["self"]
	self.DefaultWorkflow = "delivery"
	p.Members["self"] = self
	p.Jidoka.Repeat = 2
	p.Jidoka.Window = "14d"
	p.Jidoka.Correction = "correction"
	return p
}

func TestRepeatFaultOpensOneCorrection(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(jidokaPolicy(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	a, err := raiseConfirmed(f, "bob", StoryFile{Title: "first"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := raiseConfirmed(f, "bob", StoryFile{Title: "second"})
	if err != nil {
		t.Fatal(err)
	}
	fault := FaultReport{Gate: "unit", Findings: []string{"TestHolder"}, Cause: "rounds", Evidence: "log"}
	if opened, err := f.RecordFault("bob", a.ID, fault); err != nil || opened != "" {
		t.Fatalf("first fault opened %q: %v", opened, err)
	}
	if _, err := f.RecordFault("bob", a.ID, FaultReport{Gate: "unit", Findings: []string{"unclassified", ""}}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if corrections(s) != 0 {
		t.Fatal("an unclassified finding opened a correction")
	}
	opened, err := f.RecordFault("bob", b.ID, fault)
	if err != nil || opened == "" {
		t.Fatalf("second fault: %q %v", opened, err)
	}
	s, err = f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	corr := s.Items[opened]
	if corr.Kind != StoryKind || corr.Workflow != "correction" || corr.Station != "propose" || corr.Fields["origin"] != "jidoka" ||
		!strings.HasPrefix(corr.Fields["title"], "Correct process: unit TestHolder") ||
		!strings.Contains(corr.Fields["evidence"], a.ID) || !strings.Contains(corr.Fields["evidence"], b.ID) ||
		corr.Fields["signature"] == "" {
		t.Fatalf("correction: %+v", corr)
	}
	var raised bool
	for _, e := range s.Events {
		if e.Operation == "story.new" && e.Subject == opened && e.Actor == "satelle" && e.ActorKind == "satelle" {
			raised = true
		}
	}
	if !raised {
		t.Fatal("correction was not raised by satelle")
	}
	if again, err := f.RecordFault("bob", a.ID, fault); err != nil || again != "" || corrections(mustState(t, f)) != 1 {
		t.Fatalf("third fault opened %q (%v), corrections %d", again, err, corrections(mustState(t, f)))
	}
	if _, err := f.RecordFault("bob", b.ID, FaultReport{Gate: "unit", Findings: []string{"Other"}}); err != nil {
		t.Fatal(err)
	}
	if corrections(mustState(t, f)) != 1 {
		t.Fatal("a different finding opened another correction")
	}
	if err := f.update(func(s *State) error {
		s.touch(opened)
		s.Items[opened].Done = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The signature is still inside the window, and the correction is done,
	// so the next fault opens another.
	if next, err := f.RecordFault("bob", a.ID, fault); err != nil || next == "" || next == opened {
		t.Fatalf("fault after the correction was done: %q %v", next, err)
	}
}

// A rejection within rounds is ordinary rework. It is not a fault and does
// not open a correction, even when the finding id matches a later fault.
func TestRejectionWithinRoundsIsNotAFault(t *testing.T) {
	f := ownedLedger(t)
	p := jidokaPolicy()
	flow := p.Workflows["delivery"]
	flow.Stations["backlog"] = kernel.Station{Gates: []string{"unit"}, Failure: "backlog", Rounds: 2, Next: "code"}
	flow.Stations["code"] = kernel.Station{Next: "done"}
	p.Workflows["delivery"] = flow
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Command: "test"}}
	p.Members["self"] = kernel.Member{DefaultWorkflow: "delivery", Commands: map[string]string{"test": "go test"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	story, err := raiseConfirmed(f, "bob", StoryFile{Title: "rework"})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob(nil)
	if err != nil {
		t.Fatal(err)
	}
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	results := []CheckResult{{Kind: "check", Gate: "unit", Result: "reject", Policy: revA, Output: sum,
		GateDigest: BlobDigest([]byte("unit")), Findings: []Finding{{ID: "TestHolder", Text: "holder missing"}}}}
	if err := f.RecordChecks(before, story.ID, results); err != nil {
		t.Fatal(err)
	}
	if corrections(mustState(t, f)) != 0 {
		t.Fatal("a within-rounds rejection opened a correction")
	}
	if opened, err := f.RecordFault("bob", story.ID, FaultReport{Gate: "unit", Findings: []string{"TestHolder"}}); err != nil || opened != "" {
		t.Fatalf("one fault after a rejection opened %q: %v", opened, err)
	}
}

func corrections(s *State) int {
	n := 0
	for _, it := range s.Items {
		if it.Fields["origin"] == "jidoka" {
			n++
		}
	}
	return n
}

func mustState(t *testing.T, f *Factory) *State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}
