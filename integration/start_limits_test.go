package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
)

type selectedStart struct {
	Chosen     string
	Candidates []struct {
		Agent, Dropped string
		OverLimit      bool `json:"over_limit"`
	}
	Start *kernel.Start
}

func (x *driverFixture) bigStory(t *testing.T, title string, size int) string {
	t.Helper()
	body := strings.Repeat("a line of a very large story section\n", size/37+1) + "THE-LAST-STORY-LINE"
	file := writeTemp(t, fmt.Sprintf(`+++
title = %q
+++
## Description
As an operator, I want %s.
%s

## Acceptance criteria
1. Given a leased story, when I run status, then the holder is shown.
`, title, title, body))
	return x.c.confirm(x.repo, x.c.expect(0, x.repo, "-actor", "claude", "story", "new", file))
}

func (x *driverFixture) editAgents(t *testing.T, msg string, edits ...string) {
	t.Helper()
	path := filepath.Join(x.project, "agents.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for i := 0; i < len(edits); i += 2 {
		next := strings.Replace(text, edits[i], edits[i+1], 1)
		if next == text {
			t.Fatalf("%q not in agents.toml", edits[i])
		}
		text = next
	}
	writeFile(t, path, text)
	commit(t, x.repo, msg)
	x.c.expect(0, x.repo, "policy", "apply", "main")
}

func TestAC3AC4AC6APerformerStartOver96KiBReachesTheAgentWholeThroughTheFile(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.bigStory(t, "a very large story", 200<<10)
	argv := filepath.Join(x.agentDir, "prompt-"+id+"-1.txt")
	s, _ := x.until(t, 6, func(*factory.State) bool { _, err := os.Stat(argv); return err == nil })
	contextFile := filepath.Join(x.project, "runtime", "context", id+"-1.md")
	whole, err := os.ReadFile(contextFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(whole) < 200<<10 || !strings.Contains(string(whole), "THE-LAST-STORY-LINE") || !strings.Contains(string(whole), "## How to finish") ||
		strings.Contains(string(whole), "context cut") {
		t.Fatalf("the context file is not the whole prompt: %d bytes", len(whole))
	}
	pointer := x.prompt(t, id, 1)
	if len(pointer) > 4096 || !strings.Contains(pointer, kernel.PromptFileLabel+contextFile+"\n") || !strings.Contains(pointer, "satelle done") {
		t.Fatalf("the launch argv does not carry the pointer (%d bytes): %.400s", len(pointer), pointer)
	}
	sel := evidenceOf[selectedStart](t, s, factory.OpSelected, id)
	if len(sel) == 0 || sel[0].Start == nil {
		t.Fatalf("agent.selected records no start: %+v", sel)
	}
	start := *sel[0].Start
	parts := map[string]int{}
	for _, p := range start.Parts {
		parts[p.Name] = p.Bytes
	}
	if start.Total != len(whole) || parts[kernel.PartStory] < 200<<10 || parts[kernel.PartConstitution] <= 0 || parts[kernel.PartPrinciples] <= 0 ||
		parts[kernel.PartSkill] <= 0 || parts[kernel.PartRest] <= 0 || start.Exec <= 0 || start.Exec > 64<<10 {
		t.Fatalf("agent.selected start %+v for a %d-byte context", start, len(whole))
	}
	want := fmt.Sprintf("prompt by file: %d bytes over max_arg_bytes 98304", len(whole))
	if start.Delivery != want {
		t.Fatalf("delivery %q, want %q", start.Delivery, want)
	}
	launches := evidenceOf[struct{ Start *kernel.Start }](t, s, factory.OpLaunch, id)
	if len(launches) == 0 || launches[0].Start == nil || launches[0].Start.Delivery != want || launches[0].Start.Total != len(whole) {
		t.Fatalf("session.launch start: %+v", launches)
	}
}

func TestAC5APerformerStartOverEveryAgentsMaxPromptBytesHoldsUntilThePolicyChanges(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.editAgents(t, "small starts",
		"[agents.claude]\n", "[agents.claude]\nmax_prompt_bytes = 1000\n",
		"[agents.pricey]\n", "[agents.pricey]\nmax_prompt_bytes = 1200\n")
	id := x.story(t, "the lease holder", "")
	held := func(s *factory.State) bool {
		h := s.Items[id].Hold
		return h != nil && h.Obligation == factory.LaunchFailed
	}
	s, log := x.until(t, 6, held)
	it := s.Items[id]
	reason := frame.HoldReason(it.Hold)
	for _, want := range []string{"claude: start ", "over max_prompt_bytes 1000", "pricey: start ", "over max_prompt_bytes 1200", "largest parts: ", "never cut"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("the hold does not say %q: %s\n%s", want, reason, log)
		}
	}
	if it.Station != "code" || len(evidenceOf[selectedStart](t, s, factory.OpSelected, id)) != 0 || it.Lease != nil {
		t.Fatalf("an agent was launched: %+v", it)
	}
	if _, err := os.Stat(filepath.Join(x.agentDir, "prompt-"+id+"-1.txt")); !os.IsNotExist(err) {
		t.Fatal("the agent ran")
	}
	x.serve(t)
	if s := snapshotOf(t, x.project); countOps(s, id, "code", factory.OpHold) != 1 {
		t.Fatal("held more than once")
	}

	x.editAgents(t, "a roomy claude", "[agents.claude]\nmax_prompt_bytes = 1000\n", "[agents.claude]\n")
	s, log = x.until(t, 6, func(s *factory.State) bool { return len(evidenceOf[selectedStart](t, s, factory.OpSelected, id)) > 0 })
	if countOps(s, id, "code", factory.OpHoldReleased) != 1 {
		t.Fatalf("the policy change did not release the hold:\n%s", log)
	}
	sel := evidenceOf[selectedStart](t, s, factory.OpSelected, id)[0]
	if sel.Chosen != "claude" {
		t.Fatalf("chose %q", sel.Chosen)
	}
	for _, c := range sel.Candidates {
		if c.Agent == "pricey" && (!c.OverLimit || !strings.HasPrefix(c.Dropped, "start ") || !strings.HasSuffix(c.Dropped, " bytes over max_prompt_bytes 1200")) {
			t.Fatalf("pricey: %+v", c)
		}
	}
}

