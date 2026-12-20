package judge

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const todaysApproverWording = "You are the approver of this station, not a second code reviewer. Decide whether this presentation may go on: " +
	"weigh the check evidence below and the frozen criteria, and raise a finding only for a reason it may not.\n"

const todaysWeakeningWording = "approve only if each is intended and justified"

var reviewerFraming = regexp.MustCompile(`(?i)you are|as the approver|approve only|not a second code reviewer|decide whether|` +
	`review the diff|review this exact revision|check frozen acceptance|intended and justified|weigh the|is not high|raise a finding (for|only)|raise no finding|judge only|review the whole`)

func approvalSuite(t *testing.T, weakening []factory.Finding) (*suite, string) {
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
	if err := os.WriteFile(filepath.Join(dir, ".satelle", "skills", "code-review.md"), []byte("Review the code.\n"), 0o600); err != nil {
		t.Fatal(err)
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
	x.p.Gates = map[string]kernel.Gate{"approve": g}
	r, err := x.prepare("approve", g, kernel.Flow{}, kernel.Station{Gates: []string{"approve"}}, map[string]bool{"A": true})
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

func TestAC1JudgeAndFactoryCarryNoReviewerFraming(t *testing.T) {
	for _, dir := range []string{".", filepath.Join("..", "factory")} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(data), "\n") {
				if code, _, _ := strings.Cut(line, "//"); reviewerFraming.MatchString(code) {
					t.Errorf("AC1: %s:%d tells a reviewer its role or what to look for: %s", file, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}

func TestAC1TheVerdictContractStaysInTheKernelPrompt(t *testing.T) {
	x, rev := approvalSuite(t, nil)
	r, input := x.approvalPrompt(t, rev, kernel.Gate{Kind: "approval", Role: "reviewer", Skill: "code-review", Roster: "code-review"})
	prompt, _, _ := x.prompt("s", "first", input, &r, 0)
	for _, want := range []string{"CHANGES_REQUESTED followed by one or more lines", "ID FILE:LINE AC1,AC2 SCOPE TEXT",
		"An approval is APPROVED followed by one line per frozen criterion", "Story sto_1", "Diff " + rev + ".." + rev} {
		if !strings.Contains(prompt, want) {
			t.Errorf("AC1: the prompt lost %q:\n%s", want, prompt)
		}
	}
}

func TestAC2AnApprovalGateWithTheCodeReviewSkillHoldsItAndNoApproverFraming(t *testing.T) {
	x, rev := approvalSuite(t, []factory.Finding{{ID: "weakened", Location: ".satelle/gates.toml:3", Text: "approve demoted to observe"}})
	r, input := x.approvalPrompt(t, rev, kernel.Gate{Kind: "approval", Role: "reviewer", Skill: "code-review", Roster: "code-review"})
	prompt, _, _ := x.prompt("s", "first", input, &r, 0)
	if !strings.Contains(prompt, "Review skill code-review:\nReview the code.\n") {
		t.Fatalf("AC2: the prompt does not hold the code-review skill:\n%s", prompt)
	}
	if strings.Contains(prompt, todaysApproverWording) || strings.Contains(prompt, todaysWeakeningWording) {
		t.Fatalf("AC2: the binary framed the approver:\n%s", prompt)
	}
	if m := reviewerFraming.FindString(prompt); m != "" {
		t.Fatalf("AC2: the prompt frames its reviewer (%q):\n%s", m, prompt)
	}
}

func TestAC3AnApprovalGateWithNoSkillHoldsTheDefaultApprovalSkillWithTodaysWording(t *testing.T) {
	skill, err := policy.DefaultApprovalSkill()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(skill, todaysApproverWording) || !strings.Contains(skill, todaysWeakeningWording) {
		t.Fatalf("AC3: the default approval skill is not today's wording:\n%s", skill)
	}
	x, rev := approvalSuite(t, nil)
	r, input := x.approvalPrompt(t, rev, kernel.Gate{Kind: "approval", Role: "reviewer", Roster: "code-review"})
	if r.def.Skill != "" {
		t.Fatalf("AC3: a role-only approval became a reviewing one (skill %q)", r.def.Skill)
	}
	if !strings.Contains(input, "Review skill "+policy.DefaultApprovalSkillName+":\n"+skill) {
		t.Fatalf("AC3: the prompt does not hold the default approval skill:\n%s", input)
	}
	if strings.Count(input, todaysApproverWording) != 1 {
		t.Fatalf("AC3: today's wording appears %d times, want once:\n%s", strings.Count(input, todaysApproverWording), input)
	}
}

func TestAC3AnApprovalGateWithNoSkillHoldsTheAppliedPolicysApprovalSkillOverTheShippedCopy(t *testing.T) {
	x, _ := approvalSuite(t, nil)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = x.control
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	const owned = "Approve when the factory's own approval skill says so.\n"
	if err := os.WriteFile(filepath.Join(x.control, ".satelle", "skills", policy.DefaultApprovalSkillName+".md"), []byte(owned), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "approval skill")
	rev := git("rev-parse", "HEAD")
	x.p.Revision = rev
	r, input := x.approvalPrompt(t, rev, kernel.Gate{Kind: "approval", Role: "reviewer", Roster: "code-review"})
	if r.def.Skill != "" || r.skillName != policy.DefaultApprovalSkillName {
		t.Fatalf("AC3: a role-only approval took skill %q named %q", r.def.Skill, r.skillName)
	}
	if !strings.Contains(input, "Review skill "+policy.DefaultApprovalSkillName+":\n"+owned) {
		t.Fatalf("AC3: the prompt does not hold the applied policy's approval skill:\n%s", input)
	}
	if strings.Contains(input, todaysApproverWording) {
		t.Fatalf("AC3: the shipped approval skill displaced the applied policy's:\n%s", input)
	}
}

func TestAC3AnApprovalGateWithNoSkillParsesTheApprovalSkillsFrontMatter(t *testing.T) {
	x, _ := approvalSuite(t, nil)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = x.control
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	const owned = "+++\nrubric = [\"acceptance-unmet\", \"unsafe-change\"]\n+++\nApprove when the factory's own approval skill says so.\n"
	if err := os.WriteFile(filepath.Join(x.control, ".satelle", "skills", policy.DefaultApprovalSkillName+".md"), []byte(owned), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "approval skill with rubric")
	rev := git("rev-parse", "HEAD")
	x.p.Revision = rev
	r, _ := x.approvalPrompt(t, rev, kernel.Gate{Kind: "approval", Role: "reviewer", Roster: "code-review"})
	if len(r.rubric) != 2 || r.rubric[0] != "acceptance-unmet" || r.rubric[1] != "unsafe-change" {
		t.Fatalf("AC3: the approval skill's rubric was not parsed: %v", r.rubric)
	}
}
