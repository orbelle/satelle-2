package engine

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func quillLacks(kind string, items ...string) Trouble {
	return Trouble{Key: "lacks-quill", Kind: kind, For: ForOrchestrator, Title: "quill: missing", Follows: "No machine has it", Reason: "it is not installed", Machines: []string{"nut (host 1)"}, Items: items}
}

func (w *world) finds(found ...Trouble) []Trouble {
	w.t.Helper()
	w.must(w.book.Troubled(found, func(Trouble) bool { return false }, satelle))
	_, state := w.fold()
	return state.Troubles
}

func (w *world) troubles() (said []string) {
	w.t.Helper()
	events, _ := w.store.Read(0)
	for _, e := range events {
		if strings.HasPrefix(e.Operation, "trouble.") {
			var v troubleEvent
			w.must(json.Unmarshal([]byte(e.Evidence), &v))
			said = append(said, fmt.Sprintf("%s %s %s<%s", strings.TrimPrefix(e.Operation, "trouble."), e.Subject, v.Kind, v.Was))
		}
	}
	return said
}

func TestATroubleThatGetsWorseOrBetterStaysTheSameAction(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	first := w.finds(quillLacks(KindLimit))
	began := w.now()
	if len(first) != 1 || first[0].ID != w.book.f.head.Sequence || !first[0].Since.Equal(began) || first[0].By != satelle.Name {
		t.Fatalf("it is recorded as %+v", first)
	}
	id := first[0].ID
	for _, found := range []Trouble{quillLacks(KindBlocker, "sto_1"), quillLacks(KindBlocker, "sto_1", "sto_2"), quillLacks(KindLimit)} {
		w.pass(time.Hour)
		if now := w.finds(found); len(now) != 1 || now[0].ID != id || now[0].Kind != found.Kind || !slices.Equal(now[0].Items, found.Items) || !now[0].Since.Equal(began) {
			t.Errorf("after %+v it is %+v", found, now)
		}
		again := found
		again.Follows, again.Reason, again.Until = "It is said in other words", "the load is 7.31", time.Time{}
		w.finds(again)
	}
	want := []string{"raised %d limit<", "changed %d blocker<limit", "changed %d blocker<blocker", "changed %d limit<blocker"}
	for i := range want {
		want[i] = fmt.Sprintf(want[i], id)
	}
	if got := w.troubles(); !slices.Equal(got, want) {
		t.Errorf("the ledger has %q, and not %q", got, want)
	}
}

func TestATroubleThatComesBackIsANewAction(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	other := Trouble{Key: "away-2", Kind: KindLimit, For: ForOrchestrator, Title: "nut: no answer"}
	both := w.finds(quillLacks(KindLimit), other)
	if len(both) != 2 || both[1].ID != both[0].ID+1 {
		t.Fatalf("two at once are %+v", both)
	}
	w.must(w.book.Troubled([]Trouble{other}, func(t Trouble) bool { return t.Key == "lacks-quill" }, satelle))
	if now := w.finds(quillLacks(KindLimit), other); !slices.EqualFunc(now, both, func(a, b Trouble) bool { return a.ID == b.ID }) {
		t.Errorf("one that is not known to be over ended: %+v", now)
	}
	if left := w.finds(other); len(left) != 1 || left[0].ID != both[1].ID {
		t.Errorf("once its cause is gone the open ones are %+v", left)
	}
	w.pass(time.Hour)
	if now := w.finds(quillLacks(KindLimit), other); len(now) != 2 || now[1].ID <= both[1].ID || !now[1].Since.Equal(w.now()) {
		t.Errorf("when it is there again the open ones are %+v", now)
	}
}

