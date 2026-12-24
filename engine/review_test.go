package engine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func judging(set *Set, refusals int) *Set {
	set.Actions = &Actions{Do: &ActionReview{Agent: "checker", Skill: "judge-do", Refusals: refusals}, Decide: &ActionReview{Agent: "checker", Skill: "judge-decide", Refusals: refusals}}
	return manned(set)
}

func (w *world) judges(skill string, verdicts ...Verdict) {
	for _, v := range verdicts {
		w.reports[skill] = append(w.reports[skill], Report{Verdict: v, Reason: "it is " + string(v)})
	}
}

func (w *world) times(skill string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, a := range w.seen {
		if a.Skill == skill {
			n++
		}
	}
	return n
}

func (w *world) isFor(id, who string) {
	w.t.Helper()
	open := w.called(id)
	got, aside := w.aside(id)
	if open.For != who || aside != (who != ForReview) || aside && got.For != who {
		w.t.Fatalf("the action is for %s, set aside is %+v %v, and want %s\n%s", open.For, got, aside, who, w.history(id))
	}
	w.waits(id, open.awaits())
}

func TestAnActionIsWithTheOperatorOnlyAfterItsReviewPassed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, judging(startingAt(t, "code"), 2))
	w.create("sto_1", Created{})
	w.reports["coder"] = []Report{{Call: toDo(), Reason: "I need a person"}}
	hold := make(chan struct{})
	w.hold["judge-do sto_1"] = hold
	over := make(chan struct{})
	go func() {
		defer close(over)
		w.settle()
	}()
	for w.times("judge-do") == 0 {
		select {
		case <-over:
			t.Fatalf("nobody reviews it\n%s", w.history("sto_1"))
		case <-time.After(time.Millisecond):
		}
	}
	it := w.item("sto_1")
	if _, aside := w.aside("sto_1"); aside || it.Call == nil || it.Call.For != ForReview || it.Call.Said != "I need a person" || it.Place != "" {
		t.Errorf("while the reviewer reads, it is aside %v, with %+v at %q", aside, it.Call, it.Place)
	}
	w.refused(w.book.Reply(it.Call.ID, "done", "", owner), "is reviewed")
	close(hold)
	<-over
	w.isFor("sto_1", ForPerson)
	w.replies("sto_1", "done", "")
	w.until("sto_1", "done")

	set := judging(startingAt(t, "code"), 2)
	set.Actions.Do = nil
	w = newWorld(t, set)
	w.create("sto_1", Created{})
	w.asks("sto_1", toDo())
	w.isFor("sto_1", ForPerson)

	w = newWorld(t, judging(startingAt(t, "code"), 2))
	w.create("sto_1", Created{})
	was := w.item("sto_1").Version
	newer := judging(startingAt(t, "code"), 5)
	_, err := w.book.Apply(newer, owner)
	w.must(err)
	w.asks("sto_1", toDecide())
	w.settle()
	w.isFor("sto_1", ForPerson)
	if got := w.item("sto_1").Version; got != was || w.times("judge-decide") != 1 {
		t.Errorf("the review moved the item from %s to %s", was, got)
	}
}

