package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func allows(set *Set, source string, ends ...string) *Set {
	set.Source, set.Commit = source, Commit{Title: "the title of " + source, Date: time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)}
	set.Trial = &Trials{Ends: ends, Secrets: []string{"GIVEN"}}
	return set
}

func onTrial(t *testing.T, source string, changes ...string) *Set {
	t.Helper()
	set := loaded(t, edited(t, changes...))
	set.Source = source
	return set
}

func (w *world) try(id string, set *Set, c Created) {
	w.t.Helper()
	w.write(id, "story.txt", "as an operator, I want "+id+"\n")
	w.must(w.book.Try(id, c, set, orchestrator))
}

func (w *world) last(id, op string) (by string, a Action) {
	w.t.Helper()
	events, _ := w.store.Read(0)
	for _, e := range slices.Backward(events) {
		if e.Subject == id && e.Operation == op {
			w.must(json.Unmarshal([]byte(e.Evidence), &a))
			return e.Actor, a
		}
	}
	w.t.Fatalf("%s has no %s\n%s", id, op, w.history(id))
	return "", a
}

func TestAC4ATrialKeepsItsCommitWhenParkedResumedAndAnotherIsApplied(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(loaded(t, factoryDir), "aaa", "approval"))
	tried := onTrial(t, "bbb")
	w.try("sto_1", tried, Created{Tags: []string{"risk:high"}})
	w.settle()
	if got := w.item("sto_1"); got.Step != "approval" || got.Ended {
		t.Fatal(w.history("sto_1"))
	}
	w.create("sto_2", Created{})
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	w.must(w.book.Move("sto_2", "blocked", "", "stop", owner))
	_, err := w.book.Apply(allows(loaded(t, edited(t, "delivery.toml", "steps.approval]", "steps.okay]", "delivery.toml", `pass = "approval"`, `pass = "okay"`)),
		"ccc", "code"), owner)
	w.must(err)
	applied, state := w.fold()
	it := w.item("sto_1")
	if ways := Routes(applied, state, "sto_1", owner); it.Prior == "" || !slices.ContainsFunc(ways, func(o Way) bool { return o.To == it.Prior && len(o.At) == 0 }) {
		t.Errorf("the ways on from %s are %+v", it.Prior, ways)
	}
	w.must(w.book.Move("sto_1", it.Prior, "", "go on", owner))
	w.must(w.book.Move("sto_2", Prior, "", "go on", owner))
	if _, a := w.last("sto_1", OpMoved); w.item("sto_1").Version != tried.Version() || a.Commit != "" || a.Onto != tried.Version() {
		t.Errorf("the trial went to another version: %+v", a)
	}
	if w.item("sto_2").Version != applied.Current {
		t.Error("an ordinary story did not take the applied version")
	}
}

func TestAC4ATrialIsNotAdoptedAndKeepsItsCommitInAnotherRepository(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(loaded(t, factoryDir), "aaa", "approval", "propose"))
	tried := onTrial(t, "bbb", "factory.toml", "[[workflows.rule]]", "[[workflows.rule]]\nrepository = \"site\"\nworkflow = \"substrate\"\n\n"+
		"[[workflows.rule]]\nrepository = \"moon\"\nworkflow = \"article\"\n\n[[workflows.rule]]")
	w.try("sto_1", tried, Created{Repository: "child"})
	w.refused(w.book.Adopt("sto_1", "code", "", owner), "stays on commit bbb until it ends")
	w.refused(w.book.Reword("sto_1", Created{Repository: "moon"}, owner), "workflow article")
	w.must(w.book.Reword("sto_1", Created{Repository: "site"}, owner))
	if it := w.item("sto_1"); it.Version != tried.Version() || it.Workflow != "substrate" || it.Trial == nil {
		t.Errorf("%+v", it)
	}
}

