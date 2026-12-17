package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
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
	return strings.TrimSpace(x.c.expect(0, x.repo, "-actor", "claude", "story", "new", file))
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
