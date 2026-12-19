package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const leveledDelivery = "name = \"delivery\"\nkind = \"story\"\nprefix = \"sto\"\nversion = 1\nstart = \"code\"\n[stations]\n" +
	"code = { role = \"developer\", task = \"code\", worktree = true, next = \"approved\" }\napproved = { wait = \"candidate\", next = \"done\" }\n" +
	"done = { terminal = true }\n\n[risk.levels.normal]\nat_raise = \"proceed\"\nat_approval = \"proceed\"\n\n" +
	"[risk.levels.high]\nat_raise = \"return\"\nat_approval = \"andon\"\nrequest = \"risky\"\n"

func pushOutside(t *testing.T, x *trainFixture, name string) string {
	t.Helper()
	other := filepath.Join(x.root, "outside-"+name)
	git(t, x.root, "clone", "-q", x.origin, other)
	writeFile(t, filepath.Join(other, name), "outside\n")
	git(t, other, "add", name)
	git(t, other, "commit", "-q", "-m", "a change outside any story")
	git(t, other, "push", "-q", "origin", "HEAD:refs/heads/main")
	return strings.TrimSpace(git(t, other, "rev-parse", "HEAD"))
}

func TestApprovalAC5AnUntraceableChangeOnMainAsksAPersonBeforeTheCandidateLands(t *testing.T) {
	t.Parallel()
	x := trainRepoWith(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}", "", nil, map[string]string{
		".satelle/workflows/delivery.toml": leveledDelivery,
		".satelle/requests.toml":           "[policies.risky]\nmode = \"approval\"\nrole = \"operator\"\nversion = 1\n",
	})
	if err := x.f.AddPrincipal("bob", "op", kernel.Principal{Roles: []string{"operator"}, Person: true}); err != nil {
		t.Fatal(err)
	}
	tr := x.train(x.f, "satelle", x.repo)
	first := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	landed := candidates(x.state(x.f))[0]
	x.landedOnce(x.state(x.f), landed, first)
	outside := pushOutside(t, x, "outside.txt")
	second := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	s := x.state(x.f)
	var c *factory.Item
	for _, it := range candidates(s) {
		if it.ID != landed.ID {
			c = it
		}
	}
	if c == nil || c.Train.Landed != "" || c.CheckWait == nil || c.CheckWait.Gate != "andon" {
		t.Fatalf("the candidate did not wait on a request before landing: %+v\n%s", c, x.logged())
	}
	if x.remoteMain() != outside {
		t.Fatalf("main moved past the outside change before a person answered")
	}
	var step struct {
		Step, Main     string
		Commits        []string
		Level, Action  string
		ProcessFailure factory.ProcessFailure `json:"process_failure"`
	}
	for _, e := range events(s, c.ID, factory.OpTrainStep) {
		if strings.Contains(e.Evidence, `"step":"untraceable"`) {
			if err := json.Unmarshal([]byte(e.Evidence), &step); err != nil {
				t.Fatal(err)
			}
		}
	}
	if step.Main != outside || len(step.Commits) != 1 || step.Commits[0] != outside || step.Level != "high" || step.Action != factory.ActionAndon ||
		step.ProcessFailure.Cause != factory.FailureUntraceable {
		t.Fatalf("untraceable-change process failure: %+v", step)
	}
	req := s.Items[c.CheckWait.Cause]
	if req == nil || req.Andon == nil || req.Andon.Item != c.ID || req.Andon.Revision != outside || !strings.Contains(req.Andon.Question, outside[:12]) {
		t.Fatalf("Andon request: %+v", req)
	}
	x.sweep(tr)
	if x.remoteMain() != outside {
		t.Fatal("the candidate landed while its request waits")
	}
	if err := x.f.Answer("op", req.ID, "approved", ""); err != nil {
		t.Fatal(err)
	}
	s = x.state(x.f)
	if got, want := factory.Reduce(s).TraceableMains("self"), s.TraceableMains("self"); !slices.Contains(got, outside) || !slices.Equal(got, want) {
		t.Fatalf("once a person accepted main, a reduced replica's traceable landings %v and the full ledger's %v, want %s among them", got, want, outside)
	}
	x.sweep(tr)
	s = x.state(x.f)
	if it := s.Items[second]; !it.Done {
		t.Fatalf("the story did not land once the person accepted main: %+v\n%s", it, x.logged())
	}
	if got := s.TraceableMains("self"); len(got) != 1 || got[0] == outside {
		t.Fatalf("the landing did not become the traceable main: %v", got)
	}
	if got, want := factory.Reduce(s).TraceableMains("self"), s.TraceableMains("self"); !slices.Equal(got, want) || len(got) == 0 {
		t.Fatalf("a reduced replica's traceable landings %v, the full ledger's %v", got, want)
	}
}

