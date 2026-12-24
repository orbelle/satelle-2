package engine

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const (
	aCommit   = "1111111111111111111111111111111111111111"
	newCommit = "2222222222222222222222222222222222222222"
	aFork     = "https://forge.example/ann/child.git"
	branches  = "[requests]\nworkflow = \"request\"\n\n[requests.branches]\nchild = [\"https://forge.example/*/child.git\"]\nsite = []\n\n[depends]"
)

func handedCode() Code {
	return Code{Repository: "child", Branch: "lamp", Commit: aCommit, Fork: aFork}
}

func takesCode(t *testing.T, changes ...string) *Set {
	t.Helper()
	return requests(t, append([]string{"factory.toml", "[depends]", branches, "request.toml", `workflows = ["chore"]`, `workflows = ["chore", "delivery"]`}, changes...)...)
}

func aStory(id, repository string) NewStory {
	return NewStory{ID: id, Created: Created{Title: "story " + id, Repository: repository}}
}

func (w *world) handsIn(id string, c Code) {
	w.t.Helper()
	w.write(id, "story.txt", "a wish\n")
	_, _, err := w.book.Request(id, Created{Title: id, Code: &c}, owner)
	w.must(err)
}

func (w *world) reads(id string, r Reading) {
	w.t.Helper()
	w.must(w.book.Received(id, w.item(id).Code.Seq, r, satelle))
}

func TestCodeIsTakenOnlyFromWhereTheSubstrateSays(t *testing.T) {
	t.Parallel()
	w := newWorld(t, takesCode(t))
	w.sorts(func(string) *Given { return w.gives(aChore("sto_1", "site")) })
	for want, change := range map[string]func(*Code){
		`for repository "moon"`:         func(c *Code) { c.Repository = "moon" },
		"is no name of a branch":        func(c *Code) { c.Branch = "--upload-pack=x" },
		"is not the whole ID":           func(c *Code) { c.Commit = aCommit[:12] },
		"does not name its address":     func(c *Code) { c.Fork = "https://forge.example/ann/more/child.git" },
		"does not name its address for": func(c *Code) { c.Repository, c.Fork = "site", "https://forge.example/ann/site.git" },
		"it holds a sign-in":            func(c *Code) { c.Fork = "https://ann:word@forge.example/ann/child.git" },
		"leads elsewhere":               func(c *Code) { c.Fork = "https://forge.example/../child.git" },
		"without white space":           func(c *Code) { c.Fork = "--upload-pack=x" },
	} {
		c := handedCode()
		change(&c)
		_, _, err := w.book.Request("req_no", Created{Title: "no", Code: &c}, owner)
		w.refused(err, want)
	}

	w.handsIn("req_1", handedCode())
	w.handsIn("req_2", Code{Repository: "site", Branch: "lamp", Commit: aCommit})
	w.settle()
	if it := w.item("req_1"); it.Step != "sort" || len(it.Open) != 0 || it.Code.Code != handedCode() || it.Code.By != owner.Name || it.Code.Read {
		t.Fatalf("before its commit is read it is at %s with %+v", it.Step, it.Code)
	}
	w.reads("req_1", Reading{Author: "Ann", Files: []string{"lamp.go", ".satelle/x"}, Substrate: []string{".satelle/x"}})
	w.settle()
	if it := w.item("req_1"); it.Step != "processed" || it.Code.Author != "Ann" || !slices.Equal(it.Code.Files, []string{"lamp.go", ".satelle/x"}) || !slices.Equal(it.Code.Substrate, []string{".satelle/x"}) {
		t.Errorf("after its commit is read it is at %s with %+v", it.Step, it.Code)
	}
	if it := w.item("sto_1"); it.Draft != nil {
		t.Errorf("a story in another repository holds the draft: %+v", it.Draft)
	}

	w.sorts(func(string) *Given { return w.gives(aStory("sto_2", "site")) })
	w.reads("req_2", Reading{Unread: "the commit is not on the branch"})
	w.settle()
	if it := w.item("req_2"); it.Step != "processed" || it.Code.Unread == "" || w.item("sto_2").Draft != nil {
		t.Errorf("a request whose commit cannot be read is at %s with %+v, and its story has %+v", it.Step, it.Code, w.item("sto_2").Draft)
	}
}

