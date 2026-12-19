package integration

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func untraceableRequests(s *factory.State) []*factory.Item {
	var out []*factory.Item
	for _, it := range s.Items {
		if it.Kind == factory.RequestKind && it.Andon != nil && it.Andon.Cause == factory.FailureUntraceable {
			out = append(out, it)
		}
	}
	return out
}

func untraceableSteps(s *factory.State, candidate string) int {
	n := 0
	for _, e := range events(s, candidate, factory.OpTrainStep) {
		if strings.Contains(e.Evidence, `"step":"untraceable"`) {
			n++
		}
	}
	return n
}

func (x *trainFixture) closedOutside(name string) (string, string) {
	t := x.t
	t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: "Land " + name + " by hand", Body: "## Intent\n" + name + "\n", Member: x.member})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Park("bob", r.ID, "the hub is down; the fix lands by hand"); err != nil {
		t.Fatal(err)
	}
	landed := pushOutside(t, x, name)
	if err := x.f.CloseStory("bob", r.ID, landed, "merged by pull request while the factory was stopped"); err != nil {
		t.Fatal(err)
	}
	return r.ID, landed
}

func heldCandidate(s *factory.State) *factory.Item {
	for _, it := range candidates(s) {
		if it.Train.Landed == "" && it.Hold != nil && !it.Done && !it.Cancelled {
			return it
		}
	}
	return nil
}

func ancestor(t *testing.T, dir, rev, of string) bool {
	t.Helper()
	return strings.TrimSpace(git(t, dir, "merge-base", rev, of)) == rev
}

func TestTraceableAC1AC4AStoryClosedAsLandedOutsideTheTrainLetsTheNextCandidateMergeWithoutAHold(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	first := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	x.landedOnce(x.state(x.f), candidates(x.state(x.f))[0], first)
	closed, landed := x.closedOutside("hubfix.txt")
	legacy := x.state(x.f)
	recorded := legacy.TraceableMains("self")
	legacy.Traceable = nil
	if got := legacy.TraceableMains("self"); !slices.Contains(got, landed) || !slices.Equal(got, recorded) {
		t.Fatalf("a ledger without recorded landings in its header scans %v, want %v holding the closed story's %s", got, recorded, landed)
	}
	second := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	s := x.state(x.f)
	if c := heldCandidate(s); c != nil {
		t.Fatalf("the candidate was held though %s was recorded landed at %s: %+v\n%s", closed, landed, c.Hold, x.logged())
	}
	if it := s.Items[second]; !it.Done {
		t.Fatalf("the story did not land on the main holding the recorded landing: %+v\n%s", it, x.logged())
	}
	for _, c := range candidates(s) {
		if n := untraceableSteps(s, c.ID); n != 0 {
			t.Fatalf("%s recorded %d untraceable step(s)", c.ID, n)
		}
	}
	if reqs := untraceableRequests(s); len(reqs) != 0 {
		t.Fatalf("a request was raised for a recorded landing: %+v", reqs[0].Andon)
	}
	if main := x.remoteMain(); !ancestor(t, x.repo, landed, main) {
		t.Fatalf("the candidate did not build on the main holding %s (main %s)", landed, main)
	}
	if got, want := factory.Reduce(s).TraceableMains("self"), s.TraceableMains("self"); !slices.Equal(got, want) || len(want) == 0 {
		t.Fatalf("a reduced replica's traceable landings %v, the full ledger's %v", got, want)
	}
}

