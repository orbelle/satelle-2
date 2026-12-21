package factory

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3OnlyAnOwnerPersonOpensABreakGlassWithAReasonAndALimitedDuration(t *testing.T) {
	f := ownedLedger(t)
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	f.EventClock = f.Clock
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer", OrchestratorRole, OwnerRole}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		var p kernel.Process
		p.BreakGlass = &kernel.BreakGlassSettings{MaxDuration: "3h"}
		return p, strings.Repeat("b3", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		actor, why string
		d          time.Duration
		want       string
	}{
		{"claude", "sev-1", time.Hour, "is an agent"},
		{"alice", "sev-1", time.Hour, "lacks role owner"},
		{"bob", " ", time.Hour, "--why"},
		{"bob", "sev-1", 0, "more than 0"},
		{"bob", "sev-1", 3*time.Hour + time.Minute, "at most 3h"},
	} {
		if _, err := f.OpenBreakGlass(c.actor, c.why, c.d); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("AC3: %s opening %q for %s: %v, want %q", c.actor, c.why, c.d, err, c.want)
		}
	}
	b, err := f.OpenBreakGlass("bob", "sev-1: the hub is down", 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if b.Person != "bob" || b.Why != "sev-1: the hub is down" || b.Since != "2026-12-21T09:00:00Z" || b.Until != "2026-12-21T11:00:00Z" {
		t.Fatalf("AC3: %+v", b)
	}
	if _, err := f.OpenBreakGlass("bob", "again", time.Hour); err == nil || !strings.Contains(err.Error(), "already open") {
		t.Fatalf("AC3: a second break-glass opens: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]*State{"whole": s, "reduced": Reduce(s)} {
		if got := st.BreakGlassAt(now.Add(time.Hour)); got == nil || *got != b {
			t.Fatalf("AC3: the %s state shows %+v, want %+v", name, got, b)
		}
	}
	if line := b.Line(); !strings.Contains(line, b.ID) || !strings.Contains(line, "bob") || !strings.Contains(line, "until 2026-12-21T11:00:00Z") || !strings.Contains(line, "sev-1: the hub is down") {
		t.Fatalf("AC3: %s", line)
	}
}

func TestAC4ABreakGlassEndsWhenItExpiresOrItsPersonClosesIt(t *testing.T) {
	f := ownedLedger(t)
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	f.EventClock = f.Clock
	b, err := f.OpenBreakGlass("bob", "sev-1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if s.BreakGlassAt(now.Add(time.Hour)) != nil || s.BreakGlassAt(now.Add(59*time.Minute)) == nil {
		t.Fatal("AC4: the break-glass does not end at its until")
	}
	if _, err := f.CloseBreakGlass("bob"); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if got := s.BreakGlassAt(now); got != nil {
		t.Fatalf("AC4: closed break-glass %s still open: %+v", b.ID, got)
	}
	if _, err := f.CloseBreakGlass("bob"); err == nil || !strings.Contains(err.Error(), "no break-glass is open") {
		t.Fatalf("AC4: %v", err)
	}
	again, err := f.OpenBreakGlass("bob", "sev-1 again", time.Hour)
	if err != nil || again.ID == b.ID {
		t.Fatalf("AC4: a new break-glass after close: %+v %v", again, err)
	}
}

func TestAC3WithoutAPolicyMaximumABreakGlassLastsAsLongAsItsPersonSays(t *testing.T) {
	f := ownedLedger(t)
	f.Clock = func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) }
	f.EventClock = f.Clock
	b, err := f.OpenBreakGlass("bob", "sev-1", 72*time.Hour)
	if err != nil {
		t.Fatalf("AC3: no [breakglass] max_duration is no maximum: %v", err)
	}
	if b.Until != "2026-12-24T09:00:00Z" {
		t.Fatalf("AC3: %+v", b)
	}
}
