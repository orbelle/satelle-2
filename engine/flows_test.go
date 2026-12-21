package engine

import (
	"strings"
	"testing"
	"time"
)

const straight = "backlog pass plan pass code pass unit-tests pass pr pass approval pass approved pass done"

func TestDeliveryAndReleaseRunFromStartToEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{Category: "feature"})
	w.until("sto_1", "done")
	w.went("sto_1", straight)
	w.went("tsk_00000001", "merge pass integration-tests pass land pass publish-cli pass deploy pass done")
	if !strings.Contains(w.state("deployed"), "the change of sto_1") {
		t.Fatalf("deployed %q", w.state("deployed"))
	}
	if r := w.item("sto_1").Results["security#0"]; r.Verdict != Skipped || r.Rule != "when tag = risk:high" {
		t.Fatalf("security: %+v", r)
	}
}

func TestDeliveryAsksAPersonOnlyWhereTheTagSaysSo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{Tags: []string{"risk:high"}})
	w.until("sto_1", "approval")
	open := w.item("sto_1").Open["owner#0"]
	if open.Kind != KindPerson {
		t.Fatalf("nobody was asked: %s", w.history("sto_1"))
	}
	yes := open.Answer(Passed, "I have read it")
	w.refused(w.book.Finish(yes, bystander), "for the person owner to answer")
	w.refused(w.book.Finish(yes, Actor{Name: "owner", Kind: "agent"}), "for the person owner to answer")
	w.must(w.book.Finish(yes, owner))
	w.until("sto_1", "done")
	w.went("sto_1", straight)
}

func TestArticleRunsFromStartToEnd(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("art_1", Created{Workflow: "article"})
	w.until("art_1", "sign-off")
	open := w.item("art_1").Open["editor#0"]
	w.must(w.book.Finish(open.Answer(Passed, "it reads well"), owner))
	w.settle()
	if w.state("asked-art_1") == "" || w.item("art_1").Step != "sign-off" {
		t.Fatalf("legal was not asked and waited for: %s", w.history("art_1"))
	}
	w.answer("art_1", "yes")
	w.until("art_1", "done")
	w.went("art_1", "draft pass sign-off pass publish pass done")
	if w.ran("legal-ask") != 1 || w.state("published-art_1") == "" {
		t.Fatalf("asked %d times, published %q", w.ran("legal-ask"), w.state("published-art_1"))
	}
}

func TestSubstrateRunsFromStartToEndChosenByItsCategory(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.create("sto_1", Created{Category: "substrate"})
	w.until("sto_1", "done")
	w.went("sto_1", "propose pass apply pass done")
	if w.state("applied") == "" {
		t.Fatal("nothing was applied")
	}
}

func TestDeliveryGoesWhereEachFailRouteSays(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		set  func(*world)
		want string
	}{
		{"plan", func(w *world) { w.reports["plan-review"] = []Report{{Verdict: Failed, Reason: "too big"}} },
			strings.Replace(straight, "plan", "plan fail plan", 1)},
		{"code", func(w *world) { w.exits("vet", 1) }, strings.Replace(straight, "code", "code fail code", 1)},
		{"unit-tests", func(w *world) { w.exits("test", 1) },
			strings.Replace(straight, "unit-tests", "unit-tests fail code pass unit-tests", 1)},
		{"pr", func(w *world) { w.exits("pr", 1) }, strings.Replace(straight, "pr ", "pr fail code pass unit-tests pass pr ", 1)},
		{"approval", func(w *world) { w.reports["code-review"] = []Report{{Verdict: Failed, Reason: "unclear"}} },
			strings.Replace(straight, "approval", "approval fail code pass unit-tests pass pr pass approval", 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, loaded(t, factoryDir))
			c.set(w)
			w.create("sto_1", Created{})
			w.until("sto_1", "done")
			w.went("sto_1", c.want)
			for _, m := range w.moves("sto_1") {
				if m.Cause == "fail" && len(m.Evidence) == 0 {
					t.Fatalf("the move from %s carries no evidence", m.Step)
				}
			}
		})
	}
}

