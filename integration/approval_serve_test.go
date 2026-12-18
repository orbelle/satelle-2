package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

const fakeNormalApprover = `#!/bin/sh
p="$1"
f=$(printf '%s\n' "$1" | sed -n 's/^Prompt file: //p')
if [ -n "$f" ]; then p=$(cat "$f"); fi
case "$p" in
*"You are the approver"*) echo "RISK normal the hub change is tested in depth at unit"; approved "$1" ;;
*) approved "$1" ;;
esac
`

const fakePR = `#!/bin/sh
dir=%s
{
	echo "action=$SATELLE_PR_ACTION item=$SATELLE_ITEM sha=$SATELLE_SHA branch=$SATELLE_BRANCH main=$SATELLE_MAIN"
	echo "status=$SATELLE_STATUS_CONTEXT state=$SATELLE_STATUS_STATE candidate=$SATELLE_CANDIDATE landed=$SATELLE_LANDED"
	echo "title=$SATELLE_PR_TITLE"
} >> "$dir/pr-calls"
cat "$SATELLE_PR_BODY" > "$dir/pr-body-$SATELLE_PR_ACTION-$SATELLE_ITEM"
`

func TestApprovalAC7AC9AC11AC12AFollowedStoryAdvancesOnTheAgentsApprovalAndKeepsAPullRequestRecord(t *testing.T) {
	t.Parallel()
	x := riskRepo(t)
	writeFile(t, filepath.Join(x.agentDir, "risk-reviewer.sh"), withApproved(fakeNormalApprover))
	pr := filepath.Join(x.agentDir, "pr.sh")
	writeFile(t, pr, fmt.Sprintf(fakePR, x.agentDir))
	if err := os.Chmod(pr, 0o755); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(x.project, "satelle.toml")
	b, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, conf, strings.Replace(string(b), "[members.self.commands]\n", fmt.Sprintf("[members.self.commands]\npr = %q\n", "sh "+pr), 1))
	x.reapply(t, func(flow string) string { return flow })
	id := assessedStory(t, x, "hub status shows the holder")
	s, log := x.until(t, 12, func(s *factory.State) bool { return s.Items[id].Done })
	rec, ok := s.LastApproval(id)
	if !ok {
		t.Fatalf("no approval recorded\n%s", log)
	}
	if rec.Level != "normal" || rec.Action != factory.ActionProceed || len(rec.ProcessFailures) != 0 || rec.Refused != "" ||
		rec.Approver != "grok" || rec.Family != "xai" || rec.Gate != "approve" {
		t.Fatalf("approval record: %+v", rec)
	}
	if len(rec.Criteria) != 2 || rec.Criteria[0].ID != "AC1" || rec.Criteria[1].ID != "AC2" ||
		rec.Criteria[0].Evidence == "" || strings.HasPrefix(rec.Criteria[0].Evidence, "gate:approve") {
		t.Fatalf("criteria evidence: %+v", rec.Criteria)
	}
	var followed []string
	for _, g := range rec.WorkflowFollowed {
		if g.Revision != rec.Revision || g.Policy != rec.Policy {
			t.Fatalf("a followed gate is not of the approved revision and policy: %+v", g)
		}
		followed = append(followed, g.Station+"/"+g.Gate+"="+g.Result)
	}
	if strings.Join(followed, " ") != "code/scope=pass unit/unit=pass approval/review=pass approval/approve=pass" {
		t.Fatalf("workflow_followed: %v", followed)
	}
	for _, other := range s.Items {
		if other.Kind == factory.RequestKind {
			t.Fatalf("a person was asked: %+v", other.Andon)
		}
	}
	calls, err := os.ReadFile(filepath.Join(x.agentDir, "pr-calls"))
	if err != nil {
		t.Fatalf("the pr command did not run: %v\n%s", err, log)
	}
	want := fmt.Sprintf("action=open item=%s sha=%s branch=%s main=main\nstatus=satelle/approval state=success", id, rec.Revision, s.Items[id].Git.Branch)
	if !strings.HasPrefix(string(calls), want) {
		t.Fatalf("pr command environment:\n%s\nwant prefix:\n%s", calls, want)
	}
	body, _ := os.ReadFile(filepath.Join(x.agentDir, "pr-body-open-"+id))
	for _, part := range []string{"This pull request is a record", "No forge review is requested or read", "Level: normal",
		"AC1: Given a leased story", "Evidence: " + rec.Criteria[0].Evidence, "unit/unit pass on " + rec.Revision, "approved by grok (family xai)"} {
		if !strings.Contains(string(body), part) {
			t.Fatalf("pull request body lacks %q:\n%s", part, body)
		}
	}
	prs := s.PullRequests(id)
	if len(prs) != 1 || prs[0].Action != "open" || prs[0].Exit != 0 || prs[0].Revision != rec.Revision || prs[0].Approval != rec.Sequence {
		t.Fatalf("pr record: %+v", prs)
	}
	show := x.c.expect(0, x.repo, "show", id)
	for _, part := range []string{"approval approve at approval", "level normal, action proceed, approver grok (family xai)",
		"  AC1 " + rec.Criteria[0].Evidence, "  AC2 " + rec.Criteria[1].Evidence, "followed unit/unit pass", "followed approval/approve pass"} {
		if !strings.Contains(show, part) {
			t.Fatalf("satelle show lacks %q:\n%s", part, show)
		}
	}
}

