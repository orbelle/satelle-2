package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/pelletier/go-toml/v2"
)

const packAssessor = `#!/bin/sh
p="$1"
f=$(printf '%%s\n' "$1" | sed -n 's/^Prompt file: //p')
if [ -n "$f" ]; then p=$(cat "$f"); fi
printf '%%s' "$p" > %[1]s/assess-prompt-$SATELLE_SESSION
case "$p" in
*HIGH-RISK*) printf '%%s\n' "RISK high the story rewrites every factory's ledger chain" \
	"consequence high a rewritten ledger chain is not put right by a revert" \
	"breadth high the reader and the migration are two behaviours" \
	"FINDING high: rewriting the ledger chain is a consequence a revert does not put right" \
	"FINDING split: one story for the reader change, one for the chain migration behind its own test and a reversible rollout" ;;
*) printf '%%s\n' "RISK normal one behaviour a revert puts right" "consequence normal a revert puts it right" "breadth normal one behaviour" ;;
esac
`

const packReviewer = `#!/bin/sh
dir=%s
p="$1"
f=$(printf '%%s\n' "$1" | sed -n 's/^Prompt file: //p')
if [ -n "$f" ]; then p=$(cat "$f"); fi
case "$p" in
*"An approval is APPROVED"*) printf '%%s' "$p" > "$dir/approver-prompt"; echo "RISK normal secret_added: test:TestNoSecret proves no secret is written"; approved "$1" ;;
*) printf '%%s' "$p" > "$dir/review-prompt"; approved "$1" ;;
esac
`

const fakeRiskelleReport = `#!/bin/sh
echo "RISKELLE-WHOLE-START base $SATELLE_BASE"
echo "## riskelle score: 80 / 100, High"
echo "### Triggers"
echo "- secret_added: config/keys.go"
i=0
while [ $i -lt 300 ]; do echo "breakdown size lines $i from the fake riskelle report"; i=$((i+1)); done
echo "RISKELLE-WHOLE-END"
`

