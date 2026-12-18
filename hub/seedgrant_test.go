package hub

import (
	"testing"
	"time"
)

func TestAC2SeedGrantJudgedAgainstTheWindow(t *testing.T) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	fresh := SeedGrant{ID: "grt_1", Kind: KindDevice, Principal: "bob", Approver: "bob", SignedIn: now.Add(-50 * time.Minute), Approved: now.Add(-40 * time.Minute)}
	if g := fresh.Judged(now); g.Refused != "" || !g.SeedsAsOwner(KindDevice) {
		t.Fatalf("AC1: a fresh grant of the owner's own: %+v", g)
	}
	for name, edit := range map[string]func(*SeedGrant){
		"agent principal": func(g *SeedGrant) { g.Principal = "driver" },
		"another account": func(g *SeedGrant) { g.Approver = "carol" },
		"unbound account": func(g *SeedGrant) { g.Approver = "" },
		"older":           func(g *SeedGrant) { g.Approved, g.SignedIn = now.Add(-61*time.Minute), now.Add(-62*time.Minute) },
		"late approval":   func(g *SeedGrant) { g.SignedIn = g.Approved.Add(-61 * time.Minute) },
		"no approval":     func(g *SeedGrant) { g.Approved = time.Time{} },
		"no sign-in":      func(g *SeedGrant) { g.SignedIn = time.Time{} },
	} {
		g := fresh
		edit(&g)
		if j := g.Judged(now); j.Refused == "" || j.SeedsAsOwner(KindDevice) {
			t.Errorf("AC2: %s: %+v", name, j)
		}
	}
	var none *SeedGrant
	if none.SeedsAsOwner(KindDevice) || !none.SeedsAsOwner(KindPerson) || none.SeedsAsOwner(KindLease) {
		t.Error("AC2: a device credential with no account of its grant seeds, or a person's does not")
	}
}