func TestARefusedActionSendsItsStepBackUntilTheNumberIsReached(t *testing.T) {
	t.Parallel()
	asks := func(n int) (all []Report) {
		for range n {
			all = append(all, Report{Call: toDo()})
		}
		return all
	}
	for name, c := range map[string]struct {
		refusals int
		verdicts []Verdict
		ran      int
		who      string
	}{
		"the first of one":           {1, []Verdict{Failed}, 1, ForOrchestrator},
		"the first of two, and then": {2, []Verdict{Failed, Passed}, 2, ForPerson},
		"the second of two":          {2, []Verdict{Failed, Failed}, 2, ForOrchestrator},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, judging(startingAt(t, "code"), c.refusals))
			w.create("sto_1", Created{})
			w.reports["coder"] = asks(4)
			w.judges("judge-do", c.verdicts...)
			w.settle()
			w.isFor("sto_1", c.who)
			if n := w.times("coder"); n != c.ran {
				t.Errorf("the step ran %d times and not %d", n, c.ran)
			}
			refused := w.item("sto_1").Refused
			if (refused != nil) != (c.ran > 1) || refused != nil && (refused.Note != "it is failed" || refused.Call.Title != "Approve it" || refused.Step != "code") {
				t.Errorf("the step was told %+v", refused)
			}
		})
	}

	w := newWorld(t, judging(startingAt(t, "code"), 2))
	w.create("sto_1", Created{})
	w.reports["coder"] = asks(3)
	w.judges("judge-do", Passed, Failed, Failed)
	w.settle()
	w.replies("sto_1", "back", "what for?")
	w.settle()
	w.isFor("sto_1", ForOrchestrator)
	if it := w.item("sto_1"); it.Replied == nil || it.Replied.Note != "what for?" || it.Refused == nil {
		t.Errorf("the answer that was given before is %+v, and what was refused %+v", it.Replied, it.Refused)
	}
	w.must(w.book.Move("sto_1", "blocked", "", "wait", owner))
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	w.reports["coder"] = asks(2)
	w.judges("judge-do", Failed, Passed)
	w.settle()
	w.isFor("sto_1", ForPerson)
	w.replies("sto_1", "done", "")
	if it := w.item("sto_1"); it.Refused != nil {
		t.Errorf("after an answer the step is still told of %+v", it.Refused)
	}

	w = newWorld(t, judging(startingAt(t, "code"), 9))
	w.create("sto_1", Created{})
	w.asks("sto_1", toDo())
	w.judges("judge-do", Failed)
	w.settle()
	w.isFor("sto_1", ForOrchestrator)
	if n := w.times("coder"); n != 0 {
		t.Errorf("the step ran %d times for an action that it did not ask for", n)
	}

	set := firstly(judging(startingAt(t, "code"), 9))
	set.Actions.Allow = &ActionReview{Agent: "checker", Skill: "judge-allow", Refusals: 2}
	w = newWorld(t, set)
	w.create("sto_1", Created{})
	w.reports["coder"] = []Report{{Call: toAllow()}, {Call: toAllow()}}
	w.judges("judge-allow", Failed, Failed)
	w.settle()
	w.isFor("sto_1", ForOrchestrator)
	if ran, read := w.times("coder"), w.times("judge-allow"); ran != 2 || read != 2 {
		t.Errorf("the step asked %d times for a permission, and it was reviewed %d times", ran, read)
	}
}

func TestAReviewThatCannotBeDoneNowWaitsOrGoesToTheOrchestrator(t *testing.T) {
	t.Parallel()
	limited := func(t *testing.T, spare string) *world {
		w := newWorld(t, judging(startingAt(t, "code", "delivery.toml", "writes = [\"**\"]", "writes = [\"**\"]\nagent_wait = \"30m\""), 2))
		w.create("sto_1", Created{})
		w.loop.Author = limits(w, spare)
		w.loop.Runners[KindAgent] = byActor(w)
		w.reports["coder"] = []Report{{Call: toDo()}}
		w.reports["judge-do"] = []Report{atLimit(w, 1000*time.Hour)}
		w.settle()
		return w
	}
	w := limited(t, "spare")
	w.isFor("sto_1", ForPerson)
	if last := w.seen[len(w.seen)-1]; last.Skill != "judge-do" || last.Agent != "spare" {
		t.Errorf("it was reviewed by %+v", last)
	}

	w = limited(t, "")
	w.pass(20 * time.Minute)
	w.settle()
	if it := w.item("sto_1"); it.Call == nil || it.Call.For != ForReview || len(it.Waiting) != 1 {
		t.Fatalf("while its agent is at the limit it has %+v\n%s", it.Call, w.history("sto_1"))
	}
	w.pass(11 * time.Minute)
	w.settle()
	w.isFor("sto_1", ForOrchestrator)
	if r := w.called("sto_1").Review; r.Verdict != Cannot || !strings.Contains(r.Reason, "agent checker was at its limit for longer than the 30m0s") {
		t.Errorf("the review says %+v", r)
	}

	w = newWorld(t, judging(startingAt(t, "code"), 2))
	w.create("sto_1", Created{})
	w.reports["coder"] = []Report{{Call: toDo()}}
	w.judges("judge-do", Cannot)
	w.settle()
	w.isFor("sto_1", ForOrchestrator)
	if n := w.times("coder"); n != 1 {
		t.Errorf("the step ran %d times", n)
	}
}

