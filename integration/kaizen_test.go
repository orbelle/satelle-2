package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func (x *driverFixture) setKaizen(t *testing.T) {
	t.Helper()
	path := filepath.Join(x.project, "satelle.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(b)+"\n[kaizen]\nskill = \"kaizen-review\"\nroster = \"kaizen\"\nrepeat = 2\nworkflow = \"delivery\"\n")
	agents := filepath.Join(x.project, "agents.toml")
	if b, err = os.ReadFile(agents); err != nil {
		t.Fatal(err)
	}
	writeFile(t, agents, strings.Replace(string(b), "code-review = [\"grok\"]\n", "code-review = [\"grok\"]\nkaizen = [\"grok\"]\n", 1))
	writeFile(t, filepath.Join(x.project, "skills", "kaizen-review.md"), "KAIZEN-SKILL: one improvement, or none.\n")
	commit(t, x.repo, "kaizen review")
	x.c.expect(0, x.repo, "policy", "apply", "main")
}

func improvementEvents(s *factory.State, id string) []string {
	var out []string
	for _, e := range s.Events {
		if e.Subject == id && strings.HasPrefix(e.Operation, "improvement.") {
			out = append(out, e.Operation)
		}
	}
	return out
}

func TestAC1AC2TheDriverReviewsEachDoneStoryColdAndNothingWaitsOnIt(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setKaizen(t)
	a := x.story(t, "reviewed once", "")
	b := x.story(t, "review held", "")
	c := x.story(t, "review fails", "")
	for _, id := range []string{a, b, c} {
		writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
	}
	writeFile(t, filepath.Join(x.agentDir, "kaizen-"+b), "hold")
	writeFile(t, filepath.Join(x.agentDir, "kaizen-"+c), "garbage")
	p := x.inProcess(t, nil)
	p.d.Judge = nil
	p.d.RetryWait = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { writeFile(t, filepath.Join(x.agentDir, "release-kaizen-"+b), ""); cancel(); p.d.Wait() }()
	held := func(s *factory.State) bool {
		return s.Items[a].Done && s.Items[b].Done && s.Items[c].Done && exists(filepath.Join(x.agentDir, "kaizen-prompt-"+b))
	}
	s := p.sweepUntil(t, ctx, "every story done and the held review running", 120*time.Second, func(s *factory.State) bool {
		return held(s) && len(improvementEvents(s, a)) >= 2 && len(improvementEvents(s, c)) >= 2
	})
	if got := improvementEvents(s, a); strings.Join(got, " ") != "improvement.due improvement.finding" {
		t.Fatalf("AC1: %s improvement events %v\n%s", a, got, p.log.String())
	}
	if got := improvementEvents(s, c); strings.Join(got, " ") != "improvement.due improvement.failed" {
		t.Fatalf("AC2: %s improvement events %v\n%s", c, got, p.log.String())
	}
	if got := improvementEvents(s, b); strings.Join(got, " ") != "improvement.due" {
		t.Fatalf("AC2: %s improvement events while running %v", b, got)
	}
	for _, id := range []string{a, b, c} {
		if it := s.Items[id]; !it.Done || it.Hold != nil || it.CheckWait != nil {
			t.Fatalf("AC2: %s waits on its review: %+v", id, it)
		}
	}
	prompt, err := os.ReadFile(filepath.Join(x.agentDir, "kaizen-prompt-"+a))
	if err != nil {
		t.Fatal(err)
	}
	if text := string(prompt); !strings.Contains(text, "KAIZEN-SKILL") || !strings.Contains(text, `"story": "`+a+`"`) ||
		strings.Contains(text, b) || strings.Contains(text, c) || strings.Contains(text, "CONSTITUTION-TEXT") {
		t.Fatalf("AC1: the cold review was given more or less than its story's record:\n%s", text)
	}
	writeFile(t, filepath.Join(x.agentDir, "release-kaizen-"+b), "")
	p.sweepUntil(t, ctx, "the held review", 60*time.Second, func(s *factory.State) bool {
		return strings.Join(improvementEvents(s, b), " ") == "improvement.due improvement.finding"
	})
}
