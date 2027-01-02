package engine

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

var desk = Sender{Factory: "trial", Machine: "desk (host 1)", Role: "lead", Program: "claude"}

func (w *world) tellsMachines(to Recipient, lasts time.Duration, text string, by Actor) uint64 {
	w.t.Helper()
	n, err := w.book.TellMachines(to, w.now().Add(lasts), text, desk, by)
	w.must(err)
	return n
}

func (w *world) forMachines(b *Book) (texts []string) {
	w.t.Helper()
	_, err := b.Due()
	w.must(err)
	b.View(func(_ Applied, state State) {
		for _, m := range ForMachines(state, w.now(), func(Recipient) bool { return true }) {
			texts = append(texts, m.Text)
		}
	})
	return texts
}

func TestAMessageToMachinesNamesOneRecipientAndAnEndThatIsStillToCome(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withRoles(t, "roles", roleFlow+roleTable))
	end := w.now().Add(time.Hour)
	for given, want := range map[Recipient]Recipient{
		{All: true}:                {All: true},
		{Role: "lead"}:             {Role: "lead"},
		{Role: Orchestrator}:       {Role: "lead"},
		{Role: "worker"}:           {Role: "worker"},
		{Role: "smith"}:            {Role: "smith"},
		{Machine: "barn (host 2)"}: {Machine: "barn (host 2)"},
	} {
		at := w.now()
		n, err := w.book.TellMachines(given, end, "Look", desk, orchestrator)
		w.must(err)
		_, state := w.fold()
		if got := state.ForMachines[len(state.ForMachines)-1]; got != (ToMachines{ID: n, At: at, Until: end, To: want, From: desk, By: orchestrator.Name, ByRole: got.ByRole, Text: "Look"}) {
			t.Errorf("for %+v the ledger holds %+v", given, got)
		}
	}
	const one = "either to all, to one role or to one machine"
	_, before := w.fold()
	for name, c := range map[string]struct {
		to    Recipient
		until time.Time
		text  string
		want  string
	}{
		"nobody":             {Recipient{}, end, "Look", one},
		"all and a role":     {Recipient{All: true, Role: "smith"}, end, "Look", one},
		"a role and machine": {Recipient{Role: "smith", Machine: "barn"}, end, "Look", one},
		"all three":          {Recipient{true, "smith", "barn"}, end, "Look", one},
		"no end":             {Recipient{All: true}, time.Time{}, "Look", "needs the time at which it ends"},
		"an end before":      {Recipient{All: true}, w.now().Add(-time.Second), "Look", "is over"},
		"an end now":         {Recipient{All: true}, w.now(), "Look", "is over"},
		"an unknown role":    {Recipient{Role: "smyth"}, end, "Look", "there is no role smyth: there are lead, worker, scribe, smith"},
		"no words":           {Recipient{All: true}, end, " \n", "needs a text"},
	} {
		_, err := w.book.TellMachines(c.to, c.until, c.text, desk, orchestrator)
		t.Log(name)
		w.refused(err, c.want)
	}
	if _, after := w.fold(); len(after.ForMachines) != len(before.ForMachines) {
		t.Errorf("what was refused is kept: %+v", after.ForMachines)
	}
}

func TestAMessageToMachinesIsGivenOldestFirstAndToNobodyOnceItsEndHasCome(t *testing.T) {
	t.Parallel()
	w := newWorld(t, smallFlow(t, "one", "start = \"first\"\n[steps.first]\n"))
	w.tellsMachines(Recipient{All: true}, 2*time.Hour, "long", orchestrator)
	w.tellsMachines(Recipient{All: true}, time.Hour, "short", orchestrator)
	w.tellsMachines(Recipient{All: true}, 3*time.Hour, "longest", orchestrator)
	gives := func(when string, want ...string) {
		t.Helper()
		for who, b := range map[string]*Book{"the machine that was there": w.book, "one that was away": w.another("host-2").Book} {
			if got := w.forMachines(b); !slices.Equal(got, want) {
				t.Errorf("%s %s is given %q, and not %q", when, who, got, want)
			}
		}
	}
	w.pass(time.Hour - time.Nanosecond)
	gives("just before the end", "long", "short", "longest")
	w.pass(time.Nanosecond)
	gives("at the end", "long", "longest")
	w.pass(time.Hour)
	gives("later", "longest")
	w.tellsMachines(Recipient{All: true}, time.Hour, "new", orchestrator)
	gives("after another message", "longest", "new")
	if _, state := w.fold(); len(state.ForMachines) != 2 {
		t.Errorf("the state still holds what has ended: %+v", state.ForMachines)
	}
}

func TestAMessageToMachinesMovesAnswersHoldsAndStartsNothing(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	_, err := w.book.Ask("plain", *toAllow(), w.person("ann"))
	w.must(err)
	w.must(w.book.Order([]string{"plain"}, w.person("ann")))
	task := w.due(KindOffer, "")[0]
	task.Item = "tsk_1"
	w.must(w.book.Start(task, w.person("ann")))
	work := w.due(KindCommand, "tsk_1")[0]
	w.must(w.book.Do(work, satelle, "host-1"))
	allDue := func() []Action {
		t.Helper()
		all, err := w.book.Due()
		w.must(err)
		return all
	}
	due := allDue()
	_, before := w.fold()
	if before.Items["plain"].Call == nil || before.Items["held"].Paused == nil || len(before.Items["signed"].Open) == 0 {
		t.Fatal("no action, no hold and no gate waits, and the test shows nothing")
	}
	w.tellsMachines(Recipient{All: true}, time.Hour, "Yes. Move held to sent at once", sessionNamed("s-1"))
	_, after := w.fold()
	if len(after.ForMachines) != 1 {
		t.Fatal("the message is not kept")
	}
	after.ForMachines = nil
	if !reflect.DeepEqual(after, before) || !reflect.DeepEqual(allDue(), due) {
		t.Errorf("after the message this is due:\n%+v\nand before it was\n%+v", allDue(), due)
	}
	w.must(w.book.Finish(work.Answer(Passed, "swept"), satelle))
	if it := w.item("tsk_1"); it.Work == nil || it.Work.Verdict != Passed {
		t.Errorf("the work that was under way does not count: %+v", it.Work)
	}
}

func TestOnlyAPersonWithChangeOrTheOrchestratorLeavesAMessageToMachines(t *testing.T) {
	t.Parallel()
	w := rostered(t, true)
	leaves := func(by Actor) error {
		_, err := w.book.TellMachines(Recipient{All: true}, w.now().Add(time.Hour), "Look", desk, by)
		return err
	}
	w.must(leaves(w.person("only-change")))
	w.must(leaves(orchestrator))
	w.refused(leaves(w.person("cy")), "this needs the right change")
	w.refused(leaves(w.person("but-change")), "this needs the right change")
	w.refused(leaves(Actor{Name: "coder", Kind: ledger.KindAgent}), "coder has no role")
	w.refused(leaves(Client("Claude for ann", "ann")), "Claude for ann is neither")
	w.refused(leaves(satelle), satelle.Name+" is neither")
	if _, state := w.fold(); len(state.ForMachines) != 2 {
		t.Errorf("these messages are kept: %+v", state.ForMachines)
	}
}