func TestWhoMayPassOrWithdrawAnActionAndWhatIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, judging(startingAt(t, "code"), 1))
	w.create("sto_1", Created{})
	w.asks("sto_1", toDo())
	id := w.called("sto_1").ID
	rules := []func(uint64, string, Actor) error{w.book.Release, w.book.Withdraw}
	refused := func(want string, action uint64, reason string, by Actor) {
		t.Helper()
		for _, rule := range rules {
			w.refused(rule(action, reason, by), want)
		}
	}
	refused("is reviewed", id, "it is right", orchestrator)
	w.judges("judge-do", Failed)
	w.settle()
	w.isFor("sto_1", ForOrchestrator)
	refused("an agent is neither", id, "it is right", Actor{Name: "an agent", Kind: ledger.KindAgent})
	refused("with a reason", id, " ", orchestrator)
	refused("there is no open action", id+1, "it is right", orchestrator)
	w.refused(w.book.Reply(id, "done", "", owner), "waits for the orchestrator")
	w.must(w.book.Release(id, "it is right", orchestrator))
	w.isFor("sto_1", ForPerson)
	if n := w.times("judge-do"); n != 1 {
		t.Errorf("it was reviewed %d times", n)
	}
	refused("waits for the operator", id, "it is right", orchestrator)
	w.replies("sto_1", "done", "")

	w.asks("sto_1", toDecide())
	w.judges("judge-decide", Failed)
	w.settle()
	w.reports["coder"] = []Report{{Verdict: Cannot, Reason: "enough"}}
	w.must(w.book.Withdraw(w.called("sto_1").ID, "take the blue one", orchestrator))
	if r := w.item("sto_1").Refused; r == nil || r.Note != "take the blue one" || r.Call.Title != "Which one" {
		t.Errorf("the step is told %+v", r)
	}
	w.until("sto_1", "blocked")
	if n := w.times("coder"); n != 1 {
		t.Errorf("the step ran %d times after it was withdrawn", n)
	}
}

func TestTheAgentThatReviewsActionsIsNeededWhileAStepCanAsk(t *testing.T) {
	t.Parallel()
	set := judging(loaded(t, factoryDir), 1)
	for step, want := range map[string]bool{"code": true, "pr": true, "approved": true} {
		if got := slices.Contains(strings.Fields(needed(set, Item{Workflow: "delivery", Step: step}, false, "release")), "checker"); got != want {
			t.Errorf("at %s the agent is needed: %v", step, got)
		}
	}
	set.Actions = &Actions{Allow: &ActionReview{Agent: "warden", Skill: "judge-allow", Refusals: 1}}
	if got := strings.Fields(needed(set, Item{Workflow: "delivery", Step: "code"}, false, "release")); !slices.Contains(got, "warden") {
		t.Errorf("the agent that reviews an allow is not among %q", got)
	}
	set = judging(set, 1)
	open := Item{Workflow: "delivery", Step: "blocked", Call: &OpenCall{For: ForReview}}
	if got := needed(set, open, false); got != "checker" {
		t.Errorf("a parked item whose action is reviewed needs %q", got)
	}
	open.Call = nil
	if got := needed(set, open, false); got != "" {
		t.Errorf("a parked item needs %q", got)
	}
	set.Workflows["one"] = Workflow{Start: "apply", Steps: map[string]Step{"apply": {Command: "apply", Pass: "end"}, "end": {End: true}}}
	if got := needed(set, Item{Workflow: "one", Step: "apply"}, true); got != "" {
		t.Errorf("the step that applies the change needs %q", got)
	}
}

func TestAReviewComesBeforeTheOrchestratorAndOnlyMarkedActionsTakeRoom(t *testing.T) {
	t.Parallel()
	for name, verdict := range map[string]Verdict{"passed": Passed, "failed": Failed, "cannot": Cannot} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, firstly(judging(startingAt(t, "code"), 1)))
			w.create("sto_1", Created{})
			w.asks("sto_1", toDo())
			w.isFor("sto_1", ForReview)
			w.refused(w.book.Reply(w.called("sto_1").ID, "done", "I know", orchestrator), "is reviewed")
			w.refused(w.book.Release(w.called("sto_1").ID, "the account", orchestrator), "is reviewed")
			w.judges("judge-do", verdict)
			w.settle()
			id := w.unmarked("sto_1")
			if r := w.called("sto_1").Review; verdict != Passed && (r.Verdict != verdict || r.Reason != "it is "+name) || verdict == Passed && r.Verdict != "" {
				t.Errorf("the review is kept as %+v", r)
			}
			w.must(w.book.Release(id, "the account", orchestrator))
			w.isFor("sto_1", ForPerson)
			w.replies("sto_1", "done", "")
		})
	}

	w := newWorld(t, allowing(firstly(startingAt(t, "code")), 1))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
		w.asks(id, toDo())
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.unmarked(id)
	}
	w.must(w.book.Release(w.called("sto_2").ID, "the account", orchestrator))
	w.must(w.book.Release(w.called("sto_3").ID, "the key", orchestrator))
	w.unmarked("sto_1")
	w.opened("sto_1", "sto_2")
	_, err := w.book.Apply(allowing(startingAt(t, "code"), 1), owner)
	w.must(err)
	w.create("sto_4", Created{})
	w.asks("sto_4", toDo())
	w.unmarked("sto_1")
	w.opened("sto_1", "sto_2")
	w.replies("sto_2", "done", "")
	w.opened("sto_1", "sto_3")
	w.replies("sto_3", "done", "")
	w.opened("sto_1", "sto_4")
}