func TestAC5AResumeAndAnAdoptNameWhoAndBothCommits(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(loaded(t, factoryDir), "aaa", "approval"))
	w.create("sto_1", Created{})
	w.create("art_1", Created{Workflow: "article"})
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	if _, a := w.last("sto_1", OpMoved); a.Commit != "" {
		t.Errorf("a stop names another commit: %+v", a)
	}
	_, err := w.book.Apply(allows(loaded(t, factoryDir), "ccc", "approval"), owner)
	w.must(err)
	if it := w.item("sto_1"); it.Version == w.book.f.applied.Current {
		t.Fatal("the apply moved a story")
	}
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	w.must(w.book.Adopt("art_1", "draft", "", orchestrator))
	for id, want := range map[string]struct{ op, by string }{"sto_1": {OpMoved, owner.Name}, "art_1": {OpAdopted, orchestrator.Name}} {
		if by, a := w.last(id, want.op); by != want.by || a.By != want.by || a.Source != "aaa" || a.Commit != "ccc" {
			t.Errorf("%s by %s: %+v", id, by, a)
		}
	}
}

func TestAC5AStoryGivenAnotherRepositoryKeepsItsVersion(t *testing.T) {
	t.Parallel()
	first := loaded(t, edited(t, "factory.toml", "[[workflows.rule]]", byRepository))
	w := newWorld(t, first)
	w.create("sto_1", Created{Repository: "child"})
	_, err := w.book.Apply(loaded(t, factoryDir), owner)
	w.must(err)
	w.must(w.book.Reword("sto_1", Created{Repository: "site"}, owner))
	if it := w.item("sto_1"); it.Version != first.Version() || it.Workflow != "substrate" {
		t.Errorf("%+v", it)
	}
}

func TestAC6WithoutTheSettingATrialIsRefused(t *testing.T) {
	w := newWorld(t, loaded(t, factoryDir))
	w.refused(w.book.Try("sto_1", Created{}, allows(loaded(t, factoryDir), "bbb", "approval"), owner), "a trial is refused")
	for _, ends := range [][]string{nil, {"nowhere"}, {"done"}, {"blocked"}} {
		if _, err := Check(allows(loaded(t, factoryDir), "aaa", ends...)); err == nil || !strings.HasPrefix(err.Error(), "trial: ") {
			t.Errorf("%v: %v", ends, err)
		}
	}
}

func TestAC6ATrialEndsAtTheAppliedStepAndEntersNoQueue(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ changes []string }{
		"a step with a queue":    {nil},
		"a step that is skipped": {[]string{"delivery.toml", `needs = ["unit", "review"]`, "needs = [\"unit\", \"review\"]\nwhen = { tag = \"none\" }"}},
	} {
		w := newWorld(t, allows(loaded(t, factoryDir), "aaa", "approved"))
		w.try("sto_1", onTrial(t, "bbb", c.changes...), Created{})
		for range 4 {
			w.settle()
			w.pass(time.Hour)
		}
		it := w.item("sto_1")
		if it.Step != "approved" || !it.Ended || it.Trial.Result != Passed || w.count != 0 || w.ran("merge-candidate") != 0 {
			t.Errorf("%s: at %s, %+v, %d tasks\n%s", name, it.Step, it.Trial, w.count, w.history("sto_1"))
		}
		if due, err := w.book.Due(); err != nil || len(due) != 0 {
			t.Errorf("%s: after the end this is due: %+v %v", name, due, err)
		}
		w.refused(w.book.Move("sto_1", "blocked", "", "", owner), "ended at approved")
	}
}

