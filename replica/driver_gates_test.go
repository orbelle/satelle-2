package replica

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

type gateLedger interface {
	PutBlob(data []byte) (string, error)
	RecordChecks(before *factory.State, id string, results []factory.CheckResult) error
	RecordReviews(before *factory.State, id string, results []factory.CheckResult) error
	RecordVerdict(id, station string, v factory.Verdict) (bool, error)
	RecordRebase(before *factory.State, id string, rb factory.Rebase) error
	RecordRebaseConflict(before *factory.State, id string, c factory.RebaseConflict) error
	RecordProbeUnavailable(subject, station string, u factory.Unavailable, decl kernel.Unavailability) (factory.Unavailable, bool, error)
	RecordRecovered(subject, station string, rec factory.Recovered) (bool, error)
}

var (
	_ gateLedger = (*factory.Factory)(nil)
	_ gateLedger = (*Store)(nil)
)

var (
	policyRev = strings.Repeat("d", 40)
	tip       = strings.Repeat("c", 40)
	mainRev   = strings.Repeat("5", 40)
	merged    = strings.Repeat("6", 40)
)

type gatedLedger struct {
	*drivenLedger
	other string
}

func newGatedLedger(t *testing.T) *gatedLedger {
	t.Helper()
	x := newDrivenLedger(t)
	f := x.f
	check(t, f.AddPrincipal("bob", "gemini", kernel.Principal{Roles: []string{"reviewer"}}))
	flow := kernel.Flow{Name: "gated", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Agent: "agent", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "update"},
			"update":   {Action: "rebase", Gates: []string{"unit"}, Failure: "code", Rounds: 2, Next: "approval"},
			"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: 3, Next: "done"},
			"done":     {Terminal: true},
		}}
	applied, err := f.Snapshot()
	check(t, err)
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"gated": flow, "test": applied.Policy.Workflows["test"]}}
	proc.Name = "test"
	proc.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"unit": "true"}}}
	proc.Gates = map[string]kernel.Gate{"approve": {Kind: "approval", Role: "reviewer"}, "unit": {Kind: "check", Command: "unit"}}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, policyRev, nil })
	check(t, err)
	g := &gatedLedger{drivenLedger: x}
	var ids []string
	for _, title := range []string{"rebased", "conflicting"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title, Workflow: "gated"})
		check(t, err)
		_, err = f.ConfirmStory("bob", r.ID)
		check(t, err)
		ids = append(ids, r.ID)
		claimed, err := f.Claim("agent", factory.Claim{Item: r.ID})
		check(t, err)
		n := claimed.Epoch
		check(t, f.RecordWorktree("agent", r.ID, n, "story/"+r.ID, base))
		check(t, f.Push("agent", r.ID, n, "", tip))
		check(t, f.PushConfirmed("agent", r.ID, n, tip))
		_, err = f.Present("agent", r.ID, n, tip)
		check(t, err)
		s, err := f.Snapshot()
		check(t, err)
		check(t, f.AdvanceUngated(s, r.ID))
	}
	g.id, g.other = ids[0], ids[1]
	if it := g.item(t); it.Station != "update" {
		t.Fatalf("story at %s, not update", it.Station)
	}
	return g
}

func (g *gatedLedger) at(t *testing.T, id string) *factory.Item {
	t.Helper()
	s, err := g.f.Snapshot()
	check(t, err)
	return s.Items[id]
}

func (g *gatedLedger) change(t *testing.T, id, station string) {
	t.Helper()
	if _, err := g.f.DriverWait(id, station, "changed since the driver read "+time.UnixMilli(g.now.Load()).String()); err != nil {
		t.Fatal(err)
	}
	g.now.Add(1000)
}

func (g *gatedLedger) unavailable(t *testing.T) factory.Unavailable {
	t.Helper()
	s, err := g.f.Snapshot()
	check(t, err)
	for i := len(s.Events) - 1; i >= 0; i-- {
		if s.Events[i].Operation == factory.OpUnavailable {
			var u factory.Unavailable
			check(t, json.Unmarshal([]byte(s.Events[i].Evidence), &u))
			return u
		}
	}
	t.Fatal("no agent.unavailable")
	return factory.Unavailable{}
}

