package integration

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// x01 D9: the first satelle serve on a ledger never driven parks the
// stories already placed instead of working them; a person unparks one and
// the next serve works it; satelle park takes an item back out.
func TestFirstServeParksWhatWasAlreadyPlaced(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "placed before serve", "")
	out := x.c.expect(0, x.repo, "serve", "--once")
	if !strings.Contains(out, id+" parked") {
		t.Fatalf("serve did not report the park: %s", out)
	}
	s := snapshotOf(t, x.project)
	if h := s.Items[id].Hold; h == nil || h.Obligation != factory.Parked || claimsOf(s, id) != 0 {
		t.Fatalf("not parked: %+v", s.Items[id])
	}
	x.c.expect(0, x.repo, "serve", "--once")
	if s := snapshotOf(t, x.project); claimsOf(s, id) != 0 {
		t.Fatal("serve worked a parked story")
	}
	x.c.expect(0, x.repo, "unpark", id, "--why", "run it")
	x.c.expect(0, x.repo, "serve", "--once")
	if s := snapshotOf(t, x.project); claimsOf(s, id) == 0 {
		t.Fatalf("serve did not work the unparked story: %+v", s.Items[id])
	}
	x.c.expect(2, x.repo, "unpark", id)
}