func TestAC6ACommitThatPassesTheEndOrUsesAnotherSecretIsRefused(t *testing.T) {
	t.Parallel()
	secret := "secrets = [\"OTHER\"]"
	for want, c := range map[string]struct {
		end     string
		changes []string
	}{
		"step approval: it passes to done before a step":            {"approved", []string{"delivery.toml", `pass = "approved"`, `pass = "done"`}},
		"step approved: a trial ends at approval":                   {"approval", []string{"delivery.toml", "from = [\"blocked\"]\nto = \"@prior\"", "from = [\"blocked\"]\nto = \"approved\""}},
		"step pr: it enters queue release":                          {"approval", []string{"delivery.toml", `command = "pr"`, "command = \"pr\"\nqueue = \"release\""}},
		"step pr: it uses secret OTHER, which a trial may not":      {"approval", []string{"delivery.toml", `command = "pr"`, "command = \"pr\"\n" + secret}},
		"step approved: it uses secret OTHER":                       {"approved", []string{"delivery.toml", `needs = ["unit", "review"]`, `needs = ["unit", "story-shape"]`, "factory.toml", `command = "story-shape"`, "command = \"story-shape\"\n" + secret, "delivery.toml", `gates = ["story-shape"]`, ""}},
		"step unit-tests: it uses secret OTHER":                     {"approval", []string{"factory.toml", `command = "test"`, "command = \"test\"\n" + secret}},
		"step backlog: it uses secret OTHER, which a trial may not": {"approval", []string{"factory.toml", "[gates.scope]", "[gates.way]\ncommand = \"vet\"\n" + secret + "\n[gates.scope]", "delivery.toml", "from = [\"*\"]\nto = \"blocked\"", "from = [\"*\"]\nto = \"blocked\"\ngates = [\"way\"]"}},
	} {
		w := newWorld(t, allows(loaded(t, factoryDir), "aaa", c.end))
		w.refused(w.book.Try("sto_1", Created{}, onTrial(t, "bbb", c.changes...), owner), want)
	}
	w := newWorld(t, allows(loaded(t, factoryDir), "aaa", "approval"))
	w.refused(w.book.Try("sto_1", Created{Workflow: "article"}, onTrial(t, "bbb", "article.toml", `pass = "done"`, ""), owner), "workflow article reaches no step where a trial ends")
	w.must(w.book.Try("sto_1", Created{}, onTrial(t, "bbb", "delivery.toml", `command = "pr"`, "command = \"pr\"\nsecrets = [\"GIVEN\"]"), owner))
}

func TestAC7TheLedgerHoldsCommitWhoAndResult(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(loaded(t, factoryDir), "aaa", "pr"))
	tried := onTrial(t, "bbb", "delivery.toml", `command = "pr"`+"\npass = \"approval\"\nfail = \"code\"", `command = "pr"`+"\npass = \"approval\"\nfail = \"cancelled\"")
	tried.Commit.Title = "Try it"
	w.try("sto_1", tried, Created{})
	w.until("sto_1", "pr")
	w.exits("pr", 1)
	w.try("sto_2", tried, Created{})
	w.until("sto_2", "cancelled")
	w.try("sto_3", tried, Created{})
	w.must(w.book.Move("sto_3", "blocked", "", "stop", owner))
	w.must(w.book.Move("sto_3", "cancelled", "", "not wanted", owner))
	w.until("sto_3", "cancelled")
	for id, want := range map[string]Verdict{"sto_1": Passed, "sto_2": Failed, "sto_3": Cannot} {
		if it := w.item(id); it.Trial.Commit != "bbb" || it.Trial.By != orchestrator.Name || !it.Ended || it.Trial.Result != want || it.Trial.Reason == "" {
			t.Errorf("%s: %+v", id, it.Trial)
		}
	}
	if applied, _ := w.fold(); applied.Sets[tried.Version()].Commit.Title != "Try it" || applied.Sets[applied.Current].Source != "aaa" {
		t.Error("the ledger does not hold the title, or the trial changed what is applied")
	}
}

func TestAC7ATrialIsLetInWhereStoriesWaitAlsoAboveTheLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(holding(t, "factory.toml", "[depends]", tight), "aaa", "approval"))
	tried := holding(t)
	tried.Source = "bbb"
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	w.try("sto_3", tried, Created{})
	w.approve("sto_1")
	w.refused(w.book.Move("sto_2", "backlog", "", "", owner), "no place at backlog")
	if got := w.held("sto_3").Awaits; got != "waits for gate story-shape, then for a move to backlog by owner" {
		t.Errorf("the trial %s", got)
	}
	w.approve("sto_3")
	w.at("sto_3", "backlog")
	if i := w.intake(); i.Waiting != 1 {
		t.Errorf("%+v", i)
	}
}

