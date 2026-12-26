package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func (w *world) raisesAs(by Actor, r Raising, same uint64) uint64 {
	w.t.Helper()
	action, err := w.book.Raise(r, same, by)
	w.must(err)
	return action
}

func (w *world) trouble(action uint64) Trouble {
	w.t.Helper()
	_, state := w.fold()
	found, _ := state.trouble(action)
	return found
}

func limitOn(item string) Raising {
	return Raising{Kind: KindLimit, Item: item, Wrong: "The tests are slow\nEach takes a minute", Mends: "a faster disk"}
}

func blockerOn(item string) Raising {
	return Raising{Kind: KindBlocker, Item: item, Wrong: "No quill"}
}

func TestWhatAnAgentRaisesLeavesItsAttemptUnderWay(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	a := w.begun("sto_1")
	w.pass(time.Minute)
	agent := Actor{Name: a.Agent, Kind: ledger.KindAgent}
	id := w.raisesAs(agent, limitOn("sto_1"), 0)
	got := w.trouble(id)
	if len(got.Raised) != 1 {
		t.Fatalf("it is open as %+v", got)
	}
	r := got.Raised[0]
	if got.Kind != KindLimit || got.For != ForOrchestrator || got.Title != "The tests are slow" || got.Reason != "Each takes a minute" || got.By != a.Agent ||
		r.By != a.Agent || r.As != RaisedByAgent || r.Item != "sto_1" || r.Step != "code" || r.Mends != "a faster disk" || !r.At.Equal(w.now()) {
		t.Errorf("it is open as %+v", got)
	}
	_, state := w.fold()
	it := state.Items["sto_1"]
	if len(it.Open) != 1 || it.Call != nil || it.Open[key(a.Gate, a.Part)].Attempt != a.Attempt {
		t.Fatalf("after it the work under way is %+v", it.Open)
	}
	w.passed(a)
	if _, state := w.fold(); len(state.Items["sto_1"].Open) != 0 {
		t.Errorf("the result of the agent does not count: %+v", state.Items["sto_1"].Open)
	}
}

func TestOnlyWhoWorksOnAStoryOrOrchestratesRaises(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_2", Created{})
	refused := func(by Actor, item, want string) {
		t.Helper()
		_, err := w.book.Raise(limitOn(item), 0, by)
		w.refused(err, want)
	}
	agent := Actor{Name: "coder", Kind: ledger.KindAgent}
	refused(agent, "sto_2", "agent coder does no work on sto_2 now")
	agent.Name = w.begun("sto_1").Agent
	refused(agent, "sto_2", "does no work on sto_2 now")
	refused(agent, "", "there is no item")
	refused(Actor{Name: "nobody-here", Kind: ledger.KindAgent}, "sto_1", "does no work on sto_1 now")
	refused(Actor{Name: "eve", Kind: ledger.KindPerson}, "", "eve is none")
	refused(satelle, "sto_1", "satelle is none")
	w.raisesAs(agent, limitOn("sto_1"), 0)
	for _, by := range []Actor{orchestrator, keeper} {
		for _, item := range []string{"sto_2", ""} {
			r := w.trouble(w.raisesAs(by, blockerOn(item), 0)).Raised[0]
			as := ""
			if by.Kind == ledger.KindAgent {
				as = RaisedByOrchestrator
			}
			if r.By != by.Name || r.As != as || r.Item != item || r.Step != "" {
				t.Errorf("%s raises %+v", by.Name, r)
			}
		}
	}
}

func TestWhoeverJoinsAnActionItIsForTheOrchestrator(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_2", Created{})
	found := quillLacks(KindLimit, "sto_9")
	found.For = ForNobody
	id := w.finds(found)[0].ID
	agent := Actor{Name: w.begun("sto_1").Agent, Kind: ledger.KindAgent}
	joined := func(when, kind string, stories ...string) {
		t.Helper()
		if now := w.finds(found); len(now) != 1 || now[0].ID != id || now[0].Kind != kind || now[0].For != ForOrchestrator || !slices.Equal(now[0].Stories(), stories) ||
			!slices.Equal(now[0].Items, []string{"sto_9"}) || now[0].Title != found.Title {
			t.Errorf("%s the open ones are %+v", when, now)
		}
	}
	if got := w.raisesAs(agent, limitOn("sto_1"), id); got != id {
		t.Errorf("what joined %d is %d", id, got)
	}
	joined("once an agent joined", KindLimit, "sto_1", "sto_9")
	w.raisesAs(orchestrator, blockerOn("sto_2"), id)
	joined("once a blocker joined", KindBlocker, "sto_1", "sto_2", "sto_9")
	w.must(w.book.Move("sto_2", "cancelled", "", "not needed", owner))
	w.until("sto_2", "cancelled")
	joined("once the story of the blocker ended", KindLimit, "sto_1", "sto_9")
	if left := w.finds(); len(left) != 0 {
		t.Errorf("once its cause is gone the open ones are %+v", left)
	}
}

func TestWhatIsRaisedAboutStoriesEndsWithTheLastOfThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	about := w.raisesAs(orchestrator, blockerOn("sto_1"), 0)
	w.raisesAs(orchestrator, limitOn("sto_2"), about)
	factory := w.raisesAs(orchestrator, limitOn(""), 0)
	ends := func(id string) {
		t.Helper()
		w.must(w.book.Move(id, "cancelled", "", "not needed", owner))
		w.until(id, "cancelled")
		w.finds()
	}
	w.finds()
	if now := w.trouble(about); now.Kind != KindBlocker || !slices.Equal(now.Stories(), []string{"sto_1", "sto_2"}) {
		t.Errorf("while both are open it is %+v", now)
	}
	ends("sto_1")
	if now := w.trouble(about); now.ID != about || now.Kind != KindLimit || !slices.Equal(now.Stories(), []string{"sto_2"}) {
		t.Errorf("after the first story it is %+v", now)
	}
	ends("sto_2")
	if now := w.trouble(about); now.ID != 0 {
		t.Errorf("after both stories it is %+v", now)
	}
	if now := w.trouble(factory); now.ID != factory {
		t.Error("the one about the factory ended with a story")
	}
}

func TestARaiseThatDoesNotFitSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	w := newWorld(t, manned(startingAt(t, "code")))
	w.create("sto_1", Created{})
	action, err := w.book.Ask("sto_1", *toDo(), orchestrator)
	w.must(err)
	before := w.book.f.head.Sequence
	for _, c := range []struct {
		change func(*Raising)
		same   uint64
		want   string
	}{
		{func(r *Raising) { r.Kind = CallDo }, 0, `only a blocker or a limit is raised, and "do" is neither`},
		{func(r *Raising) { r.Wrong = " \n\t" }, 0, "a limit is raised with what is wrong, and this says nothing"},
		{func(r *Raising) { r.Wrong = "a\x00b" }, 0, "without a zero byte"},
		{func(r *Raising) { r.Wrong = "a\xff" }, 0, "text in UTF-8"},
		{func(r *Raising) { r.Mends = "one\ntwo" }, 0, "what would mend it is one line"},
		{func(r *Raising) { r.Item = "sto_9" }, 0, "there is no item sto_9"},
		{func(*Raising) {}, action, "to join: raise one of its own"},
		{func(*Raising) {}, before + 9, "there is no open blocker or limit"},
	} {
		r := limitOn("sto_1")
		c.change(&r)
		_, err := w.book.Raise(r, c.same, orchestrator)
		w.refused(err, c.want)
	}
	if now := w.book.f.head.Sequence; now != before {
		t.Errorf("the refusals wrote %d events", now-before)
	}
}