func TestAnAnswerToABlockerIsRefusedWithWhatEndsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "plan")))
	id := w.finds(quillLacks(KindBlocker, "sto_1"))[0].ID
	want := fmt.Sprintf("action %d is a blocker that satelle raised, and is for the orchestrator: satelle ask %d FILE puts a question about it to the operator, and satelle action resolve %d REASON says what became of it", id, id, id)
	w.refused(w.book.Reply(id, "done", "it is there", owner), want)
	w.refused(w.book.Withdraw(id, "it is there", orchestrator), want)
	w.refused(w.book.Release(id, "it is there", orchestrator), want)
	w.finds()
	w.refused(w.book.Reply(id, "done", "it is there", owner), fmt.Sprintf("there is no open action %d: its cause is gone", id))
	w.create("sto_1", Created{})
	about := w.raisesAs(orchestrator, limitOn("sto_1"), 0)
	deal := func(id uint64) string {
		return fmt.Sprintf("action %d is a limit that %s raised, and is for the orchestrator: satelle ask %d FILE puts a question about it to the operator, and satelle action resolve %d REASON says what became of it", id, orchestrator.Name, id, id)
	}
	w.refused(w.book.Reply(about, "done", "it is there", owner), deal(about)+"; it ends by itself when no story that it is about is open: sto_1")
	factory := w.raisesAs(orchestrator, limitOn(""), 0)
	if err := w.book.Reply(factory, "done", "it is there", owner); err == nil || !strings.HasSuffix(err.Error(), deal(factory)) {
		t.Errorf("an answer to one about the factory gets %v", err)
	}
}

func TestAResolvedTroubleEndsUnlessSatelleFoundIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	coder := Actor{Name: w.begun("sto_1").Agent, Kind: ledger.KindAgent}
	raised := w.raisesAs(coder, blockerOn("sto_1"), 0)
	limit, blocker := quillLacks(KindLimit), quillLacks(KindBlocker, "sto_1")
	found := w.finds(limit)
	if len(found) != 2 {
		t.Fatalf("a round of satelle leaves %+v", found)
	}
	id := found[1].ID
	w.refused(w.book.Resolve(id, " ", orchestrator), "a limit is resolved with a reason")
	w.refused(w.book.Resolve(id, "installed", coder), coder.Name+" is neither")
	w.refused(w.book.Resolve(id+1, "installed", orchestrator), "there is no open action")
	w.must(w.book.Resolve(raised, "the key is in the vault", orchestrator))
	w.refused(w.book.Resolve(raised, "again", orchestrator), "conductor resolved it: the key is in the vault")

	w.pass(time.Minute)
	w.must(w.book.Resolve(id, "installed quill on nut", orchestrator))
	at := w.now()
	w.pass(time.Minute)
	limit.Machines = []string{"nut (host 1)", "desk (host 2)"}
	left := w.finds(limit)
	if len(left) != 1 || left[0].ID != id || left[0].Whose() != ForNobody || len(left[0].Machines) != 2 {
		t.Fatalf("what stays is %+v", left)
	}
	if done := left[0].Done; done == nil || *done != (Handled{By: orchestrator.Name, At: at, Reason: "installed quill on nut"}) {
		t.Errorf("what was done is %+v", done)
	}
	if worse := w.finds(blocker)[0]; worse.ID != id || worse.Whose() != ForOrchestrator || worse.Done == nil || worse.Done.Reason != "installed quill on nut" {
		t.Errorf("once it is worse it is for %s: %+v", worse.Whose(), worse)
	}
	if over := w.finds(); len(over) != 0 {
		t.Errorf("without its cause there is still %+v", over)
	}
}