func record(t *testing.T, l gateLedger, g *gatedLedger, read func() *factory.State, refused func(string, error)) {
	t.Helper()
	put := func(s string) string {
		t.Helper()
		sum, err := l.PutBlob([]byte(s))
		check(t, err)
		return sum
	}

	before := read()
	g.change(t, g.id, "update")
	rb := factory.Rebase{Station: "update", From: tip, Main: mainRev, Revision: merged, Base: mainRev, Merged: true, Output: put("Merge made by the 'ort' strategy.")}
	refused("driver.rebase", l.RecordRebase(before, g.id, rb))
	check(t, l.RecordRebase(read(), g.id, rb))
	if it := g.item(t); it.Station != "update" || it.Git.Pushed != merged || it.Git.Presented == nil {
		t.Fatalf("after the rebase: %s %+v", it.Station, it.Git)
	}

	before = read()
	g.change(t, g.id, "update")
	unit := []factory.CheckResult{{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: merged, Base: mainRev,
		Policy: policyRev, GateDigest: factory.BlobDigest([]byte("unit")), Command: "true", Output: put("ok")}}
	refused("gate.results", l.RecordChecks(before, g.id, unit))
	check(t, l.RecordChecks(read(), g.id, unit))
	if it := g.item(t); it.Station != "approval" {
		t.Fatalf("after the checks: %s", it.Station)
	}

	limit := put("You have hit your usage limit")
	if wrote, err := l.RecordVerdict(g.id, "approval", factory.Verdict{Gate: "approve", Result: "wait", Cause: kernel.CauseQuota, Evidence: limit}); err != nil || !wrote {
		t.Fatalf("judge.verdict: %v %v", wrote, err)
	}
	if w := g.item(t).CheckWait; w == nil || w.Gate != "approve" || w.Cause != kernel.CauseQuota {
		t.Fatalf("the verdict's wait: %+v", w)
	}

	reviews := func(before *factory.State) []factory.CheckResult {
		p, ok := before.ReviewPresentation(g.id)
		if !ok {
			t.Fatal("no review presentation")
		}
		return []factory.CheckResult{{Gate: "approve", Kind: "approval", Mode: kernel.Enforce, Result: "wait", Cause: kernel.CauseQuota,
			Revision: merged, Base: mainRev, Policy: policyRev, GateDigest: factory.BlobDigest([]byte("approve")), Output: limit, Presented: p.Seq,
			Reviews: []factory.ReviewAttempt{{Agent: "gemini", Family: "gemini", Session: "review-1", Prompt: put("prompt"), Context: put("context"),
				Output: limit, Result: "wait", Cause: kernel.CauseQuota, Exit: 1, Unavailable: kernel.Unavailability{Cooldown: "2h"}}}}}
	}
	before = read()
	g.change(t, g.id, "approval")
	refused("gate.reviews", l.RecordReviews(before, g.id, reviews(before)))
	before = read()
	given := reviews(before)
	check(t, l.RecordReviews(before, g.id, given))
	if u := g.unavailable(t); u.Agent != "gemini" || u.Role != "judge" || u.Cooldown != "2h0m0s" {
		t.Fatalf("the reviewer cools for its declared cooldown: %+v", u)
	}
	if given[0].Reviews[0].Unavailable.Cooldown != "2h" {
		t.Fatalf("the caller's declaration: %+v", given[0].Reviews[0].Unavailable)
	}

	g.now.Add((2*time.Hour + time.Minute).Milliseconds())
	u, wrote, err := l.RecordProbeUnavailable(g.id, "approval", factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota, Output: limit, Exit: 1},
		kernel.Unavailability{Cooldown: "3h"})
	if err != nil || !wrote || u.Role != factory.ProbeRole || u.Cooldown != "4h0m0s" || u.Consecutive != 2 {
		t.Fatalf("agent.unavailable by the probe: %+v %v %v", u, wrote, err)
	}
	g.now.Add((4*time.Hour + time.Minute).Milliseconds())
	if wrote, err := l.RecordRecovered(g.id, "approval", factory.Recovered{Agent: "gemini", By: factory.RecoveredByProbe,
		Probe: []string{"gemini", "--version"}, Output: put("0.1.0")}); err != nil || !wrote {
		t.Fatalf("agent.recovered: %v %v", wrote, err)
	}

	before = read()
	g.change(t, g.other, "update")
	conflict := factory.RebaseConflict{Station: "update", From: tip, MainBranch: "main", Main: mainRev, Output: put("CONFLICT (content): a.go"), Paths: []string{"a.go"}}
	refused("driver.rebase-conflict", l.RecordRebaseConflict(before, g.other, conflict))
	check(t, l.RecordRebaseConflict(read(), g.other, conflict))
	if it := g.at(t, g.other); it.Station != "code" {
		t.Fatalf("a conflicting story returns to code, not %s", it.Station)
	}
}

