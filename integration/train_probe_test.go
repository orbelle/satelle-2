package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
)

// sto_6edba8de: a release candidate's isolation probes queue for the one
// host gate slot with the train's priority and keep their place between
// sweeps, so queued story checks cannot starve them.

// isolating brings a candidate of a (clean) and b (broken) into isolation
// while slow (a slow story check) holds the host gate slot: the first
// sweep's integration run waits for the slot, and its rejection is then
// recorded as a finished run records it, so the candidate's next pass
// isolates. The queue wait is short (200ms) unless a test sets another.
func isolating(t *testing.T) (x *trainFixture, tr *driver.Train, c *factory.Item, a, b string, slow *os.File) {
	t.Helper()
	x = trainRepo(t, 2, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	t.Setenv(gate.LockDirEnv, x.slots)
	prev := gate.QueueWait
	gate.QueueWait = 200 * time.Millisecond
	t.Cleanup(func() { gate.QueueWait = prev })
	a = x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	b = x.approve(x.f, "Break it", map[string]string{"broken": "x\n"})
	slow, err := gate.AcquireTicket(t.Context(), gate.Ticket{Key: "sto_slow@rev"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { slow.Close() })
	tr = x.train(x.f, "satelle", x.repo)
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 || cs[0].Station != "integration-tests" || cs[0].CheckWait == nil || cs[0].CheckWait.Cause != "queue" {
		t.Fatalf("the candidate's integration run does not wait for the held slot: %+v\n%s", cs, x.logged())
	}
	c = cs[0]
	claimed, err := x.f.ClaimTrain("satelle", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	flow := s.Policy.Workflows[c.Workflow]
	st := flow.Stations[c.Station]
	out, _ := x.f.PutBlob([]byte("SATELLE-FINDING broken-file the tree holds broken\n"))
	var results []factory.CheckResult
	for _, name := range st.Gates {
		g := s.Policy.Gates[name]
		results = append(results, factory.CheckResult{Gate: name, Kind: "check", Result: "reject", Exit: 1,
			Mode: kernel.EffectiveMode(kernel.Mode(s.Policy.Mode), flow.Mode, st.Mode, g.Mode), Policy: s.Policy.Revision,
			Revision: c.Train.Revision, Base: c.Train.Base, GateDigest: factory.BlobDigest([]byte(name)), Output: out})
	}
	if err := x.f.RecordTrain("satelle", c.ID, claimed.Epoch, factory.TrainStep{Step: factory.StepTested, Results: results}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Release("satelle", c.ID, claimed.Epoch); err != nil {
		t.Fatal(err)
	}
	if it := x.state(x.f).Items[c.ID]; it.Train.Failed != it.Train.Revision {
		t.Fatalf("the candidate is not isolating: %+v", it.Train)
	}
	return x, tr, c, a, b, slow
}

// trainQueue is the host gate slot's train-class tickets.
func trainQueue(t *testing.T) []gate.Queued {
	t.Helper()
	q, err := gate.Queue(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	var out []gate.Queued
	for _, e := range q {
		if e.Priority == gate.PriorityTrain {
			out = append(out, e)
		}
	}
	return out
}

// soon waits up to ten seconds for cond.
func soon(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// AC1: a candidate in isolate and three story checks queued for the one
// slot a slow check holds: when the slow check releases the slot, the
// probe takes it before every story check, and the next probe follows
// before them too. AC3: each probe's gate result is recorded with its
// evidence, and the extraction follows in the same sweep.
func TestAProbeTakesTheReleasedSlotBeforeQueuedStoryChecks(t *testing.T) {
	probesBeforeStoryChecks(t, 0, "")
}

// AC1/AC3: a probe's check that outlasts the queue's keep (QueueKeep) does
// not let the queued story checks take the slot before the next probe: the
// places of the probes still to run are renewed while an earlier one runs.
func TestAProbeLongerThanTheQueueKeepKeepsTheNextProbesPlace(t *testing.T) {
	probesBeforeStoryChecks(t, 300*time.Millisecond, "1")
}

// probesBeforeStoryChecks runs AC1 and AC3 with the queue keeping a place
// for keep (the default when zero) and each check sleeping sleep seconds.
func probesBeforeStoryChecks(t *testing.T, keep time.Duration, sleep string) {
	order := filepath.Join(t.TempDir(), "order")
	t.Setenv("TRAIN_ORDER", order)
	t.Setenv("TRAIN_SLEEP", sleep)
	x, tr, c, a, b, slow := isolating(t)
	if keep > 0 {
		prev := gate.QueueKeep
		gate.QueueKeep = keep
		t.Cleanup(func() { gate.QueueKeep = prev })
	}
	gate.QueueWait = 30 * time.Second // the probe waits for the slot in this sweep
	var mu sync.Mutex
	note := func(line string) {
		mu.Lock()
		defer mu.Unlock()
		f, err := os.OpenFile(order, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Error(err)
			return
		}
		fmt.Fprintln(f, line)
		f.Close()
	}
	storyTickets := func() int {
		q, _ := gate.Queue(t.Context(), "")
		n := 0
		for _, e := range q {
			if e.Priority == gate.PriorityStory && e.Live {
				n++
			}
		}
		return n
	}
	var wg sync.WaitGroup
	for i := 1; i <= 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slot, err := gate.AcquireTicket(t.Context(), gate.Ticket{Key: fmt.Sprintf("sto_queued%d@rev", i)}, 0)
			if err != nil {
				t.Error(err)
				return
			}
			note(fmt.Sprintf("story-%d", i))
			time.Sleep(20 * time.Millisecond)
			slot.Close()
		}()
		soon(t, fmt.Sprintf("story check %d queued", i), func() bool { return storyTickets() == i })
	}
	swept := make(chan error, 1)
	go func() { swept <- tr.Sweep(t.Context()) }()
	soon(t, "the probe queued for the slot", func() bool {
		for _, e := range trainQueue(t) {
			if e.Live {
				return true
			}
		}
		return false
	})
	slow.Close() // the slow check ends: the slot is released
	if err := <-swept; err != nil {
		t.Fatalf("sweep: %v\n%s", err, x.logged())
	}
	wg.Wait()
	raw, _ := os.ReadFile(order)
	lines := strings.Fields(string(raw))
	// Without a the tree still holds b's broken file; without b it is clean.
	if len(lines) < 5 || lines[0] != "check-broken" || lines[1] != "check-clean" {
		t.Fatalf("AC1: slot order %v, want both probes before any story check\n%s", lines, x.logged())
	}
	s := x.state(x.f)
	// AC3: a gate result per probe revision, with its evidence.
	probed := events(s, c.ID, factory.OpProbeResult)
	if len(probed) != 2 {
		t.Fatalf("AC3: %d probe results, want 2\n%s", len(probed), x.logged())
	}
	for i, without := range []string{a, b} {
		var r factory.ProbeResult
		if err := json.Unmarshal([]byte(probed[i].Evidence), &r); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{a: "reject", b: "pass"}[without]
		if r.Without != without || r.Result != want || r.Candidate != c.Train.Revision || r.Revision == "" || r.Revision == c.Train.Revision {
			t.Fatalf("AC3: probe result %d: %+v", i, r)
		}
		if out, err := x.f.Blob(r.Output); err != nil || (want == "reject") != strings.Contains(string(out), "broken-file") {
			t.Fatalf("AC3: the probe's evidence %q: %v", out, err)
		}
	}
	// The extraction followed in the same sweep: b went back to code.
	if it := s.Items[b]; it.Station != "code" {
		t.Fatalf("AC3: the culprit %s is at %s\n%s", b, it.Station, x.logged())
	}
	if n := len(trainQueue(t)); n != 0 {
		t.Fatalf("AC1: %d train places left in the queue", n)
	}
}

// AC2: a probe that waited a full queue wait without the slot keeps the
// same ticket and place on the next sweep, and satelle show names the
// probe, the story it rebuilds without and how long it has waited.
func TestAProbeKeepsItsTicketAcrossSweeps(t *testing.T) {
	cl := newCLI(t)
	x, tr, c, a, b, _ := isolating(t)
	x.sweep(tr)
	first := trainQueue(t)
	// The probe without a gave up and kept its place; the probe without b
	// has its place reserved behind it.
	if len(first) != 2 || first[0].Live || first[1].Live || first[0].Kept.IsZero() {
		t.Fatalf("AC2: the probes' places after a queue wait: %+v\n%s", first, x.logged())
	}
	it := x.state(x.f).Items[c.ID]
	if it.Train.Probing != a || it.CheckWait == nil || it.CheckWait.Cause != "isolate" {
		t.Fatalf("AC2: the candidate's wait: %+v %+v", it.CheckWait, it.Train)
	}
	since := it.CheckWait.Since
	x.now.Add(time.Minute.Milliseconds())
	x.sweep(tr)
	again := trainQueue(t)
	if len(again) != 2 || again[0].Name != first[0].Name || again[1].Name != first[1].Name {
		t.Fatalf("AC2: the probe's ticket changed across sweeps: before %+v after %+v", first, again)
	}
	s := x.state(x.f)
	it = s.Items[c.ID]
	if it.Train.Probing != a || !it.CheckWait.Since.Equal(since) {
		t.Fatalf("AC2: the probe's wait restarted: %+v", it.CheckWait)
	}
	if n := len(events(s, c.ID, factory.OpProbeResult)); n != 0 {
		t.Fatalf("AC2: %d probe results without the slot", n)
	}
	out := cl.run(x.repo, true, "", "show", c.ID)
	if want := "probe:     without " + a + " waits for the gate slot since " + since.UTC().Format(time.RFC3339); !strings.Contains(out, want) {
		t.Fatalf("AC2: show lacks %q:\n%s", want, out)
	}
	var v struct {
		Candidate struct {
			Probe struct{ Without, Since, Waited string }
		}
	}
	if err := json.Unmarshal([]byte(cl.run(x.repo, true, "", "show", c.ID, "--json")), &v); err != nil {
		t.Fatal(err)
	}
	if p := v.Candidate.Probe; p.Without != a || p.Since != since.UTC().Format(time.RFC3339) || p.Waited == "" {
		t.Fatalf("AC2: show --json probe: %+v", p)
	}
	_ = b
}

// AC4: a candidate that has waited in isolate longer than its gate's
// timeout (5m in the fixture) with no probe result records one andon-class
// event naming the slot's holder, and satelle status shows it starved, not
// running, even while its lease is held.
func TestAStarvedProbeRaisesOneAndonEvent(t *testing.T) {
	cl := newCLI(t)
	x, tr, c, a, _, _ := isolating(t)
	x.sweep(tr)
	x.now.Add(4 * time.Minute.Milliseconds())
	x.sweep(tr)
	if n := len(events(x.state(x.f), c.ID, factory.OpTrainStarved)); n != 0 {
		t.Fatalf("AC4: starved within the gate's timeout (%d events)", n)
	}
	x.now.Add(time.Minute.Milliseconds() + 1000)
	x.sweep(tr)
	x.sweep(tr)
	s := x.state(x.f)
	starved := events(s, c.ID, factory.OpTrainStarved)
	if len(starved) != 1 {
		t.Fatalf("AC4: %d starved events, want one\n%s", len(starved), x.logged())
	}
	var ev struct{ Class, Story, Holder, Timeout string }
	if err := json.Unmarshal([]byte(starved[0].Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Class != "andon" || ev.Story != a || !strings.Contains(ev.Holder, "sto_slow@rev") || ev.Timeout != "5m0s" {
		t.Fatalf("AC4: the starved event: %+v", ev)
	}
	// Status, with the candidate's lease held as it is while a probe waits.
	claimed, err := x.f.ClaimTrain("satelle", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer x.f.Release("satelle", c.ID, claimed.Epoch)
	var fr frame.Frame
	if err := json.Unmarshal([]byte(cl.run(x.repo, true, "", "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if len(fr.Candidates) != 1 || fr.Candidates[0].State != "starved" || !strings.Contains(fr.Candidates[0].Starved, "sto_slow@rev") ||
		fr.Candidates[0].Probing != a {
		t.Fatalf("AC4: status --json candidate: %+v", fr.Candidates)
	}
	if out := cl.run(x.repo, true, "", "status"); !strings.Contains(out, c.ID+" release") || !strings.Contains(out, "starved") || strings.Contains(out, "running 2 stories") {
		t.Fatalf("AC4: status does not show the candidate starved:\n%s", out)
	}
	out := cl.run(x.repo, true, "", "show", c.ID)
	for _, want := range []string{"state:     starved", "starved:   past its gates' timeout; the slot is held by sto_slow@rev"} {
		if !strings.Contains(out, want) {
			t.Fatalf("AC4: show lacks %q:\n%s", want, out)
		}
	}
}

// AC3: a sweep resumes isolation after the probes already recorded: with
// the probe without a recorded on an earlier sweep, the next sweep runs
// only the probe without b (the probe without a, run again, would check a
// tree holding b's broken file), records it and extracts b in the same
// sweep.
func TestAC3ASweepResumesIsolationAfterTheRecordedProbes(t *testing.T) {
	order := filepath.Join(t.TempDir(), "order")
	t.Setenv("TRAIN_ORDER", order)
	x, tr, c, a, b, slow := isolating(t)
	claimed, err := x.f.ClaimTrain("satelle", c.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := x.state(x.f)
	flow := s.Policy.Workflows[c.Workflow]
	st := flow.Stations[c.Station]
	out, _ := x.f.PutBlob([]byte("SATELLE-FINDING broken-file the tree holds broken\n"))
	rev := strings.Repeat("a", 40)
	var results []factory.CheckResult
	for _, name := range st.Gates {
		g := s.Policy.Gates[name]
		results = append(results, factory.CheckResult{Gate: name, Kind: "check", Result: "reject", Exit: 1,
			Mode: kernel.EffectiveMode(kernel.Mode(s.Policy.Mode), flow.Mode, st.Mode, g.Mode), Policy: s.Policy.Revision,
			Revision: rev, Base: c.Train.Base, GateDigest: factory.BlobDigest([]byte(name)), Output: out})
	}
	p := factory.TrainProbe{Without: a, Stories: []string{b}, Revision: rev, Result: "reject"}
	if err := x.f.RecordTrain("satelle", c.ID, claimed.Epoch, factory.TrainStep{Step: factory.StepProbed, Story: a, Revision: rev, Probe: &p, Results: results}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Release("satelle", c.ID, claimed.Epoch); err != nil {
		t.Fatal(err)
	}
	slow.Close()
	x.sweep(tr)
	raw, _ := os.ReadFile(order)
	if lines := strings.Fields(string(raw)); len(lines) == 0 || lines[0] != "check-clean" || strings.Contains(string(raw), "check-broken") {
		t.Fatalf("AC3: the resumed sweep ran %v, want only the probe without %s\n%s", lines, b, x.logged())
	}
	s = x.state(x.f)
	probed := events(s, c.ID, factory.OpProbeResult)
	if len(probed) != 2 {
		t.Fatalf("AC3: %d probe results, want 2\n%s", len(probed), x.logged())
	}
	var r factory.ProbeResult
	if err := json.Unmarshal([]byte(probed[1].Evidence), &r); err != nil {
		t.Fatal(err)
	}
	if r.Without != b || r.Result != "pass" || r.Candidate != c.Train.Revision {
		t.Fatalf("AC3: the resumed probe's result: %+v", r)
	}
	if it := s.Items[b]; it.Station != "code" {
		t.Fatalf("AC3: the culprit %s is at %s\n%s", b, it.Station, x.logged())
	}
	if it := s.Items[a]; it.Station == "code" {
		t.Fatalf("AC3: %s was extracted too\n%s", a, x.logged())
	}
	if n := len(trainQueue(t)); n != 0 {
		t.Fatalf("AC1: %d train places left in the queue", n)
	}
}
