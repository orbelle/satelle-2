package main

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

var (
	joinedPolicy = strings.Repeat("a1", 20)
	joinedBase   = strings.Repeat("b2", 20)
	joinedPushed = strings.Repeat("c3", 20)
)

func joinedLandLedger(t *testing.T) (*factory.Factory, string) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]kernel.Principal{
		"orc": {Roles: []string{factory.OrchestratorRole}},
		"dev": {Roles: []string{"developer"}},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	substrate := kernel.Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":  {Role: "developer", Task: "code", Worktree: true, Next: "check"},
		"check": {Gates: []string{"unit", "lint"}, Failure: "code", Rounds: 3, Next: "land"},
		"land":  {Command: "land", Next: "apply"},
		"apply": {Action: "apply", Next: "done"},
		"done":  {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"substrate": substrate}}
		p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"land": "true", "test": "true", "lint": "true"}}}
		p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Command: "test"}, "lint": {Kind: "check", Command: "lint"}}
		return p, joinedPolicy, nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "A process change", Workflow: "substrate", Body: "## Intent\nA process change\n"})
	if err != nil {
		t.Fatal(err)
	}
	confirmed(t, f, r.ID)
	id := r.ID
	it, err := f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	e := it.Lease.Epoch
	snapshot := func() *factory.State {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, step := range []func() error{
		func() error { return f.RecordWorktree("dev", id, e, "story/"+id, joinedBase) },
		func() error { return f.Push("dev", id, e, "", joinedPushed) },
		func() error { return f.PushConfirmed("dev", id, e, joinedPushed) },
		func() error { _, err := f.Present("dev", id, e, joinedPushed); return err },
		func() error { return f.AdvanceUngated(snapshot(), id) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	s := snapshot()
	var given []factory.CheckResult
	for _, g := range []string{"unit", "lint"} {
		r := factory.CheckResult{Gate: g, Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: s.Items[id].Git.Pushed,
			Base: s.Items[id].Git.Base, Policy: joinedPolicy, GateDigest: factory.BlobDigest([]byte("g")), Output: factory.BlobDigest([]byte("o"))}
		if g == "unit" {
			r.Findings = []factory.Finding{{ID: "f1", Text: "retried", Location: "pkg/x", Test: "TestFlaky", Flake: true}}
		}
		given = append(given, r)
	}
	if err := f.RecordChecks(s, id, given); err != nil {
		t.Fatal(err)
	}
	return f, id
}

func joinedHeld(t *testing.T, s *factory.State) *factory.State {
	t.Helper()
	r := factory.Reduce(s)
	items, stubs := r.HeldItems()
	header := *s
	header.Items = items
	held := factory.Held(&header, stubs, r.IndexSince(0), r.HeldEvents(), r.PinnedSequences())
	if held.Events != nil || !held.Reduced() {
		t.Fatalf("Held kept the chain: %d events, reduced %v", len(held.Events), held.Reduced())
	}
	return held
}

func TestAC3LandShowAndStatusOnAJoinedCheckoutReadTheItemsHeldEvents(t *testing.T) {
	f, id := joinedLandLedger(t)
	full, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	held := joinedHeld(t, full)
	if it := held.Items[id]; it == nil || it.Stubbed() || it.Station != "land" {
		t.Fatalf("the story is not held active at land: %+v", it)
	}

	if err := held.MayLand("orc", id); err != nil {
		t.Fatalf("land: MayLand refused on the held events: %v", err)
	}
	reviewed, ok := held.ReviewPresentation(id)
	if !ok || reviewed.Revision != joinedPushed {
		t.Fatalf("land: reviewed presentation on the held events = %+v, %v, want revision %s", reviewed, ok, joinedPushed)
	}

	now := time.Now()
	shown, err := buildShow(held, id, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, err := buildShow(full, id, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(shown.Gates) == 0 || len(shown.Gates) != len(want.Gates) {
		t.Fatalf("show: %d gate results on the held events, %d on the full chain", len(shown.Gates), len(want.Gates))
	}
	for i, g := range shown.Gates {
		if g.Result != "pass" || !reflect.DeepEqual(g, want.Gates[i]) {
			t.Fatalf("show: gate %d on the held events = %+v, on the full chain %+v", i, g, want.Gates[i])
		}
	}

	set := frame.Settings{Factory: "app", Now: now}
	heldFlow, fullFlow := frame.Build(held, set).Flow, frame.Build(full, set).Flow
	if heldFlow == nil || fullFlow == nil || len(heldFlow.Flakes) != 1 || heldFlow.Flakes[0] != fullFlow.Flakes[0] {
		t.Fatalf("status: flakes on the held events = %+v, on the full chain %+v", heldFlow, fullFlow)
	}
	if fl := heldFlow.Flakes[0]; fl.Test != "TestFlaky" || fl.Gate != "unit" || fl.Count != 1 {
		t.Fatalf("status: flake = %+v", fl)
	}
	heldObs, err := held.Observations(factory.OpGateResult)
	if err != nil {
		t.Fatal(err)
	}
	fullObs, err := full.Observations(factory.OpGateResult)
	if err != nil {
		t.Fatal(err)
	}
	if len(heldObs) != 2 || len(heldObs) != len(fullObs) {
		t.Fatalf("status: %d gate results observed on the held events, %d on the full chain", len(heldObs), len(fullObs))
	}
}
