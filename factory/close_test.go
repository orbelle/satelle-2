package factory

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const landedSHA = "0123456789abcdef0123456789abcdef01234567"

func lastEvent(t *testing.T, f *Factory) Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Events[len(s.Events)-1]
}

func closeFixture(t *testing.T) *Factory {
	t.Helper()
	f, _ := trainLedger(t)
	if err := f.AddPrincipal("bob", "ann", kernel.Principal{Person: true, Roles: []string{"intake", "operator"}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func raiseStory(t *testing.T, f *Factory, title string) string {
	t.Helper()
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: title, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

// AC1: the owner closes a parked story and a waiting story as done at the
// landed commit; story.close records the revision and why, the hold or
// wait is cleared and the route frozen.
func TestCloseStoryParkedOrWaiting(t *testing.T) {
	f := closeFixture(t)
	parked := raiseStory(t, f, "parked")
	if err := f.Park("bob", parked, "merged by a PR"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", parked, landedSHA, "  merged by PR #12  "); err != nil {
		t.Fatal(err)
	}
	e := lastEvent(t, f)
	var ev map[string]string
	if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if e.Operation != OpStoryClose || e.Subject != parked || e.Actor != "bob" || ev["revision"] != landedSHA || ev["why"] != "merged by PR #12" {
		t.Fatalf("story.close event: %+v", e)
	}
	s, _ := f.Snapshot()
	it := s.Items[parked]
	if !it.Done || it.Revision != landedSHA || it.Hold != nil || it.CheckWait != nil || it.Lease != nil ||
		!slices.Equal(it.Route, []string{"code", "approved", "done"}) {
		t.Fatalf("closed story: %+v", it)
	}

	waiting := raiseStory(t, f, "waiting")
	if _, err := f.DriverWait(waiting, "code", "no agent"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", waiting, landedSHA, "landed"); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if it := s.Items[waiting]; !it.Done || it.CheckWait != nil {
		t.Fatalf("closed waiting story: %+v", it)
	}
	if err := f.CloseStory("bob", waiting, landedSHA, "again"); err == nil {
		t.Fatal("closed a done story twice")
	}
	// An active story is parked first, so serve is not working it.
	active := raiseStory(t, f, "active")
	if err := f.CloseStory("bob", active, landedSHA, "landed"); err == nil || !strings.Contains(err.Error(), "park") {
		t.Fatalf("closed an active story: %v", err)
	}
	// The factory records only a full commit ID.
	if err := f.Park("bob", active, "x"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", active, "0123abc", "landed"); err == nil {
		t.Fatal("closed at an abbreviated revision")
	}
}

// AC3: an agent, a person without role owner, a live lease or a missing
// why is refused, for close and cancel alike, and nothing is recorded.
func TestCloseAndCancelRefusals(t *testing.T) {
	f := closeFixture(t)
	id := raiseStory(t, f, "refused")
	leased, err := f.Claim("dev", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	other := raiseStory(t, f, "parked")
	if err := f.Park("bob", other, "x"); err != nil {
		t.Fatal(err)
	}
	before, _ := f.Snapshot()
	for name, try := range map[string]func() error{
		"close agent":      func() error { return f.CloseStory("dev", other, landedSHA, "why") },
		"close non-owner":  func() error { return f.CloseStory("ann", other, landedSHA, "why") },
		"close no why":     func() error { return f.CloseStory("bob", other, landedSHA, "  ") },
		"close leased":     func() error { return f.CloseStory("bob", id, landedSHA, "why") },
		"close unknown":    func() error { return f.CloseStory("bob", "sto_00000000", landedSHA, "why") },
		"cancel agent":     func() error { return f.CancelStory("dev", other, "why", "") },
		"cancel non-owner": func() error { return f.CancelStory("ann", other, "why", "") },
		"cancel no why":    func() error { return f.CancelStory("bob", other, "", "") },
		"cancel leased":    func() error { return f.CancelStory("bob", id, "why", "") },
	} {
		if err := try(); err == nil {
			t.Errorf("%s: not refused", name)
		}
	}
	after, _ := f.Snapshot()
	if after.Sequence != before.Sequence {
		t.Fatalf("a refusal recorded %d events", after.Sequence-before.Sequence)
	}
	if err := f.Release("dev", id, leased.Lease.Epoch); err != nil {
		t.Fatal(err)
	}
	if err := f.CancelStory("bob", id, "no longer wanted", ""); err != nil {
		t.Fatalf("cancel once the lease ended: %v", err)
	}
}

// AC4: the owner cancels an active, a parked and a waiting story, the
// last superseded by another; story.cancel records why and superseded_by,
// and a cancelled story is never claimed again. AC5: an unknown or the
// story's own ID as --superseded-by is refused and records nothing.
func TestCancelStory(t *testing.T) {
	f := closeFixture(t)
	active := raiseStory(t, f, "active")
	parked := raiseStory(t, f, "parked")
	waiting := raiseStory(t, f, "waiting")
	successor := raiseStory(t, f, "successor")
	if err := f.Park("bob", parked, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.DriverWait(waiting, "code", "no agent"); err != nil {
		t.Fatal(err)
	}

	before, _ := f.Snapshot()
	for name, by := range map[string]string{"unknown": "sto_00000000", "itself": waiting} {
		if err := f.CancelStory("bob", waiting, "superseded", by); err == nil {
			t.Errorf("AC5 %s: superseded-by not refused", name)
		}
	}
	if after, _ := f.Snapshot(); after.Sequence != before.Sequence {
		t.Fatal("AC5: a refused cancel recorded an event")
	}

	for _, id := range []string{active, parked} {
		if err := f.CancelStory("bob", id, "obsolete", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.CancelStory("bob", waiting, "replaced", successor); err != nil {
		t.Fatal(err)
	}
	e := lastEvent(t, f)
	var ev map[string]string
	if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if e.Operation != OpStoryCancel || e.Subject != waiting || ev["why"] != "replaced" || ev["superseded_by"] != successor {
		t.Fatalf("story.cancel event: %+v", e)
	}
	s, _ := f.Snapshot()
	for _, id := range []string{active, parked, waiting} {
		if it := s.Items[id]; !it.Cancelled || it.Hold != nil || it.CheckWait != nil || it.Done {
			t.Fatalf("cancelled story %s: %+v", id, it)
		}
	}
	if _, err := f.Claim("dev", Claim{Item: active}); err == nil {
		t.Fatal("claimed a cancelled story")
	}
	if err := f.CancelStory("bob", active, "again", ""); err == nil {
		t.Fatal("cancelled twice")
	}
	if err := f.CloseStory("bob", parked, landedSHA, "landed"); err == nil {
		t.Fatal("closed a cancelled story")
	}
}

func TestAC1AC3OrchestratorCancelsAStoryLandedElsewhere(t *testing.T) {
	f := closeFixture(t)
	if err := f.AddPrincipal("bob", "orc", kernel.Principal{Roles: []string{OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	duplicate := raiseStory(t, f, "duplicate")
	plain := raiseStory(t, f, "plain")
	if err := f.Park("bob", duplicate, "moved to the second host"); err != nil {
		t.Fatal(err)
	}

	before, _ := f.Snapshot()
	for name, try := range map[string]func() error{
		"AC3 orchestrator with neither": func() error { return f.CancelStory("orc", plain, "not wanted", "") },
		"abbreviated commit":            func() error { return f.CancelLandedStory("orc", duplicate, "landed", "0123abc") },
		"developer":                     func() error { return f.CancelLandedStory("dev", duplicate, "landed", landedSHA) },
		"no why":                        func() error { return f.CancelLandedStory("orc", duplicate, " ", landedSHA) },
	} {
		if err := try(); err == nil {
			t.Errorf("%s: not refused", name)
		} else if name == "AC3 orchestrator with neither" && !strings.Contains(err.Error(), "role owner") {
			t.Errorf("%s: not refused as a person's act: %v", name, err)
		}
	}
	if after, _ := f.Snapshot(); after.Sequence != before.Sequence {
		t.Fatalf("a refusal recorded %d events", after.Sequence-before.Sequence)
	}

	if err := f.CancelLandedStory("orc", duplicate, "  landed on the second host  ", landedSHA); err != nil {
		t.Fatalf("AC1: %v", err)
	}
	e := lastEvent(t, f)
	var ev map[string]string
	if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
		t.Fatal(err)
	}
	if e.Operation != OpStoryCancel || e.Subject != duplicate || e.Actor != "orc" || ev["landed_at"] != landedSHA || ev["why"] != "landed on the second host" || ev["superseded_by"] != "" {
		t.Fatalf("AC1 story.cancel event: %+v", e)
	}
	s, _ := f.Snapshot()
	if it := s.Items[duplicate]; !it.Cancelled || it.Done || it.Hold != nil {
		t.Fatalf("AC1 cancelled story: %+v", it)
	}
}
