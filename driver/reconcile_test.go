package driver

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	digestZ = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	revD    = "4444444444444444444444444444444444444444"
)

// reconcileProcess is code (agent, tree) -> unit (checks) -> approval
// (approval gate) -> done; rounds sets approval's rounds, so each value is
// a policy that changes nothing on the way from code to approval.
func reconcileProcess(rounds int) kernel.Process {
	p := kernel.Process{Workflows: map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: rounds, Start: "code", Stations: map[string]kernel.Station{
			"code":     {Role: "developer", Task: "code", Worktree: true, Next: "unit"},
			"unit":     {Gates: []string{"unit"}, Failure: "code", Rounds: 3, Next: "approval"},
			"approval": {Gates: []string{"approve"}, Failure: "code", Rounds: rounds, Next: "done"},
			"done":     {Terminal: true}}}}}
	p.Name = "demo"
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"unit": "true"}}}
	p.Gates = map[string]kernel.Gate{
		"unit":    {Kind: "check", Command: "unit", Mode: kernel.Enforce},
		"approve": {Kind: "approval", Role: "reviewer", Mode: kernel.Enforce},
	}
	return p
}

func applyProcess(t *testing.T, f *factory.Factory, p kernel.Process, rev string) {
	t.Helper()
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return p, rev, nil }); err != nil {
		t.Fatal(err)
	}
}

// AC3: a re-presentation that loses a race (another policy is applied
// between the sweep's snapshot and the write) is deferred to the next
// sweep: reconcilePolicy reports that it acted, so the sweep does not
// review the stale snapshot and record "nothing current was presented",
// and the next sweep reconciles under the policy then applied.
func TestReconcileLostRaceDefersToTheNextSweep(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	v1 := reconcileProcess(3)
	applyProcess(t, f, v1, revA)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Race me", Body: "## Intent\nrace\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	it, err := f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	n := it.Lease.Epoch
	for _, step := range []func() error{
		func() error { return f.RecordWorktree("dev", id, n, "story/"+id, revA) },
		func() error { return f.Push("dev", id, n, "", revC) },
		func() error { return f.PushConfirmed("dev", id, n, revC) },
		func() error { _, err := f.Present("dev", id, n, revC); return err },
		func() error { s, _ := f.Snapshot(); return f.AdvanceUngated(s, id) },
		func() error {
			s, _ := f.Snapshot()
			return f.RecordChecks(s, id, []factory.CheckResult{{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "pass",
				Revision: revC, Base: revA, Policy: revA, GateDigest: digestZ, Command: "unit", Output: digestZ}})
		},
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	applyProcess(t, f, reconcileProcess(4), revB)
	stale, _ := f.Snapshot()
	if it := stale.Items[id]; it.Station != "approval" {
		t.Fatalf("at %s, not approval", it.Station)
	}
	applyProcess(t, f, reconcileProcess(5), revD) // applied after the sweep read
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log, priors: map[string]factory.PolicyDefs{revA: factory.DefsOf(revA, v1)}}
	if !d.reconcilePolicy(stale, stale.Items[id]) {
		t.Fatalf("a lost race falls through to the review\n%s", log.String())
	}
	if !strings.Contains(log.String(), id+": reconcile at approval deferred to the next sweep") {
		t.Fatalf("the deferral is not logged:\n%s", log.String())
	}
	s, _ := f.Snapshot()
	for _, e := range s.Events {
		if e.Subject == id && (e.Operation == factory.OpDriverWait || e.Operation == factory.OpPresent && e.Actor == "satelle") {
			t.Fatalf("the lost race recorded %s: %s", e.Operation, e.Evidence)
		}
	}
	// The next sweep's snapshot reconciles under the policy now applied.
	if !d.reconcilePolicy(s, s.Items[id]) {
		t.Fatalf("not reconciled on the next sweep\n%s", log.String())
	}
	s, _ = f.Snapshot()
	if p, ok := s.ReviewPresentation(id); !ok || p.Policy != revD || p.By != "satelle" {
		t.Fatalf("review presentation %+v %v\n%s", p, ok, log.String())
	}
}
