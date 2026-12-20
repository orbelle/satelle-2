package factory

import (
	"slices"
	"strings"
	"testing"
)

const revAloneA = "6666666666666666666666666666666666666666"
const revAloneB = "7777777777777777777777777777777777777777"

func probeStep(p TrainProbe, results ...CheckResult) TrainStep {
	return TrainStep{Step: StepProbed, Story: p.Story(), Revision: p.Revision, Probe: &p, Results: results}
}

func rejectedWith(rev, test string) CheckResult {
	r := passing("it", rev, revA)
	r.Result = "reject"
	r.Findings = []Finding{{ID: "it:test", Location: "pkg", Test: test, Text: test + " failed"}}
	return r
}

func failedWithoutEach(t *testing.T, f *Factory, c *Item, a, b string) {
	t.Helper()
	for _, p := range []TrainProbe{
		{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"},
		{Without: b, Stories: []string{a}, Revision: revD, Result: "reject"},
	} {
		if err := f.RecordTrain("m1", c.ID, 1, probeStep(p, rejectedWith(p.Revision, "TestBoth"))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAC1AStoryIsRebuiltAloneOnlyOnceEveryRebuildWithoutOneStoryFails(t *testing.T) {
	f, _, c, a, b := isolatingCandidate(t)
	alone := TrainProbe{Alone: a, Stories: []string{a}, Revision: revAloneA, Result: "reject"}
	if err := f.RecordTrain("m1", c.ID, 1, probeStep(alone, rejectedWith(revAloneA, "TestA"))); err == nil {
		t.Fatal("AC1: a probe alone was recorded before the probes without one story")
	}
	failedWithoutEach(t, f, c, a, b)
	for name, p := range map[string]TrainProbe{
		"both fields":     {Without: b, Alone: a, Stories: []string{a}, Revision: revAloneA, Result: "reject"},
		"more than alone": {Alone: a, Stories: []string{a, b}, Revision: revAloneA, Result: "reject"},
	} {
		if err := f.RecordTrain("m1", c.ID, 1, probeStep(p, rejectedWith(revAloneA, "TestA"))); err == nil {
			t.Fatalf("AC1: %s: the probe was recorded", name)
		}
	}
	if err := f.RecordTrain("m1", c.ID, 1, probeStep(alone, rejectedWith(revAloneA, "TestA"))); err != nil {
		t.Fatal(err)
	}
	got := candidate(t, f, c.ID).Train.AloneProbes()
	if len(got) != 1 || got[0].Alone != a || !slices.Equal(got[0].Failing, []string{"pkg TestA"}) || !got[0].FailsAlone() {
		t.Fatalf("AC1: the probe alone recorded is %+v, want %s failing pkg TestA", got, a)
	}
}

func TestAC1AC2EachStoryThatFailsAloneLeavesInTurnAndTheRestRebuild(t *testing.T) {
	f, _, c, a, b := isolatingCandidate(t)
	failedWithoutEach(t, f, c, a, b)
	aloneA := TrainProbe{Alone: a, Stories: []string{a}, Revision: revAloneA, Result: "reject"}
	aloneB := TrainProbe{Alone: b, Stories: []string{b}, Revision: revAloneB, Result: "pass"}
	if err := f.RecordTrain("m1", c.ID, 1, probeStep(aloneA, rejectedWith(revAloneA, "TestA"))); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, probeStep(aloneB, passing("it", revAloneB, revA))); err != nil {
		t.Fatal(err)
	}
	extract := func(p TrainProbe) TrainStep {
		return TrainStep{Step: StepExtract, Story: p.Alone, Cause: "gates", Why: "fails alone", Probe: &p}
	}
	if err := f.RecordTrain("m1", c.ID, 1, extract(aloneB)); err == nil {
		t.Fatalf("AC1: %s, which passes alone, was extracted for it", b)
	}
	other := aloneA
	other.Revision = revE
	if err := f.RecordTrain("m1", c.ID, 1, extract(other)); err == nil {
		t.Fatal("AC1: an extraction naming another rebuild alone was recorded")
	}
	if err := f.RecordTrain("m1", c.ID, 1, extract(aloneA)); err != nil {
		t.Fatal(err)
	}
	it := candidate(t, f, c.ID)
	if !slices.Equal(it.Train.Stories, []string{b}) || it.Train.Failed != "" || it.Station != "merge" || it.Rejections["check"] != 1 {
		t.Fatalf("AC2: after the only story failing alone left, the candidate is %+v at %s (rejections %v), want %s rebuilt at merge", it.Train, it.Station, it.Rejections, b)
	}
	ret := opsOf(t, f, a, OpReturn)
	if len(ret) != 1 || !strings.Contains(ret[0].Evidence, "TestA") || strings.Contains(ret[0].Evidence, "TestBoth") {
		t.Fatalf("AC1: %s's return does not carry its own failure alone: %+v", a, ret)
	}
}

func TestAC1EveryStoryFailingAloneLeavesBeforeTheCandidateRebuilds(t *testing.T) {
	f, _, c, a, b := isolatingCandidate(t)
	failedWithoutEach(t, f, c, a, b)
	aloneA := TrainProbe{Alone: a, Stories: []string{a}, Revision: revAloneA, Result: "reject"}
	aloneB := TrainProbe{Alone: b, Stories: []string{b}, Revision: revAloneB, Result: "reject"}
	if err := f.RecordTrain("m1", c.ID, 1, probeStep(aloneA, rejectedWith(revAloneA, "TestA"))); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, probeStep(aloneB, rejectedWith(revAloneB, "TestB"))); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: a, Cause: "gates", Why: "fails alone", Probe: &aloneA}); err != nil {
		t.Fatal(err)
	}
	it := candidate(t, f, c.ID)
	if !slices.Equal(it.Train.Stories, []string{b}) || it.Train.Failed != revB || it.Station != "check" || len(it.Train.AloneProbes()) != 2 || it.Rejections["check"] != 0 {
		t.Fatalf("AC1: with %s still failing alone the candidate stops isolating: %+v at %s (rejections %v)", b, it.Train, it.Station, it.Rejections)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: b, Cause: "gates", Why: "fails alone", Probe: &aloneB}); err != nil {
		t.Fatal(err)
	}
	it = candidate(t, f, c.ID)
	if !it.Cancelled || it.Train.Emptied == "" || !slices.Equal(it.Train.Extracted, []string{a, b}) {
		t.Fatalf("AC1: both stories failing alone left, yet the candidate is %+v", it.Train)
	}
}