func TestAC6ATrialThatEndedBeforeStoriesWaitIsNotHeld(t *testing.T) {
	t.Parallel()
	passes := func() *Set {
		return holding(t, "delivery.toml", "[steps.inbox]", "[steps.inbox]\npass = \"backlog\"",
			"delivery.toml", "[[route]]\nfrom = [\"inbox\"]\nto = \"backlog\"\nby = [\"owner\"]\n\n", "")
	}
	w := newWorld(t, allows(passes(), "aaa", "inbox"))
	tried := passes()
	tried.Source = "bbb"
	w.try("sto_1", tried, Created{})
	if got := w.held("sto_1").Awaits; got != "waits for gate story-shape, then for the end of its trial" {
		t.Errorf("the trial %s", got)
	}
	w.settle()
	applied, state := w.fold()
	if it := w.item("sto_1"); !it.Ended || it.Step != "inbox" || it.Trial.Result != Passed {
		t.Fatalf("%+v", it)
	}
	if held := Holding(applied, state, w.now()); len(held) != 0 {
		t.Errorf("%+v", held)
	}
	if got := Awaits(applied, state, w.now(), "sto_1"); got != "sto_1 is at inbox" {
		t.Error(got)
	}
}

const (
	tryOut = "start = \"door\"\nwaits = \"yard\"\n[steps.door]\n[steps.yard]\npass = \"work\"\n[steps.work]\ncommand = \"vet\"\npass = \"ends\"\n[steps.ends]\ncommand = \"vet\"\npass = \"done\"\n" +
		"[[route]]\nfrom = [\"door\"]\nto = \"yard\"\n"
	waysOut = "[steps.aside]\npark = true\n[steps.gone]\nend = true\n[steps.sold]\nend = true\n[gates.boss]\nperson = \"owner\"\nquestion = \"May {item} go?\"\nyes = \"It goes.\"\nno = \"It stays.\"\n" +
		"[[route]]\nfrom = [\"work\"]\nto = \"aside\"\n[[route]]\nfrom = [\"*\"]\nto = \"gone\"\n[[route]]\nfrom = [\"work\"]\nto = \"sold\"\ngates = [\"boss\"]\n"
)

func tryingOut(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, allows(manned(smallFlow(t, "", tryOut+waysOut)), "aaa", "ends"))
	w.create("sto_1", Created{Title: "The change"})
	w.read("sto_1")
	return w
}

func (w *world) trialOf(id, commit, steps string) {
	w.t.Helper()
	w.try(id, manned(smallFlow(w.t, commit, steps)), Created{Title: "Trial " + id})
}

func (w *world) stays(id string) {
	w.t.Helper()
	w.must(w.book.Move(id, "yard", "", "agreed", owner))
	w.exits("vet", 1)
	w.settle()
	if w.item(id).Stay == "" {
		w.t.Fatalf("%s does not stay\n%s", id, w.history(id))
	}
}

