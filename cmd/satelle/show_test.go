package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

// showLedger is an owned ledger with a delivery workflow applied and three
// stories: one queued at code, one parked there and one recorded done.
func showLedger(t *testing.T) (*factory.Factory, map[string]string) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code": {Next: "approved"}, "approved": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("a1", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, title := range []string{"Queued", "Parked"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		confirmed(t, f, r.ID)
		ids[title] = r.ID
	}
	if err := f.Park("bob", ids["Parked"], "waiting on the design review"); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Landed", Origin: "bootstrap", State: "done", Revision: "abc1234"})
	if err != nil {
		t.Fatal(err)
	}
	ids["Landed"] = r.ID
	return f, ids
}

// stdout runs fn and returns what it printed.
func stdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = w
	done := make(chan []byte)
	go func() {
		b, _ := io.ReadAll(r)
		done <- b
	}()
	runErr := fn()
	os.Stdout = saved
	w.Close()
	return string(<-done), runErr
}

func noBlobs(string) ([]byte, error) { return nil, os.ErrNotExist }

// AC1: show prints a story's ID, kind, title, member, workflow, state,
// station, route, hold (obligation, reason and recovery), gate results
// (gate, kind, mode, result, findings) and evidence digests, for each state.
func TestShowStoryInEveryState(t *testing.T) {
	f, ids := showLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	out := map[string]string{}
	for _, title := range []string{"Queued", "Parked", "Landed"} {
		v, err := buildShow(s, ids[title], now, noBlobs)
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		writeShow(&b, v)
		out[title] = b.String()
	}
	for title, wants := range map[string][]string{
		"Queued": {ids["Queued"] + "  story  Queued", "member:    self", "workflow:  delivery", "state:     queued",
			"station:   code", "route:     code -> approved -> done", "hold:      none", "gate results:\n  none"},
		"Parked": {"state:     parked", "hold:      parked at code", "reason:   waiting on the design review",
			"recovery: satelle unpark " + ids["Parked"]},
		"Landed": {"state:     done", "revision:  abc1234"},
	} {
		for _, want := range wants {
			if !strings.Contains(out[title], want) {
				t.Errorf("%s lacks %q:\n%s", title, want, out[title])
			}
		}
	}

	// Held, waiting, running and cancelled, with a gate result and its
	// evidence, on the snapshot.
	id := ids["Queued"]
	it := s.Items[id]
	output := factory.BlobDigest([]byte("--- FAIL: TestX\n"))
	r := factory.CheckResult{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "reject", Revision: strings.Repeat("b2", 20),
		Output: output, Findings: []factory.Finding{{ID: "F1", Text: "TestX fails", Criteria: []string{"AC1"}}}}
	evidence, _ := json.Marshal(r)
	s.Events = append(s.Events, factory.Event{Sequence: 99, Operation: factory.OpGateResult, Subject: id, Station: "code", Evidence: string(evidence)})
	it.Hold = &factory.Hold{Station: "code", Obligation: "gate-failed", Role: "developer", Recovery: "rework it",
		Evidence: `{"cause":"gates","why":"unit rejected twice"}`}
	v, err := buildShow(s, id, now, func(sum string) ([]byte, error) {
		if sum == output {
			return []byte("--- FAIL: TestX\n"), nil
		}
		return nil, os.ErrNotExist
	})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	writeShow(&b, v)
	for _, want := range []string{"state:     held", "hold:      gate-failed at code", "reason:   unit rejected twice", "role:     developer",
		"recovery: rework it", "#99 code unit check enforce reject on b2b2b2b2b2b2", "finding F1: TestX fails", "output " + output,
		"#99 gate.result unit output " + output + " (local)"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("held lacks %q:\n%s", want, b.String())
		}
	}
	it.Hold = nil
	it.CheckWait = &factory.CheckWait{Gate: "unit", Cause: "quota"}
	if v, _ := buildShow(s, id, now, noBlobs); v.State != "waiting" || v.Waiting != "unit: quota" {
		t.Fatalf("waiting: %+v", v)
	}
	it.CheckWait = nil
	it.Lease = &factory.Lease{Owner: "dev", Epoch: 3, Until: now.Add(time.Minute).UnixMilli()}
	if v, _ := buildShow(s, id, now, noBlobs); v.State != "running" || v.Lease == nil || !v.Lease.Live || v.Lease.Owner != "dev" {
		t.Fatalf("running: %+v", v)
	}
	it.Lease, it.Cancelled = nil, true
	if v, _ := buildShow(s, id, now, noBlobs); v.State != "cancelled" {
		t.Fatalf("cancelled: %+v", v)
	}
}

