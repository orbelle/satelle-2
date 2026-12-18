package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// S22 rework round 1: the review's must-fix items on the ledger side.

// openMerged opens m1's candidate with two stories and records its build.
func openMerged(t *testing.T, f *Factory) (*Item, string, string) {
	t.Helper()
	a := approvedStory(t, f, revC)
	b := approvedStory(t, f, revD)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a, b}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revB, Stories: []string{a, b}}); err != nil {
		t.Fatal(err)
	}
	return c, a, b
}

func candidate(t *testing.T, f *Factory, id string) *Item {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Items[id]
}

// Must-fix 1: a landing needs an enforced pass on the exact revision under
// the applied policy. Kind and mode are the policy's, not the caller's; a
// pass is void once another policy is applied; a failing or merely passing
// gate that is not enforced holds the candidate.
func TestTrainLandsOnlyOnAnEnforcedPassUnderTheAppliedPolicy(t *testing.T) {
	f, _ := trainLedger(t)
	c, _, _ := openMerged(t, f)
	// The caller claims observe for a gate the policy enforces: refused, so
	// a rejection cannot pass as would_refuse.
	lying := passing("it", revB, revA)
	lying.Result, lying.Mode = "reject", kernel.Observe
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{lying}}); err == nil {
		t.Fatal("a result whose mode differs from the applied policy's was accepted")
	}
	judged := passing("it", revB, revA)
	judged.Kind = "judge"
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{judged}}); err == nil {
		t.Fatal("a result whose kind differs from the applied policy's was accepted")
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}}); err != nil {
		t.Fatal(err)
	}
	it := candidate(t, f, c.ID)
	if it.Station != "land" || !it.Train.PassedOn("check", revA) || it.Train.Passed["check"] != (TrainPass{Revision: revB, Policy: revA}) {
		t.Fatalf("enforced pass not bound to revision and policy: %s %+v", it.Station, it.Train.Passed)
	}
	// A policy applied since voids the pass: the landing is refused until
	// the candidate passes again under it.
	if _, err := f.ApplyPolicy("bob", "", source(trainProcess(kernel.Enforce), revD, nil)); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepLanded, Revision: revB}); err == nil || !strings.Contains(err.Error(), "enforced pass") {
		t.Fatalf("landed on a pass under a policy no longer applied: %v", err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepRebuild, Cause: "policy changed"}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	stories := s.Items[c.ID].Train.Stories
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revC, Stories: stories}); err != nil {
		t.Fatal(err)
	}
	again := passing("it", revC, revA)
	again.Policy = revD
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{again}}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepLanded, Revision: revC}); err != nil {
		t.Fatalf("an enforced pass under the applied policy did not land: %v", err)
	}

	// Gates that are not enforced never let a candidate land.
	for _, tc := range []struct{ result, cause string }{{"reject", "gate-failed"}, {"pass", "not-enforced"}} {
		g, _ := trainLedgerMode(t, kernel.Observe)
		c, _, _ := openMerged(t, g)
		r := passing("it", revB, revA)
		r.Mode, r.Result = kernel.Observe, tc.result
		if err := g.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{r}}); err != nil {
			t.Fatal(err)
		}
		s, _ := g.Snapshot()
		it := s.Items[c.ID]
		if it.Hold == nil || it.Hold.Obligation != tc.cause || it.Station != "check" || len(it.Train.Passed) != 0 || it.Lease != nil {
			t.Fatalf("%s under observe: station %s hold %+v passed %+v", tc.result, it.Station, it.Hold, it.Train.Passed)
		}
		refusals := 0
		for _, e := range s.Events {
			if e.Subject == c.ID && e.Operation == OpWouldRefuse {
				refusals++
			}
		}
		if want := map[string]int{"reject": 1, "pass": 0}[tc.result]; refusals != want {
			t.Fatalf("%s under observe: %d would_refuse events, want %d", tc.result, refusals, want)
		}
	}
}

// Must-fix 2: the candidate ref is derived from the candidate and its
// build, one per build; a step naming any branch, main above all, is
// refused.
func TestTrainCandidateRefIsDerivedPerBuild(t *testing.T) {
	f, _ := trainLedger(t)
	a := approvedStory(t, f, revC)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	for _, branch := range []string{"main", "story/" + a, "candidate/" + c.ID} {
		err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revB, Branch: branch, Stories: []string{a}})
		if err == nil {
			t.Fatalf("a merge naming branch %q was recorded", branch)
		}
	}
	if candidate(t, f, c.ID).Station != "merge" {
		t.Fatal("a refused step moved the candidate")
	}
	first := TrainBranch("candidate", c.ID, revB)
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revA, Revision: revB, Branch: first, Stories: []string{a}}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepRebuild, Cause: "main moved"}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepMerged, Base: revD, Revision: revC, Stories: []string{a}}); err != nil {
		t.Fatal(err)
	}
	tr := candidate(t, f, c.ID).Train
	second := TrainBranch("candidate", c.ID, revC)
	if tr.Branch != second || len(tr.Refs) != 2 || tr.Refs[first] != revB || tr.Refs[second] != revC {
		t.Fatalf("refs: branch %s refs %v", tr.Branch, tr.Refs)
	}
	if !TrainBranchOf("candidate", c.ID, first) || TrainBranchOf("candidate", c.ID, "main") || TrainBranchOf("candidate", c.ID, "candidate/"+c.ID) {
		t.Fatal("TrainBranchOf")
	}
}

