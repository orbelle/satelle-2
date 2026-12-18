package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC1ThePromptStatesStationRoundLeaseAndTheLeaseCheckInAtMostThreeLines(t *testing.T) {
	pol := &policy.Policy{}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": {Task: "code", Worktree: true}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "self", Station: "code", Fields: map[string]string{"title": "Metered"}}
	b := Brief{Factory: "demo", Policy: pol, Control: t.TempDir(), Item: it, Station: "code", Worktree: "/wt/x", Situation: Rework,
		Round: 2, LeaseSeconds: factory.LeaseSeconds}
	out := b.Prompt()
	var meter []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "- Meter:") || len(meter) > 0 && strings.HasPrefix(l, "  ") {
			meter = append(meter, l)
		} else if len(meter) > 0 {
			break
		}
	}
	if len(meter) == 0 || len(meter) > 3 {
		t.Fatalf("AC1: the meter is %d lines:\n%s", len(meter), out)
	}
	text := strings.Join(meter, "\n")
	for _, want := range []string{"station code", "round 2", "2nd session", "lease 5m0s", `"$SATELLE_BIN" lease check`, "time left"} {
		if !strings.Contains(text, want) {
			t.Errorf("AC1: the meter lacks %q:\n%s", want, text)
		}
	}
	b.Round = 0
	if strings.Contains(b.Prompt(), "- Meter:") {
		t.Fatal("a brief with no round carries a meter")
	}
}

func TestAC1BriefForCountsTheRoundFromTheSessionsLaunchedAtTheStation(t *testing.T) {
	pol := &policy.Policy{}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": {Task: "code", Worktree: true}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "self", Station: "code", Fields: map[string]string{"title": "Metered"}}
	s := &factory.State{Items: map[string]*factory.Item{it.ID: it}, Events: []factory.Event{
		{Sequence: 1, Operation: factory.OpLaunch, Subject: it.ID, Station: "code", Epoch: 1},
		{Sequence: 2, Operation: factory.OpLaunch, Subject: it.ID, Station: "code", Epoch: 1},
		{Sequence: 3, Operation: factory.OpLaunch, Subject: it.ID, Station: "review", Epoch: 2},
	}}
	b := BriefFor(pol, s, t.TempDir(), nil, it, pol.Workflows["delivery"].Stations["code"], "/wt/x", 3)
	if b.Round != 2 || b.LeaseSeconds != factory.LeaseSeconds {
		t.Fatalf("AC1: round %d lease %d", b.Round, b.LeaseSeconds)
	}
	if !strings.Contains(b.Prompt(), "round 2 (the 2nd session at this station)") {
		t.Fatalf("AC1: prompt:\n%s", b.Prompt())
	}
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd", 101: "101st", 111: "111th"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}
