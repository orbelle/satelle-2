package judge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func reviewingApprovalSuite(t *testing.T, weakening []factory.Finding) (*suite, string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(dir, ".satelle", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, skill := range []string{"code-review", "approve"} {
		if err := os.WriteFile(filepath.Join(dir, ".satelle", "skills", skill+".md"), []byte("Review the code.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-q", "-m", "policy")
	rev := git("rev-parse", "HEAD")
	p := &policy.Policy{Revision: rev}
	p.Agents = map[string]kernel.Agent{"author": {Family: "A"}, "first": {Family: "G"}, "second": {Family: "H"}}
	p.Rosters = map[string][]string{"code-review": {"first", "second"}}
	auth := kernel.Authority{"first": {Roles: []string{"reviewer"}}, "second": {Roles: []string{"reviewer"}}}
	return &suite{p: p, control: dir, f: &factory.Factory{Dir: t.TempDir()}, item: &factory.Item{ID: "sto_1", Member: "self"},
		state: &factory.State{Authority: auth}, weakening: weakening}, rev
}

func (x *suite) approvalPrompt(t *testing.T, rev string, g kernel.Gate) (review, string) {
	t.Helper()
	return x.stationPrompt(t, rev, g, kernel.Station{Gates: []string{"approve"}})
}

func (x *suite) stationPrompt(t *testing.T, rev string, g kernel.Gate, st kernel.Station) (review, string) {
	t.Helper()
	x.p.Gates = map[string]kernel.Gate{"approve": g, "cold-review": {Kind: "judge", Roster: "code-review", Skill: "code-review"}}
	r, err := x.prepare("approve", g, kernel.Flow{}, st, map[string]bool{"A": true})
	if err != nil {
		t.Fatal(err)
	}
	r.result.Base, r.result.Revision = rev, rev
	input, err := x.inputs(t.Context(), x.control, &r, factory.CheckResult{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r, input
}

func TestAC1AnApprovalGateNamingASkillAsksItsReviewerToReviewTheCode(t *testing.T) {
	x, rev := reviewingApprovalSuite(t, nil)
	reviewing := kernel.Gate{Kind: "approval", Role: "reviewer", Skill: "code-review", Roster: "code-review"}
	r, input := x.approvalPrompt(t, rev, reviewing)
	if !r.reviews || r.def.Panel > 1 || !strings.Contains(input, reviewingApprover) || strings.Contains(input, approverOnly) ||
		!strings.Contains(input, "Review skill code-review:\nReview the code.") {
		t.Fatalf("AC1: a reviewing approval's prompt:\n%s", input)
	}
	roleOnly := kernel.Gate{Kind: "approval", Role: "reviewer", Roster: "code-review"}
	r, input = x.approvalPrompt(t, rev, roleOnly)
	if r.reviews || !strings.Contains(input, approverOnly) || strings.Contains(input, reviewingApprover) {
		t.Fatalf("AC1: a role-only approval's prompt changed:\n%s", input)
	}
}

func TestAC3AReviewingApprovalStillAsksForTheSecondIndependentReviewerOnAWeakening(t *testing.T) {
	x, rev := reviewingApprovalSuite(t, []factory.Finding{{ID: "weakened", Location: ".satelle/gates.toml:3", Text: "approve demoted to observe"}})
	reviewing := kernel.Gate{Kind: "approval", Role: "reviewer", Skill: "code-review", Roster: "code-review"}
	r, input := x.approvalPrompt(t, rev, reviewing)
	if r.def.Panel != factory.SecondApproval || len(r.roster) != 2 {
		t.Fatalf("AC3: panel %d over %v, want a second, independent reviewer", r.def.Panel, r.roster)
	}
	if !strings.Contains(input, "This approval needs a second, independent reviewer") ||
		!strings.Contains(input, "- weakened .satelle/gates.toml:3: approve demoted to observe") || !strings.Contains(input, reviewingApprover) {
		t.Fatalf("AC3: the weakening is not put to the reviewing approver:\n%s", input)
	}
}

func TestAC1AnApprovalGateNamingASkillBesideAJudgeKeepsTheApproverOnlyPrompt(t *testing.T) {
	x, rev := reviewingApprovalSuite(t, nil)
	companion := kernel.Gate{Kind: "approval", Role: "reviewer", Skill: "approve", Roster: "code-review"}
	r, input := x.stationPrompt(t, rev, companion, kernel.Station{Gates: []string{"cold-review", "approve"}})
	if r.reviews || !strings.Contains(input, approverOnly) || strings.Contains(input, reviewingApprover) {
		t.Fatalf("AC1: an approval beside a judge became a second code reviewer:\n%s", input)
	}
	alone, _ := x.approvalPrompt(t, rev, companion)
	if !alone.reviews || alone.result.GateDigest == r.result.GateDigest {
		t.Fatalf("AC1: the reviewing approval's digest %s does not differ from the companion's %s", alone.result.GateDigest, r.result.GateDigest)
	}
}
