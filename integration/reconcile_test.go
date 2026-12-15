package integration

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Post-apply reconciliation through the driver, with real repositories,
// policy revisions and the judge runner: a story presented at code and
// checked at unit waits at review under policy v1 when v2 is applied.

const reconcileWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", agent = "author", task = "code", worktree = true, scope.write = ["**"], gates = ["scope"], return = "code", rounds = 3, next = "unit" }
unit = { gates = ["unit"], return = "code", rounds = 3, next = "review" }
review = { gates = ["cold", "approve"], return = "code", rounds = 3, next = "approved" }
approved = { wait = "candidate", next = "done" }
done = { terminal = true }
`

const reconcileGates = `[gates]
scope = { kind = "check", builtin = "scope" }
unit = { kind = "check", command = "unit", timeout = "5m", mode = "enforce" }
cold = { kind = "judge", skill = "code-review", roster = "review", combine = "all", panel = 1, mode = "enforce", timeout = "1m" }
approve = { kind = "approval", role = "reviewer", mode = "enforce" }
`

// hookedLauncher approves, running before once (at its first launch).
type hookedLauncher struct {
	approvingLauncher
	once   sync.Once
	before func()
}

func (l *hookedLauncher) Launch(ctx context.Context, s judge.Session) ([]byte, int, error) {
	if l.before != nil {
		l.once.Do(l.before)
	}
	return l.approvingLauncher.Launch(ctx, s)
}

func reconcileRepo(t *testing.T) (*rebaseFixture, *hookedLauncher) {
	t.Helper()
	x := rebaseRepoWith(t, reconcileWorkflow, map[string]string{
		".satelle/agents.toml": `[agents]
author = { harness = "test", family = "A", launch = ["author", "{prompt}"] }
independent = { harness = "test", family = "C", launch = ["independent", "{prompt}"] }
approver = { harness = "test", family = "D", launch = ["approver", "{prompt}"] }
[rosters]
review = ["independent", "approver"]
`,
		".satelle/gates.toml":            reconcileGates,
		".satelle/skills/code-review.md": "Review the change.\n",
	}, map[string]kernel.Principal{
		"author":   {Roles: []string{"developer"}},
		"approver": {Roles: []string{"reviewer"}},
	})
	launcher := &hookedLauncher{}
	x.d.Judge = runnerJudge{f: x.f, control: x.repo, runner: judge.Runner{Launcher: launcher}}
	return x, launcher
}

// policyV2 writes the next policy's files into the control repository's
// working tree; commitV2 commits it to main and returns the revision.
func (x *rebaseFixture) policyV2(workflow, gates string) {
	writeFile(x.t, filepath.Join(x.repo, ".satelle", "workflows", "delivery.toml"), workflow)
	writeFile(x.t, filepath.Join(x.repo, ".satelle", "gates.toml"), gates)
}

func (x *rebaseFixture) commitV2() string {
	t := x.t
	t.Helper()
	git(t, x.repo, "add", ".satelle")
	git(t, x.repo, "commit", "-q", "-m", "policy v2")
	git(t, x.repo, "push", "-q", "origin", "HEAD:refs/heads/main")
	return strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
}

func (x *rebaseFixture) applyRev(rev string) {
	x.t.Helper()
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p, err := policy.Load(x.repo, rev)
		if err != nil {
			return kernel.Process{}, "", err
		}
		return p.Process, rev, nil
	}); err != nil {
		x.t.Fatal(err)
	}
}

// codedFetched raises a story and works it through code as the author
// (claim, worktree, commit, push, present), then runs code's scope gate on
// the control repository, which fetches the story branch first; the story
// moves on to unit.
func codedFetched(x *rebaseFixture, title string) string {
	t := x.t
	t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: title, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	id := r.ID
	claimed, err := x.f.Claim("author", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	epoch := claimed.Lease.Epoch
	w, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt"), id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree("author", id, epoch, w.Branch, w.Base); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(w.Path, "feature.txt"), "feature\n")
	git(t, w.Path, "add", ".")
	git(t, w.Path, "commit", "-q", "-m", title)
	rev := strings.TrimSpace(git(t, w.Path, "rev-parse", "HEAD"))
	if err := x.f.Push("author", id, epoch, "", rev); err != nil {
		t.Fatal(err)
	}
	git(t, w.Path, "push", "-q", "origin", "HEAD:refs/heads/"+w.Branch)
	if err := x.f.PushConfirmed("author", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("author", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	git(t, x.repo, "fetch", "-q", "origin", "story/"+id)
	if _, err := gate.Run(t.Context(), x.f, x.repo, id, w.Base, rev); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Station != "unit" {
		t.Fatalf("%s at %s, not unit (wait %+v)", id, it.Station, it.CheckWait)
	}
	return id
}

func v2(workflow string) string { return strings.Replace(workflow, "version = 1", "version = 2", 1) }

// AC1-AC4 (and AC5's preview through satelle validate --plan): each policy
// change settles the story waiting at review once, automatically, and the
// story goes on to be approved under the new policy, never stranded.
func TestDriverReconcilesStalePresentationsAfterApply(t *testing.T) {
	withUpdate := v2(strings.Replace(reconcileWorkflow, `next = "review" }`, `next = "update" }