func TestTheFirstStoryInTheRepositoryTakesTheDraftAndNoOther(t *testing.T) {
	t.Parallel()
	w := newWorld(t, takesCode(t))
	w.sorts(func(string) *Given {
		g := w.gives(aChore("sto_0", "child"), aStory("sto_1", "child"), aStory("sto_2", "child"))
		w.write("sto_1", "story.txt", "")
		return g
	})
	w.handsIn("req_1", handedCode())
	w.reads("req_1", Reading{Author: "Ann", Files: []string{"lamp.go"}})
	w.settle()
	for id, takes := range map[string]bool{"sto_0": false, "sto_1": true, "sto_2": false} {
		if d := w.item(id).Draft; (d != nil) != takes || takes && (d.Request != "req_1" || d.Commit != aCommit || d.Author != "Ann") {
			t.Errorf("%s has %+v", id, d)
		}
	}
	w.must(w.book.Reword("sto_1", Created{Title: "for the site", Repository: "site"}, owner))
	if d := w.item("sto_1").Draft; d != nil {
		t.Errorf("a story that went to another repository keeps %+v", d)
	}
}

func TestAStoryRaisedFromATalkTakesTheDraftAndIsJudgedBeforeItIsWorkedOn(t *testing.T) {
	t.Parallel()
	talk := &Talk{Agent: "planner", Skill: "sort", Turns: 9, Talks: 9}
	set := takesCode(t, "factory.toml", "[[workflows.rule]]\ncategory = \"substrate\"\nworkflow = \"substrate\"\n", "")
	set.Requests.Talk = talk
	w := newWorld(t, set)
	w.handsIn("req_1", handedCode())
	w.reads("req_1", Reading{Author: "Ann", Files: []string{"lamp.go"}})
	w.must(w.book.Say("req_1", "draft it", owner))
	w.tells("req_1", "here", aStory("sto_1", "child"))
	w.must(w.book.RaiseDraft("req_1", "sto_1", w.item("req_1").Talk.Drafts[0].Worded, owner))
	if d := w.item("sto_1").Draft; d == nil || d.Request != "req_1" || d.Commit != aCommit || d.Author != "Ann" {
		t.Errorf("the story that was raised from the talk has %+v", d)
	}

	open := requests(t, "factory.toml", "[depends]", branches, "delivery.toml", `gates = ["story-shape"]`, `fail = "code"`)
	const unjudged = "a story of workflow delivery can reach step code, where an agent writes, before a gate or a person has judged it"
	if _, err := Check(open); err != nil && strings.Contains(err.Error(), unjudged) {
		t.Errorf("no request raises for the workflow delivery, and still: %v", err)
	}
	open.Requests.Talk = talk
	if _, err := Check(open); err == nil || !strings.Contains(err.Error(), unjudged) {
		t.Errorf("a draft of a talk can be raised to the workflow delivery, and check says %v", err)
	}
}

func TestADraftThatAGateRefusesGoesBackAsAnyWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t, takesCode(t))
	w.sorts(func(string) *Given { return w.gives(aStory("sto_1", "child")) })
	w.exits("vet", 1)
	w.reports["plan-review"] = []Report{{Verdict: Failed, Reason: "too wide"}}
	w.handsIn("req_1", handedCode())
	w.reads("req_1", Reading{Author: "Ann", Files: []string{"lamp.go", "wire.go"}})
	w.until("sto_1", "done")
	if got := w.path("sto_1"); !strings.HasPrefix(got, "backlog pass plan fail plan pass code fail code pass unit-tests pass pr ") {
		t.Errorf("the story with the draft went %s", got)
	}
	if n := w.ran("vet"); n != 2 {
		t.Errorf("the gate that refused judged %d times, want 2", n)
	}
}