func TestAQuestionAboutATroubleNeedsTheFormOfADoOrADecide(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "plan")))
	id := w.finds(quillLacks(KindBlocker, "sto_1"))[0].ID
	with := func(c *Call, change func(*Call)) Call { change(c); return *c }
	for want, c := range map[string]Call{
		"it has no title":                   with(toDo(), func(c *Call) { c.Title = "" }),
		"it has no reason":                  with(toDo(), func(c *Call) { c.Reason = " " }),
		"a do has steps":                    with(toDo(), func(c *Call) { c.Steps = nil }),
		"and this has none":                 with(toDecide(), func(c *Call) { c.Options = nil }),
		"with one option":                   with(toDecide(), func(c *Call) { c.Options = c.Options[:1] }),
		"exactly one option":                with(toDecide(), func(c *Call) { c.Options = []Option{{Title: "a", Follows: "b"}, {Title: "c", Follows: "d"}} }),
		"is a do or a decide":               {Kind: CallAllow, Title: "t", Reason: "r", Act: "a", Target: "b", Refused: "c"},
		"no item that an answer could move": with(toDo(), func(c *Call) { c.Moves = []CallMove{{Answer: ReplyDone, To: "code"}} }),
	} {
		w.refused(w.book.AskAbout(id, c, orchestrator), want)
		if now := w.trouble(id); now.Call != nil || now.Whose() != ForOrchestrator {
			t.Errorf("after %q it is %+v", want, now)
		}
	}
	w.refused(w.book.AskAbout(id, *toDo(), Actor{Name: "coder", Kind: ledger.KindAgent}), "coder is neither")
	w.must(w.book.AskAbout(id, *toDo(), orchestrator))
	w.refused(w.book.AskAbout(id, *toDecide(), orchestrator), "has an open question already")
}

func TestATroubleGoesToTheOperatorAndComesBackWithTheAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "plan")))
	found := quillLacks(KindBlocker, "sto_1")
	id := w.finds(found)[0].ID
	w.must(w.book.AskAbout(id, *toDecide(), orchestrator))
	if all := w.finds(found); len(all) != 1 || all[0].ID != id || all[0].Whose() != ForPerson || all[0].Entry().Asks != Operator || all[0].Call.Title != toDecide().Title {
		t.Fatalf("once it is passed on there is %+v", all)
	}
	w.refused(w.book.Resolve(id, "installed", orchestrator), "while the operator is asked")
	w.refused(w.book.Reply(id, "1", "it is best", orchestrator), "is answered by the operator")
	w.refused(w.book.Reply(id, "done", "", owner), "the answers are 1, 2, none, back")
	w.refused(w.book.Reply(id, "back", "", owner), "with a note")
	w.pass(time.Minute)
	w.must(w.book.Reply(id, "2", "it is cheaper", owner))
	now := w.trouble(id)
	if a := now.Answered; now.Whose() != ForOrchestrator || now.Call != nil || a == nil || a.By != owner.Name || a.Answer != "2" || a.Note != "it is cheaper" || !a.At.Equal(w.now()) || a.Call.Title != toDecide().Title {
		t.Errorf("after the answer it is %+v", now)
	}
	w.refused(w.book.Reply(id, "1", "", owner), "since ann answered it with 2: ")
	w.must(w.book.AskAbout(id, *toDo(), orchestrator))
	if again := w.trouble(id); again.Whose() != ForPerson || again.Answered != nil {
		t.Errorf("asked again it is %+v", again)
	}
	w.must(w.book.Reply(id, "done", "", owner))
	w.must(w.book.Resolve(id, "it is ordered", orchestrator))
	if done := w.trouble(id); done.Whose() != ForNobody || done.Answered != nil {
		t.Errorf("once it is resolved it is %+v", done)
	}
}

func TestAQuestionAboutATroubleEndsWithItsCause(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "plan")))
	id := w.finds(quillLacks(KindBlocker, "sto_1"))[0].ID
	w.must(w.book.AskAbout(id, *toDo(), orchestrator))
	if left := w.finds(); len(left) != 0 {
		t.Fatalf("without its cause there is still %+v", left)
	}
	w.refused(w.book.Reply(id, "done", "", owner), fmt.Sprintf("there is no open action %d: its cause is gone", id))
}

