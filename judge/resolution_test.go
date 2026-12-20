package judge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

type conflictRepo struct {
	t                         *testing.T
	dir                       string
	base, passed, main, merge string
}

func (c *conflictRepo) git(args ...string) string {
	c.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
	cmd.Dir = c.dir
	out, err := cmd.CombinedOutput()
	if err != nil && !(len(args) > 0 && args[0] == "merge") {
		c.t.Fatal(err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func (c *conflictRepo) write(name, body string) {
	c.t.Helper()
	if err := os.WriteFile(filepath.Join(c.dir, name), []byte(body), 0600); err != nil {
		c.t.Fatal(err)
	}
}

func mergingMain(t *testing.T, mainMoves func(c *conflictRepo)) *conflictRepo {
	t.Helper()
	c := &conflictRepo{t: t, dir: t.TempDir()}
	c.git("init", "-q", "-b", "main")
	c.write("app.txt", "one\ntwo\nthree\n")
	c.write("other.txt", "other\n")
	c.git("add", ".")
	c.git("commit", "-qm", "base")
	c.base = c.git("rev-parse", "HEAD")
	c.git("checkout", "-qb", "story/story")
	c.write("app.txt", "one\nSTORY-SIDE\nthree\n")
	c.write("feature.txt", "WHOLE-STORY-FEATURE\n")
	c.git("add", ".")
	c.git("commit", "-qm", "the story")
	c.passed = c.git("rev-parse", "HEAD")
	c.git("checkout", "-q", "main")
	mainMoves(c)
	c.main = c.git("rev-parse", "HEAD")
	c.git("checkout", "-q", "story/story")
	c.git("merge", "-q", "--no-ff", "--no-commit", "main")
	return c
}

func mainChangesApp(c *conflictRepo) {
	c.write("app.txt", "one\nMAIN-SIDE\nthree\n")
	c.git("commit", "-qam", "main moves")
}

func (c *conflictRepo) commitMerge() {
	c.git("commit", "-qm", "merge main")
	c.merge = c.git("rev-parse", "HEAD")
}

func resolvedConflict(t *testing.T) *conflictRepo {
	t.Helper()
	c := mergingMain(t, mainChangesApp)
	c.write("app.txt", "one\nSTORY-SIDE MAIN-SIDE RESOLVED\nthree\n")
	c.git("add", "app.txt")
	c.commitMerge()
	return c
}

func passedSuite(t *testing.T, c *conflictRepo, launcher Launcher) *suite {
	t.Helper()
	x := &suite{Runner: Runner{Launcher: launcher}, p: &policy.Policy{}, state: &factory.State{}, control: c.dir,
		f: &factory.Factory{Dir: t.TempDir()}, item: &factory.Item{ID: "story", Member: "self", Station: "review"}, reset: map[string]time.Time{}}
	x.p.Agents = map[string]kernel.Agent{"first": {Family: "B"}, "second": {Family: "B"}}
	x.p.Members = map[string]kernel.Member{"self": {Main: "main"}}
	x.state.Events = []factory.Event{gateResult(t, "review", factory.CheckResult{Gate: "cold", Kind: "judge", Result: "pass", Round: 1,
		Presented: 4, Base: c.base, Revision: c.passed, Reviews: []factory.ReviewAttempt{{Agent: "second", Result: "pass"}}})}
	return x
}

func judgeReview(agent string, c *conflictRepo, revision string) review {
	return review{def: kernel.Gate{Kind: "judge", Panel: 1}, roster: []string{agent}, timeout: time.Minute,
		result: factory.CheckResult{Gate: "cold", Kind: "judge", Round: 1, Presented: 9, Base: c.base, Revision: revision, Policy: revision}}
}

func TestAC1AReviewAfterAMergeOfMainJudgesTheResolutionAndTheEarlierPass(t *testing.T) {
	c := resolvedConflict(t)
	fake := &fakeLauncher{}
	x := passedSuite(t, c, fake)
	r := judgeReview("first", c, c.merge)
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("AC1: %d reviewer sessions", len(fake.calls))
	}
	prompt := fake.calls[0].Prompt
	for _, want := range []string{"Resolution review", "Earlier pass: gate cold passed " + c.passed, "by second",
		"Merges since the pass: " + c.merge, "Resolved files: app.txt", "+STORY-SIDE MAIN-SIDE RESOLVED", "-<<<<<<<"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("AC1: the resolution review prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "WHOLE-STORY-FEATURE") || strings.Contains(prompt, "Diff "+c.base+".."+c.merge) {
		t.Fatalf("AC1: the resolution review was given the whole story diff:\n%s", prompt)
	}
	if r.result.Resolves != c.passed {
		t.Fatalf("AC1: the result does not record the pass whose resolution it judged: %+v", r.result)
	}
	if r.result.Result != "pass" || len(r.result.Findings) != 0 || len(r.result.Deferred) != 1 || r.result.Deferred[0].Location != "x:1" {
		t.Fatalf("AC1: a finding outside the resolution blocked the review: %+v", r.result)
	}
}

func TestAC2AChangeOfTheStorysOwnAfterThePassGetsTheWholeReview(t *testing.T) {
	c := resolvedConflict(t)
	c.write("other.txt", "the story changed this after its pass\n")
	c.git("commit", "-qam", "more of the story")
	after := c.git("rev-parse", "HEAD")
	fake := &fakeLauncher{}
	x := passedSuite(t, c, fake)
	r := judgeReview("second", c, after)
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("AC2: %d reviewer sessions", len(fake.calls))
	}
	prompt := fake.calls[0].Prompt
	if strings.Contains(prompt, "Resolution review") || !strings.Contains(prompt, "Diff "+c.base+".."+after) || !strings.Contains(prompt, "WHOLE-STORY-FEATURE") {
		t.Fatalf("AC2: the reviewer was not given the whole story diff:\n%s", prompt)
	}
	if r.result.Resolves != "" || r.result.Result != "pass" {
		t.Fatalf("AC2: %+v", r.result)
	}
}

func TestAC2AResolutionInAFileTheStoryNeverChangedGetsTheWholeReview(t *testing.T) {
	c := resolvedConflict(t)
	c.write("other.txt", "slipped into the merge\n")
	c.git("add", "other.txt")
	c.git("commit", "-q", "--amend", "--no-edit")
	amended := c.git("rev-parse", "HEAD")
	x := passedSuite(t, c, &fakeLauncher{})
	r := judgeReview("second", c, amended)
	if _, ok, err := x.resolution(t.Context(), c.dir, &r); ok || err != nil {
		t.Fatalf("AC2: a merge that changed a file outside the story was judged as a resolution only: %v", err)
	}
}

func TestAC2AMergeOfABranchOtherThanMainGetsTheWholeReview(t *testing.T) {
	c := resolvedConflict(t)
	c.git("checkout", "-q", "-b", "elsewhere", c.base)
	c.write("app.txt", "one\nELSEWHERE\nthree\n")
	c.git("commit", "-qam", "elsewhere")
	c.git("checkout", "-q", "-B", "story/story", c.passed)
	c.git("merge", "-q", "elsewhere")
	c.write("app.txt", "one\nSTORY-SIDE ELSEWHERE\nthree\n")
	c.git("add", "app.txt")
	c.git("commit", "-qm", "merge elsewhere")
	merged := c.git("rev-parse", "HEAD")
	x := passedSuite(t, c, &fakeLauncher{})
	r := judgeReview("second", c, merged)
	if _, ok, err := x.resolution(t.Context(), c.dir, &r); ok || err != nil {
		t.Fatalf("AC2: a merge of a branch other than main was judged as a resolution only: %v", err)
	}
}

func TestAC2ARejectAfterThePassOrAnApprovalGateGetsTheWholeReview(t *testing.T) {
	c := resolvedConflict(t)
	x := passedSuite(t, c, &fakeLauncher{})
	approval := judgeReview("second", c, c.merge)
	approval.def.Kind = "approval"
	if _, ok, err := x.resolution(t.Context(), c.dir, &approval); ok || err != nil {
		t.Fatalf("AC2: an approval gate was judged as a resolution only: %v", err)
	}
	x.state.Events = append(x.state.Events, gateResult(t, "review", factory.CheckResult{Gate: "cold", Kind: "judge", Result: "reject",
		Round: 1, Base: c.base, Revision: c.merge}))
	r := judgeReview("second", c, c.merge)
	if _, ok, err := x.resolution(t.Context(), c.dir, &r); ok || err != nil {
		t.Fatalf("AC2: a reject after the pass left a resolution-only review: %v", err)
	}
}

type verdictLauncher struct {
	calls   []Session
	verdict string
}

func (v *verdictLauncher) Launch(_ context.Context, s Session) ([]byte, int, error) {
	v.calls = append(v.calls, s)
	return []byte(v.verdict), 0, nil
}

func resolutionPanel(t *testing.T, x *suite, r *review) string {
	t.Helper()
	if err := x.panel(t.Context(), r, nil); err != nil {
		t.Fatal(err)
	}
	calls := x.Launcher.(*verdictLauncher).calls
	if len(calls) != 1 {
		t.Fatalf("%d reviewer sessions", len(calls))
	}
	return calls[0].Prompt
}

func TestAC1AConflictResolvedByTakingOneSideIsTheResolutionUnderReview(t *testing.T) {
	for _, side := range []string{"--ours", "--theirs"} {
		t.Run(side, func(t *testing.T) {
			c := mergingMain(t, mainChangesApp)
			c.git("checkout", side, "app.txt")
			c.git("add", "app.txt")
			c.commitMerge()
			x := passedSuite(t, c, &verdictLauncher{verdict: "CHANGES_REQUESTED\nbug app.txt:2 AC1 introduced one side of the conflict was dropped"})
			r := judgeReview("first", c, c.merge)
			prompt := resolutionPanel(t, x, &r)
			for _, want := range []string{"Resolution review", "Resolved files: app.txt", "conflicted app.txt", "-<<<<<<<"} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("AC1: a %s resolution is missing %q from the review:\n%s", side, want, prompt)
				}
			}
			if r.result.Resolves != c.passed || r.result.Result != "reject" || len(r.result.Findings) != 1 || r.result.Findings[0].Location != "app.txt:2" {
				t.Fatalf("AC1: a finding on the %s resolution did not block: %+v", side, r.result)
			}
		})
	}
}

