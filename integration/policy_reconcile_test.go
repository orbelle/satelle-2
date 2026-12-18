package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Post-apply reconciliation, with real repositories and the driver: a story
// passed unit and stands at approval under policy v1 when v2 is applied
// (the factory run's sto_b609940b, stranded at approval forever).

const reconcileWorkflowV1 = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, next = "unit" }
unit = { gates = ["unit"], return = "code", rounds = 3, next = "approval" }
approval = { gates = ["approve"], return = "code", rounds = 3, next = "done" }
done = { terminal = true }
`

const reconcileGates = "[gates]\nunit = { kind = \"check\", command = \"unit\", timeout = \"5m\", mode = \"enforce\" }\n" +
	"approve = { kind = \"approval\", role = \"reviewer\", mode = \"enforce\" }\n"

// countingJudge stands in for the judge runner: it counts the reviews the
// driver asks for and records nothing.
type countingJudge struct {
	mu sync.Mutex
	n  map[string]int
}

func (j *countingJudge) Judge(_ context.Context, id string) (factory.Verdict, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.n == nil {
		j.n = map[string]int{}
	}
	j.n[id]++
	return factory.Verdict{}, nil
}

func (j *countingJudge) count(id string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.n[id]
}

func reconcileRepo(t *testing.T) (*rebaseFixture, *countingJudge) {
	t.Helper()
	x := rebaseRepoWith(t, reconcileWorkflowV1, map[string]string{".satelle/gates.toml": reconcileGates},
		map[string]kernel.Principal{"approver": {Roles: []string{"reviewer"}}})
	j := &countingJudge{}
	x.d.Judge = j
	return x, j
}

// atApproval works a story through code as the developer and lets the
// driver run unit: it stands at approval with a presentation under v1.
func (x *rebaseFixture) atApproval(title string) string {
	t := x.t
	t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: title, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	claimed, err := x.f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	epoch := claimed.Lease.Epoch
	w, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt"), id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree("dev", id, epoch, w.Branch, w.Base); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(w.Path, "feature.txt"), title+"\n")
	git(t, w.Path, "add", ".")
	git(t, w.Path, "commit", "-q", "-m", title)
	rev := strings.TrimSpace(git(t, w.Path, "rev-parse", "HEAD"))
	if err := x.f.Push("dev", id, epoch, "", rev); err != nil {
		t.Fatal(err)
	}
	git(t, w.Path, "push", "-q", "origin", "HEAD:refs/heads/"+w.Branch)
	if err := x.f.PushConfirmed("dev", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("dev", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Run(t.Context(), x.f, x.repo, id, w.Base, rev); err != nil {
		t.Fatal(err)
	}
	git(t, x.repo, "fetch", "-q", "origin", w.Branch) // unit checks the revision in the control repository
	x.sweep()                                         // unit's gate passes
	s := x.state()
	if it := s.Items[id]; it.Station != "approval" {
		for _, e := range events(s, id, factory.OpGateResult) {
			var r factory.CheckResult
			_ = json.Unmarshal([]byte(e.Evidence), &r)
			b, _ := x.f.Blob(r.Output)
			t.Logf("gate %s %s cause %s: %s", r.Gate, r.Result, r.Cause, b)
		}
		t.Fatalf("%s at %s, not approval\n%s", id, it.Station, x.log)
	}
	if _, ok := s.ReviewPresentation(id); !ok {
		t.Fatalf("approval has nothing to review under v1\n%s", x.log)
	}
	return id
}

// applyEdit commits the policy files edit returns in the control
// repository (not pushed: main stays where the story branched) and applies
// that revision as the owner.
func (x *rebaseFixture) applyEdit(files map[string]string) string {
	t := x.t
	t.Helper()
	for name, body := range files {
		writeFile(t, filepath.Join(x.repo, name), body)
	}
	git(t, x.repo, "add", ".")
	git(t, x.repo, "commit", "-q", "-m", "policy v2")
	rev := strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p, err := policy.Load(x.repo, rev)
		if err != nil {
			return kernel.Process{}, "", err
		}
		return p.Process, rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	return rev
}

func policyReturns(s *factory.State, id string) []factory.Event {
	var out []factory.Event
	for _, e := range events(s, id, factory.OpReturn) {
		var ev struct{ Cause string }
		if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Cause == factory.CausePolicy {
			out = append(out, e)
		}
	}
	return out
}

// AC1, AC3: v2 inserts update (action = "rebase") between unit and
// approval while the story is reviewed at approval. The review in flight
// commits nothing; the next sweep routes the story back to update once
// (wait cleared, no round, no person), the rebase presents it under v2 and
// approval reviews it; no sweep repeats the move.
func TestSweepRoutesAStalePresentationBackToAnInsertedStation(t *testing.T) {
	x, j := reconcileRepo(t)
	id := x.atApproval("Insert update")
	reviewing := x.state()
	p, _ := reviewing.ReviewPresentation(id)
	v2 := strings.Replace(reconcileWorkflowV1, "version = 1", "version = 2", 1)
	v2 = strings.Replace(v2, `next = "approval" }`, `next = "update" }`+"\nupdate = { action = \"rebase\", return = \"code\", rounds = 3, next = \"approval\" }", 1)
	rev := x.applyEdit(map[string]string{".satelle/workflows/delivery.toml": v2})
	// AC3: the review that was running commits nothing under v2.
	if err := x.f.RecordReviews(reviewing, id, []factory.CheckResult{{Gate: "approve", Kind: "approval", Result: "pass",
		Revision: p.Revision, Base: p.Base, Policy: p.Policy, Presented: p.Seq}}); err == nil || !strings.Contains(err.Error(), "check inputs changed") {
		t.Fatalf("a review of the v1 presentation committed under v2: %v", err)
	}
	if _, err := x.f.DriverWait(id, "approval", "a judge station reviews a presentation; nothing current was presented for review"); err != nil {
		t.Fatal(err)
	}
	x.sweep()
	s := x.state()
	it := s.Items[id]
	returns := policyReturns(s, id)
	if it.Station != "update" || it.CheckWait != nil || len(it.Rejections) != 0 || len(returns) != 1 || returns[0].Actor != "satelle" ||
		returns[0].ActorKind == "person" || !strings.Contains(returns[0].Evidence, `"round":0`) || !strings.Contains(returns[0].Evidence, rev) {
		t.Fatalf("after the first sweep: %s at %s, wait %+v, rejections %v, returns %+v\n%s", id, it.Station, it.CheckWait, it.Rejections, returns, x.log)
	}
	if !strings.Contains(x.log.String(), id+": routed back from approval to update") {
		t.Fatalf("the route-back is not logged:\n%s", x.log)
	}
	x.sweep() // update rebases and presents under v2
	x.sweep() // approval reviews it
	s = x.state()
	got, ok := s.ReviewPresentation(id)
	if it := s.Items[id]; it.Station != "approval" || !ok || got.Policy != rev || j.count(id) == 0 {
		t.Fatalf("%s at %s, review presentation %+v %v, judged %d\n%s", id, it.Station, got, ok, j.count(id), x.log)
	}
	x.sweep()
	if n := len(policyReturns(x.state(), id)); n != 1 {
		t.Fatalf("the route-back was repeated: %d", n)
	}
	if strings.Contains(x.log.String(), "nothing current was presented for review") {
		t.Fatalf("the story waited stranded:\n%s", x.log)
	}
}

// AC2: v2 changes nothing on the way from code to approval (only
// approval's rounds): the sweep re-presents the confirmed tip and base
// under v2, once, by satelle at the story's epoch, and approval proceeds.
func TestSweepRepresentsWhenNothingOnTheWayChanged(t *testing.T) {
	x, j := reconcileRepo(t)
	id := x.atApproval("Nothing changed")
	before := x.state().Items[id]
	v2 := strings.Replace(reconcileWorkflowV1, "version = 1", "version = 2", 1)
	v2 = strings.Replace(v2, `approval = { gates = ["approve"], return = "code", rounds = 3`, `approval = { gates = ["approve"], return = "code", rounds = 4`, 1)
	rev := x.applyEdit(map[string]string{".satelle/workflows/delivery.toml": v2})
	x.sweep()
	s := x.state()
	it := s.Items[id]
	got, ok := s.ReviewPresentation(id)
	if !ok || got.Policy != rev || got.By != "satelle" || got.Epoch != it.Epoch || got.Revision != before.Git.Pushed || got.Base != before.Git.Base ||
		it.Station != "approval" || len(it.Rejections) != 0 || len(policyReturns(s, id)) != 0 {
		t.Fatalf("after the sweep: %+v %v, item %+v\n%s", got, ok, it, x.log)
	}
	presents := len(events(s, id, factory.OpPresent))
	x.sweep()
	if s := x.state(); len(events(s, id, factory.OpPresent)) != presents || j.count(id) == 0 {
		t.Fatalf("re-presented again, or not judged (%d)\n%s", j.count(id), x.log)
	}
}

// AC4: v2 changes unit's gate definition: the story returns to unit, the
// gate passes under v2, and the story reaches approval with a presentation
// bound to v2 that approval reviews.
func TestSweepRouteBackToACheckStationLeavesAReviewablePresentation(t *testing.T) {
	x, j := reconcileRepo(t)
	id := x.atApproval("Unit changed")
	rev := x.applyEdit(map[string]string{".satelle/gates.toml": strings.Replace(reconcileGates, `timeout = "5m"`, `timeout = "6m"`, 1)})
	x.sweep()
	if it := x.state().Items[id]; it.Station != "unit" {
		t.Fatalf("%s at %s, not unit\n%s", id, it.Station, x.log)
	}
	x.sweep() // unit passes under v2
	s := x.state()
	got, ok := s.ReviewPresentation(id)
	if it := s.Items[id]; it.Station != "approval" || !ok || got.Policy != rev || len(it.Rejections) != 0 {
		t.Fatalf("%s at %s, review presentation %+v %v\n%s", id, it.Station, got, ok, x.log)
	}
	x.sweep()
	if j.count(id) == 0 || len(policyReturns(x.state(), id)) != 1 {
		t.Fatalf("approval did not review, or the route-back repeated\n%s", x.log)
	}
}

// AC5: satelle validate --plan (working tree and --rev) previews the
// route-back before policy apply, and writes nothing. AC6: satelle return
// moves an item back for an owner and refuses everyone and everything else.
func TestValidatePlanPreviewsReconcileAndOwnerReturns(t *testing.T) {
	x, _ := reconcileRepo(t)
	id := x.atApproval("Preview me")
	c := newCLI(t)
	v2 := strings.Replace(reconcileWorkflowV1, "version = 1", "version = 2", 1)
	v2 = strings.Replace(v2, `next = "approval" }`, `next = "update" }`+"\nupdate = { action = \"rebase\", return = \"code\", rounds = 3, next = \"approval\" }", 1)
	// A candidate validate accepts: the performer and an independent
	// reviewer declared, and a scope gate at code (the presenting station,
	// which reconciliation never compares).
	v2 = strings.Replace(v2, `task = "code", worktree = true, next`, `task = "code", worktree = true, gates = ["scope"], next`, 1)
	writeFile(t, filepath.Join(x.repo, ".satelle", "workflows", "delivery.toml"), v2)
	writeFile(t, filepath.Join(x.repo, ".satelle", "gates.toml"), reconcileGates+"scope = { kind = \"check\", builtin = \"scope\" }\n")
	writeFile(t, filepath.Join(x.repo, ".satelle", "agents.toml"), `[agents.dev]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}"]