// Must-fix 4: an extracted story's return carries failed[] like a gated
// return, so its rework sees the gate, findings and output.
func TestTrainExtractionCarriesFailed(t *testing.T) {
	f, _ := trainLedger(t)
	c, a, b := openMerged(t, f)
	out, _ := f.PutBlob([]byte("FAIL TestPair\n"))
	r := passing("it", revB, revA)
	r.Result, r.Output, r.Findings = "reject", out, []Finding{{ID: "TestPair", Text: "left and right clash"}}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{r}}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: b, Cause: "gates", Findings: r.Findings}); err != nil {
		t.Fatal(err)
	}
	conflict, _ := f.PutBlob([]byte("CONFLICT (content): shared.txt\n"))
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepExtract, Story: a, Cause: "conflict", Output: conflict}); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	failed := func(id string) []map[string]any {
		for i := len(s.Events) - 1; i >= 0; i-- {
			if e := s.Events[i]; e.Subject == id && e.Operation == OpReturn {
				var ev struct{ Failed []map[string]any }
				_ = json.Unmarshal([]byte(e.Evidence), &ev)
				return ev.Failed
			}
		}
		return nil
	}
	if fb := failed(b); len(fb) != 1 || fb[0]["gate"] != "it" || fb[0]["output"] != out || !strings.Contains(mustJSON(fb[0]["findings"]), "TestPair") {
		t.Fatalf("gate extraction failed[]: %+v", fb)
	}
	if fa := failed(a); len(fa) != 1 || fa[0]["gate"] != "conflict" || fa[0]["output"] != conflict {
		t.Fatalf("conflict extraction failed[]: %+v", fa)
	}
}

// Must-fix 5: a live train lease is refused to everyone, its holder's own
// actor name included; the holder renews.
func TestTrainLiveLeaseIsNobodysToClaim(t *testing.T) {
	f, now := trainLedger(t)
	c, _, _ := openMerged(t, f)
	for _, actor := range []string{"m1", "m2"} {
		if _, err := f.ClaimTrain(actor, c.ID); !errors.Is(err, ErrLeased) {
			t.Fatalf("%s claimed a live train lease: %v", actor, err)
		}
	}
	if candidate(t, f, c.ID).Epoch != 1 {
		t.Fatal("a refused claim moved the epoch")
	}
	if _, err := f.Renew("m1", c.ID, 1); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(LeaseSeconds*time.Second + time.Second)
	if it, err := f.ClaimTrain("m1", c.ID); err != nil || it.Epoch != 2 {
		t.Fatalf("claim of an expired lease: %v", err)
	}
}

// Must-fix 7: the driver role is checked on every record and renewal, so a
// revoked principal stops at once.
func TestTrainRevokedDriverCannotRecordOrRenew(t *testing.T) {
	f, _ := trainLedger(t)
	c, _, _ := openMerged(t, f)
	if err := f.AddPrincipal("bob", "m1", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Renew("m1", c.ID, 1); err == nil || !strings.Contains(err.Error(), DriverRole) {
		t.Fatalf("a revoked driver renewed: %v", err)
	}
	if err := f.RecordTrain("m1", c.ID, 1, TrainStep{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}}); err == nil || !strings.Contains(err.Error(), DriverRole) {
		t.Fatalf("a revoked driver recorded: %v", err)
	}
	if candidate(t, f, c.ID).Station != "check" {
		t.Fatal("a revoked driver's step moved the candidate")
	}
}

// Must-fix 8: park, the driver's not-built hold and the first enable work
// on items whose lease expired (a held item has no lease); a live lease
// still refuses them.
func TestHoldsClearAnExpiredLease(t *testing.T) {
	f, now := trainLedger(t)
	claimed := func() string {
		t.Helper()
		raised++
		r, err := raiseConfirmed(f, "bob", StoryFile{Title: fmt.Sprintf("leased %d", raised), Body: "## Intent\nl\n"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Claim("dev", Claim{Item: r.ID}); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	live, parked, held := claimed(), claimed(), claimed()
	if wrote, err := f.DriverHold(live, "code", "not built"); wrote || err == nil {
		t.Fatalf("held under a live lease: %v %v", wrote, err)
	}
	*now = now.Add(LeaseSeconds*time.Second + time.Second)
	if err := f.Park("bob", parked, "stop"); err != nil {
		t.Fatalf("park on an expired lease: %v", err)
	}
	if wrote, err := f.DriverHold(held, "code", "not built"); !wrote || err != nil {
		t.Fatalf("driver hold on an expired lease: %v %v", wrote, err)
	}
	enabled, err := f.EnableDriver(false)
	if err != nil {
		t.Fatalf("first enable with an expired lease: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{live, parked, held} {
		if it := s.Items[id]; it.Hold == nil || it.Lease != nil {
			t.Fatalf("%s: hold %+v lease %+v", id, it.Hold, it.Lease)
		}
	}
	if len(enabled) != 1 || enabled[0] != live {
		t.Fatalf("first enable parked %v, want %s", enabled, live)
	}
}