// AC2: a landed candidate shows its carried stories with their approved
// revisions, extracted stories, base and candidate revision, refs, passed
// stations and land status with the land output digest and its text.
func TestShowLandedCandidate(t *testing.T) {
	f, ids := showLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	base, rev, approved := strings.Repeat("0a", 20), strings.Repeat("1b", 20), strings.Repeat("2c", 20)
	ref := factory.TrainBranch("candidate", "cnd_1a2b3c4d", rev)
	land := factory.BlobDigest([]byte("To origin\n   0a..1b  main\n"))
	s.Items["cnd_1a2b3c4d"] = &factory.Item{ID: "cnd_1a2b3c4d", Kind: "candidate", Member: "self", Workflow: "release", Station: "done", Done: true,
		Train: &factory.Train{Stories: []string{ids["Queued"]}, Revisions: map[string]string{ids["Queued"]: approved}, Base: base, Revision: rev,
			Branch: ref, Refs: map[string]string{ref: rev}, Extracted: []string{ids["Parked"]}, Landed: rev,
			Passed: map[string]factory.TrainPass{"integration-tests": {Revision: rev, Policy: s.Policy.Revision}}}}
	step, _ := json.Marshal(map[string]any{"step": factory.StepLanded, "revision": rev, "evidence": land, "why": "main is at 1b1b1b1"})
	s.Events = append(s.Events, factory.Event{Sequence: 120, Operation: factory.OpTrainStep, Subject: "cnd_1a2b3c4d", Station: "release", Evidence: string(step)})
	v, err := buildShow(s, "cnd_1a2b3c4d", time.Now(), func(sum string) ([]byte, error) {
		if sum == land {
			return []byte("To origin\n   0a..1b  main\n"), nil
		}
		return nil, errors.New("absent")
	})
	if err != nil {
		t.Fatal(err)
	}
	c := v.Candidate
	if c == nil || v.State != "done" || c.Base != base || c.Revision != rev || len(c.Stories) != 1 || c.Stories[0].Approved != approved ||
		c.Extracted[0] != ids["Parked"] || c.Refs[ref] != rev || len(c.Passed) != 1 || !c.Passed[0].Current ||
		c.Land.Status != "landed" || c.Land.Output != land || c.Land.Seq != 120 || !strings.Contains(c.Land.Text, "0a..1b  main") {
		t.Fatalf("candidate: %+v %+v", v, c)
	}
	var b bytes.Buffer
	writeShow(&b, v)
	for _, want := range []string{"cnd_1a2b3c4d  candidate", "base:      " + base, "revision:  " + rev, "ref:       " + ref,
		ids["Queued"] + " approved " + approved, "extracted: " + ids["Parked"], "    " + ref + " " + rev,
		"passed:    integration-tests on " + rev, "(current)", "land:      landed " + rev + " (#120)", "output: " + land, "| To origin"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("candidate lacks %q:\n%s", want, b.String())
		}
	}
	// The story it carried names it only while the candidate is unfinished.
	if sv, _ := buildShow(s, ids["Queued"], time.Now(), noBlobs); sv.CarriedBy != "" {
		t.Fatalf("a landed candidate still carries: %+v", sv)
	}
}