suited_to = ["code"]
[agents.approver]
harness = "grok"
family = "xai"
launch = ["grok", "-p", "{prompt}"]
read_only = true
`)
	want := "would route back " + id + " delivery/approval -> update: policy the working tree inserted station update"
	if out := c.expect(0, x.repo, "validate", "--plan"); !strings.Contains(out, want) || !strings.Contains(out, "No item migrations") {
		t.Fatalf("validate --plan:\n%s", out)
	}
	git(t, x.repo, "add", ".")
	git(t, x.repo, "commit", "-q", "-m", "insert update")
	head := strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
	if out := c.expect(0, x.repo, "validate", "--rev", "HEAD", "--plan"); !strings.Contains(out, "would route back "+id+" delivery/approval -> update: policy "+head[:12]+" inserted station update") {
		t.Fatalf("validate --rev HEAD --plan:\n%s", out)
	}
	if it := x.state().Items[id]; it.Station != "approval" {
		t.Fatalf("validate --plan moved %s to %s", id, it.Station)
	}

	// AC6: refusals, then the owner's return.
	for _, args := range [][]string{
		{"-actor", "dev", "return", id, "--to", "unit", "--why", "agent"},
		{"-actor", "bob", "return", id, "--to", "unit", "--why", ""},
		{"-actor", "bob", "return", id, "--to", "unit"},
		{"-actor", "bob", "return", id, "--to", "done", "--why", "later"},
		{"-actor", "bob", "return", id, "--to", "approval", "--why", "itself"},
	} {
		c.expect(2, x.repo, args...)
	}
	if code, out, errOut := c.exec(x.repo, "", []string{"SATELLE_ITEM=" + id}, "-actor", "bob", "return", id, "--to", "unit", "--why", "session"); code != 2 {
		t.Fatalf("a session returned an item: exit %d\n%s%s", code, out, errOut)
	}
	if n := len(events(x.state(), id, factory.OpReturn)); n != 0 {
		t.Fatalf("a refused return recorded %d returns", n)
	}
	out := c.expect(0, x.repo, "-actor", "bob", "return", id, "--to", "unit", "--why", "stranded by policy 96c78b8")
	if !strings.Contains(out, id+" returned from approval to unit by bob") {
		t.Fatal(out)
	}
	s := x.state()
	it := s.Items[id]
	returns := events(s, id, factory.OpReturn)
	var ev map[string]any
	if it.Station != "unit" || it.CheckWait != nil || len(it.Rejections) != 0 || len(returns) != 1 || returns[0].Actor != "bob" ||
		json.Unmarshal([]byte(returns[0].Evidence), &ev) != nil || ev["why"] != "stranded by policy 96c78b8" || ev["round"] != float64(0) ||
		ev["from"] != "approval" || ev["to"] != "unit" {
		t.Fatalf("after return: %+v, returns %+v", it, returns)
	}
}

// reconcileRepoJudged is reconcileRepo with the driver's built-in judge
// runner (d.Judge nil): judge.Runner.Run reviews at approval through a
// fake reviewer agent (approver, of another family than the performer
// dev) that approves.
func reconcileRepoJudged(t *testing.T) *rebaseFixture {
	t.Helper()
	reviewer := filepath.Join(t.TempDir(), "reviewer.sh")
	writeFile(t, reviewer, withApproved("#!/bin/sh\napproved \"$1\"\n"))
	if err := os.Chmod(reviewer, 0o755); err != nil {
		t.Fatal(err)
	}
	agents := fmt.Sprintf(`[agents.dev]
