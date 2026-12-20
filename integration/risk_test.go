package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const fakeAssessor = `#!/bin/sh
p="$1"
f=$(printf '%%s\n' "$1" | sed -n 's/^Prompt file: //p')
if [ -n "$f" ]; then p=$(cat "$f"); fi
echo "$SATELLE_SESSION" >> %[1]s/assessments
case "$p" in
*HIGH-RISK*) printf '%%s\n' "RISK high rewrites the ledger chain" "blast high every factory's ledger" "FINDING split the chain migration from the reader change" ;;
*) printf '%%s\n' "RISK normal one command" "blast normal the status output only" ;;
esac
`

const fakeRiskReviewer = `#!/bin/sh
p="$1"
f=$(printf '%s\n' "$1" | sed -n 's/^Prompt file: //p')
if [ -n "$f" ]; then p=$(cat "$f"); fi
case "$p" in
*"An approval is APPROVED"*) echo "RISK high the change reaches the hub"; approved "$1" ;;
*) approved "$1" ;;
esac
`

func riskRepo(t *testing.T) *driverFixture {
	t.Helper()
	x := driverRepo(t, false)
	assessor := filepath.Join(x.agentDir, "assessor.sh")
	writeFile(t, assessor, fmt.Sprintf(fakeAssessor, x.agentDir))
	reviewer := filepath.Join(x.agentDir, "risk-reviewer.sh")
	writeFile(t, reviewer, withApproved(fakeRiskReviewer))
	for _, p := range []string{assessor, reviewer} {
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	agentsPath := filepath.Join(x.project, "agents.toml")
	agents, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(agents), filepath.Join(x.agentDir, "reviewer.sh"), reviewer, 1)
	text = strings.Replace(text, "[rosters]\n", fmt.Sprintf(`[agents.gem]
harness = "fake"
family = "google"
read_only = true
launch = [%q, "{prompt}"]

[rosters]
assessors = ["gem"]
`, assessor), 1)
	writeFile(t, agentsPath, text)
	gatesPath := filepath.Join(x.project, "gates.toml")
	gates, err := os.ReadFile(gatesPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, gatesPath, string(gates)+"risk = { kind = \"assess\", skill = \"riskelle\", roster = \"assessors\", mode = \"enforce\", timeout = \"30s\" }\n")
	writeFile(t, filepath.Join(x.project, "requests.toml"), "[policies.risky]\nmode = \"approval\"\nrole = \"operator\"\nversion = 1\n")
	writeFile(t, filepath.Join(x.project, "skills", "riskelle.md"), "+++\nlevels = [\"normal\", \"high\"]\nfactors = [\"blast\"]\npaths = \"Files likely touched\"\n+++\nRate the story's risk.\n")
	writeFile(t, filepath.Join(x.project, "skills", "code-review.md"), "+++\nrubric = [\"acceptance-unmet\"]\nlevels = [\"normal\", \"high\"]\n+++\nReview.\n")
	x.reapply(t, func(flow string) string {
		flow = strings.Replace(flow, `backlog = { gates = ["story-shape"], next = "code" }`,
			`backlog = { gates = ["story-shape", "risk"], return = "backlog", rounds = 2, next = "code" }`, 1)
		return flow + `
[risk.levels.normal]
at_raise = "proceed"
at_approval = "proceed"

[risk.levels.high]
at_raise = "return"
at_approval = "andon"
request = "risky"
selection = "high"
`
	})
	return x
}

func riskStory(t *testing.T, x *driverFixture, title string) string {
	t.Helper()
	file := writeTemp(t, fmt.Sprintf(`+++
title = %q
+++
## Description
As an operator, I want %s, so that I can see it.

## Acceptance criteria
1. Given a leased story, when I run status, then the holder is shown.

## Files likely touched
cmd/satelle/status.go
`, title, title))
	id := firstLine(x.c.expect(0, x.repo, "-actor", "claude", "story", "new", file))
	out := x.c.expect(0, x.repo, "story", "confirm", id)
	if !strings.Contains(out, id+" waits in the inbox for its risk assessment (gate risk of delivery)") {
		t.Fatalf("story confirm did not say the story waits for its assessment:\n%s", out)
	}
	return id
}

