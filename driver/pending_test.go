package driver

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func storyAtUnit(t *testing.T) (*factory.Factory, string, factory.PolicySource) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	applyProcess(t, f, reconcileProcess(3), revA)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Review me", Body: "## Intent\nreview\n"})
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
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	next := reconcileProcess(4)
	next.Gates["unit"] = kernel.Gate{Kind: "check", Command: "unit", Mode: kernel.Enforce, Timeout: "6m"}
	source := func(kernel.Authority, string) (kernel.Process, string, error) { return next, revB, nil }
	rep, err := f.ApplyPolicyWhen("bob", factory.ApplyRequest{WhenClear: true}, source)
	if err != nil || rep.Pending == nil || len(rep.Pending.Waits) != 1 || rep.Pending.Waits[0] != id {
		t.Fatalf("when-clear with %s at unit: %+v %v", id, rep.Pending, err)
	}
	return f, id, source
}

func TestAC3APendingApplyWaitsForAReviewInFlightAtAChangedStationThenApplies(t *testing.T) {
	f, id, source := storyAtUnit(t)
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	s, _ := f.Snapshot()
	if err := f.RecordChecks(s, id, []factory.CheckResult{{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "pass",
		Revision: revC, Base: revA, Policy: revA, GateDigest: digestZ, Command: "unit", Output: digestZ}}); err != nil {
		t.Fatal(err)
	}
	if s, _ = f.Snapshot(); s.Items[id].Station != "approval" || len(s.ApplyBlockers()) != 0 {
		t.Fatalf("AC3: %s at %s, blockers %v", id, s.Items[id].Station, s.ApplyBlockers())
	}
	d.reviewing = map[string]bool{id: true}
	if d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: applied while the review of %s at the changed approval station is in flight\n%s", id, log.String())
	}
	d.reviewing = nil
	if !d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: the pending apply waited with nothing in flight\n%s", log.String())
	}
	if s, _ = f.Snapshot(); s.Policy.Revision != revB || s.Pending != nil {
		t.Fatalf("AC3: policy %s pending %+v\n%s", s.Policy.Revision, s.Pending, log.String())
	}
}

func TestAC4APendingApplyPastTheDefaultBoundRecordsOneAndonNamingWhatItWaitsFor(t *testing.T) {
	f, id, source := storyAtUnit(t)
	start := time.Now()
	f.Clock = func() time.Time { return start.Add(9 * time.Minute) }
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	d.checking = map[string]bool{id: true}
	pol := &policy.Policy{}
	d.applyPending(pol)
	if s, _ := f.Snapshot(); s.Pending.Overdue {
		t.Fatalf("AC4: overdue before the default bound of %s", pol.Driver.ApplyLimit())
	}
	f.Clock = func() time.Time { return start.Add(11 * time.Minute) }
	d.applyPending(pol)
	d.applyPending(pol)
	s, _ := f.Snapshot()
	var andons []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpApplyOverdue {
			andons = append(andons, e)
		}
	}
	if len(andons) != 1 || !strings.Contains(andons[0].Evidence, id) || !s.Pending.Overdue {
		t.Fatalf("AC4: andons %+v pending %+v\n%s", andons, s.Pending, log.String())
	}
	if lines := strings.Join(frame.PendingOf(s, f.Now()).Lines(100), "\n"); !strings.Contains(lines, "overdue") || !strings.Contains(lines, id) {
		t.Fatalf("AC4: status of the overdue apply:\n%s", lines)
	}
}

func TestAC3ThePendingApplyWaitsOnlyForTheChangedGateRunsInFlight(t *testing.T) {
	f, id, source := storyAtUnit(t)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Untouched", Body: "## Intent\nuntouched\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if p := s.Pending; p == nil || !slices.Equal(p.Stations, []string{"delivery/approval", "delivery/unit"}) || !slices.Equal(p.Gates, []string{"unit"}) {
		t.Fatalf("AC3: the pending apply touches %+v", p)
	}
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	d.checking = map[string]bool{id: true, r.ID: true}
	if d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: applied while the changed unit run of %s is in flight\n%s", id, log.String())
	}
	d.checking = map[string]bool{r.ID: true}
	if !d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: the apply waited with only %s's unchanged run in flight and %s's changed run due\n%s", r.ID, id, log.String())
	}
	if s, _ = f.Snapshot(); s.Policy.Revision != revB || s.Pending != nil {
		t.Fatalf("AC3: policy %s pending %+v", s.Policy.Revision, s.Pending)
	}
}

func TestAC3ThePendingApplyWaitsForAGateHostToReportItAndItsChangedRunsInFlight(t *testing.T) {
	f, id, source := storyAtUnit(t)
	proc := reconcileProcess(4)
	unit := proc.Gates["unit"]
	unit.Resource = "tests"
	proc.Gates["unit"] = unit
	proc.Driver.GateHosts = map[string][]string{"tests": {"gate-a"}}
	pol := &policy.Policy{Process: proc}
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	limit := 1
	report := func(pending uint64, checking ...string) {
		t.Helper()
		if err := f.ReportDriver("satelle", factory.DriverClaim{Host: "gate-a", MaxParallel: &limit, Pending: pending, Checking: checking}); err != nil {
			t.Fatal(err)
		}
	}
	report(0)
	if d.applyPending(pol) {
		t.Fatalf("AC3: applied before gate host gate-a reported the pending apply\n%s", log.String())
	}
	s, _ := f.Snapshot()
	report(s.Pending.Seq, id)
	if d.applyPending(pol) {
		t.Fatalf("AC3: applied while gate host gate-a runs the changed unit gate of %s\n%s", id, log.String())
	}
	if s, _ = f.Snapshot(); !slices.Equal(frame.PendingOf(s, f.Now()).Waits, []string{id}) {
		t.Fatalf("AC4: status lists %v", frame.PendingOf(s, f.Now()).Waits)
	}
	report(s.Pending.Seq)
	if !d.applyPending(pol) {
		t.Fatalf("AC3: the apply waited once gate-a reported no changed run in flight\n%s", log.String())
	}
}

func TestAC3AGateRunDueAfterARebaseIsPausedForAPendingApplyThatChangesIt(t *testing.T) {
	f, id, _ := storyAtUnit(t)
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log}
	s, _ := f.Snapshot()
	pol := &policy.Policy{Process: reconcileProcess(3)}
	d.rebasedGates(t.Context(), pol, s.Items[id], pol.Workflows[s.Items[id].Workflow].Stations["unit"])
	if d.checkingNow(id) {
		t.Fatalf("AC3: the changed unit run of %s started after its rebase while the apply is pending\n%s", id, log.String())
	}
	s, _ = f.Snapshot()
	if w := s.Items[id].CheckWait; w == nil || w.Cause != PausedCause(s.Pending, "unit") {
		t.Fatalf("AC3: %s waits %+v", id, w)
	}
}