func TestAC3SharedFailuresAreWhatEveryRebuildAloneShows(t *testing.T) {
	probes := []TrainProbe{
		{Alone: "a", Result: "reject", Failing: []string{"pkg TestBase", "pkg TestA"}},
		{Alone: "b", Result: "reject", Failing: []string{"pkg TestB", "pkg TestBase"}},
	}
	if got := SharedFailures(probes); !slices.Equal(got, []string{"pkg TestBase"}) {
		t.Fatalf("AC3: shared failures %v, want pkg TestBase", got)
	}
	probes[1].Failing = []string{"pkg TestB"}
	if got := SharedFailures(probes); len(got) != 0 {
		t.Fatalf("AC3: independent failures share %v", got)
	}
	probes = append(probes, TrainProbe{Alone: "c", Result: "pass"})
	probes[1].Failing = []string{"pkg TestBase"}
	if got := SharedFailures(probes); len(got) != 0 {
		t.Fatalf("AC3: a story passing alone shares %v", got)
	}
}

func TestAC4FailingTestsNameEachEnforcedRejection(t *testing.T) {
	test := rejectedWith(revC, "TestX")
	test.Findings = append(test.Findings, Finding{ID: "it:flake", Test: "TestFlaky", Flake: true})
	plain := passing("vet", revC, revA)
	plain.Result, plain.Findings = "reject", []Finding{{ID: "broken-file", Text: "the tree holds broken"}}
	bare := passing("lint", revC, revA)
	bare.Result = "reject"
	advisory := rejectedWith(revC, "TestAdvisory")
	advisory.Mode = "advisory"
	got := FailingTests([]CheckResult{test, plain, bare, advisory, passing("ok", revC, revA)})
	if want := []string{"pkg TestX", "broken-file", "gate lint"}; !slices.Equal(got, want) {
		t.Fatalf("AC4: failing tests %v, want %v", got, want)
	}
}