func TestAC1AModifyDeleteConflictResolvedByTheDeletionIsTheResolutionUnderReview(t *testing.T) {
	c := mergingMain(t, func(c *conflictRepo) {
		c.git("rm", "-q", "app.txt")
		c.git("commit", "-qm", "main deletes app")
	})
	c.git("rm", "-q", "app.txt")
	c.commitMerge()
	x := passedSuite(t, c, &verdictLauncher{verdict: "APPROVED"})
	r := judgeReview("first", c, c.merge)
	prompt := resolutionPanel(t, x, &r)
	for _, want := range []string{"Resolution review", "Resolved files: app.txt", "conflicted app.txt", "deleted file mode", "-STORY-SIDE"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("AC1: the modify/delete resolution is missing %q from the review:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "WHOLE-STORY-FEATURE") || r.result.Resolves != c.passed || r.result.Result != "pass" {
		t.Fatalf("AC1: %+v\n%s", r.result, prompt)
	}
}

func TestAC2AMergeThatRevertsMainsChangeInAFileOutsideTheStoryGetsTheWholeReview(t *testing.T) {
	c := mergingMain(t, func(c *conflictRepo) {
		c.write("other.txt", "main changed other\n")
		c.git("commit", "-qam", "main moves other")
	})
	c.git("checkout", c.passed, "--", "other.txt")
	c.commitMerge()
	x := passedSuite(t, c, &verdictLauncher{verdict: "APPROVED"})
	r := judgeReview("first", c, c.merge)
	if _, ok, err := x.resolution(t.Context(), c.dir, &r); ok || err != nil {
		t.Fatalf("AC2: a merge that silently reverted main's change to other.txt was judged as a resolution only: %v", err)
	}
	prompt := resolutionPanel(t, x, &r)
	if strings.Contains(prompt, "Resolution review") || !strings.Contains(prompt, "WHOLE-STORY-FEATURE") {
		t.Fatalf("AC2: the reviewer was not given the whole story diff:\n%s", prompt)
	}
}

func resolutionPassed(t *testing.T) (*conflictRepo, *suite, string) {
	t.Helper()
	c := mergingMain(t, func(c *conflictRepo) {
		c.write("app.txt", "one\nMAIN-SIDE\nthree\n")
		c.write("other.txt", "main changed other\n")
		c.git("commit", "-qam", "main moves")
	})
	c.write("app.txt", "one\nSTORY-SIDE MAIN-SIDE RESOLVED\nthree\n")
	c.git("add", "app.txt")
	c.commitMerge()
	first := c.merge
	x := passedSuite(t, c, &verdictLauncher{verdict: "APPROVED"})
	x.state.Events = append(x.state.Events, gateResult(t, "review", factory.CheckResult{Gate: "cold", Kind: "judge", Result: "pass", Round: 1,
		Presented: 7, Base: c.base, Revision: first, Resolves: c.passed, Reviews: []factory.ReviewAttempt{{Agent: "first", Result: "pass"}}}))
	c.git("checkout", "-q", "main")
	c.write("app.txt", "one\nMAIN-AGAIN\nthree\n")
	c.git("commit", "-qam", "main moves again")
	c.git("checkout", "-q", "story/story")
	c.git("merge", "-q", "--no-ff", "--no-commit", "main")
	c.write("app.txt", "one\nSTORY-SIDE MAIN-AGAIN RESOLVED\nthree\n")
	c.git("add", "app.txt")
	return c, x, first
}

func TestAC1ASecondConflictingMergeAfterAResolutionReviewIsJudgedAgainstThatPass(t *testing.T) {
	c, x, first := resolutionPassed(t)
	c.commitMerge()
	r := judgeReview("first", c, c.merge)
	prompt := resolutionPanel(t, x, &r)
	for _, want := range []string{"Resolution review", "Earlier pass: gate cold passed " + first, "Merges since the pass: " + c.merge + "\n",
		"Resolved files: app.txt\n", "+STORY-SIDE MAIN-AGAIN RESOLVED"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("AC1: the second resolution review lacks %q:\n%s", want, prompt)
		}
	}
	if r.result.Resolves != first || r.result.Result != "pass" {
		t.Fatalf("AC1: %+v", r.result)
	}
}

func TestAC2ASecondMergeChangingAFileOnlyMainChangedGetsTheWholeReview(t *testing.T) {
	c, x, _ := resolutionPassed(t)
	c.write("other.txt", "slipped into the second merge\n")
	c.git("add", "other.txt")
	c.commitMerge()
	r := judgeReview("first", c, c.merge)
	if _, ok, err := x.resolution(t.Context(), c.dir, &r); ok || err != nil {
		t.Fatalf("AC2: a second merge changing other.txt, which only main changed, was judged as a resolution only: %v", err)
	}
}