func TestTraceableAC2AC4AnUnrecordedCommitRaisesOneRequestToTheOwnerNamingMemberCommitsAndAct(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	first := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	x.landedOnce(x.state(x.f), candidates(x.state(x.f))[0], first)
	outside := pushOutside(t, x, "outside.txt")
	x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	s := x.state(x.f)
	c := heldCandidate(s)
	if c == nil || c.Hold.Obligation != factory.ResumeProcess {
		t.Fatalf("the candidate was not held for the untraceable change\n%s", x.logged())
	}
	reqs := untraceableRequests(s)
	if len(reqs) != 1 {
		t.Fatalf("%d requests for the untraceable main, want 1", len(reqs))
	}
	a := reqs[0].Andon
	switch {
	case a.Status != "forwarded" || reqs[0].Done:
		t.Fatalf("the request was not forwarded to a person: %+v", a)
	case a.Role != factory.OwnerRole || a.Kind != "approval":
		t.Fatalf("the request is not the owner's approval: %+v", a)
	case a.Item != c.ID || a.Revision != outside:
		t.Fatalf("the request names %s at %s, want %s at %s", a.Item, a.Revision, c.ID, outside)
	case !strings.Contains(a.Question, "member self") || !strings.Contains(a.Question, outside) || !strings.Contains(a.Question, "satelle unpark "+c.ID):
		t.Fatalf("the question does not name the member, the commits and the act that accepts them: %s", a.Question)
	}
	if !strings.Contains(c.Hold.Evidence, reqs[0].ID) {
		t.Fatalf("the hold does not name its request %s: %s", reqs[0].ID, c.Hold.Evidence)
	}
	x.approve(x.f, "Add c", map[string]string{"c.txt": "c\n"})
	x.sweep(tr)
	x.sweep(tr)
	s = x.state(x.f)
	held := 0
	for _, it := range candidates(s) {
		if it.Hold != nil && it.Train.Landed == "" {
			held++
		}
	}
	if held < 2 {
		t.Fatalf("the second candidate was not held on the same main (%d held)\n%s", held, x.logged())
	}
	if reqs := untraceableRequests(s); len(reqs) != 1 {
		t.Fatalf("%d requests for the same untraceable main, want 1", len(reqs))
	}
}

func TestTraceableAC3AnAcceptedMainThatMovedOnByARecordedLandingIsNotHeldAgain(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	first := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	x.landedOnce(x.state(x.f), candidates(x.state(x.f))[0], first)
	pushOutside(t, x, "outside.txt")
	second := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	early := heldCandidate(x.state(x.f))
	if early == nil {
		t.Fatalf("the first candidate was not held\n%s", x.logged())
	}
	third := x.approve(x.f, "Add c", map[string]string{"c.txt": "c\n"})
	x.sweep(tr)
	var late *factory.Item
	for _, it := range candidates(x.state(x.f)) {
		if it.ID != early.ID && it.Hold != nil && it.Train.Landed == "" {
			late = it
		}
	}
	if late == nil {
		t.Fatalf("the second candidate was not held on the same main\n%s", x.logged())
	}
	if err := x.f.Unpark("bob", late.ID, "the outside commit is the hub fix"); err != nil {
		t.Fatal(err)
	}
	x.sweep(tr)
	if it := x.state(x.f).Items[third]; !it.Done {
		t.Fatalf("the unparked candidate did not land: %+v\n%s", it, x.logged())
	}
	moved := x.remoteMain()
	before := untraceableSteps(x.state(x.f), early.ID)
	if err := x.f.Unpark("bob", early.ID, "the outside commit is the hub fix"); err != nil {
		t.Fatal(err)
	}
	x.sweep(tr)
	s := x.state(x.f)
	if it := s.Items[early.ID]; it.Hold != nil {
		t.Fatalf("the candidate accepted at an older main was held again after main moved on by a landing: %+v\n%s", it.Hold, x.logged())
	}
	if n := untraceableSteps(s, early.ID); n != before {
		t.Fatalf("%s recorded another untraceable step after its main was accepted", early.ID)
	}
	if it := s.Items[second]; !it.Done {
		t.Fatalf("the story did not land: %+v\n%s", it, x.logged())
	}
	if main := x.remoteMain(); !ancestor(t, x.repo, moved, main) {
		t.Fatalf("the candidate did not build on the current main %s (main %s)", moved, main)
	}
}

func andonTrain(t *testing.T) *trainFixture {
	t.Helper()
	x := trainRepoWith(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}", "", nil, map[string]string{
		".satelle/workflows/delivery.toml": leveledDelivery,
		".satelle/requests.toml":           "[policies.risky]\nmode = \"approval\"\nrole = \"operator\"\nversion = 1\n",
	})
	if err := x.f.AddPrincipal("bob", "op", kernel.Principal{Roles: []string{"operator"}, Person: true}); err != nil {
		t.Fatal(err)
	}
	return x
}

func live(it *factory.Item) bool { return it != nil && !it.Done && !it.Cancelled }