func TestAQuestionAboutATroubleTakesARoomOfTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allowing(startingAt(t, "code"), 1))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	w.asks("sto_1", toDo())
	id := w.finds(quillLacks(KindBlocker, "sto_1"))[0].ID
	w.must(w.book.AskAbout(id, *toDo(), orchestrator))
	w.asks("sto_2", toDo())
	w.opened("sto_1")
	if t := w.trouble(id); t.Asked() || t.Whose() != ForOrchestrator {
		w.t.Fatalf("beside the question of an item it is %+v", t.Call)
	}
	w.refused(w.book.Reply(id, "done", "", owner), NoRoom)
	w.replies("sto_1", "done", "")
	w.opened()
	if t := w.trouble(id); !t.Asked() {
		w.t.Fatalf("once there is room it is %+v", t.Call)
	}
	w.must(w.book.Reply(id, "done", "", owner))
	w.opened("sto_2")
}

func TestOneWhoJoinsAResolvedTroubleBringsItBackToTheOrchestrator(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "plan")))
	w.create("sto_1", Created{})
	found := quillLacks(KindBlocker, "sto_9")
	id := w.finds(found)[0].ID
	w.must(w.book.Resolve(id, "installed quill on nut", orchestrator))
	w.raisesAs(orchestrator, limitOn("sto_1"), id)
	if now := w.finds(found); len(now) != 1 || now[0].ID != id || now[0].Whose() != ForOrchestrator || now[0].Done == nil || now[0].Done.Reason != "installed quill on nut" {
		t.Errorf("once somebody joined it is %+v", now)
	}
}

func TestAQuestionAboutARaisedTroubleOutlivesALookAndEndsWithItsStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	id := w.raisesAs(orchestrator, blockerOn("sto_1"), 0)
	w.must(w.book.AskAbout(id, *toDo(), orchestrator))
	w.raisesAs(orchestrator, limitOn("sto_2"), id)
	for _, story := range []string{"sto_1", "sto_2"} {
		if now := w.finds(); len(now) != 1 || now[0].ID != id || now[0].Whose() != ForPerson {
			t.Fatalf("while %s is open there is %+v", story, now)
		}
		w.must(w.book.Move(story, "cancelled", "", "not needed", owner))
		w.until(story, "cancelled")
	}
	if left := w.finds(); len(left) != 0 {
		t.Fatalf("without its stories there is still %+v", left)
	}
	w.refused(w.book.Reply(id, "done", "", owner), fmt.Sprintf("there is no open action %d: sto_2 ended", id))
}

func withoutWord(word string, items ...string) Trouble {
	return Trouble{Key: "lacks-the word " + word, Kind: KindBlocker, For: ForOrchestrator, Title: "the word " + word + ": missing", Reason: "no machine offers it", Items: items, Rests: true}
}