update = { action = "rebase", return = "code", rounds = 3, next = "review" }`, 1))
	for _, c := range []struct {
		name, workflow, gates string
		// inFlight applies v2 while the review's reviewers run (AC3).
		inFlight bool
		to       string // "" re-presents
		preview  string
	}{
		{"AC1 inserted rebase station", withUpdate, reconcileGates, false, "update", "-> update after apply: presented at code"},
		{"AC2 nothing earlier changed", v2(strings.Replace(reconcileWorkflow, `rounds = 3, next = "approved"`, `rounds = 4, next = "approved"`, 1)), reconcileGates, false, "", "again at delivery/review after apply"},
		{"AC3 applied while reviewing", withUpdate, reconcileGates, true, "update", ""},
		{"AC4 check station's gate changed", v2(reconcileWorkflow), strings.Replace(reconcileGates, `timeout = "5m"`, `timeout = "6m"`, 1), false, "unit", "-> unit after apply"},
	} {
		t.Run(c.name, func(t *testing.T) {
			x, launcher := reconcileRepo(t)
			id := codedFetched(x, "Reconcile me")
			x.sweep() // unit passes; the story waits at review under v1
			s := x.state()
			v1 := s.Policy.Revision
			if it := s.Items[id]; it.Station != "review" {
				t.Fatalf("%s at %s, not review (wait %+v)\n%s", id, it.Station, it.CheckWait, x.log)
			}
			if p, ok := s.ReviewPresentation(id); !ok || p.Policy != v1 {
				t.Fatalf("review presentation %+v (%v)", p, ok)
			}
			x.policyV2(c.workflow, c.gates)
			if c.preview != "" {
				// AC5: the preview, before apply, of the working tree.
				cli := newCLI(t)
				out := cli.expect(0, x.repo, "validate", "--plan")
				if !strings.Contains(out, id) || !strings.Contains(out, c.preview) {
					t.Fatalf("validate --plan does not preview %q for %s:\n%s", c.preview, id, out)
				}
			}
			rev := x.commitV2()
			if c.inFlight {
				launcher.before = func() { x.applyRev(rev) }
				x.sweep() // the review runs; v2 is applied under it
				if it := x.state().Items[id]; it.Station != "review" || x.state().Policy.Revision != rev {
					t.Fatalf("after the review in flight: %s at %s under %s\n%s", id, it.Station, x.state().Policy.Revision, x.log)
				}
			} else {
				x.applyRev(rev)
			}
			x.sweep() // reconcile
			s = x.state()
			it := s.Items[id]
			returns := events(s, id, factory.OpReturn)
			if c.to != "" {
				if it.Station != c.to || len(returns) != 1 || returns[0].Actor != "satelle" || it.CheckWait != nil {
					t.Fatalf("%s at %s (want %s), returns %+v, wait %+v\n%s", id, it.Station, c.to, returns, it.CheckWait, x.log)
				}
				var ev struct {
					Cause string
					Round int
				}
				if json.Unmarshal([]byte(returns[0].Evidence), &ev) != nil || ev.Cause != "policy" || ev.Round != 0 {
					t.Fatalf("return evidence %s", returns[0].Evidence)
				}
			} else {
				p, ok := s.ReviewPresentation(id)
				if it.Station != "review" || len(returns) != 0 || !ok || p.Policy != rev || p.By != "satelle" {
					t.Fatalf("%s at %s, returns %+v, presentation %+v (%v)\n%s", id, it.Station, returns, p, ok, x.log)
				}
			}
			for i := 0; i < 4 && x.state().Items[id].Station != "approved"; i++ {
				x.sweep()
			}
			s = x.state()
			it = s.Items[id]
			if it.Station != "approved" || it.Hold != nil || len(it.Rejections) != 0 || it.ApprovedBy == "" {
				t.Fatalf("%s at %s, hold %+v, rejections %v\n%s", id, it.Station, it.Hold, it.Rejections, x.log)
			}
			// The move was made once: no second return, no person.
			if n := len(events(s, id, factory.OpReturn)); n != len(returns) {
				t.Fatalf("%d returns, want %d\n%s", n, len(returns), x.log)
			}
			for _, e := range events(s, id, factory.OpReturn) {
				if e.ActorKind == "person" {
					t.Fatalf("a person returned %s: %+v", id, e)
				}
			}
			if strings.Contains(x.log.String(), "nothing current was presented for review") {
				t.Fatalf("the story stranded at review:\n%s", x.log)
			}
			// Every verdict at review is bound to the v2 presentation.
			for _, e := range events(s, id, factory.OpGateResult) {
				var r factory.CheckResult
				if e.Station == "review" && json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Result == "pass" && r.Policy != rev {
					t.Fatalf("review gate %s passed under %s, not %s", r.Gate, r.Policy, rev)
				}
			}
		})
	}
}

// AC6: satelle return through the CLI: an owner returns a story to an
// earlier station with a reason (round 0, attributed to the owner); an
// agent, a non-owner person, a session (SATELLE_ITEM), an empty reason and
// a station not earlier on the route are refused with exit 2.
func TestReturnCommand(t *testing.T) {
	x, _ := reconcileRepo(t)
	id := codedFetched(x, "Return me")
	x.sweep() // to review
	c := newCLI(t)
	c.expect(0, x.repo, "-actor", "bob", "principal", "add", "carol", "--kind", "person", "--roles", "developer")
	c.expect(2, x.repo, "-actor", "author", "return", id, "--to", "unit", "--why", "redo")
	c.expect(2, x.repo, "-actor", "carol", "return", id, "--to", "unit", "--why", "redo")
	if code, out, errOut := c.exec(x.repo, "", []string{"SATELLE_ITEM=" + id}, "-actor", "bob", "return", id, "--to", "unit", "--why", "redo"); code != 2 {
		t.Fatalf("a session returned: exit %d\n%s%s", code, out, errOut)
	}
	c.expect(2, x.repo, "-actor", "bob", "return", id, "--to", "unit", "--why", "")
	c.expect(2, x.repo, "-actor", "bob", "return", id, "--to", "approved", "--why", "redo")
	c.expect(2, x.repo, "-actor", "bob", "return", id, "--to", "review", "--why", "redo")
	if it := x.state().Items[id]; it.Station != "review" {
		t.Fatalf("a refused return moved %s to %s", id, it.Station)
	}
	out := c.expect(0, x.repo, "-actor", "bob", "return", id, "--to", "unit", "--why", "the unit gate was wrong")
	if !strings.Contains(out, id+" returned to unit") {
		t.Fatal(out)
	}
	s := x.state()
	it := s.Items[id]
	returns := events(s, id, factory.OpReturn)
	if it.Station != "unit" || len(it.Rejections) != 0 || it.CheckWait != nil || len(returns) != 1 || returns[0].ActorKind != "person" {
		t.Fatalf("after return: %+v, returns %+v", it, returns)
	}
	var ev struct {
		From, To, Why string
		Round         *int
	}
	if err := json.Unmarshal([]byte(returns[0].Evidence), &ev); err != nil || ev.From != "review" || ev.To != "unit" ||
		ev.Why != "the unit gate was wrong" || ev.Round == nil || *ev.Round != 0 {
		t.Fatalf("return evidence %s", returns[0].Evidence)
	}
	// The story goes on from unit: checked, re-reviewed and approved.
	for i := 0; i < 3 && x.state().Items[id].Station != "approved"; i++ {
		x.sweep()
	}
	if it := x.state().Items[id]; it.Station != "approved" {
		t.Fatalf("%s at %s after its return\n%s", id, it.Station, x.log)
	}
}