func TestApprovalAC10TheTrainClosesAnApprovedStorysPullRequestAsLanded(t *testing.T) {
	t.Parallel()
	capture := t.TempDir()
	pr := filepath.Join(capture, "pr.sh")
	writeFile(t, pr, fmt.Sprintf(fakePR, capture))
	if err := os.Chmod(pr, 0o755); err != nil {
		t.Fatal(err)
	}
	x := trainRepoWith(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}", fmt.Sprintf("pr = %q\n", "sh "+pr), nil, nil)
	id := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	approved := x.state(x.f).Items[id].Git.Pushed
	if err := x.f.RecordPullRequest(id, factory.PullRequest{Action: "open", Revision: approved, Branch: "story/" + id}); err != nil {
		t.Fatal(err)
	}
	x.sweep(x.train(x.f, "satelle", x.repo))
	s := x.state(x.f)
	c := candidates(s)[0]
	x.landedOnce(s, c, id)
	calls, err := os.ReadFile(filepath.Join(capture, "pr-calls"))
	if err != nil {
		t.Fatalf("no pr command ran at the landing: %v\n%s", err, x.logged())
	}
	want := fmt.Sprintf("action=close item=%s sha=%s", id, approved)
	if !strings.HasPrefix(string(calls), want) || !strings.Contains(string(calls), "candidate="+c.ID+" landed="+c.Train.Landed) {
		t.Fatalf("pr close call:\n%s\nwant %s with candidate %s", calls, want, c.ID)
	}
	body, _ := os.ReadFile(filepath.Join(capture, "pr-body-close-"+id))
	if !strings.Contains(string(body), "Landed through candidate "+c.ID) {
		t.Fatalf("close body: %s", body)
	}
	prs := s.PullRequests(id)
	if len(prs) != 2 || prs[1].Action != "close" || prs[1].Candidate != c.ID || prs[1].Landed != c.Train.Landed || prs[1].Exit != 0 {
		t.Fatalf("pr records: %+v", prs)
	}
}

func TestApprovalAC5AnUntraceableChangeWithNoLevelsHoldsTheCandidateUntilAPersonUnparksIt(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	first := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	x.landedOnce(x.state(x.f), candidates(x.state(x.f))[0], first)
	outside := pushOutside(t, x, "outside.txt")
	second := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	x.sweep(tr)
	var c *factory.Item
	for _, it := range candidates(x.state(x.f)) {
		if it.Train.Landed == "" {
			c = it
		}
	}
	if c == nil || c.Hold == nil || c.Hold.Obligation != factory.ResumeProcess || !strings.Contains(c.Hold.Evidence, outside[:12]) {
		t.Fatalf("the candidate was not held for the untraceable change: %+v\n%s", c, x.logged())
	}
	if err := x.f.Unpark("bob", c.ID, "the outside commit removed a stray binary"); err != nil {
		t.Fatal(err)
	}
	x.sweep(tr)
	if it := x.state(x.f).Items[second]; !it.Done {
		t.Fatalf("the story did not land once a person unparked the candidate: %+v\n%s", it, x.logged())
	}
}