harness = "fake"
family = "anthropic"
suited_to = ["code"]
launch = [%q, "{prompt}"]

[agents.approver]
harness = "fake"
family = "xai"
read_only = true
launch = [%q, "{prompt}"]
`, reviewer, reviewer)
	x := rebaseRepoWith(t, reconcileWorkflowV1, map[string]string{".satelle/gates.toml": reconcileGates, ".satelle/agents.toml": agents},
		map[string]kernel.Principal{"approver": {Roles: []string{"reviewer"}}})
	if x.d.Judge != nil {
		t.Fatal("the fixture replaced the judge runner")
	}
	return x
}

// judgedThrough sweeps until the story leaves approval through the real
// judge runner, and fails on any sign it was stranded or refused.
func (x *rebaseFixture) judgedThrough(id string) {
	t := x.t
	t.Helper()
	for range 4 {
		x.sweep()
		if x.state().Items[id].Station == "done" {
			break
		}
	}
	log := x.log.String()
	if it := x.state().Items[id]; it.Station != "done" || !strings.Contains(log, id+": reviewed at approval: pass") {
		t.Fatalf("%s at %s, not reviewed through approval\n%s", id, it.Station, log)
	}
	for _, stranded := range []string{"nothing current was presented for review", "needs a current, unheld presentation", "review at approval:"} {
		if strings.Contains(log, stranded) {
			t.Fatalf("the review was stranded or refused (%q):\n%s", stranded, log)
		}
	}
}

// AC3, AC4 through the built-in judge runner: v2 inserts update between
// unit and approval while the story stands at approval. The sweep routes
// it back to update, the rebase presents under v2, and the real
// d.review path and judge.Runner.Run review it at approval and pass it.
func TestSweepJudgesARoutedBackStoryWithTheBuiltInRunner(t *testing.T) {
	x := reconcileRepoJudged(t)
	id := x.atApproval("Judged after insert")
	v2 := strings.Replace(reconcileWorkflowV1, "version = 1", "version = 2", 1)
	v2 = strings.Replace(v2, `next = "approval" }`, `next = "update" }`+"\nupdate = { action = \"rebase\", return = \"code\", rounds = 3, next = \"approval\" }", 1)
	x.applyEdit(map[string]string{".satelle/workflows/delivery.toml": v2})
	x.sweep()
	if it := x.state().Items[id]; it.Station != "update" {
		t.Fatalf("%s at %s, not update\n%s", id, it.Station, x.log)
	}
	x.judgedThrough(id)
	if n := len(policyReturns(x.state(), id)); n != 1 {
		t.Fatalf("%d policy route-backs", n)
	}
}

// AC2, AC3 through the built-in judge runner: v2 changes nothing on the
// way; the sweep re-presents under v2 and judge.Runner.Run accepts the
// re-presentation and passes the story.
func TestSweepJudgesARepresentedStoryWithTheBuiltInRunner(t *testing.T) {
	x := reconcileRepoJudged(t)
	id := x.atApproval("Judged after re-presentation")
	v2 := strings.Replace(reconcileWorkflowV1, "version = 1", "version = 2", 1)
	v2 = strings.Replace(v2, `approval = { gates = ["approve"], return = "code", rounds = 3`, `approval = { gates = ["approve"], return = "code", rounds = 4`, 1)
	x.applyEdit(map[string]string{".satelle/workflows/delivery.toml": v2})
	x.judgedThrough(id)
	if !strings.Contains(x.log.String(), id+": re-presented") || len(policyReturns(x.state(), id)) != 0 {
		t.Fatalf("not re-presented, or routed back:\n%s", x.log)
	}
}

// AC4 through the built-in judge runner: v2 changes unit's gate; the story
// returns to unit, passes it under v2, and the check station's
// re-presentation is what judge.Runner.Run reviews at approval.
func TestSweepJudgesACheckStationRepresentationWithTheBuiltInRunner(t *testing.T) {
	x := reconcileRepoJudged(t)
	id := x.atApproval("Judged after unit")
	rev := x.applyEdit(map[string]string{".satelle/gates.toml": strings.Replace(reconcileGates, `timeout = "5m"`, `timeout = "6m"`, 1)})
	x.sweep()
	if it := x.state().Items[id]; it.Station != "unit" {
		t.Fatalf("%s at %s, not unit\n%s", id, it.Station, x.log)
	}
	x.judgedThrough(id)
	var reviewed bool
	for _, e := range events(x.state(), id, factory.OpGateResult) {
		var r factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Gate == "approve" && r.Result == "pass" && r.Policy == rev {
			reviewed = true
		}
	}
	if !reviewed {
		t.Fatalf("approval did not pass under v2\n%s", x.log)
	}
}