func TestAC5AReviewerRosterWithNoAgentThatFitsHoldsWithoutCooling(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.editAgents(t, "a small reviewer", "[agents.grok]\n", "[agents.grok]\nmax_prompt_bytes = 300\n")
	id := x.story(t, "small reviewer", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
	s, log := x.until(t, 8, func(s *factory.State) bool {
		h := s.Items[id].Hold
		return h != nil && h.Obligation == factory.LaunchFailed
	})
	it := s.Items[id]
	reason := frame.HoldReason(it.Hold)
	if it.Station != "approval" || !strings.Contains(reason, "cannot be launched") || !strings.Contains(reason, "grok: start ") ||
		!strings.Contains(reason, "over max_prompt_bytes 300") || !strings.Contains(reason, "largest parts: ") {
		t.Fatalf("hold %s\n%s", reason, log)
	}
	if n := len(reviewCalls(x, id)); n != 0 {
		t.Fatalf("the reviewer ran %d times", n)
	}
	if n := countOps(s, id, "", factory.OpUnavailable); n != 0 {
		t.Fatalf("a refused start cooled the reviewer (%d)", n)
	}
}

func TestAC3AC5AReviewerOverMaxPromptBytesIsPassedOverForTheNextEntry(t *testing.T) {
	x := reviewRepoProject(t, false, func(agents string) string {
		return strings.Replace(agents, `busy={harness="test",family="B",`, `busy={harness="test",family="B",max_prompt_bytes=100,`, 1)
	}, patientJudge(t))
	x.present(t, "small", false)
	out := x.run(t, "APPROVED", "pass")
	r := out.Gates[0]
	if len(r.Reviews) != 2 || r.Reviews[0].Agent != "busy" || r.Reviews[0].Cause != factory.CauseSize || r.Reviews[1].Agent != "independent" || r.Reviews[1].Result != "pass" {
		t.Fatalf("reviews: %+v", r.Reviews)
	}
	over := r.Reviews[0]
	text, err := x.f.Blob(over.Output)
	if err != nil || over.Start == nil || over.Start.Total <= 100 ||
		!strings.Contains(string(text), fmt.Sprintf("start %d bytes over max_prompt_bytes 100 (largest parts: ", over.Start.Total)) {
		t.Fatalf("the passed-over reviewer's evidence: %+v %q %v", over, text, err)
	}
	calls, _ := os.ReadFile(filepath.Join(x.capture, "calls"))
	if strings.Contains(string(calls), "busy") {
		t.Fatalf("busy was launched: %s", calls)
	}
	voted := r.Reviews[1].Start
	if voted == nil || voted.Exec <= 0 || voted.Delivery != "" {
		t.Fatalf("the reviewer's start: %+v", voted)
	}
	parts := map[string]int{}
	for _, p := range voted.Parts {
		parts[p.Name] = p.Bytes
	}
	prompt, _ := x.f.Blob(r.Reviews[1].Prompt)
	if voted.Total != len(prompt) || parts[kernel.PartSkill] <= 0 || parts[kernel.PartStory] <= 0 || parts[kernel.PartDiff] <= 0 || parts[kernel.PartRest] <= 0 {
		t.Fatalf("parts %+v for a %d-byte prompt", voted, len(prompt))
	}
	s := snapshotOf(t, x.project)
	if countOps(s, x.id, "", factory.OpUnavailable) != 0 {
		t.Fatal("a refused start cooled the reviewer")
	}
}

func TestAC3AC4AReviewerOverItsMaxArgBytesReceivesThePromptByFile(t *testing.T) {
	x := reviewRepoProject(t, false, func(agents string) string {
		return strings.Replace(agents, `independent={harness="claude",family="C",`, `independent={harness="claude",family="C",max_arg_bytes=1000,`, 1)
	}, patientJudge(t))
	x.present(t, "small", false)
	out := x.run(t, "APPROVED", "pass")
	var voted *factory.ReviewAttempt
	for i, a := range out.Gates[0].Reviews {
		if a.Agent == "independent" {
			voted = &out.Gates[0].Reviews[i]
		}
	}
	if voted == nil || voted.Result != "pass" || voted.Start == nil {
		t.Fatalf("reviews: %+v", out.Gates[0].Reviews)
	}
	if !strings.HasPrefix(voted.Start.Delivery, "prompt by file: ") || !strings.HasSuffix(voted.Start.Delivery, " bytes over max_arg_bytes 1000") {
		t.Fatalf("delivery %q", voted.Start.Delivery)
	}
	if _, err := os.Stat(filepath.Join(x.capture, "file-"+voted.Session)); err != nil {
		t.Fatalf("independent was not given the prompt file: %v", err)
	}
	pointer, _ := os.ReadFile(filepath.Join(x.capture, voted.Session))
	if len(pointer) > 1000 || !strings.Contains(string(pointer), kernel.PromptFileLabel) {
		t.Fatalf("the argument is not the pointer (%d bytes): %.300s", len(pointer), pointer)
	}
}

func padLaunch(t *testing.T, agents string, names ...string) string {
	t.Helper()
	argMax, known := kernel.HostArgMax()
	if !known {
		t.Fatal("no ARG_MAX on this host")
	}
	chunk := fmt.Sprintf("%q", strings.Repeat("x", 120000))
	padded := `"{prompt}",` + strings.TrimSuffix(strings.Repeat(chunk+",", argMax.Bytes/120000+2), ",")
	lines := strings.Split(agents, "\n")
	for i, line := range lines {
		for _, name := range names {
			if strings.HasPrefix(line, name+"=") {
				lines[i] = strings.Replace(line, `"{prompt}"`, padded, 1)
			}
		}
	}
	return strings.Join(lines, "\n")
}

func TestAC4AC5AReviewerWhosePointerLaunchExceedsArgMaxIsPassedOverWithoutCooling(t *testing.T) {
	x := reviewRepoProject(t, false, func(agents string) string { return padLaunch(t, agents, "busy") }, patientJudge(t))
	x.present(t, "small", false)
	out := x.run(t, "APPROVED", "pass")
	r := out.Gates[0]
	if len(r.Reviews) != 2 || r.Reviews[0].Agent != "busy" || r.Reviews[0].Cause != factory.CauseSize || r.Reviews[1].Agent != "independent" || r.Reviews[1].Result != "pass" {
		t.Fatalf("reviews: %+v", r.Reviews)
	}
	over := r.Reviews[0]
	text, err := x.f.Blob(over.Output)
	want := fmt.Sprintf("start %d bytes: argv and environment ", over.Start.Total)
	if err != nil || over.Start == nil || !strings.HasPrefix(string(text), want) || !strings.Contains(string(text), " over ARG_MAX ") ||
		!strings.Contains(string(text), "with the prompt by file (largest parts: ") || !strings.Contains(string(text), "never cut") {
		t.Fatalf("the passed-over reviewer's evidence: %+v %q %v", over, text, err)
	}
	if calls, _ := os.ReadFile(filepath.Join(x.capture, "calls")); strings.Contains(string(calls), "busy") {
		t.Fatalf("busy was launched: %s", calls)
	}
	if countOps(snapshotOf(t, x.project), x.id, "", factory.OpUnavailable) != 0 {
		t.Fatal("a refused start cooled the reviewer")
	}
}

func TestAC4AC5AJudgeWhoseEveryReviewerExceedsArgMaxWaitsOnAnExecCause(t *testing.T) {
	x := reviewRepoProject(t, false, func(agents string) string { return padLaunch(t, agents, "busy", "independent", "approver") }, patientJudge(t))
	x.present(t, "small", false)
	out := x.run(t, "APPROVED", "wait")
	var cold factory.CheckResult
	for _, g := range out.Gates {
		if g.Gate == "cold" {
			cold = g
		}
	}
	if cold.Cause != judge.CauseExec || len(cold.Reviews) != 3 {
		t.Fatalf("cold: %+v", cold)
	}
	for _, a := range cold.Reviews {
		text, _ := x.f.Blob(a.Output)
		if a.Cause != factory.CauseSize || !strings.Contains(string(text), fmt.Sprintf("start %d bytes: ", a.Start.Total)) || !strings.Contains(string(text), "(largest parts: ") {
			t.Fatalf("%s: %+v %q", a.Agent, a, text)
		}
	}
	if calls, _ := os.ReadFile(filepath.Join(x.capture, "calls")); len(calls) != 0 {
		t.Fatalf("a reviewer was launched: %s", calls)
	}
	if countOps(snapshotOf(t, x.project), x.id, "", factory.OpUnavailable) != 0 {
		t.Fatal("a refused start cooled a reviewer")
	}
}

func TestAC8DoctorMeasuresAReviewersStartAtAReviewStation(t *testing.T) {
	x := reviewRepoProject(t, false, func(agents string) string {
		return strings.Replace(agents, `busy={harness="test",family="B",`, `busy={harness="test",family="B",max_prompt_bytes=100,`, 1)
	}, patientJudge(t))
	x.present(t, "small", false)
	_, out, _ := x.c.exec(x.repo, "", nil, "doctor", "--agents")
	_, busy, found := strings.Cut(out, "\nagent busy ")
	if !found {
		t.Fatalf("no busy block:\n%s", out)
	}
	if end := strings.Index(busy, "\nagent "); end > 0 {
		busy = busy[:end]
	}
	for _, want := range []string{"largest start: " + x.id + " at review gate cold, ", "headroom ", "to max_prompt_bytes 100",
		"fail: the start of " + x.id + " at review gate cold would be refused: start ", "over max_prompt_bytes 100 (largest parts: "} {
		if !strings.Contains(busy, want) {
			t.Fatalf("busy does not say %q:\n%s", want, out)
		}
	}
}