func TestRiskAC12AStoryRatedHighAtRaiseReturnsToTheInbox(t *testing.T) {
	t.Parallel()
	x := riskRepo(t)
	id := riskStory(t, x, "HIGH-RISK ledger chain rewrite")
	if it := snapshotOf(t, x.project).Items[id]; it.Station != "" || !it.AwaitsAssessment() {
		t.Fatalf("placed before its assessment: %+v", it)
	}
	s, log := x.until(t, 4, func(s *factory.State) bool { return s.Items[id].Returned != nil })
	it := s.Items[id]
	if it.Station != "" || it.InboxState() != factory.InboxReturned || it.Assessed == nil || it.Assessed.Level != "high" {
		t.Fatalf("not returned to the inbox: %+v\n%s", it, log)
	}
	as := s.Assessments(id)
	if len(as) != 1 || as[0].Moment != kernel.MomentRaise || as[0].Judge != "gem" || as[0].Family != "google" || as[0].Base == "" ||
		as[0].Action != factory.ActionReturn || len(as[0].Factors) != 1 || as[0].Prompt == "" || as[0].Context == "" {
		t.Fatalf("risk.assessed: %+v", as)
	}
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	prompt, err := f.Blob(as[0].Prompt)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"CONSTITUTION-TEXT", "Rate the story's risk.", "AC1: Given a leased story", "cmd/satelle/status.go", as[0].Base} {
		if !strings.Contains(string(prompt), want) {
			t.Fatalf("the assessment prompt lacks %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(strings.Join(factory.InboxFindingLines(it.Returned), "\n"), "split the chain migration") {
		t.Fatalf("findings: %v", factory.InboxFindingLines(it.Returned))
	}
	for _, other := range s.Items {
		if other.Kind == factory.RequestKind {
			t.Fatalf("a return at raise opened an Andon request: %+v", other.Andon)
		}
	}
	show := x.c.expect(0, x.repo, "show", id)
	if !strings.Contains(show, "risk at raise: high, action return") || !strings.Contains(show, "factor blast high") {
		t.Fatalf("satelle show:\n%s", show)
	}
	status := x.c.expect(0, x.repo, "status")
	if !strings.Contains(status, "risk at raise: high") {
		t.Fatalf("satelle status:\n%s", status)
	}
}

func TestRiskAC12AStoryRatedNormalIsPlacedAndAnAndonApprovalLevelOpensARequest(t *testing.T) {
	t.Parallel()
	x := riskRepo(t)
	id := riskStory(t, x, "status shows the holder")
	s, log := x.until(t, 12, func(s *factory.State) bool {
		w := s.Items[id].CheckWait
		return w != nil && w.Gate == "andon"
	})
	it := s.Items[id]
	if it.Station != "approval" || it.Done {
		t.Fatalf("an andon approval advanced: %+v\n%s", it, log)
	}
	as := s.Assessments(id)
	if len(as) != 2 || as[0].Moment != kernel.MomentRaise || as[0].Level != "normal" || as[0].Action != factory.ActionProceed ||
		as[1].Moment != kernel.MomentApproval || as[1].Level != "high" || as[1].Action != factory.ActionAndon || as[1].Revision == "" || as[1].Judge != "grok" {
		t.Fatalf("assessments: %+v", as)
	}
	req := s.Items[it.CheckWait.Cause]
	if req == nil || req.Andon == nil || req.Andon.Item != id || req.Andon.Revision != as[1].Revision || req.Andon.Mode != "approval" || req.Andon.Status != "forwarded" {
		t.Fatalf("Andon request: %+v", req)
	}
	if it.Assessed.Level != "high" {
		t.Fatalf("the approval's level does not decide: %+v", it.Assessed)
	}
	before := len(s.Events)
	x.serve(t)
	if after := snapshotOf(t, x.project); after.Items[id].Station != "approval" || len(after.Assessments(id)) != 2 || len(after.Events) < before {
		t.Fatalf("the item moved or was reviewed again while it waits on its request: %+v", after.Items[id])
	}
}
