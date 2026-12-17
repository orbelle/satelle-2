package factory

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func isolatingCandidate(t *testing.T) (*Factory, *time.Time, *Item, string, string) {
	t.Helper()
	f, now := trainLedger(t)
	c, a, b := openMerged(t, f)
	failing := passing("it", revB, revA)
	failing.Result = "reject"
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{failing}}); err != nil {
		t.Fatal(err)
	}
	if it := candidate(t, f, c.ID); it.Train.Failed != revB || it.Train.Revision != revB {
		t.Fatalf("the candidate is not isolating: %+v", it.Train)
	}
	return f, now, c, a, b
}

func opsOf(t *testing.T, f *Factory, id, op string) []Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

func TestAC3GatesTimeoutIsTheLongestOfTheNamedGates(t *testing.T) {
	gates := map[string]kernel.Gate{
		"short":   {Kind: "check", Timeout: "2m"},
		"long":    {Kind: "check", Timeout: "20m"},
		"none":    {Kind: "check"},
		"invalid": {Kind: "check", Timeout: "soon"},
		"zero":    {Kind: "check", Timeout: "0s"},
	}
	for _, c := range []struct {
		names []string
		want  time.Duration
	}{
		{[]string{"short"}, 2 * time.Minute},
		{[]string{"short", "long"}, 20 * time.Minute},
		{[]string{"short", "none"}, DefaultGateTimeout},
		{[]string{"invalid"}, DefaultGateTimeout},
		{[]string{"zero", "short"}, 2 * time.Minute},
		{nil, DefaultGateTimeout},
	} {
		if got := GatesTimeout(gates, c.names); got != c.want {
			t.Fatalf("GatesTimeout(%v) = %s, want %s", c.names, got, c.want)
		}
	}
}

func TestAC3AProbeIsRecordedOnceWithValidEvidence(t *testing.T) {
	f, _ := trainLedger(t)
	c, a, b := openMerged(t, f)
	reject := passing("it", revC, revA)
	reject.Result = "reject"
	probe := func(p TrainProbe, results ...CheckResult) TrainStep {
		return TrainStep{Step: StepProbed, Story: p.Without, Revision: p.Revision, Probe: &p, Results: results}
	}
	valid := probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"}, reject)
	if err := f.RecordTrain("m1", c.ID, 1, valid); err == nil {
		t.Fatal("a probe was recorded on a candidate that isolates nothing")
	}
	failing := passing("it", revB, revA)
	failing.Result = "reject"
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{failing}}); err != nil {
		t.Fatal(err)
	}
	wrongRev := reject
	wrongRev.Revision = revD
	wrongBase := reject
	wrongBase.Base = revD
	waiting := reject
	waiting.Result, waiting.Cause = "wait", "queue"
	badDigest := reject
	badDigest.Output = "nope"
	for name, step := range map[string]TrainStep{
		"no probe":               {Step: StepProbed, Story: a},
		"a story not in it":      probe(TrainProbe{Without: "sto_other", Stories: []string{a, b}, Revision: revC, Result: "reject"}, reject),
		"stories not the rest":   probe(TrainProbe{Without: a, Stories: []string{a, b}, Revision: revC, Result: "reject"}, reject),
		"another failed rev":     probe(TrainProbe{Without: a, Stories: []string{b}, Failed: revD, Revision: revC, Result: "reject"}, reject),
		"unbuilt with results":   probe(TrainProbe{Without: a, Stories: []string{b}, Result: "unbuilt", Why: "conflict"}, reject),
		"unbuilt without why":    probe(TrainProbe{Without: a, Stories: []string{b}, Result: "unbuilt"}),
		"a short revision":       probe(TrainProbe{Without: a, Stories: []string{b}, Revision: "abc", Result: "reject"}, reject),
		"no results":             probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"}),
		"another revision":       probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"}, wrongRev),
		"another base":           probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"}, wrongBase),
		"a waiting result":       probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"}, waiting),
		"no output blob":         probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"}, badDigest),
		"pass against its gates": probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "pass"}, reject),
		"an unknown result":      probe(TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "maybe"}, reject),
	} {
		if err := f.RecordTrain("m1", c.ID, 1, step); err == nil {
			t.Fatalf("AC3: %s: the probe was recorded", name)
		}
	}
	if n := len(opsOf(t, f, c.ID, OpProbeResult)); n != 0 {
		t.Fatalf("AC3: refused probes recorded %d results", n)
	}
	if err := f.RecordTrain("m1", c.ID, 1, valid); err != nil {
		t.Fatal(err)
	}
	results := opsOf(t, f, c.ID, OpProbeResult)
	if len(results) != 1 {
		t.Fatalf("AC3: %d probe results, want 1", len(results))
	}
	var r ProbeResult
	if err := json.Unmarshal([]byte(results[0].Evidence), &r); err != nil {
		t.Fatal(err)
	}
	if r.Without != a || r.Candidate != revB || r.Revision != revC || r.Result != "reject" || r.Output != reject.Output || r.Members[b] != revD {
		t.Fatalf("AC3: the probe result's evidence: %+v", r)
	}
	it := candidate(t, f, c.ID)
	if ps := it.Train.ProbesOf(); len(ps) != 1 || ps[0].Without != a || ps[0].Failed != revB || it.Train.Probing != "" || it.CheckWait != nil {
		t.Fatalf("AC3: the candidate after the probe: %+v %+v", it.Train, it.CheckWait)
	}
	n := len(candidateEvents(t, f, c.ID))
	if err := f.RecordTrain("m1", c.ID, 1, valid); err != nil {
		t.Fatalf("AC3: a probe recorded again: %v", err)
	}
	if got := len(candidateEvents(t, f, c.ID)); got != n {
		t.Fatalf("AC3: a probe recorded again appended %d events", got-n)
	}
	unbuilt := probe(TrainProbe{Without: b, Stories: []string{a}, Result: "unbuilt", Why: "a does not merge alone"})
	if err := f.RecordTrain("m1", c.ID, 1, unbuilt); err != nil {
		t.Fatal(err)
	}
	if n := len(opsOf(t, f, c.ID, OpProbeResult)); n != 1 {
		t.Fatalf("AC3: an unbuilt probe recorded gate results (%d)", n)
	}
	if ps := candidate(t, f, c.ID).Train.ProbesOf(); len(ps) != 2 || ps[1].Without != b || ps[1].Result != "unbuilt" {
		t.Fatalf("AC3: the probes: %+v", ps)
	}
}

