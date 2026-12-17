package factory

import (
	"strings"
	"testing"
)

func (x *leaseFixture) presentForDriver(id, rev string) uint64 {
	x.t.Helper()
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		x.t.Fatal(err)
	}
	e := a.Lease.Epoch
	if err := x.f.RecordWorktree("claude", id, e, "story/"+id, polA); err != nil {
		x.t.Fatal(err)
	}
	if err := x.f.PushForDriver("claude", id, e, "", rev); err != nil {
		x.t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, e, rev); err != nil {
		x.t.Fatalf("a revision recorded for the driver is not presented: %v", err)
	}
	return e
}

func TestAC1AC2ARevisionRecordedForTheDriverIsPresentedThenDeliveredBeforeItsGates(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	x.presentForDriver(id, tipB)
	s := x.state()
	it := s.Items[id]
	if it.Git.Pushed != "" || it.Git.Pending != tipB || it.Git.Deliver != tipB || it.Lease != nil {
		t.Fatalf("recorded for the driver: %+v lease %+v", it.Git, it.Lease)
	}
	for _, e := range s.Events {
		if e.Subject == id && (e.Operation == OpPush || e.Operation == OpPresent) && !strings.Contains(e.Evidence, `"driver"`) {
			t.Fatalf("%s does not say the driver pushes: %s", e.Operation, e.Evidence)
		}
	}
	p, ok := s.Undelivered(id)
	if !ok || p.Revision != tipB {
		t.Fatalf("undelivered: %+v %v", p, ok)
	}
	if wrote, err := x.f.RecordDelivery(id, PushDelivery{Revision: tipC}); wrote || err != nil {
		t.Fatalf("a delivery of another revision was recorded: %v %v", wrote, err)
	}
	if wrote, err := x.f.RecordDelivery(id, PushDelivery{Revision: tipB}); !wrote || err != nil {
		t.Fatalf("delivery: %v %v", wrote, err)
	}
	s = x.state()
	if g := s.Items[id].Git; g.Pushed != tipB || g.Pending != "" || g.Deliver != "" {
		t.Fatalf("delivered: %+v", g)
	}
	if _, ok := s.Undelivered(id); ok {
		t.Fatal("a delivered revision is still undelivered")
	}
	if got, ok := s.PresentedRevision(id); !ok || got != p {
		t.Fatalf("the presentation the gates take: %+v %v", got, ok)
	}
	if wrote, _ := x.f.RecordDelivery(id, PushDelivery{Revision: tipB}); wrote {
		t.Fatal("a second delivery was recorded")
	}
	if got := strings.Join(x.ops(id), ","); got != "story.new,item.place,claim,worktree,push,present,push.deliver" {
		t.Fatalf("history: %s", got)
	}
}

func TestAC3AFailedDriverPushHoldsTheItemWithTheGitError(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	x.presentForDriver(id, tipB)
	gitErr := "git push: ! [rejected] story/" + id + " (non-fast-forward)"
	if wrote, err := x.f.RecordDelivery(id, PushDelivery{Revision: tipB, Error: gitErr}); !wrote || err != nil {
		t.Fatalf("failed delivery: %v %v", wrote, err)
	}
	s := x.state()
	it := s.Items[id]
	if it.Hold == nil || it.Hold.Obligation != PushFailed || it.Hold.Evidence != gitErr || it.Hold.Station != "code" || !strings.Contains(it.Hold.Recovery, "satelle unpark "+id) {
		t.Fatalf("hold: %+v", it.Hold)
	}
	if it.Git.Pushed != "" {
		t.Fatalf("a failed push was recorded as pushed: %+v", it.Git)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id}); err == nil {
		t.Fatal("a held item was claimed again")
	}
	if wrote, _ := x.f.RecordDelivery(id, PushDelivery{Revision: tipB}); wrote {
		t.Fatal("a held item was delivered")
	}
	last := s.Events[len(s.Events)-1]
	if last.Operation != OpHold || !strings.Contains(last.Evidence, PushFailed) || !strings.Contains(last.Evidence, "non-fast-forward") {
		t.Fatalf("hold event: %+v", last)
	}
}

func TestAC4AnOrdinaryUnconfirmedPushIsNeitherPresentedNorDelivered(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, _ := x.f.Claim("claude", Claim{Item: id})
	e := a.Lease.Epoch
	if err := x.f.RecordWorktree("claude", id, e, "story/"+id, polA); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushForDriver("claude", id, e, "", tipB); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Push("claude", id, e, "", tipB); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("claude", id, e, tipB); err == nil {
		t.Fatal("an ordinary push the remote never confirmed was presented")
	}
	if _, ok := x.state().Undelivered(id); ok {
		t.Fatal("an ordinary push is left to the driver")
	}
}