func TestApprovalAC1AnApprovalMissingACriterionIsAskedAgain(t *testing.T) {
	t.Parallel()
	x := riskRepo(t)
	writeFile(t, filepath.Join(x.agentDir, "risk-reviewer.sh"), withApproved(`#!/bin/sh
p="$1"
f=$(printf '%s\n' "$1" | sed -n 's/^Prompt file: //p')
if [ -n "$f" ]; then p=$(cat "$f"); fi
case "$p" in
*"You are the approver"*) printf '%s\n' "RISK normal ok" APPROVED "AC1 gate:approve only the first" "AC2 no-such-file.go:3 missing" ;;
*) approved "$1" ;;
esac
`))
	id := assessedStory(t, x, "hub status shows the holder")
	s, log := x.until(t, 12, func(s *factory.State) bool {
		for _, e := range s.Events {
			if e.Subject == id && e.Operation == factory.OpGateResult && strings.Contains(e.Evidence, `"gate":"approve"`) {
				return true
			}
		}
		return false
	})
	if _, ok := s.LastApproval(id); ok || s.Items[id].Done {
		t.Fatalf("an approval citing evidence that does not exist was recorded\n%s", log)
	}
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == factory.OpGateResult && strings.Contains(e.Evidence, `"gate":"approve"`) &&
			(!strings.Contains(e.Evidence, `"result":"wait"`) || !strings.Contains(e.Evidence, `"cause":"verdict"`)) {
			t.Fatalf("the invalid approval is not a verdict wait: %s", e.Evidence)
		}
	}
}

func assessedStory(t *testing.T, x *driverFixture, title string) string {
	t.Helper()
	file := writeTemp(t, fmt.Sprintf(`+++
title = %q
+++
## Description
As an operator, I want %s, so that I can see it.

## Acceptance criteria
1. Given a leased story, when I run status, then the holder is shown.
2. Given a free story, when I run status, then no holder is shown.
`, title, title))
	out := x.c.expect(0, x.repo, "-actor", "claude", "story", "new", file)
	id, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(id)
}

func TestApprovalAC8AC9AnAndonAnsweredApprovedOpensThePullRequest(t *testing.T) {
	t.Parallel()
	x := riskRepo(t)
	pr := filepath.Join(x.agentDir, "pr.sh")
	writeFile(t, pr, fmt.Sprintf(fakePR, x.agentDir))
	if err := os.Chmod(pr, 0o755); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(x.project, "satelle.toml")
	b, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, conf, strings.Replace(string(b), "[members.self.commands]\n", fmt.Sprintf("[members.self.commands]\npr = %q\n", "sh "+pr), 1))
	x.reapply(t, func(flow string) string { return flow })
	id := assessedStory(t, x, "hub status shows the holder")
	s, log := x.until(t, 12, func(s *factory.State) bool {
		w := s.Items[id].CheckWait
		return w != nil && w.Gate == "andon"
	})
	rec, ok := s.LastApproval(id)
	if !ok || rec.Action != factory.ActionAndon || len(s.PullRequests(id)) != 0 {
		t.Fatalf("the approval did not wait on a person: %+v %+v\n%s", rec, s.PullRequests(id), log)
	}
	if _, err := os.Stat(filepath.Join(x.agentDir, "pr-calls")); err == nil {
		t.Fatal("a pull request was opened before the person answered")
	}
	x.c.expectTTY(0, x.repo, "answer", s.Items[id].CheckWait.Cause, "approved")
	s, log = x.until(t, 4, func(s *factory.State) bool { return len(s.PullRequests(id)) > 0 })
	prs := s.PullRequests(id)
	if len(prs) != 1 || prs[0].Action != "open" || prs[0].Exit != 0 || prs[0].Revision != rec.Revision || prs[0].Approval != rec.Sequence {
		t.Fatalf("pr record after the answer: %+v\n%s", prs, log)
	}
	calls, err := os.ReadFile(filepath.Join(x.agentDir, "pr-calls"))
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("action=open item=%s sha=%s branch=%s main=main\nstatus=satelle/approval state=success", id, rec.Revision, s.Items[id].Git.Branch)
	if string(calls) != want+" candidate= landed=\ntitle="+id+": hub status shows the holder\n" {
		t.Fatalf("pr command calls:\n%s", calls)
	}
	x.serve(t)
	if again := snapshotOf(t, x.project).PullRequests(id); len(again) != 1 {
		t.Fatalf("the pull request was opened again: %+v", again)
	}
}