func TestNoLimitMovesAStoryWhileNoMachineOffersItsWord(t *testing.T) {
	t.Parallel()
	moves := func(w *world) bool { return len(w.due(KindMove, "sto_1"))+len(w.due(KindExpire, "sto_1")) != 0 }
	lost := func(t *testing.T) *world {
		w := timed(t)
		w.must(w.book.lose(w.begun("sto_1"), "it was stopped", satelle))
		return w
	}
	asked := func(t *testing.T) *world {
		w := timed(t)
		w.waitsForAnswer("sto_1")
		return w
	}
	step := func(begin func(*testing.T) *world, rests bool, meanwhile func(*world)) func(*testing.T) {
		return func(t *testing.T) {
			t.Parallel()
			w := begin(t)
			w.pass(10 * time.Minute)
			gone := withoutWord("kiln", "sto_1")
			gone.Rests = rests
			w.finds(gone)
			meanwhile(w)
			if moves(w) == rests {
				t.Fatalf("while no machine offers the word a limit ends it: %v\n%s", !rests, w.history("sto_1"))
			}
			if !rests {
				return
			}
			w.finds()
			w.pass(19 * time.Minute)
			if moves(w) {
				t.Errorf("the time without the word counts\n%s", w.history("sto_1"))
			}
			w.pass(2 * time.Minute)
			if !moves(w) {
				t.Errorf("the time with the word does not count\n%s", w.history("sto_1"))
			}
		}
	}
	hour := func(w *world) { w.pass(time.Hour) }
	t.Run("a step whose work was lost", step(lost, true, hour))
	t.Run("a gate that asked", step(asked, true, func(w *world) {
		hour(w)
		if len(w.due(KindCheck, "sto_1")) != 1 {
			w.t.Error("no answer is looked for any more")
		}
	}))
	t.Run("a trouble that lets no limit rest", step(lost, false, hour))
	t.Run("two words, and an event in between", step(lost, true, func(w *world) {
		w.pass(20 * time.Minute)
		w.finds(withoutWord("kiln", "sto_1"), withoutWord("scanner", "sto_1"))
		w.pass(20 * time.Minute)
		_, err := w.book.Tag([]string{"sto_1"}, []string{"area:web"}, nil, "", orchestrator)
		w.must(err)
		w.pass(20 * time.Minute)
		w.finds(withoutWord("scanner", "sto_1"))
		w.pass(20 * time.Minute)
	}))
	t.Run("a hold in between", step(lost, true, func(w *world) {
		w.pass(20 * time.Minute)
		w.must(w.book.Pause("sto_1", "", time.Time{}, "later", orchestrator))
		w.pass(20 * time.Minute)
		w.finds()
		w.pass(20 * time.Minute)
		w.must(w.book.Unpause("sto_1", "now", orchestrator))
		w.finds(withoutWord("kiln", "sto_1"))
	}))
	t.Run("a story that joins later", func(t *testing.T) {
		t.Parallel()
		w := lost(t)
		w.finds(withoutWord("kiln", "sto_other"))
		w.pass(15 * time.Minute)
		w.finds(withoutWord("kiln", "sto_1", "sto_other"))
		w.pass(time.Hour)
		w.finds(withoutWord("kiln", "sto_other"))
		w.pass(14 * time.Minute)
		if moves(w) {
			t.Error("the time after it joined counts")
		}
		w.pass(2 * time.Minute)
		if !moves(w) {
			t.Error("the time before it joined does not count")
		}
	})
	t.Run("an agent at its limit", func(t *testing.T) {
		t.Parallel()
		w := awaiting(t, "delivery.toml", planGates, planGates+"\nagent_wait = \"30m\"")
		w.reports["plan"] = []Report{atLimit(w, 50*time.Hour)}
		w.after(0, "plan")
		w.after(10*time.Minute, "plan")
		w.finds(withoutWord("kiln", "sto_1"))
		w.after(time.Hour, "plan")
		w.finds()
		w.after(19*time.Minute, "plan")
		w.after(2*time.Minute, "blocked")
	})
	t.Run("a look that only the prime does", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, loaded(t, lookedAt(t)))
		w.waiting("sto_1")
		w.finds(withoutWord("kiln", "sto_1"))
		w.pass(11 * day)
		if w.dueLook("sto_1") == nil {
			t.Error("it is not looked at again")
		}
	})
}