func stale(t *testing.T, remote bool) func(string, error) {
	return func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "check inputs changed") || remote && status(err) != 409 {
			t.Fatalf("%s against a precondition that no longer holds: %d %v", what, status(err), err)
		}
	}
}

func TestAC2AC5JoinedDriverRecordsGatesReviewsVerdictsRebasesAndRecoveriesAsALocalDriverDoes(t *testing.T) {
	local, remote := newGatedLedger(t), newGatedLedger(t)
	d := join(t, remote.f, remote.serve(t), "driver")
	d.Origin.Host = "nuc"
	local.f.Origin.Host = "nuc"
	from, fromRemote := head(t, local.f), head(t, remote.f)
	record(t, local.f, local, func() *factory.State {
		s, err := local.f.Snapshot()
		check(t, err)
		return s
	}, stale(t, false))
	record(t, d, remote, func() *factory.State {
		check(t, d.Sync(t.Context(), false))
		s, err := d.Snapshot()
		check(t, err)
		return s
	}, stale(t, true))
	want, got := local.ops(t, from), remote.ops(t, fromRemote)
	if !slices.Equal(want, got) {
		t.Fatalf("a joined driver recorded\n%v\na local driver\n%v", got, want)
	}
	for _, op := range []string{factory.OpRebase, factory.OpGateResult, factory.OpUnavailable, factory.OpRecovered, "item.return"} {
		if !slices.Contains(got, op) {
			t.Fatalf("%s missing from %v", op, got)
		}
	}
}

func TestAC3AC4ADriverThatHoldsTheStationRoleDispatchesToItself(t *testing.T) {
	x := newDrivenLedger(t)
	check(t, x.f.AddPrincipal("bob", "both", kernel.Principal{Roles: []string{factory.DriverRole, "developer"}}))
	d := join(t, x.f, x.serve(t), "both")
	d.Origin = factory.Origin{Host: "nuc", Session: "driver-session"}
	from := head(t, x.f)
	claimed, err := d.Claim("both", factory.Claim{Item: x.id, Selection: `{"agent":"both"}`})
	check(t, err)
	if l := claimed.Lease; l.Owner != "both" || l.Dispatcher != "both" || l.Host != "nuc" || !l.Dispatched {
		t.Fatalf("a lease the driver dispatched to itself: %+v", l)
	}
	s, err := x.f.Snapshot()
	check(t, err)
	for _, e := range s.Events[from:] {
		if e.Host != "nuc" || e.Session != "driver-session" {
			t.Fatalf("%s recorded from %s/%s, not nuc/driver-session", e.Operation, e.Host, e.Session)
		}
	}
	e := claimed.Epoch
	check(t, d.RecordLaunch(x.id, e, factory.Run{Session: "s1", Launcher: "child"}, map[string]any{"agent": "both"}))
	if wrote, err := d.SetRunState(x.id, e, factory.RunLive, 7, ""); err != nil || !wrote {
		t.Fatalf("session.state: %v %v", wrote, err)
	}
	check(t, d.AdoptRun(x.id, e, "nuc:2:t", "restarted"))
	if r := x.item(t).Run; r == nil || r.Dispatcher != "both" || r.State != factory.RunLive {
		t.Fatalf("dispatched run: %+v", r)
	}
}