func TestCodeHandedInAgainStartsTheCodeStepAnewAndIsRefusedAfterItPassed(t *testing.T) {
	t.Parallel()
	set := takesCode(t, "delivery.toml", "[steps.code]", "[steps.forge]", "delivery.toml", `pass = "code"`, `pass = "forge"`,
		"delivery.toml", `fail = "code"`, `fail = "forge"`, "delivery.toml", `fail = "code"`, `fail = "forge"`, "delivery.toml", `fail = "code"`, `fail = "forge"`,
		"delivery.toml", `fail = "code"`, `fail = "forge"`, "delivery.toml", `fail = "code"`, `fail = "forge"`,
		"factory.toml", `steps = ["code", "unit-tests"]`, `steps = ["forge", "unit-tests"]`)
	set.Roles = map[string][]string{"keeper": rights, "user": {RightAsk, RightFollow}}
	set.People = map[string][]string{"ann": {"keeper"}, "cy": {"user"}, "dee": {"user"}}
	w := newWorld(t, set)
	w.sorts(func(string) *Given { return w.gives(aStory("sto_1", "child")) })
	other := w.loop.Runners[KindAgent]
	code := handedCode()
	begun := 0
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		if a.Skill != "coder" {
			return other.Run(ctx, a)
		}
		begun++
		before := w.item("sto_1")
		if begun > 1 {
			w.reports["coder"] = []Report{{Verdict: Passed, Reason: "wire.go was too long", Draft: &Drafted{Seq: before.Draft.Seq, Commit: "made", Kept: []string{"lamp.go"}, Changed: []string{"wire.go"}}}}
			return other.Run(ctx, a)
		}
		code.Commit = newCommit
		w.refused(w.book.HandIn("req_1", handedCode(), w.person("cy")), "holds this commit already")
		if err := w.book.HandIn("req_1", code, w.person("dee")); err == nil {
			t.Error("a person who did not raise the request and may change nothing handed in a commit for it")
		}
		w.must(w.book.HandIn("req_1", code, w.person("cy")))
		if d := w.item("sto_1").Draft; d.Commit != aCommit {
			t.Errorf("the draft is %s before the new commit is read", d.Commit)
		}
		w.reads("req_1", Reading{Author: "Cy", Files: []string{"lamp.go"}})
		after := w.item("sto_1")
		if after.Step != "forge" || after.Draft.Commit != newCommit || after.Visit == before.Visit || len(after.Open) != 0 {
			t.Errorf("after the new commit it is at %s, visit %d after %d, with %+v and %v open", after.Step, after.Visit, before.Visit, after.Draft, after.Open)
		}
		return Report{Verdict: Passed, Session: "stale", Family: "first", Draft: &Drafted{Seq: before.Draft.Seq, Commit: "stale"}}
	})
	w.write("req_1", "story.txt", "a wish\n")
	_, _, err := w.book.Request("req_1", Created{Title: "a lamp", Code: &code}, w.person("cy"))
	w.must(err)
	w.reads("req_1", Reading{Author: "Cy", Files: []string{"lamp.go", "wire.go"}})
	w.until("sto_1", "done")
	if begun != 2 {
		t.Errorf("the step that writes began %d times, want 2", begun)
	}
	it := w.item("sto_1")
	take, taken := it.Draft.Taken()
	if !taken || len(it.Draft.Takes) != 1 || take.Step != "forge" || take.Reason != "wire.go was too long" || !slices.Equal(take.Kept, []string{"lamp.go"}) || !slices.Equal(take.Changed, []string{"wire.go"}) || !it.Coded {
		t.Errorf("what became of the draft is %+v", it.Draft)
	}
	if got := w.breaches("sto_1", w.store.events); len(got) != 0 {
		t.Errorf("a story whose code was handed in again did not comply: %+v", got)
	}
	code.Commit = aCommit
	w.refused(w.book.HandIn("req_1", code, w.person("ann")), "it is too late to hand in a commit for req_1: sto_1 has passed the step")
}

func TestWithoutBranchesInTheSubstrateCodeIsRefusedAndRequestsGoAsBefore(t *testing.T) {
	t.Parallel()
	set := requests(t, "factory.toml", "[depends]", "[requests]\nworkflow = \"request\"\n\n[depends]",
		"request.toml", `workflows = ["chore"]`, `workflows = ["delivery"]`)
	if text, err := json.Marshal(set.Requests); err != nil || string(text) != `{"Workflow":"request"}` {
		t.Errorf("the version is made of %s %v, and it changes with the release", text, err)
	}
	w := newWorld(t, set)
	w.sorts(func(string) *Given { return w.gives(aStory("sto_1", "child")) })
	code := handedCode()
	_, _, err := w.book.Request("req_1", Created{Title: "a lamp", Code: &code}, owner)
	w.refused(err, "takes no commit with a request")
	_, _, err = w.book.Request("req_1", Created{Title: "a lamp"}, owner)
	w.must(err)
	w.refused(w.book.HandIn("req_1", code, owner), "takes no commit with a request")
	w.write("req_1", "story.txt", "a wish\n")
	w.until("sto_1", "done")
	if it := w.item("req_1"); it.Step != "closed" || it.Code != nil || w.item("sto_1").Draft != nil {
		t.Errorf("the request is at %s with %+v", it.Step, it.Code)
	}
}
