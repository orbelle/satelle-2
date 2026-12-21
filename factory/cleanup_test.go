package factory

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func cleanupPrincipals(t *testing.T, f *Factory) {
	t.Helper()
	for name, p := range map[string]kernel.Principal{
		"orc":   {Roles: []string{OrchestratorRole}},
		"olive": {Person: true, Roles: []string{OperatorRole}},
		"ivy":   {Person: true, Roles: []string{"intake"}},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAC1OrchestratorOrOperatorCancelsWithoutEvidence(t *testing.T) {
	f := closeFixture(t)
	cleanupPrincipals(t, f)
	unconfirmed, err := f.NewStory("ivy", StoryFile{Title: "unconfirmed", Body: "## Intent\nunconfirmed\n"})
	if err != nil {
		t.Fatal(err)
	}
	if !unconfirmed.Item.AwaitsConfirmation() {
		t.Fatalf("fixture story is confirmed: %+v", unconfirmed.Item)
	}
	parked := raiseStory(t, f, "parked")
	if err := f.Park("bob", parked, "x"); err != nil {
		t.Fatal(err)
	}
	waiting := raiseStory(t, f, "waiting")
	if _, err := f.DriverWait(waiting, "code", "no agent"); err != nil {
		t.Fatal(err)
	}
	leased := raiseStory(t, f, "leased")
	if _, err := f.Claim("dev", Claim{Item: leased}); err != nil {
		t.Fatal(err)
	}

	before, _ := f.Snapshot()
	for name, try := range map[string]func() error{
		"intake person": func() error { return f.CancelStory("ivy", parked, "not wanted", "") },
		"agent":         func() error { return f.CancelStory("dev", parked, "not wanted", "") },
		"live lease":    func() error { return f.CancelStory("orc", leased, "not wanted", "") },
		"no why":        func() error { return f.CancelStory("olive", parked, " ", "") },
	} {
		if err := try(); err == nil {
			t.Errorf("AC1 %s: not refused", name)
		}
	}
	if after, _ := f.Snapshot(); after.Sequence != before.Sequence {
		t.Fatalf("AC1: a refusal recorded %d events", after.Sequence-before.Sequence)
	}

	for id, by := range map[string]string{unconfirmed.ID: "orc", parked: "olive", waiting: "orc"} {
		if err := f.CancelStory(by, id, "  duplicate of other work  ", ""); err != nil {
			t.Fatalf("AC1 %s cancels %s: %v", by, id, err)
		}
		s, _ := f.Snapshot()
		e, ok := subjectEvent(s, id, OpStoryCancel)
		var ev map[string]string
		if !ok || json.Unmarshal([]byte(e.Evidence), &ev) != nil {
			t.Fatalf("AC1 %s: no story.cancel event", id)
		}
		if e.Actor != by || ev["why"] != "duplicate of other work" || ev["superseded_by"] != "" || ev["landed_at"] != "" {
			t.Fatalf("AC1 %s story.cancel names %s: %s", id, e.Actor, e.Evidence)
		}
		if it := s.Items[id]; !it.Cancelled || it.Done || it.Hold != nil || it.CheckWait != nil {
			t.Fatalf("AC1 cancelled story %s: %+v", id, it)
		}
	}
}

func TestAC1AnOperatorCancelsWithSupersededByOrLandedAt(t *testing.T) {
	f := closeFixture(t)
	cleanupPrincipals(t, f)
	superseded, landed, successor := raiseStory(t, f, "superseded"), raiseStory(t, f, "landed"), raiseStory(t, f, "successor")
	for _, id := range []string{superseded, landed} {
		if err := f.Park("bob", id, "x"); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := f.Snapshot()
	for name, try := range map[string]func() error{
		"intake person superseded": func() error { return f.CancelStory("ivy", superseded, "replaced", successor) },
		"intake person landed":     func() error { return f.CancelLandedStory("ivy", landed, "landed", landedSHA) },
		"agent landed":             func() error { return f.CancelLandedStory("dev", landed, "landed", landedSHA) },
	} {
		if err := try(); err == nil {
			t.Errorf("AC1 %s: not refused", name)
		}
	}
	if after, _ := f.Snapshot(); after.Sequence != before.Sequence {
		t.Fatalf("AC1: a refusal recorded %d events", after.Sequence-before.Sequence)
	}
	if err := f.CancelStory("olive", superseded, "replaced", successor); err != nil {
		t.Fatalf("AC1 an operator cancels a superseded story: %v", err)
	}
	if err := f.CancelLandedStory("olive", landed, "landed by hand", landedSHA); err != nil {
		t.Fatalf("AC1 an operator cancels a story landed elsewhere: %v", err)
	}
	s, _ := f.Snapshot()
	for id, key := range map[string]string{superseded: "superseded_by", landed: "landed_at"} {
		e, ok := subjectEvent(s, id, OpStoryCancel)
		var ev map[string]string
		if !ok || json.Unmarshal([]byte(e.Evidence), &ev) != nil || e.Actor != "olive" || ev[key] == "" {
			t.Fatalf("AC1 %s story.cancel: %+v", id, e)
		}
		if !s.Items[id].Cancelled {
			t.Fatalf("AC1 %s not cancelled", id)
		}
	}
}

func heldLandedCandidate(t *testing.T) (*Factory, string, string) {
	t.Helper()
	f := postLandLedger(t)
	cleanupPrincipals(t, f)
	a := approvedStory(t, f, revC)
	c, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{a}})
	if err != nil {
		t.Fatal(err)
	}
	failed := TrainStep{Step: StepFailed, Cause: "post-land", Why: "deploy failed", Evidence: BlobDigest([]byte("deploy: 502"))}
	for _, step := range []TrainStep{
		{Step: StepMerged, Base: revA, Revision: revB, Stories: []string{a}},
		{Step: StepTested, Results: []CheckResult{passing("it", revB, revA)}},
		{Step: StepLanded, Revision: revB},
		failed, failed,
	} {
		if err := f.RecordTrain("m1", c.ID, 1, step); err != nil {
			t.Fatalf("%s: %v", step.Step, err)
		}
	}
	s, _ := f.Snapshot()
	if cand := s.Items[c.ID]; cand.Hold == nil || cand.Station != "rebuild" || cand.Train.Landed != revB {
		t.Fatalf("fixture candidate not held after landing: %+v", cand)
	}
	return f, c.ID, a
}

func TestAC2CloseEndsALandedCandidatesPostLandHold(t *testing.T) {
	for _, by := range []string{"orc", "olive"} {
		t.Run(by, func(t *testing.T) {
			f, id, story := heldLandedCandidate(t)
			before, _ := f.Snapshot()
			for name, try := range map[string]func() error{
				"intake person": func() error { _, err := f.CloseCandidate("ivy", id, "live already"); return err },
				"agent":         func() error { _, err := f.CloseCandidate("dev", id, "live already"); return err },
				"no why":        func() error { _, err := f.CloseCandidate(by, id, "  "); return err },
				"a story":       func() error { _, err := f.CloseCandidate(by, story, "live already"); return err },
			} {
				if err := try(); err == nil {
					t.Errorf("AC2 %s: not refused", name)
				}
			}
			if after, _ := f.Snapshot(); after.Sequence != before.Sequence {
				t.Fatalf("AC2: a refusal recorded %d events", after.Sequence-before.Sequence)
			}

			it, err := f.CloseCandidate(by, id, "the change is already live")
			if err != nil {
				t.Fatalf("AC2: %v", err)
			}
			if it == nil || !it.Done || it.Cancelled || it.Hold != nil || it.Lease != nil || it.Train.Landed != revB {
				t.Fatalf("AC2 closed candidate: %+v", it)
			}
			s, _ := f.Snapshot()
			e, ok := subjectEvent(s, id, OpCandidateClosed)
			if !ok || e.Actor != by || !strings.Contains(e.Evidence, "the change is already live") || !strings.Contains(e.Evidence, revB) {
				t.Fatalf("AC2 candidate.closed event: %+v", e)
			}
			if st := s.Items[story]; !st.Done || st.Cancelled || st.Revision != revB {
				t.Fatalf("AC2: the landing's story does not stand: %+v", st)
			}
			if active(s.Items[id]) {
				t.Fatal("AC2: the closed candidate is still active")
			}
			if _, err := f.ClaimTrain("m1", id); err == nil {
				t.Fatal("AC2: the closed candidate was claimed, so its post-land command would run again")
			}
			if _, err := f.CloseCandidate(by, id, "again"); err == nil {
				t.Fatal("AC2: closed twice")
			}
		})
	}
}

func TestAC2CloseRefusesACandidateThatHasNotLanded(t *testing.T) {
	f, _ := abandonLedger(t)
	cleanupPrincipals(t, f)
	a := approvedStory(t, f, revC)
	c := heldCandidate(t, f, a)
	if _, err := f.CloseCandidate("orc", c.ID, "not wanted"); err == nil || !strings.Contains(err.Error(), "candidate abandon") {
		t.Fatalf("AC2: an unlanded candidate was closed or refused without naming abandon: %v", err)
	}
}

func raisedRequest(t *testing.T, f *Factory, id string, a Andon) {
	t.Helper()
	if a.Asker == "" {
		a.Asker = "satelle"
	}
	a.Status, a.Verdict, a.Screener = "forwarded", "forward", "unscreened"
	if err := f.update(func(s *State) error {
		s.Items[id] = &Item{ID: id, Kind: RequestKind, Fields: map[string]string{"title": a.Question}, Andon: &a}
		s.record("satelle", "request.new", id, "", mustJSON(map[string]any{"cause": a.Cause, "item": a.Item}))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func requestClosed(t *testing.T, s *State, id string) Event {
	t.Helper()
	it := s.Items[id]
	if it == nil || !it.Done || it.Andon.Status != RequestClosed {
		t.Fatalf("%s is not closed: %+v", id, it)
	}
	e, ok := subjectEvent(s, id, OpRequestClosed)
	if !ok {
		t.Fatalf("%s: no request.closed event", id)
	}
	return e
}

func TestAC3MootRequestsCloseThemselvesNamingWhy(t *testing.T) {
	f, _ := abandonLedger(t)
	cleanupPrincipals(t, f)
	cancelled := heldCandidate(t, f, approvedStory(t, f, revC))
	if _, err := f.AbandonTrain("orc", cancelled.ID, "superseded"); err != nil {
		t.Fatal(err)
	}
	running, err := f.OpenTrain("m1", "ship", "self", TrainStep{Step: StepSelect, Stories: []string{approvedStory(t, f, revD)}})
	if err != nil {
		t.Fatal(err)
	}
	raisedRequest(t, f, "req_0000a001", Andon{Kind: "action", Question: "stopped", Cause: FactoryStoppedCause + ":2026-12-20T10:00:00Z"})
	raisedRequest(t, f, "req_0000a002", Andon{Kind: "action", Question: "stopped now", Cause: FactoryStoppedCause + ":2026-12-21T08:00:00Z"})
	raisedRequest(t, f, "req_0000b001", Andon{Kind: "approval", Question: "accept main", Cause: FailureUntraceable, Item: cancelled.ID, Revision: revA})
	raisedRequest(t, f, "req_0000b002", Andon{Kind: "approval", Question: "accept main", Cause: FailureUntraceable, Item: running.ID, Revision: revA})

	closed, err := f.CloseMootRequests([]string{"2026-12-21T08:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(closed, ",") != "req_0000a001,req_0000b001" {
		t.Fatalf("AC3 closed %v", closed)
	}
	s, _ := f.Snapshot()
	if e := requestClosed(t, s, "req_0000a001"); !strings.Contains(e.Evidence, "the factory moves again") || e.Actor != "satelle" {
		t.Fatalf("AC3 factory-stopped close names no why: %+v", e)
	}
	if e := requestClosed(t, s, "req_0000b001"); !strings.Contains(e.Evidence, cancelled.ID+" is cancelled") {
		t.Fatalf("AC3 accept-main close names no why: %+v", e)
	}
	for _, id := range []string{"req_0000a002", "req_0000b002"} {
		if it := s.Items[id]; it.Done || it.Andon.Status != "forwarded" {
			t.Fatalf("AC3 %s, whose condition holds, was closed: %+v", id, it.Andon)
		}
	}
	if again, err := f.CloseMootRequests([]string{"2026-12-21T08:00:00Z"}); err != nil || len(again) != 0 {
		t.Fatalf("AC3 a second sweep closed %v: %v", again, err)
	}
	if after, _ := f.Snapshot(); after.Sequence != s.Sequence {
		t.Fatal("AC3 a sweep with nothing moot recorded an event")
	}
}

func TestAC3AnAcceptMainRequestClosesWhenItsCandidateLanded(t *testing.T) {
	f, id, _ := heldLandedCandidate(t)
	raisedRequest(t, f, "req_0000e001", Andon{Kind: "approval", Question: "accept main", Cause: FailureUntraceable, Item: id, Revision: revA})
	closed, err := f.CloseMootRequests(nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(closed, ",") != "req_0000e001" {
		t.Fatalf("AC3 closed %v", closed)
	}
	s, _ := f.Snapshot()
	if e := requestClosed(t, s, "req_0000e001"); e.Actor != "satelle" || !strings.Contains(e.Evidence, id+" landed "+short(revB)) {
		t.Fatalf("AC3 accept-main close for a landed candidate names no why: %+v", e)
	}
}

func TestAC3OrchestratorOrOperatorClosesARequestSatelleRaised(t *testing.T) {
	f, _ := abandonLedger(t)
	cleanupPrincipals(t, f)
	raisedRequest(t, f, "req_0000c001", Andon{Kind: "action", Question: "stopped", Cause: FactoryStoppedCause + ":2026-12-20T10:00:00Z"})
	raisedRequest(t, f, "req_0000c002", Andon{Kind: "action", Question: "stale", Cause: StaleBacklogCause})
	raisedRequest(t, f, "req_0000d001", Andon{Kind: "decision", Question: "which", Asker: "dev"})
	before, _ := f.Snapshot()
	for name, try := range map[string]func() error{
		"intake person": func() error { return f.CloseRequest("ivy", "req_0000c001", "stale") },
		"agent":         func() error { return f.CloseRequest("dev", "req_0000c001", "stale") },
		"no why":        func() error { return f.CloseRequest("orc", "req_0000c001", "") },
		"agent's ask":   func() error { return f.CloseRequest("orc", "req_0000d001", "stale") },
		"not a request": func() error { return f.CloseRequest("orc", "sto_00000000", "stale") },
	} {
		if err := try(); err == nil {
			t.Errorf("AC3 %s: not refused", name)
		}
	}
	if after, _ := f.Snapshot(); after.Sequence != before.Sequence {
		t.Fatalf("AC3: a refusal recorded %d events", after.Sequence-before.Sequence)
	}
	for id, by := range map[string]string{"req_0000c001": "orc", "req_0000c002": "olive"} {
		if err := f.CloseRequest(by, id, "the hub answers again"); err != nil {
			t.Fatalf("AC3 %s closes %s: %v", by, id, err)
		}
		s, _ := f.Snapshot()
		if e := requestClosed(t, s, id); e.Actor != by || !strings.Contains(e.Evidence, "the hub answers again") {
			t.Fatalf("AC3 request.closed: %+v", e)
		}
	}
	if err := f.CloseRequest("orc", "req_0000c001", "again"); err == nil {
		t.Fatal("AC3: closed twice")
	}
}

func TestAC4AnOperatorResumesAHeldStory(t *testing.T) {
	f, id := roundsHeld(t)
	if err := f.AddPrincipal("bob", "olive", kernel.Principal{Person: true, Roles: []string{OperatorRole}}); err != nil {
		t.Fatal(err)
	}
	if err := f.Resume("olive", id, Resume{Why: "the cause is fixed"}); err != nil {
		t.Fatalf("AC4: an operator's resume: %v", err)
	}
	s := snap(t, f)
	e, ok := subjectEvent(s, id, OpResume)
	if !ok || e.Actor != "olive" || s.Items[id].Hold != nil {
		t.Fatalf("AC4: resume by an operator: %+v hold %+v", e, s.Items[id].Hold)
	}
}
