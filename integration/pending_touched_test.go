package integration

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

const sessionAgents = `[agents.dev]
harness = "claude"
family = "anthropic"
launch = ["true", "{prompt}"]
suited_to = ["code"]
`

func unitChanged() map[string]string {
	return map[string]string{".satelle/gates.toml": strings.Replace(pendingGates, "5m", "6m", 1)}
}

func (x *rebaseFixture) atStation(id, station string) {
	x.t.Helper()
	if it := x.state().Items[id]; it.Station != station {
		x.t.Fatalf("%s at %s, want %s\n%s", id, it.Station, station, x.log)
	}
}

func (x *rebaseFixture) pausedAt(id, station string) {
	x.t.Helper()
	s := x.state()
	it := s.Items[id]
	if it.Station != station || it.CheckWait == nil || s.Pending == nil || it.CheckWait.Cause != driver.PausedCause(s.Pending, station) {
		x.t.Fatalf("%s at %s waits %+v, want paused at %s\n%s", id, it.Station, it.CheckWait, station, x.log)
	}
}

func TestAC1AC3APendingApplyPausesOnlyTheGateRunsItChangesAndAppliesAtTheFirstSweepNoneIsInFlight(t *testing.T) {
	x := pendingRepoWith(t, checkedWorkflow)
	c := newCLI(t)
	atUnit := x.presentOnly("at unit")
	x.sweep()
	x.atStation(atUnit, "unit")
	v1 := x.state().Policy.Revision
	v2 := x.commitPolicy("policy v2", unitChanged())
	atCode := x.presentOnly("at code")
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	s := x.state()
	if p := s.Pending; p == nil || !slices.Equal(p.Waits, []string{atUnit}) || !slices.Equal(p.Gates, []string{"unit"}) || !slices.Equal(p.Stations, []string{"delivery/unit"}) {
		t.Fatalf("AC3: when-clear with %s due at unit: %+v", atUnit, p)
	}
	source := x.d.ApplySource
	x.d.ApplySource = nil

	x.sweep()
	s = x.state()
	if got := gatePolicies(t, s, atCode); s.Items[atCode].Station != "unit" || !slices.Equal(got["scope"], []string{v1 + ":pass"}) {
		t.Fatalf("AC1: %s at %s with gates %v; its scope run waited for the apply\n%s", atCode, s.Items[atCode].Station, got, x.log)
	}
	x.pausedAt(atUnit, "unit")
	if got := gatePolicies(t, s, atUnit); len(got["unit"]) != 0 {
		t.Fatalf("AC3: %s ran its changed unit gate while the apply was pending: %v", atUnit, got)
	}
	x.sweep()
	x.pausedAt(atCode, "unit")
	if s := x.state(); s.Pending == nil || s.Policy.Revision != v1 {
		t.Fatalf("the apply went through with no source: policy %s pending %+v", s.Policy.Revision, s.Pending)
	}

	x.d.ApplySource = source
	x.sweep()
	if s := x.state(); s.Policy.Revision != v2 || s.Pending != nil {
		t.Fatalf("AC3: policy %s pending %+v after a sweep with no changed gate run in flight\n%s", s.Policy.Revision, s.Pending, x.log)
	}
	x.sweepToFixedPoint()
	s = x.state()
	for _, id := range []string{atUnit, atCode} {
		if got := gatePolicies(t, s, id); s.Items[id].Station != "done" || !slices.Equal(got["unit"], []string{v2 + ":pass"}) {
			t.Fatalf("AC3: %s at %s with gates %v, want unit once under %s\n%s", id, s.Items[id].Station, got, v2[:12], x.log)
		}
	}
}

func TestAC2ASessionStartsAtAnAgentStationWhileAnApplyIsPending(t *testing.T) {
	x := rebaseRepoWith(t, checkedWorkflow, map[string]string{
		"check.sh":             "#!/bin/sh\nexit 0\n",
		".satelle/agents.toml": sessionAgents,
		".satelle/gates.toml":  pendingGates,
	}, nil)
	x.d.Installed = func([]string) bool { return true }
	c := newCLI(t)
	presented := x.presentOnly("presented")
	x.sweep()
	x.atStation(presented, "unit")
	x.commitPolicy("policy v2", unitChanged())
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: "fresh", Body: "## Intent\nfresh\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	x.sweep()
	s := x.state()
	if s.Pending == nil {
		t.Fatalf("the apply is not pending\n%s", x.log)
	}
	if n := len(events(s, r.ID, factory.OpLaunch)); n != 1 {
		t.Fatalf("AC2: %d sessions launched for %s at code while the apply is pending\n%s", n, r.ID, x.log)
	}
}

func TestAC4StatusDuringAPendingApplyListsOnlyTheRunsItWaitsFor(t *testing.T) {
	x := pendingRepoWith(t, checkedWorkflow)
	c := newCLI(t)
	atUnit := x.presentOnly("at unit")
	x.sweep()
	x.atStation(atUnit, "unit")
	atCode := x.presentOnly("at code")
	v2 := x.commitPolicy("policy v2", unitChanged())
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	later := x.presentOnly("later")
	waitsFor := func(text string) []string {
		for line := range strings.Lines(text) {
			if strings.Contains(line, "  waits for ") {
				return storyIDs.FindAllString(line, -1)
			}
		}
		return nil
	}
	status := c.expect(0, x.repo, "status")
	if !strings.Contains(status, "policy apply pending: "+v2[:12]) || !slices.Equal(waitsFor(status), []string{atUnit}) {
		t.Fatalf("AC4: status names %v, want only %s (not %s or %s):\n%s", waitsFor(status), atUnit, atCode, later, status)
	}
	if !strings.Contains(status, "gate runs it changes are paused for it, at delivery/unit (changed gates: unit)") {
		t.Fatalf("AC4: status does not name the runs the apply pauses:\n%s", status)
	}
	x.d.ApplySource = nil
	x.sweep()
	status = c.expect(0, x.repo, "status")
	if ids := waitsFor(status); len(ids) != 0 || !strings.Contains(status, "waits for nothing") {
		t.Fatalf("AC4: with %s paused and no run in flight, status names %v:\n%s", atUnit, ids, status)
	}
}