func TestATrialEndsAsOverWhenItsCommitIsReplacedOrItsStoryEnds(t *testing.T) {
	t.Parallel()
	for rest, c := range map[string]struct {
		steps string
		then  func(*world)
	}{
		"stayed with no way out": {tryOut, func(w *world) { w.stays("try_1") }},
		"parked": {tryOut + waysOut, func(w *world) {
			w.stays("try_1")
			w.must(w.book.Move("try_1", "aside", "", "stop", owner))
		}},
		"on hold": {tryOut + waysOut, func(w *world) {
			w.stays("try_1")
			w.pause("try_1")
		}},
		"an open action": {tryOut + waysOut, func(w *world) {
			w.stays("try_1")
			w.asks("try_1", toDo())
		}},
		"a move that is judged": {tryOut + waysOut, func(w *world) {
			w.stays("try_1")
			w.must(w.book.Move("try_1", "sold", "", "enough", owner))
			w.settle()
		}},
		"before its approval": {tryOut + waysOut, func(w *world) { w.settle() }},
	} {
		for _, ended := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, story ended %t", rest, ended), func(t *testing.T) {
				t.Parallel()
				w := tryingOut(t)
				commit := w.item("sto_1").Revision.ID
				w.trialOf("try_1", commit, c.steps)
				w.trialOf("try_none", "nobody", tryOut)
				c.then(w)
				w.settle()
				if it := w.item("try_1"); it.Ended || it.Trial.Story != "sto_1" {
					t.Fatalf("while its story is at the commit it is %+v\n%s", it.Trial, w.history("try_1"))
				}
				want := "the trial is over: sto_1 ended at gone"
				if ended {
					w.must(w.book.Move("sto_1", "gone", "", "not wanted", owner))
				} else {
					w.write("sto_1", "story.txt", "another change\n")
					w.read("sto_1")
					now := w.item("sto_1").Revision.ID
					want = fmt.Sprintf("the trial is over: commit %s of sto_1 was replaced by %s", commit, now)
					w.trialOf("try_new", now, tryOut)
				}
				w.settle()
				it := w.item("try_1")
				if !it.Ended || it.Trial.Result != Cannot || it.Trial.Reason != want || it.Call != nil || it.Paused != nil || it.Request != nil || len(it.Open) != 0 {
					t.Fatalf("it is %+v, and its trial %+v\n%s", it, it.Trial, w.history("try_1"))
				}
				if by, a := w.last("try_1", OpEnded); by != satelle.Name || a.Cause != CauseOver {
					t.Errorf("%s ended it with %+v", by, a)
				}
				if kinds := w.kinds("try_1"); len(kinds) != 0 {
					t.Errorf("after the end %v is due", kinds)
				}
				if w.item("try_none").Ended || !ended && w.item("try_new").Ended {
					t.Error("a trial that is not over ended too")
				}
			})
		}
	}
}

func TestTheWorkOfATrialThatIsOverIsStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(startingAt(t, "code"), "aaa", "approval"))
	w.create("sto_1", Created{})
	w.read("sto_1")
	w.pause("sto_1")
	tried := startingAt(t, "code")
	tried.Source = w.item("sto_1").Revision.ID
	w.try("try_1", tried, Created{})
	started, stopped := make(chan struct{}, 1), make(chan struct{}, 1)
	w.loop.Runners[KindAgent] = fake(func(ctx context.Context, a Action) Report {
		started <- struct{}{}
		<-ctx.Done()
		stopped <- struct{}{}
		return Report{Verdict: Passed, Session: "late", Family: "first"}
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.loop.Run(ctx) }()
	wait := func(what string, came <-chan struct{}) {
		t.Helper()
		select {
		case <-came:
		case err := <-done:
			t.Fatalf("the loop ended before %s: %v", what, err)
		}
	}
	wait("the agent began", started)
	w.write("sto_1", "story.txt", "another change\n")
	wait("the agent was stopped", stopped)
	late := func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return slices.ContainsFunc(w.told, func(s string) bool { return strings.Contains(s, "came too late to count") })
	}
	for !late() {
		if ctx.Err() != nil {
			t.Fatal("the late result is not refused")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if it := w.item("try_1"); !it.Ended || it.Trial.Result != Cannot || it.Work != nil || strings.Contains(w.history("try_1"), OpFinished) {
		t.Errorf("the late result counts: %+v\n%s", it.Trial, w.history("try_1"))
	}
}

func TestATrialThatWasOverBeforeTheStartEndsAtTheStart(t *testing.T) {
	t.Parallel()
	w := tryingOut(t)
	w.trialOf("try_1", w.item("sto_1").Revision.ID, tryOut)
	w.pause("try_1")
	w.write("sto_1", "story.txt", "another change\n")
	w.read("sto_1")
	if strings.Contains(w.of("try_1")[0].Evidence, "sto_1") {
		t.Fatal("the ledger names the story of the trial")
	}
	if w.item("try_1").Ended {
		t.Fatal("it ended before the start")
	}
	for range 2 {
		w.open("host-1")
		w.settle()
		if n := strings.Count(w.history("try_1"), OpEnded); n != 1 || !w.item("try_1").Ended {
			t.Fatalf("it ended %d times\n%s", n, w.history("try_1"))
		}
	}
}
