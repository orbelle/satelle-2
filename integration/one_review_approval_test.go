package integration

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const oneReviewWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", agent = "author", task = "code", worktree = true, next = "update" }
update = { action = "rebase", return = "code", rounds = 3, next = "approval" }
approval = { gates = ["unit", "approve"], return = "code", rounds = 3, next = "approved" }
approved = { wait = "candidate", next = "done" }
done = { terminal = true }
`

var scopedOneReviewWorkflow = strings.Replace(oneReviewWorkflow, `worktree = true, next`,
	`worktree = true, scope = { write = ["**"] }, gates = ["scope"], return = "code", rounds = 3, next`, 1)

type verdictLauncher struct {
	verdict string
	mu      sync.Mutex
	calls   []reviewed
}

func (l *verdictLauncher) Launch(_ context.Context, s judge.Session) ([]byte, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, reviewed{agent: s.Agent, prompt: s.Prompt})
	return []byte(l.verdict), 0, nil
}

func oneReviewStation(t *testing.T, workflow, verdict string) (*rebaseFixture, *verdictLauncher) {
	t.Helper()
	x := rebaseRepoWith(t, workflow, map[string]string{
		".satelle/agents.toml": `[agents]
author = { harness = "test", family = "A", launch = ["author", "{prompt}"] }
approver = { harness = "test", family = "D", launch = ["approver", "{prompt}"] }
[rosters]
code-review = ["approver"]
`,
		".satelle/gates.toml": `[gates]
scope = { kind = "check", builtin = "scope" }
unit = { kind = "check", command = "unit", timeout = "5m", mode = "enforce" }
approve = { kind = "approval", role = "reviewer", skill = "code-review", roster = "code-review", mode = "enforce", timeout = "1m" }
`,
		".satelle/skills/code-review.md": "# Code review\nReview the diff against the frozen criteria.\n",
	}, map[string]kernel.Principal{
		"author":   {Roles: []string{"developer"}},
		"approver": {Roles: []string{"reviewer"}},
	})
	launcher := &verdictLauncher{verdict: verdict}
	x.d.Judge = runnerJudge{f: x.f, control: x.repo, runner: judge.Runner{Launcher: launcher}}
	return x, launcher
}

func (x *rebaseFixture) atOneReviewStation(title string) string {
	x.t.Helper()
	id, _ := x.codedWith(title, map[string]string{"feature.txt": "feature\n"}, "author", false, nil)
	x.sweep()
	if it := x.state().Items[id]; it.Station != "approval" {
		x.t.Fatalf("%s at %s, not approval\n%s", id, it.Station, x.log)
	}
	return id
}

func approvalResults(s *factory.State, id string) []factory.CheckResult {
	var out []factory.CheckResult
	for _, e := range events(s, id, factory.OpGateResult) {
		var r factory.CheckResult
		if e.Station == "approval" && json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Gate == "approve" {
			out = append(out, r)
		}
	}
	return out
}

func TestAC2AStationWhoseOnlyReviewIsAReviewingApprovalValidates(t *testing.T) {
	t.Parallel()
	x, _ := oneReviewStation(t, scopedOneReviewWorkflow, "APPROVED")
	s := x.state()
	_, ds, err := policy.Validate(x.repo, s.Policy.Revision, s.Authority)
	if err != nil || len(ds.Errors()) != 0 {
		t.Fatalf("AC2: satelle validate reports errors: %v %v", err, ds.Errors())
	}
	if strings.Contains(ds.Warnings().Error(), "no-independent-check") {
		t.Fatalf("AC2: the reviewing approval does not count as the independent review: %v", ds.Warnings())
	}
}

func TestAC1AC4AOneGateApprovalStationApprovesWithOneReviewSession(t *testing.T) {
	t.Parallel()
	x, launcher := oneReviewStation(t, oneReviewWorkflow, "APPROVED")
	id := x.atOneReviewStation("Add a feature reviewed once")
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "approved" || it.Hold != nil || it.ApprovedBy != "approver" {
		t.Fatalf("AC4: %s at %s, hold %v, approved by %q\n%s", id, it.Station, it.Hold, it.ApprovedBy, x.log)
	}
	if len(launcher.calls) != 1 || launcher.calls[0].agent != "approver" {
		t.Fatalf("AC4: review sessions launched: %+v", launcher.calls)
	}
	prompt := launcher.calls[0].prompt
	if !strings.Contains(prompt, "You are the code reviewer and the approver of this station") || strings.Contains(prompt, "not a second code reviewer") ||
		!strings.Contains(prompt, "Review skill code-review:") || !strings.Contains(prompt, "+feature") {
		t.Fatalf("AC1: the approver was not asked to review the code:\n%s", prompt)
	}
	results := approvalResults(s, id)
	if len(results) != 1 || results[0].Result != "pass" || len(results[0].Reviews) != 1 {
		t.Fatalf("AC4: approve results: %+v", results)
	}
	rec, ok := s.LastApproval(id)
	if !ok || rec.Refused != "" || rec.Approver != "approver" || rec.Gate != "approve" {
		t.Fatalf("AC1: approval record: %+v %v", rec, ok)
	}
	if _, due := s.PullRequestDue(id); !due {
		t.Fatalf("AC1: no pull request is due for the approved story")
	}
}

func TestAC1AOneGateApprovalStationReturnsTheStoryToCodeWithItsFindings(t *testing.T) {
	t.Parallel()
	x, launcher := oneReviewStation(t, oneReviewWorkflow, "CHANGES_REQUESTED\nbug feature.txt:1 AC1 introduced the feature is wrong\n")
	id := x.atOneReviewStation("Add a feature the reviewer rejects")
	x.sweep()
	s := x.state()
	it := s.Items[id]
	if it.Station != "code" || it.Rejections["approval"] != 1 {
		t.Fatalf("AC1: %s at %s, rejections %v\n%s", id, it.Station, it.Rejections, x.log)
	}
	if len(launcher.calls) != 1 {
		t.Fatalf("AC1: review sessions launched: %d", len(launcher.calls))
	}
	results := approvalResults(s, id)
	if len(results) != 1 || results[0].Result != "reject" || len(results[0].Findings) != 1 || results[0].Findings[0].Location != "feature.txt:1" {
		t.Fatalf("AC1: approve results: %+v", results)
	}
	if _, ok := s.LastApproval(id); ok {
		t.Fatal("AC1: a rejected review recorded an approval")
	}
}
