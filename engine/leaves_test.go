package engine

import (
	"context"
	"testing"
	"time"
)

const leftFlow = `name = "small"
start = "first"

[steps.first]
agent = "coder"
skill = "do"
gates = [["left", "right"], ["asked"]]
pass = "last"

[steps.last]
end = true

[gates.left]
review = "read"
agents = ["reader"]

[gates.right]
review = "read"
agents = ["reader"]

[gates.asked]
ask = "send"
answer = "reply"

[workflows]
default = "small"
`

func TestTheTimeThatWorkIsLeftToOthersCountsOnlyWhileItIsReadyAndNobodyWorksOnIt(t *testing.T) {
	t.Parallel()
	leaving := func(source string) *Set {
		set := withRoles(t, source, leftFlow)
		set.MachinesLeave = map[string]map[string]Duration{"nut": {"small": Duration(time.Hour)}}
		return set
	}
	w := newWorld(t, leaving("one"))
	w.loop.Take = func(a Action) (string, []string) {
		w.must(w.book.LeavesToOthers(a, satelle))
		return "", nil
	}
	w.loop.Runners[KindCheck] = fake(func(_ context.Context, a Action) Report {
		w.must(w.book.LeavesToOthers(a, satelle))
		return Report{Verdict: Cannot, Lost: "no machine looks"}
	})
	counts := func(when string, from time.Time) {
		t.Helper()
		w.settle()
		w.settle()
		if got := w.item("sto_1").LeftSince; !got.Equal(from) {
			t.Fatalf("%s the time counts from %s, and not from %s\n%s", when, got, from, w.history("sto_1"))
		}
		w.pass(10 * time.Minute)
	}
	never := time.Time{}
	works := func(kind Kind, gate string) Action {
		t.Helper()
		for _, a := range w.due(kind, "sto_1") {
			if a.Gate == gate {
				w.must(w.book.Do(a, satelle, "host 9"))
				return a
			}
		}
		t.Fatalf("no %s of gate %q is due\n%s", kind, gate, w.history("sto_1"))
		return Action{}
	}
	limited := func(gate string) {
		w.loop.Author = func(a Action) (Author, error) {
			if a.Gate == gate {
				return Author{}, Waits("its agent is at its limit")
			}
			return Author{Agent: a.Agent}, nil
		}
	}

	w.create("sto_1", Created{})
	from := w.now()
	counts("when it is ready", from)
	counts("in a later round", from)
	_, err := w.book.Apply(leaving("two"), owner)
	w.must(err)
	counts("after another version is applied", from)

	w.must(w.book.Pause("sto_1", "", never, "not now", orchestrator))
	counts("on hold", never)
	w.must(w.book.Unpause("sto_1", "go on", orchestrator))
	counts("after the hold", w.now())

	limited("")
	counts("while its agent is at its limit", never)
	w.loop.Author = nil
	counts("after the limit", w.now())

	lost := works(KindAgent, "")
	counts("while a machine works", never)
	w.must(w.book.lose(lost, "the machine is gone", satelle))
	counts("after a lapse", w.now())

	w.passed(works(KindAgent, ""))
	from = w.now()
	counts("after the step", from)
	limited("left")
	counts("while the agent of one of two gates is at its limit", from)
	w.loop.Author = nil
	for _, gate := range []string{"left", "right"} {
		r := works(KindCold, gate).Answer(Passed, "")
		r.Session = "reads " + gate
		w.must(w.book.Finish(r, satelle))
	}
	counts("after the gates", w.now())

	w.passed(works(KindAsk, "asked"))
	from = w.now()
	counts("when an answer is to be looked for", from)
	w.must(w.book.Looks("sto_1", false, satelle))
	if got := w.item("sto_1").LeftSince; !got.IsZero() {
		t.Errorf("while a machine looks the time counts from %s", got)
	}
	counts("after a look", w.now())
}