func riskellePackRepo(t *testing.T, riskelle bool) *driverFixture {
	t.Helper()
	x := driverRepo(t, false)
	settingsPath, agentsPath := filepath.Join(x.project, "satelle.toml"), filepath.Join(x.project, "agents.toml")
	settings, agents := read(t, settingsPath), read(t, agentsPath)
	copyPolicy(t, "delivery", x.project)
	copyPolicy(t, "process", x.project)
	writeFile(t, settingsPath, settings)
	writeFile(t, agentsPath, agents)
	if err := os.Remove(filepath.Join(x.project, "constitution.md")); err != nil {
		t.Fatal(err)
	}
	assessor := filepath.Join(x.agentDir, "pack-assessor.sh")
	writeFile(t, assessor, fmt.Sprintf(packAssessor, x.agentDir))
	reviewer := filepath.Join(x.agentDir, "reviewer.sh")
	writeFile(t, reviewer, withApproved(fmt.Sprintf(packReviewer, x.agentDir)))
	report := filepath.Join(x.agentDir, "riskelle.sh")
	writeFile(t, report, fakeRiskelleReport)
	for _, p := range []string{assessor, reviewer, report} {
		if err := os.Chmod(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	agents = strings.Replace(agents, "[rosters]\n", fmt.Sprintf(`[agents.gem]
harness = "fake"
family = "google"
read_only = true
launch = [%q, "{prompt}"]

[rosters]
risk = ["gem"]
constitution = ["grok"]
screener = ["grok"]
kaizen = ["grok"]
`, assessor), 1)
	writeFile(t, agentsPath, agents)
	commands := fmt.Sprintf("[members.self.commands]\ntest = %q\nvet = \"true\"\nvalidate = \"satelle validate --rev HEAD\"\nland = \"true\"\n", filepath.Join(x.agentDir, "unit.sh"))
	if riskelle {
		commands += fmt.Sprintf("riskelle = %q\n", "sh "+report)
	} else {
		var gates map[string]map[string]any
		if err := toml.Unmarshal([]byte(read(t, filepath.Join(x.project, "gates.toml"))), &gates); err != nil {
			t.Fatal(err)
		}
		delete(gates["gates"], "riskelle")
		data, err := toml.Marshal(gates)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(x.project, "gates.toml"), string(data))
		flow := filepath.Join(x.project, "workflows", "delivery.toml")
		text := strings.Replace(read(t, flow), `pr = { gates = ["riskelle"], return = "code", rounds = 2, next = "approval", category = "test" }`+"\n", "", 1)
		writeFile(t, flow, strings.Replace(text, `next = "pr", category = "test" }`, `next = "approval", category = "test" }`, 1))
		substrate := filepath.Join(x.project, "workflows", "substrate.toml")
		writeFile(t, substrate, strings.Replace(read(t, substrate), `"weakening", "riskelle"]`, `"weakening"]`, 1))
	}
	settings = strings.Replace(settings, "[members.self.commands]\n", commands, 1)
	writeFile(t, settingsPath, strings.Replace(settings, "[members.self]\n", "[members.self]\ndefault_workflow = \"delivery\"\n", 1))
	if out := x.c.expect(0, x.repo, "validate"); strings.Contains(out, "error:") {
		t.Fatalf("the pack as added does not validate:\n%s", out)
	}
	commit(t, x.repo, "pack add jidoka-delivery")
	x.c.expect(0, x.repo, "policy", "apply", "main")
	git(t, x.repo, "push", "-q", "origin", "main")
	return x
}

func TestRiskellePackAC5AHighStoryReturnsToBeSplitAndANormalOneIsPlaced(t *testing.T) {
	t.Parallel()
	x := riskellePackRepo(t, true)
	high := packStory(t, x, "HIGH-RISK ledger chain rewrite")
	normal := packStory(t, x, "status shows the holder")
	s, log := x.until(t, 6, func(s *factory.State) bool {
		return s.Items[high].Returned != nil && s.Items[normal].Station == "code"
	})
	it := s.Items[high]
	if it.Station != "" || it.InboxState() != factory.InboxReturned || it.Assessed == nil || it.Assessed.Level != "high" {
		t.Fatalf("the high story was not returned to the inbox: %+v %+v %s\n%s", it.Hold, it.Returned, it.InboxState(), log)
	}
	findings := strings.Join(factory.InboxFindingLines(it.Returned), "\n")
	if !strings.Contains(findings, "a revert does not put right") || !strings.Contains(findings, "split: one story for the reader change") {
		t.Fatalf("the returned story lacks the split findings: %s", findings)
	}
	as := s.Assessments(high)
	if len(as) != 1 || as[0].Judge != "gem" || as[0].Action != factory.ActionReturn || len(as[0].Factors) != 2 {
		t.Fatalf("risk.assessed: %+v", as)
	}
	prompts, _ := filepath.Glob(filepath.Join(x.agentDir, "assess-prompt-*"))
	if len(prompts) == 0 || !strings.Contains(read(t, prompts[0]), "# Assess a raised story") {
		t.Fatalf("the assessment prompt does not hold the pack's riskelle skill: %v", prompts)
	}
	for _, other := range s.Items {
		if other.Kind == factory.RequestKind {
			t.Fatalf("a high story at raise opened an Andon request: %+v", other.Andon)
		}
	}
	if placed := s.Items[normal]; placed.Station != "code" || placed.Assessed == nil || placed.Assessed.Level != "normal" {
		t.Fatalf("the normal story was not placed: %+v", placed)
	}
}

func TestRiskellePackAC7TheWholeReportReachesTheReviewAndApprovalPromptsAndSetsNoLevel(t *testing.T) {
	t.Parallel()
	x := riskellePackRepo(t, true)
	id := packStory(t, x, "status shows the holder")
	s, log := x.until(t, 16, func(s *factory.State) bool { return s.Items[id].Station == "approved" })
	for _, name := range []string{"review-prompt", "approver-prompt"} {
		prompt := read(t, filepath.Join(x.agentDir, name))
		if !strings.Contains(prompt, "Whole report of riskelle:\nRISKELLE-WHOLE-START") || !strings.Contains(prompt, "breakdown size lines 0 from") ||
			!strings.Contains(prompt, "RISKELLE-WHOLE-END") {
			t.Fatalf("%s does not hold the whole riskelle report:\n%s\n%s", name, prompt, log)
		}
	}
	rec, ok := s.LastApproval(id)
	if !ok || rec.Level != "normal" || rec.Action != factory.ActionProceed || len(rec.ProcessFailures) != 0 {
		t.Fatalf("approval record: %+v", rec)
	}
	followed := false
	for _, g := range rec.WorkflowFollowed {
		followed = followed || g.Station == "pr" && g.Gate == "riskelle" && g.Result == "pass" && g.Revision == rec.Revision
	}
	if !followed {
		t.Fatalf("workflow_followed lacks pr/riskelle: %+v", rec.WorkflowFollowed)
	}
	if it := s.Items[id]; it.Assessed == nil || it.Assessed.Level != "normal" {
		t.Fatalf("riskelle's High set the item's level: %+v", it.Assessed)
	}
	for _, other := range s.Items {
		if other.Kind == factory.RequestKind {
			t.Fatalf("riskelle's High opened a request: %+v", other.Andon)
		}
	}
}

func TestRiskellePackAC12WithTheRiskelleCheckRemovedAndNoCommandAStoryIsDriven(t *testing.T) {
	t.Parallel()
	x := riskellePackRepo(t, false)
	if strings.Contains(read(t, filepath.Join(x.project, "satelle.toml")), "riskelle") {
		t.Fatal("the fixture still declares a riskelle command")
	}
	id := packStory(t, x, "status shows the holder")
	s, log := x.until(t, 16, func(s *factory.State) bool { return s.Items[id].Station == "approved" })
	rec, ok := s.LastApproval(id)
	if !ok || rec.Level != "normal" || rec.Action != factory.ActionProceed || len(rec.ProcessFailures) != 0 {
		t.Fatalf("approval record: %+v\n%s", rec, log)
	}
	if strings.Contains(read(t, filepath.Join(x.agentDir, "approver-prompt")), "Whole report of riskelle") {
		t.Fatal("a removed riskelle check still reached the approver")
	}
}

func packStory(t *testing.T, x *driverFixture, title string) string {
	t.Helper()
	file := writeTemp(t, fmt.Sprintf(`+++
title = %q
category = "feature"
+++
## Description
As an operator, I want %s, so that I can see it.

## Acceptance criteria
1. Given a leased story, when I run status, then the holder is shown.
`, title, title))
	id := firstLine(x.c.expect(0, x.repo, "-actor", "claude", "story", "new", file))
	out := x.c.expect(0, x.repo, "story", "confirm", id)
	if !strings.Contains(out, id+" waits in the inbox for its risk assessment (gate risk of delivery)") {
		t.Fatalf("story confirm did not say the story waits for its assessment:\n%s", out)
	}
	return id
}

func riskellePrProcess(t *testing.T, version int, prReturn string, prGates []string) kernel.Process {
	t.Helper()
	dir := testutil.TempDir(t)
	copyPolicy(t, "delivery", dir)
	copyPolicy(t, "process", dir)
	pack, err := policy.LoadFS(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	p := approvalProcessAt(true, version, "pr", prReturn, prGates, nil)
	flow := p.Workflows["delivery"]
	flow.Risk = pack.Workflows["delivery"].Risk
	p.Workflows["delivery"] = flow
	p.Gates["riskelle"] = pack.Gates["riskelle"]
	p.Members["self"].Commands["riskelle"] = "true"
	p.Policies = pack.Policies
	return p
}

func TestRiskellePackAC9AMissingRiskelleReportIsAProcessFailure(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, riskellePrProcess(t, 1, "code", []string{"unit"}))
	id := x.story("no riskelle report for the presented revision")
	x.unit(id, "pass", "unit")
	v2 := riskellePrProcess(t, 2, "code", []string{"unit", "riskelle"})
	riskelle := v2.Gates["riskelle"]
	riskelle.Mode = kernel.Observe
	v2.Gates["riskelle"] = riskelle
	x.apply(v2, apRevB)
	x.reconcile(id)
	if it := x.snap().Items[id]; it.Station != "pr" {
		t.Fatalf("the hub did not route the item back to pr, whose gates the policy changed: %+v", it)
	}
	riskelleNeverReports := func() {
		s := x.snap()
		var results []factory.CheckResult
		for _, g := range []string{"unit", "riskelle"} {
			r := factory.CheckResult{Gate: g, Kind: "check", Mode: v2.Gates[g].Mode, Result: "pass", Revision: apWork, Base: apBase,
				Policy: s.Policy.Revision, GateDigest: apDigest, Command: "true", Output: apDigest}
			if g == "riskelle" {
				r.Result, r.Cause = "wait", "riskelle is unavailable"
			}
			results = append(results, r)
		}
		x.must(x.f.RecordChecks(s, id, results))
	}
	riskelleNeverReports()
	if it := x.snap().Items[id]; it.Station != "pr" || it.CheckWait == nil || it.CheckWait.Gate != "riskelle" {
		t.Fatalf("the item did not wait on riskelle's report at pr: %+v", it)
	}
	x.f.Clock = func() time.Time { return time.Now().Add(factory.WaitBound + time.Hour) }
	riskelleNeverReports()
	if it := x.snap().Items[id]; it.Station != "approval" {
		t.Fatalf("an observed riskelle wait past its bound did not let the item reach approval: %+v", it)
	}
	x.approve(id, normalRisk(), nil)
	s, _ := x.failedAndAsked(id, factory.FailureMissing, "pr", "riskelle")
	if req := s.Items[s.Items[id].CheckWait.Cause]; req.Andon.Policy != "risk-approval" {
		t.Fatalf("the Andon request is not under risk-approval: %+v", req.Andon)
	}
}

func TestRiskellePackAC9AFailedRiskelleReportIsAProcessFailure(t *testing.T) {
	t.Parallel()
	x := newApprovalLedger(t, riskellePrProcess(t, 1, "approval", []string{"riskelle"}))
	id := x.story("riskelle failed on the presented revision")
	x.unit(id, "reject", "riskelle")
	if it := x.snap().Items[id]; it.Station != "approval" {
		t.Fatalf("the return route did not take the item to approval: %+v", it)
	}
	x.approve(id, normalRisk(), nil)
	s, _ := x.failedAndAsked(id, factory.FailureFailed, "pr", "riskelle")
	if req := s.Items[s.Items[id].CheckWait.Cause]; req.Andon.Policy != "risk-approval" {
		t.Fatalf("the Andon request is not under risk-approval: %+v", req.Andon)
	}
}