func TestTheRoundsLimitLeadsToBlockedAndTheItemResumesWhereItWas(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.exits("vet", 1, 1, 1)
	w.create("sto_1", Created{})
	w.until("sto_1", "blocked")
	w.went("sto_1", "backlog pass plan pass code fail code fail code hold blocked")
	if it := w.item("sto_1"); it.Prior != "code" || !strings.Contains(it.Last.Reason, "vet was told to exit 1") {
		t.Fatalf("blocked from %s: %s", it.Prior, it.Last.Reason)
	}
	w.must(w.book.Move("sto_1", Prior, "", "the check is mended", bystander))
	w.until("sto_1", "done")
	w.went("sto_1", "backlog pass plan pass code fail code fail code hold blocked request "+straight[strings.Index(straight, "code"):])
	var last Action
	for _, a := range w.seen {
		if a.Skill == "coder" {
			last = a
		}
	}
	if len(last.Evidence) == 0 || !strings.Contains(last.Evidence[0], "vet was told to exit 1") {
		t.Fatalf("the resumed agent is not told why it failed: %v", last.Evidence)
	}
}

func TestWhatCouldNotBeDoneIsNoRoundAndGoesToStuck(t *testing.T) {
	t.Parallel()
	w := newWorld(t, loaded(t, factoryDir))
	w.exits("vet", 1, 75, 1, 1)
	w.create("sto_1", Created{})
	w.until("sto_1", "blocked")
	w.went("sto_1", "backlog pass plan pass code fail code stuck blocked")
	if n := w.item("sto_1").Failures["code"]; n != 1 {
		t.Fatalf("%d failures counted, want 1", n)
	}
	w.reports["coder"] = []Report{{Verdict: Cannot, Reason: "no agent is available"}}
	w.must(w.book.Move("sto_1", Prior, "", "again", owner))
	w.until("sto_1", "blocked")
	if it := w.item("sto_1"); it.Failures["code"] != 0 || !strings.Contains(it.Last.Reason, "no agent is available") {
		t.Fatalf("%d failures, %s", it.Failures["code"], it.Last.Reason)
	}
}

func three(t *testing.T) *world {
	w := newWorld(t, loaded(t, factoryDir))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
	}
	return w
}

func TestReleaseSendsBackTheStoryAtFaultAndReleasesTheOthers(t *testing.T) {
	t.Parallel()
	w := three(t)
	w.write("sto_2", "change.txt", "integration-fault\n")
	w.until("sto_1", "done")
	w.went("sto_1", straight)
	w.went("sto_3", straight)
	w.went("tsk_00000001", "merge pass integration-tests fail find-cause pass merge pass integration-tests pass land pass publish-cli pass deploy pass done")
	if got := w.path("sto_2"); !strings.HasPrefix(got, "backlog pass plan pass code pass unit-tests pass pr pass approval pass approved fail code") {
		t.Fatalf("sto_2 went %s", got)
	}
	if got := w.state("deployed"); !strings.Contains(got, "sto_1") || !strings.Contains(got, "sto_3") || strings.Contains(got, "sto_2") {
		t.Fatalf("deployed %q", got)
	}
	for _, m := range w.moves("sto_2") {
		if m.Cause == "fail" && m.Evidence[0] != "its change breaks the integration tests" {
			t.Fatalf("evidence %v", m.Evidence)
		}
	}
	w.until("sto_2", "done")
}

func TestReleaseWithNothingProvedAtFaultBlamesNoStory(t *testing.T) {
	t.Parallel()
	w := three(t)
	w.exits("integration", 1)
	w.until("tsk_00000001", "blocked")
	w.went("tsk_00000001", "merge pass integration-tests fail find-cause fail blocked")
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		if it := w.item(id); it.Step != "approved" || it.Task != "tsk_00000001" || it.Failures["approved"] != 0 {
			t.Fatalf("%s: at %s, carried by %q", id, it.Step, it.Task)
		}
	}
	w.must(w.book.Move("tsk_00000001", Prior, "", "try once more", owner))
	w.settle()
	if got := w.item("tsk_00000001").Step; got != "blocked" {
		t.Fatalf("the release resumed at find-cause and is at %s", got)
	}
	w.refused(w.book.Move("tsk_00000001", "cancelled", "", "", bystander), "is for owner or orchestrator, and bo is not one")
	w.must(w.book.Move("tsk_00000001", "cancelled", "", "start afresh", orchestrator))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		it := w.item(id)
		if it.Step != "approved" || it.Task != "" || it.Queued != nil {
			t.Fatalf("%s is not back in the queue: %+v", id, it)
		}
	}
	if due := w.due(KindTask, ""); len(due) != 0 {
		t.Fatalf("a release is due before its wait is over: %+v", due)
	}
	w.pass(15 * time.Minute)
	if due := w.due(KindTask, ""); len(due) != 1 || len(due[0].Carries) != 3 {
		t.Fatalf("the queue does not offer the three again: %+v", due)
	}
	w.until("sto_3", "done")
	w.went("sto_3", straight)
}
