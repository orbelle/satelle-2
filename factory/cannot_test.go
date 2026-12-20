package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestAC1DoneCannotReturnsTheStoryToItsStationsQueueWithTheReasonAndTheHost(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	x.f.Origin = Origin{Host: "nuc"}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	e := a.Lease.Epoch
	if _, err := x.f.Cannot("claude", id, e, "  "); err == nil {
		t.Fatal("AC1: a return without a reason was recorded")
	}
	if _, err := x.f.Cannot("claude", id, e, strings.Repeat("x", MaxCannotReason+1)); err == nil {
		t.Fatal("AC1: an unbounded reason was recorded")
	}
	if _, err := x.f.Cannot("other", id, e, "no flyctl"); !errors.Is(err, ErrFenced) {
		t.Fatalf("AC1: a principal without the lease returned the story: %v", err)
	}
	c, err := x.f.Cannot("claude", id, e, "flyctl is not installed")
	if err != nil {
		t.Fatal(err)
	}
	if c != (Cannot{Station: "code", Host: "nuc", Reason: "flyctl is not installed", Epoch: e, By: "claude"}) {
		t.Fatalf("AC1: the return records %+v", c)
	}
	s := x.state()
	it := s.Items[id]
	if it.Lease != nil || it.Hold != nil || it.Station != "code" || it.Done || it.Cancelled {
		t.Fatalf("AC1: the story is not back in code's queue: lease %+v hold %+v at %s", it.Lease, it.Hold, it.Station)
	}
	if len(it.Cannot) != 1 || it.Cannot[0] != c {
		t.Fatalf("AC1: the story records %+v", it.Cannot)
	}
	last := s.Events[len(s.Events)-1]
	var ev Cannot
	if last.Operation != OpCannot || last.Epoch != e || json.Unmarshal([]byte(last.Evidence), &ev) != nil || ev != c {
		t.Fatalf("AC1: the ledger records %+v", last)
	}
	if _, err := x.f.Cannot("claude", id, e, "again"); !errors.Is(err, ErrFenced) {
		t.Fatalf("AC1: the ended lease returned the story twice: %v", err)
	}
	if n := s.Lapses(id); n != 0 {
		t.Fatalf("AC1: the return counts as %d lapse(s) toward abandonment", n)
	}
}

func TestAC2AHostThatReturnedAStoryIsNotOfferedItAtThatStationAndAnotherHostIs(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	x.f.Origin = Origin{Host: "nuc"}
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Cannot("claude", id, a.Lease.Epoch, "flyctl is not installed"); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Claim("claude", Claim{Item: id}); err == nil || !strings.Contains(err.Error(), "host nuc, which cannot do its work (flyctl is not installed)") {
		t.Fatalf("AC2: host nuc claimed the story it returned: %v", err)
	}
	next, err := x.f.Claim("claude", Claim{})
	if err != nil || next.ID != x.ids[1] {
		t.Fatalf("AC2: host nuc's next claim is %+v (%v), not the other story", next, err)
	}
	x.f.Origin = Origin{Host: "laptop"}
	b, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil || b.Lease.Epoch != a.Lease.Epoch+1 {
		t.Fatalf("AC2: host laptop cannot claim the returned story: %+v %v", b, err)
	}
}