func waitingCandidate(s *factory.State) *factory.Item {
	for _, it := range candidates(s) {
		if live(it) && it.Train.Landed == "" && it.CheckWait != nil && it.CheckWait.Gate == "andon" {
			return it
		}
	}
	return nil
}

func TestTraceableAC2ACandidateAfterAnAbandonedOneWaitsOnTheSameAndonRequest(t *testing.T) {
	t.Parallel()
	x := andonTrain(t)
	tr := x.train(x.f, "satelle", x.repo)
	first := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	x.landedOnce(x.state(x.f), candidates(x.state(x.f))[0], first)
	outside := pushOutside(t, x, "outside.txt")
	second := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	early := waitingCandidate(x.state(x.f))
	if early == nil {
		t.Fatalf("the candidate did not wait on a request\n%s", x.logged())
	}
	if err := x.f.Park("bob", early.ID, "rebuild it"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.AbandonTrain("bob", early.ID, "rebuild it"); err != nil {
		t.Fatal(err)
	}
	x.sweep(tr)
	x.sweep(tr)
	s := x.state(x.f)
	late := waitingCandidate(s)
	if late == nil || late.ID == early.ID {
		t.Fatalf("the next candidate did not wait on the request\n%s", x.logged())
	}
	reqs := untraceableRequests(s)
	if len(reqs) != 1 || late.CheckWait.Cause != reqs[0].ID || reqs[0].Andon.Item != late.ID || reqs[0].Andon.Revision != outside {
		t.Fatalf("%d requests; the next candidate waits on %s, want the one open request for main %s", len(reqs), late.CheckWait.Cause, outside)
	}
	if late.Hold != nil || late.Train.Untraceable != "" {
		t.Fatalf("the candidate was held for unpark to accept main though the workflow asks a request: %+v", late.Hold)
	}
	if err := x.f.Answer("op", reqs[0].ID, "approved", ""); err != nil {
		t.Fatal(err)
	}
	x.sweep(tr)
	if it := x.state(x.f).Items[second]; !it.Done {
		t.Fatalf("the story did not land once the request was approved: %+v\n%s", it, x.logged())
	}
}

func TestTraceableAC2ADeniedAndonRequestIsNotBypassedByUnpark(t *testing.T) {
	t.Parallel()
	x := andonTrain(t)
	tr := x.train(x.f, "satelle", x.repo)
	first := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	x.landedOnce(x.state(x.f), candidates(x.state(x.f))[0], first)
	outside := pushOutside(t, x, "outside.txt")
	x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	early := waitingCandidate(x.state(x.f))
	if early == nil {
		t.Fatalf("the candidate did not wait on a request\n%s", x.logged())
	}
	if err := x.f.Answer("op", early.CheckWait.Cause, factory.Denied, ""); err != nil {
		t.Fatal(err)
	}
	if it := x.state(x.f).Items[early.ID]; live(it) {
		if it.Hold == nil {
			if err := x.f.Park("bob", early.ID, "the outside change was denied"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := x.f.AbandonTrain("bob", early.ID, "the outside change was denied"); err != nil {
			t.Fatal(err)
		}
	}
	x.sweep(tr)
	x.sweep(tr)
	s := x.state(x.f)
	late := heldCandidate(s)
	if late == nil || late.ID == early.ID || late.Hold.Obligation != factory.ResumeProcess {
		t.Fatalf("the next candidate was not held on the denied main\n%s", x.logged())
	}
	if late.Train.Untraceable != "" || strings.Contains(late.Hold.Evidence, "accepts main") {
		t.Fatalf("the hold offers unpark to accept a main the request denied: %s", late.Hold.Evidence)
	}
	if reqs := untraceableRequests(s); len(reqs) != 1 {
		t.Fatalf("%d requests for the same untraceable main, want 1", len(reqs))
	}
	if err := x.f.Unpark("bob", late.ID, "try again"); err != nil {
		t.Fatal(err)
	}
	after := x.state(x.f)
	if slices.Contains(after.TraceableMains("self"), outside) {
		t.Fatalf("unpark accepted main %s that the request denied", outside)
	}
	after.Traceable = nil
	if slices.Contains(after.TraceableMains("self"), outside) {
		t.Fatalf("the ledger scan accepted main %s that the request denied, through the unpark of its andon hold", outside)
	}
}