func candidateEvents(t *testing.T, f *Factory, id string) []Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	for _, e := range s.Events {
		if e.Subject == id {
			out = append(out, e)
		}
	}
	return out
}

func TestAC4AProbeWaitStartsOnTheHubClockAndStarvesOncePastTheTimeout(t *testing.T) {
	f, now, c, a, b := isolatingCandidate(t)
	starved := func(story string) TrainStep {
		return TrainStep{Step: StepStarved, Story: story, Holder: "sto_slow@rev (story class)"}
	}
	if err := f.RecordTrain("m1", c.ID, 1, starved(a)); err == nil {
		t.Fatal("AC4: a candidate with no probe waiting was starved")
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepWait, Cause: "isolate", Story: "sto_other"}); err == nil {
		t.Fatal("AC4: a wait named a probe of a story not in the candidate")
	}
	*now = now.Add(-time.Hour)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepWait, Cause: "isolate", Story: a, Why: "slot"}); err != nil {
		t.Fatal(err)
	}
	it := candidate(t, f, c.ID)
	if it.Train.Probing != a || it.CheckWait == nil || !it.CheckWait.Since.Equal(time.UnixMilli(now.UnixMilli())) {
		t.Fatalf("AC4: the probe's wait does not start on the hub's clock %s: %+v", *now, it.CheckWait)
	}
	since := it.CheckWait.Since
	*now = now.Add(time.Minute)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepWait, Cause: "isolate", Story: a, Why: "slot"}); err != nil {
		t.Fatal(err)
	}
	if w := candidate(t, f, c.ID).CheckWait; !w.Since.Equal(since) {
		t.Fatalf("AC2: the same probe's wait restarted: %+v", w)
	}
	if err := f.RecordTrain("m1", c.ID, 1, starved(b)); err == nil {
		t.Fatal("AC4: starved a probe that is not the one waiting")
	}
	*now = since.Add(DefaultGateTimeout - time.Second)
	if err := f.RecordTrain("m1", c.ID, 1, starved(a)); err == nil {
		t.Fatal("AC4: starved within the gates' timeout")
	}
	*now = since.Add(DefaultGateTimeout + time.Second)
	for range 2 {
		if err := f.RecordTrain("m1", c.ID, 1, starved(a)); err != nil {
			t.Fatal(err)
		}
	}
	events := opsOf(t, f, c.ID, OpTrainStarved)
	if len(events) != 1 {
		t.Fatalf("AC4: %d starved events, want one", len(events))
	}
	var ev struct{ Class, Story, Holder, Timeout string }
	if err := json.Unmarshal([]byte(events[0].Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Class != "andon" || ev.Story != a || ev.Holder != "sto_slow@rev (story class)" || ev.Timeout != DefaultGateTimeout.String() {
		t.Fatalf("AC4: the starved event: %+v", ev)
	}
	if st := candidate(t, f, c.ID).Train.Starved; st == nil || st.Without != a || !st.Since.Equal(since) {
		t.Fatalf("AC4: the candidate's starved state: %+v", st)
	}
}

func TestAC4UnparkingAStarvedCandidateEndsItsIsolation(t *testing.T) {
	f, now, c, a, b := isolatingCandidate(t)
	reject := passing("it", revC, revA)
	reject.Result = "reject"
	p := TrainProbe{Without: a, Stories: []string{b}, Revision: revC, Result: "reject"}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepProbed, Story: a, Revision: revC, Probe: &p, Results: []CheckResult{reject}}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(-time.Hour)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepWait, Cause: "isolate", Story: b}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(DefaultGateTimeout + time.Second)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepStarved, Story: b, Holder: "sto_slow@rev"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Release("m1", c.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Park("bob", c.ID, "look at it"); err != nil {
		t.Fatal(err)
	}
	if err := f.Unpark("bob", c.ID, "go on"); err != nil {
		t.Fatal(err)
	}
	it := candidate(t, f, c.ID)
	if tr := it.Train; tr.Starved != nil || tr.Probing != "" || len(tr.Probes) != 0 || tr.Failed != "" || it.CheckWait != nil {
		t.Fatalf("AC4: the unparked candidate keeps its isolation: %+v %+v", tr, it.CheckWait)
	}
}
