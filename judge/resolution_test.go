package judge

import (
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

func resolvedConflict(t *testing.T) *conflictRepo {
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
	c.write("app.txt", "one\nMAIN-SIDE\nthree\n")
	c.git("commit", "-qam", "main moves")
	c.main = c.git("rev-parse", "HEAD")
	c.git("checkout", "-q", "story/story")
	c.git("merge", "-q", "main")
	c.write("app.txt", "one\nSTORY-SIDE MAIN-SIDE RESOLVED\nthree\n")
	c.git("add", "app.txt")
	c.git("commit", "-qm", "merge main")
	c.merge = c.git("rev-parse", "HEAD")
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
		"Merges since the pass: " + c.merge, "Resolved files: app.txt", "++STORY-SIDE MAIN-SIDE RESOLVED"} {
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