// AC3 and AC4: through the command, --json prints one valid object with
// the structured fields; an unknown item fails naming it.
func TestShowCommandJSONAndUnknown(t *testing.T) {
	f, ids := showLedger(t)
	g := globals{dir: f.Dir}
	out, err := stdout(t, func() error { return showCommand([]string{ids["Parked"], "--json"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	dec := json.NewDecoder(strings.NewReader(out))
	if err := dec.Decode(&v); err != nil || dec.More() {
		t.Fatalf("not one JSON object: %v\n%s", err, out)
	}
	hold, _ := v["hold"].(map[string]any)
	if v["id"] != ids["Parked"] || v["kind"] != "story" || v["state"] != "parked" || v["workflow"] != "delivery" ||
		hold["obligation"] != "parked" || hold["reason"] != "waiting on the design review" || v["gates"] == nil || v["evidence"] == nil {
		t.Fatalf("show --json: %s", out)
	}
	if human, err := stdout(t, func() error { return showCommand([]string{ids["Parked"]}, g) }); err != nil || !strings.Contains(human, "state:     parked") {
		t.Fatalf("show: %v\n%s", err, human)
	}
	_, err = stdout(t, func() error { return showCommand([]string{"sto_00000000"}, g) })
	if err == nil || !strings.Contains(err.Error(), `no item "sto_00000000"`) {
		t.Fatalf("unknown item: %v", err)
	}
	for _, args := range [][]string{nil, {"a", "b"}, {"--raw", "a"}} {
		if err := showCommand(args, g); err == nil || err.Error() != showUsage {
			t.Fatalf("show %v: %v", args, err)
		}
	}
}

// AC6: help commands and help release document satelle show ITEM [--json].
func TestHelpDocumentsShow(t *testing.T) {
	for _, name := range []string{"commands", "release"} {
		topic, _ := help.Lookup(name)
		if !strings.Contains(topic.Body, "satelle show ITEM [--json]") {
			t.Errorf("help %s does not document satelle show ITEM [--json]", name)
		}
	}
	if !strings.Contains(showUsage, "satelle show ITEM [--json]") {
		t.Fatalf("usage %q", showUsage)
	}
}

func TestShowJSONIsTheFrameItemTheWebShowsAC1(t *testing.T) {
	f, ids := showLedger(t)
	out, err := stdout(t, func() error { return showCommand([]string{ids["Queued"], "--json"}, globals{dir: f.Dir}) })
	if err != nil {
		t.Fatal(err)
	}
	var got frame.Item
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	want, err := frame.ItemOf(s, ids["Queued"], time.Now(), f.Blob)
	if err != nil {
		t.Fatal(err)
	}
	if want.Lease != nil {
		want.Lease.Live = got.Lease.Live
	}
	if n := len(want.StationTimes) - 1; n >= 0 && len(got.StationTimes) == n+1 && want.StationTimes[n].Station == want.Station {
		open, live := &want.StationTimes[n], got.StationTimes[n]
		open.Waited, open.WaitSeconds, open.Worked, open.WorkSeconds = live.Waited, live.WaitSeconds, live.Worked, live.WorkSeconds
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if !bytes.Equal(a, b) || got.Version != 1 || got.Presentations == nil || got.Requests == nil {
		t.Fatalf("AC1: show --json is not frame.Item:\n%s\n%s", a, b)
	}
}

func TestShowJSONEvidenceFromFrameCitedAC2(t *testing.T) {
	f, ids := showLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	id := ids["Queued"]
	output, free := factory.BlobDigest([]byte("cited output")), factory.BlobDigest([]byte("typed in a park reason"))
	r, _ := json.Marshal(factory.CheckResult{Gate: "unit", Result: "pass", Output: output})
	park, _ := json.Marshal(map[string]string{"why": free})
	answer, _ := json.Marshal(map[string]string{"answer": "see " + free})
	s.Events = append(s.Events,
		factory.Event{Sequence: 98, Operation: factory.OpPark, Subject: id, Station: "code", Evidence: string(park)},
		factory.Event{Sequence: 99, Operation: factory.OpGateResult, Subject: id, Station: "code", Evidence: string(r)},
		factory.Event{Sequence: 100, Operation: "request.answer", Subject: id, Evidence: string(answer)})
	v, err := buildShow(s, id, time.Now(), noBlobs)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(v)
	var out struct {
		Evidence []map[string]any `json:"evidence"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Evidence) != 1 || out.Evidence[0]["digest"] != output || out.Evidence[0]["gate"] != "unit" || out.Evidence[0]["field"] != "output" {
		t.Fatalf("AC2: show --json evidence %v", out.Evidence)
	}
}

func TestAC6ShowGivesTheWaitApartFromTheWorkAtEachStation(t *testing.T) {
	v := frame.Item{ID: "sto_x", Kind: "story", Title: "X", StationTimes: []factory.StationSplit{
		{Station: "code", Kind: factory.StationPerformer, Visits: 2, WaitLabel: "waiting for a slot", WorkLabel: "agent", Waited: "14m", WaitSeconds: 840, Worked: "1h2m", WorkSeconds: 3720},
		{Station: "unit", Kind: factory.StationGate, Visits: 1, WaitLabel: "waiting for the gate", WorkLabel: "gate", Waited: "1h1m", WaitSeconds: 3660, Worked: "3m", WorkSeconds: 180}}}
	var b bytes.Buffer
	writeShow(&b, v)
	want := "time at stations:\n  code: waited 14m (waiting for a slot), worked 1h2m (agent), 2 visits\n  unit: waited 1h1m (waiting for the gate), worked 3m (gate), 1 visit\n"
	if !strings.Contains(b.String(), want) {
		t.Fatalf("AC6: show prints\n%s", b.String())
	}
}
