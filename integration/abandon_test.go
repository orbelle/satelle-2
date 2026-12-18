package integration

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC5CandidateAbandonReleasesAHeldCandidatesStoryToBeCancelledSuperseded(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "echo land refused by the fixture; exit 1")
	a := x.approve(x.f, "Add a superseded store", map[string]string{"a.txt": "a\n"})
	successor := x.approve(x.f, "Add the successor store", map[string]string{"b.txt": "b\n"})
	if err := x.f.AddPrincipal("bob", "orc", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	tr := x.train(x.f, "satelle", x.repo)
	var c *factory.Item
	for range 8 {
		x.sweep(tr)
		for _, it := range candidates(x.state(x.f)) {
			if it.Hold != nil {
				c = it
			}
		}
		if c != nil {
			break
		}
	}
	if c == nil {
		t.Fatalf("no held candidate\n%s", x.logged())
	}
	carried := c.Train.Stories
	ref := c.Train.Branch
	if ref == "" || !strings.Contains(git(t, x.repo, "ls-remote", x.origin, "refs/heads/"+ref), c.Train.Revision) {
		t.Fatalf("the held candidate has no pushed ref %q", ref)
	}
	cl := newCLI(t)
	sequence := func() uint64 { return x.state(x.f).Sequence }

	before := sequence()
	if out := cl.expect(2, x.repo, "-actor", "bob", "story", "cancel", a, "--why", "superseded", "--superseded-by", successor); !strings.Contains(out, "candidate abandon "+c.ID) {
		t.Fatalf("AC5: cancel of a carried story does not name candidate abandon: %s", out)
	}
	cl.expect(2, x.repo, "-actor", "bob", "candidate", "abandon", c.ID)
	cl.expect(2, x.repo, "-actor", "bob", "candidate", "abandon", c.ID, "--why", " ")
	cl.expect(2, x.repo, "-actor", "dev", "candidate", "abandon", c.ID, "--why", "not mine")
	cl.expect(2, x.repo, "-actor", "bob", "candidate", "abandon", a, "--why", "a story")
	if code, out, errOut := cl.exec(x.repo, "", []string{"SATELLE_ITEM=" + a}, "-actor", "bob", "candidate", "abandon", c.ID, "--why", "in a session"); code != 2 {
		t.Fatalf("AC5: under SATELLE_ITEM: exit %d %s%s", code, out, errOut)
	}
	if after := sequence(); after != before {
		t.Fatalf("AC5: refusals recorded %d events", after-before)
	}

	out := cl.expect(0, x.repo, "-actor", "orc", "candidate", "abandon", c.ID, "--why", "its smoke check migrates the live ledger")
	for _, want := range []string{c.ID + " abandoned by orc", ref} {
		if !strings.Contains(out, want) {
			t.Errorf("AC1: abandon output lacks %q:\n%s", want, out)
		}
	}
	s := x.state(x.f)
	got := s.Items[c.ID]
	if !got.Cancelled || got.Hold != nil || got.Train.Abandoned == "" {
		t.Fatalf("AC1: candidate after abandon: %+v %+v", got, got.Train)
	}
	if !strings.Contains(git(t, x.repo, "ls-remote", x.origin, "refs/heads/"+ref), c.Train.Revision) {
		t.Fatalf("AC1: the candidate ref %s was not kept", ref)
	}
	for _, id := range carried {
		it := s.Items[id]
		if it.Station != "approved" || s.TrainCarrying()[id] != "" || len(events(s, id, factory.OpTrainRelease)) != 1 {
			t.Fatalf("AC2: %s after abandon: %+v", id, it)
		}
		if !strings.Contains(out, id+" returned to its approved station") {
			t.Errorf("AC2: abandon output does not name %s:\n%s", id, out)
		}
	}
	if show := cl.run(x.repo, true, "", "show", c.ID); !strings.Contains(show, "abandoned: its smoke check migrates the live ledger") {
		t.Errorf("AC1: show does not report the abandonment:\n%s", show)
	}
	cl.expect(2, x.repo, "-actor", "bob", "candidate", "abandon", c.ID, "--why", "again")

	cancelled := cl.expect(0, x.repo, "-actor", "orc", "story", "cancel", a, "--why", "superseded by the successor store", "--superseded-by", successor)
	if !strings.Contains(cancelled, a+" cancelled, superseded by "+successor) {
		t.Fatalf("AC5: cancel after abandon: %s", cancelled)
	}
	steps := len(events(x.state(x.f), c.ID, factory.OpTrainStep))
	x.sweep(tr)
	s = x.state(x.f)
	if n := len(events(s, c.ID, factory.OpTrainStep)); n != steps {
		t.Fatalf("AC1: the abandoned candidate ran %d more steps\n%s", n-steps, x.logged())
	}
	if !s.Items[a].Cancelled || s.TrainCarrying()[a] != "" {
		t.Fatalf("AC5: %s: %+v", a, s.Items[a])
	}
}