func TestAResolvedStandstillIsBackWithTheOrchestratorOnceItsTimeIsOver(t *testing.T) {
	t.Parallel()
	w := newBranched(t)
	stands := func(late bool, says string) Trouble {
		return Trouble{Key: "awaits-sto_9", Kind: KindLimit, For: ForOrchestrator, Title: "sto_9: others wait for it", Items: []string{"sto_1"},
			Still: []Still{{ID: "sto_1", Step: "write", Since: w.now().UTC(), MovedBy: MovedBy{By: ByItem, Items: []string{"sto_9"}, Says: says}, Nothing: true, Late: late}}}
	}
	first := stands(false, "it waits for sto_9")
	id := w.finds(first)[0].ID
	w.must(w.book.Resolve(id, "sto_9 is looked at", orchestrator))
	w.finds(first)
	other, late := first, first
	other.Still, late.Still = slices.Clone(first.Still), slices.Clone(first.Still)
	other.Still[0].Says = "it waits for sto_9, which is on hold"
	late.Still[0].Late = true
	if now := w.finds(other)[0]; now.ID != id || now.Whose() != ForNobody || now.Still[0].Says != other.Still[0].Says {
		t.Errorf("with other words it is %+v", now)
	}
	if now := w.finds(late)[0]; now.ID != id || now.Whose() != ForOrchestrator || now.Done == nil {
		t.Errorf("once the time is over it is for %s: %+v", now.Whose(), now)
	}
	w.must(w.book.Resolve(id, "it is known", orchestrator))
	if now := w.finds(late)[0]; now.Whose() != ForNobody {
		t.Errorf("resolved after its time it is for %s", now.Whose())
	}
	if got := len(w.troubles()); got != 5 {
		t.Errorf("the ledger has %d entries of it: %q", got, w.troubles())
	}
}

func TestAQuestionAboutATroubleThatIsTakenBackLeavesItToTheOrchestrator(t *testing.T) {
	t.Parallel()
	blocker, limit := quillLacks(KindBlocker, "sto_1"), quillLacks(KindLimit)
	limit.For = ForNobody
	for name, c := range map[string]struct {
		found  Trouble
		before func(*world, uint64)
		answer string
	}{
		"a blocker":          {blocker, func(*world, uint64) {}, ""},
		"a limit for nobody": {limit, func(*world, uint64) {}, ""},
		"one that was resolved before": {blocker, func(w *world, id uint64) {
			w.must(w.book.Resolve(id, "it is ordered", orchestrator))
		}, ""},
		"one that was answered before": {blocker, func(w *world, id uint64) {
			w.must(w.book.AskAbout(id, *toDecide(), orchestrator))
			w.must(w.book.Reply(id, "2", "it is cheaper", owner))
		}, "2"},
		"one that waits for room": {blocker, func(w *world, _ uint64) {
			w.create("sto_1", Created{})
			w.asks("sto_1", toDo())
		}, ""},
	} {
		w := newWorld(t, allowing(startingAt(t, "code"), 1))
		id := w.finds(c.found)[0].ID
		c.before(w, id)
		for range 2 {
			w.must(w.book.AskAbout(id, *toDo(), orchestrator))
			w.pass(time.Minute)
			w.takesBack(id)
			w.finds(c.found)
			now := w.trouble(id)
			if now.Whose() != ForOrchestrator || now.Call != nil || (now.Answered != nil) != (c.answer != "") || now.Answered != nil && now.Answered.Answer != c.answer {
				t.Errorf("%s is then %+v, for %s", name, now, now.Whose())
			}
			w.refused(w.book.Recall(id, wrongly, orchestrator), "there is no open question about action")
		}
		w.must(w.book.Resolve(id, "installed", orchestrator))
		if done := w.trouble(id); done.Whose() != ForNobody {
			t.Errorf("%s is for %s once it is resolved", name, done.Whose())
		}
	}

	w := newWorld(t, manned(startingAt(t, "code")))
	id := w.finds(blocker)[0].ID
	w.refused(w.book.Recall(id, wrongly, orchestrator), "the operator is not asked about it")
	w.must(w.book.AskAbout(id, *toDo(), keeper))
	w.refused(w.book.Recall(id, wrongly, orchestrator), "was neither asked nor passed on by the orchestrator")
	w.must(w.book.Reply(id, "done", "", owner))
	w.refused(w.book.Recall(id, wrongly, orchestrator), "ann answered it, with done")
	w.must(w.book.AskAbout(id, *toDo(), orchestrator))
	w.refused(w.book.Recall(id, " ", orchestrator), "with a reason")
	w.finds()
	w.refused(w.book.Recall(id, wrongly, orchestrator), "its cause is gone")
}
