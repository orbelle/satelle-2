package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func timed(t *testing.T) *world {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"small.toml": "name = \"small\"\nstart = \"first\"\nstuck = \"held\"\n[steps.first]\nagent = \"coder\"\nskill = \"coder\"\nlimit = \"30m\"\npass = \"asked\"\n" +
			"[steps.asked]\ngates = [\"legal\"]\npass = \"ready\"\n[steps.ready]\nqueue = \"train\"\npass = \"last\"\n[steps.last]\nend = true\n[steps.held]\npark = true\n",
		"train.toml": "name = \"train\"\nstart = \"go\"\n[steps.go]\ncommand = \"publish\"\npass = \"out\"\n[steps.out]\nend = true\ncarried = \"pass\"\n",
		"rules.toml": "[gates.legal]\nask = \"legal-ask\"\nanswer = \"legal-answer\"\nlimit = \"30m\"\n[queues.train]\nworkflow = \"train\"\nstart = \"auto\"\nmin = 1\nwait = \"30m\"\n[workflows]\ndefault = \"small\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return newWorld(t, loaded(t, dir))
}

func (w *world) first(kind Kind, id string) Action {
	w.t.Helper()
	due := w.due(kind, id)
	if len(due) != 1 {
		all, _ := w.book.Due()
		w.t.Fatalf("%d of %s are due for %s: %+v", len(due), kind, id, all)
	}
	return due[0]
}

func (w *world) begun(id string) Action {
	w.t.Helper()
	w.create(id, Created{Revision: Revision{ID: "r1"}})
	a := w.first(KindAgent, id)
	w.must(w.book.Do(a, satelle, "host 1"))
	return a
}

func (w *world) passed(a Action) {
	w.t.Helper()
	w.must(w.book.Finish(a.Answer(Passed, ""), satelle))
}

func (w *world) waitsForAnswer(id string) {
	w.t.Helper()
	w.passed(w.begun(id))
	w.must(w.book.Do(w.first(KindMove, id), satelle, ""))
	ask := w.first(KindAsk, id)
	w.must(w.book.Do(ask, satelle, "host 1"))
	w.passed(ask)
}

func TestAC1TheTimeWithoutAPrimeCountsAgainstNoLimit(t *testing.T) {
	t.Parallel()
	step := func(w *world) bool { return len(w.due(KindMove, "sto_1")) != 0 }
	for name, c := range map[string]struct {
		begin func(*world)
		over  func(*world) bool
	}{
		"a step": {func(w *world) { w.begun("sto_1") }, step},
		"a gate that asked": {func(w *world) { w.waitsForAnswer("sto_1") },
			func(w *world) bool { return len(w.due(KindExpire, "sto_1")) != 0 }},
		"a queue": {func(w *world) {
			w.waitsForAnswer("sto_1")
			w.passed(w.first(KindCheck, "sto_1"))
			w.must(w.book.Do(w.first(KindMove, "sto_1"), satelle, ""))
		}, func(w *world) bool { return len(w.due(KindTask, "")) != 0 }},
	} {
		w := timed(t)
		c.begin(w)
		w.create("sto_plain", Created{})
		w.pass(10 * time.Minute)
		from := w.now()
		w.pass(time.Hour)
		if !c.over(w) {
			t.Fatalf("%s: an hour runs against no limit in this test", name)
		}
		w.must(w.book.Away(from, satelle))
		w.must(w.book.Away(from, satelle))
		if c.over(w) {
			t.Fatalf("AC1: %s: the hour without a prime counts\n%s", name, w.history("sto_1"))
		}
		w.pass(19 * time.Minute)
		if c.over(w) {
			t.Errorf("AC1: %s: more than the time with a prime counts", name)
		}
		w.pass(2 * time.Minute)
		if !c.over(w) {
			t.Errorf("AC1: %s: the time with a prime does not count, or the outage was moved twice\n%s", name, w.history("sto_1"))
		}
	}

	w := timed(t)
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	a := w.first(KindAgent, "sto_1")
	w.must(w.book.Do(a, satelle, "host 1"))
	w.pass(10 * time.Minute)
	w.must(w.book.lose(a, "it was stopped", satelle))
	w.must(w.book.await(w.first(KindAgent, "sto_1"), "its agent is at its limit", satelle))
	from := w.now()
	w.pass(time.Hour)
	w.must(w.book.Away(from, satelle))
	if it := w.item("sto_1"); len(it.Waiting) != 1 {
		t.Fatalf("AC1: an item that waits for an agent does not wait any more: %+v", it)
	}
	w.pass(time.Hour)
	w.must(w.book.resume("sto_1", satelle))
	if it := w.item("sto_1"); w.now().Sub(it.Began) != 10*time.Minute {
		t.Errorf("AC1: of its step %s have run, and not the 10 minutes before it waited", w.now().Sub(it.Began))
	}
}

func TestWorkThatLeftACommitWhereNoneCanBePushedStaysMarked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, startingAt(t, "code", "delivery.toml", "agent = \"coder\"\nskill = \"coder\"\nwrites = [\"**\"]\n", ""))
	w.create("sto_1", Created{Revision: Revision{ID: "r1"}})
	due := w.due(KindCommand, "sto_1")
	if len(due) != 2 {
		t.Fatalf("not both gates are due: %+v", due)
	}
	marked, other := due[0], due[1]
	w.must(w.book.Do(marked, satelle, "host 2"))
	lost := marked
	lost.Left = true
	w.must(w.book.lose(lost, "it left a commit", satelle))
	stays := func(when string) {
		t.Helper()
		for _, a := range w.due(KindCommand, "sto_1") {
			if a.Left != (a.Gate == marked.Gate) {
				t.Errorf("%s the mark of gate %s is %v, and the commit was left by %s", when, a.Gate, a.Left, marked.Gate)
			}
		}
	}
	stays("at once")
	w.open("host-2")
	stays("after the ledger is read anew,")
	w.must(w.book.Revise("sto_1", Revision{ID: "r2"}, satelle))
	if again := w.due(KindCommand, "sto_1"); len(again) != 2 || again[0].Revision.ID != "r2" || other.Gate == marked.Gate {
		t.Fatalf("not both gates are due for the next revision: %+v", again)
	}
	stays("for the next revision")

	w = timed(t)
	w.waitsForAnswer("sto_1")
	asked := w.first(KindCheck, "sto_1")
	if asked.Left {
		t.Fatal("a look for an answer is marked before it ran")
	}
	w.loop.Revisions = fixed{&Revision{ID: "r1"}}
	w.loop.Runners[KindCheck] = fake(func(_ context.Context, a Action) Report {
		if !a.Left {
			return Report{Verdict: Cannot, Reason: "it left a commit", Lost: "it left a commit", Left: "host 2"}
		}
		return Report{Verdict: Passed}
	})
	w.settle()
	w.settle()
	said := w.history("sto_1")
	if strings.Count(said, OpLapsed) != 1 || !strings.Contains(said, `"Worker":"host 2"`) || strings.Count(said, `"Kind":"ask"`) != 1 {
		t.Errorf("the look that left a commit is not recorded once under its worker, or its question was asked again:\n%s", said)
	}
	if it := w.item("sto_1"); it.Step == "asked" {
		t.Errorf("the look was not done again: %+v\n%s", it.Open, said)
	}
}
