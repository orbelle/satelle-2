package factory_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func newKept(t *testing.T) *hosttest.Trial {
	t.Helper()
	w := hosttest.NewGated(t)
	w.Gated("sto_open", "host 1", 1)
	w.Gated("sto_over", "host 1", 2)
	it, err := w.Item("sto_over")
	hosttest.Must(t, err)
	for _, open := range it.Open {
		r := open.Answer(engine.Passed, "good")
		r.Item = it.ID
		hosttest.Must(t, w.Book.Finish(r, factory.Satelle))
	}
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == it.ID && a.Kind == engine.KindMove })
	if i < 0 {
		t.Fatalf("sto_over is not due to move: %+v", due)
	}
	hosttest.Must(t, w.Book.Do(due[i], factory.Satelle, ""))
	hosttest.Must(t, w.Book.Troubled([]engine.Trouble{{Key: "lacks-tool quill", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing", Items: []string{"sto_open"}}},
		func(engine.Trouble) bool { return true }, factory.Satelle))
	hosttest.Must(t, w.Book.Note(factory.OpNotTaken, "sto_open", work.NotTaken{Item: "sto_open", Host: "host 2", Event: "x", Reason: "too late"}, factory.Satelle))
	hosttest.Must(t, w.Book.Note(factory.OpChecked, "", factory.Health{ID: 1, Host: "host 1", Agent: "coder", Program: "p", Model: "m", State: cloud.Working}, factory.Satelle))
	return w
}

func TestAKeptStateThatIsMissingOfAnotherProgramOrOfAnotherLedgerIsMadeAgain(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	for _, c := range w.Damages() {
		c.Does()
		if c.When == "the acts are gone" {
			f, err := host.Read(w.Root, &factory.Opener{Form: "mine"})
			hosttest.Must(t, err)
			if f.Book.Did("an act") || !f.Book.Anew() {
				t.Error("a state without its acts is used to say what was done")
			}
			hosttest.Must(t, f.Close())
		}
		w.ReadsLikeTheLedger("mine")
		head, err := w.KeptAt()
		last, unread := w.Store.Last()
		hosttest.Must(t, errors.Join(err, unread))
		if head.Form != "mine" || head.Sequence != last || !w.Store.Holds(head.Sequence, head.Hash) {
			t.Errorf("when %s, what is kept afterwards is of %+v, and the ledger has %d events", c.When, head, last)
		}
		if f := w.ReadsLikeTheLedger("mine"); f.Book.Anew() {
			t.Errorf("when %s, the whole ledger is read each time after it", c.When)
		}
	}
}

func TestACommandSaysWhyItCouldNotUseTheKeptState(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	reads := func() {
		t.Helper()
		f, err := host.Read(w.Root, &factory.Opener{Command: "status", Form: "mine"})
		hosttest.Must(t, err)
		f.Book.Did("an act")
		w.SaysAll(f)
		hosttest.Must(t, f.Close())
	}
	for _, c := range w.Damages() {
		c.Does()
		reads()
		w.SaysOnceWhy(c.When, "status", c.Why)
		reads()
		if lines := w.Remade(); len(lines) != 0 {
			t.Errorf("after %s was mended, the log gets %q", c.When, lines)
		}
	}
}

func TestAChangeIsRecordedAndTheStateKeptAgainWhenTheKeptOneCannotBeUsed(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	for i, c := range w.Damages() {
		c.Does()
		before, err := w.Store.Last()
		hosttest.Must(t, err)
		by, tag := hosttest.Ann, fmt.Sprintf("tag-%d", i)
		by.Roles, by.Act = []string{engine.Orchestrator}, "act "+tag
		f, err := host.Record(w.Root, &factory.Opener{Form: "mine"})
		hosttest.Must(t, err)
		changed, err := f.Book.Tag([]string{"sto_over"}, []string{tag}, nil, "", by)
		if err != nil || !slices.Equal(changed, []string{"sto_over"}) {
			t.Errorf("when %s, the change says %v, %v", c.When, changed, err)
		}
		hosttest.Must(t, f.Close())
		events, err := w.Store.Read(before)
		hosttest.Must(t, err)
		if len(events) != 1 || events[0].Operation != engine.OpTagged || events[0].Subject != "sto_over" || !strings.Contains(events[0].Evidence, tag) {
			t.Errorf("when %s, the change recorded %+v", c.When, events)
		}
		if head, err := w.KeptAt(); err != nil || head.Form != "mine" || head.Sequence < before {
			t.Errorf("when %s, the state is kept at %+v, %v, and before the change the ledger had %d events", c.When, head, err, before)
		}
		next, err := host.Record(w.Root, &factory.Opener{Form: "mine"})
		hosttest.Must(t, err)
		if _, err := next.Book.Tag([]string{"sto_over"}, []string{"other"}, nil, "", by); !errors.Is(err, engine.ErrDone) {
			t.Errorf("when %s, the next change does the same act again: %v", c.When, err)
		}
		if next.Book.Anew() {
			t.Errorf("when %s, the next change reads the whole ledger", c.When)
		}
		hosttest.Must(t, next.Close())
		hosttest.Must(t, os.Remove(w.Runtime(factory.StateFile)))
		w.ReadsLikeTheLedger("mine")
	}
}

func TestAChangeThatIsEndedBeforeItIsRecordedRecordsNothing(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	before, err := w.Store.Last()
	hosttest.Must(t, err)
	ctx, end := context.WithCancel(t.Context())
	f, err := host.Record(w.Root, &factory.Opener{Form: "mine", Ends: ctx})
	hosttest.Must(t, err)
	end()
	by := hosttest.Ann
	by.Roles = []string{engine.Orchestrator}
	if _, err := f.Book.Tag([]string{"sto_over"}, []string{"late"}, nil, "", by); !errors.Is(err, factory.ErrEnded) {
		t.Errorf("the change says %v", err)
	}
	hosttest.Must(t, f.Close())
	if last, err := w.Store.Last(); err != nil || last != before {
		t.Errorf("the ledger had %d events, and has %d: %v", before, last, err)
	}
	if head, err := w.KeptAt(); err != nil || head.Sequence != before {
		t.Errorf("the state is kept at %+v, %v, and the ledger has %d events", head, err, before)
	}
}

func TestAChangeFromAKeptStateIsJudgedAgainWithWhatAnotherProcessRecorded(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	hosttest.Must(t, w.Book.TakeRunning(nil, "the files", factory.Satelle))
	w.ReadsLikeTheLedger("mine")
	one := []engine.RunningChange{{Key: engine.RunningMax, To: "1"}}
	fits := func(engine.Running) error { return nil }
	during := func(other func(*host.Factory) error, changes []engine.RunningChange) (judged int, err error) {
		t.Helper()
		f, err := host.Record(w.Root, &factory.Opener{Form: "mine"})
		hosttest.Must(t, err)
		defer f.Close()
		err = f.Book.SetRunning(changes, "less load", func(engine.Running) error {
			if judged++; judged == 1 {
				second, err := host.Record(w.Root, &factory.Opener{Form: "mine"})
				hosttest.Must(t, err)
				hosttest.Must(t, errors.Join(other(second), second.Close()))
			}
			return nil
		}, hosttest.Ann)
		if f.Book.Anew() {
			t.Error("the kept state is not used, so this shows nothing")
		}
		return judged, err
	}
	set := func() (n int) {
		events, err := w.Store.Read(0)
		hosttest.Must(t, errors.Join(err, ledger.Verify(events)))
		for _, e := range events {
			if e.Operation == engine.OpRunningSet {
				n++
			}
		}
		return n
	}
	_, err := during(func(f *host.Factory) error { return f.Book.SetRunning(one, "less load", fits, hosttest.Ann) }, one)
	hosttest.Holds(t, err, engine.RunningMax+" is 1 already")
	if n := set(); n != 1 {
		t.Errorf("the ledger holds the setting %d times", n)
	}
	judged, err := during(func(f *host.Factory) error {
		return f.Book.Note("host.checked", "", map[string]string{"Reason": "x"}, factory.Satelle)
	},
		[]engine.RunningChange{{Key: engine.RunningMax, To: "2"}})
	hosttest.Must(t, err)
	if n := set(); n != 2 || judged != 2 {
		t.Errorf("after something else came between, the ledger holds %d settings, and the change was judged %d times", n, judged)
	}
}

func TestAKeptStateFollowsTheLedgerAndIsWrittenAgainOnceManyEventsCame(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	aside := func(file string) {
		hosttest.Must(t, w.Book.Note(factory.OpAside, "", share.SetAside{File: file, Host: "host 2"}, factory.Satelle))
	}
	knows := func(files ...string) {
		t.Helper()
		f, err := host.Read(w.Root, &factory.Opener{Command: "status", Form: "mine"})
		hosttest.Must(t, err)
		defer f.Close()
		if f.Book.Anew() {
			t.Error("the kept state is not used, so this shows nothing")
		}
		for _, file := range files {
			if is, err := f.Recorded(file); err != nil || !is {
				t.Errorf("that %s was set aside is not known from the kept state: %v", file, err)
			}
		}
	}
	aside("file one")
	w.ReadsLikeTheLedger("mine")
	w.SaysOnceWhy("nothing is kept", "story ls", "there is no state.db")
	knows("file one")
	first, err := w.KeptAt()
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Create("sto_later", engine.Created{Title: "later", Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, w.Book.Note(factory.OpNotTaken, "sto_later", work.NotTaken{Item: "sto_later", Host: "host 2", Event: "y", Reason: "too late"}, factory.Satelle))
	w.ReadsLikeTheLedger("mine")
	if now, err := w.KeptAt(); err != nil || now != first {
		t.Errorf("it is written again after two events: %+v, %v", now, err)
	}
	aside("file two")
	knows("file one", "file two")
	last := w.ManyEventsCome()
	w.ReadsLikeTheLedger("mine")
	if now, err := w.KeptAt(); err != nil || now.Sequence != last {
		t.Errorf("it is kept at %+v, %v, and the ledger has %d events", now, err, last)
	}
	if f := w.ReadsLikeTheLedger("mine"); f.Book.Anew() || f.Book.Later() != 0 {
		t.Error("what was written again is not used")
	}
	if lines := w.Remade(); len(lines) != 0 {
		t.Errorf("the kept state was used each time, and the log gets %q", lines)
	}
}

func TestAnEndedStoryIsStillThereAfterTheKeptStateCouldNotBeWrittenAgain(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	w.ReadsLikeTheLedger("mine")
	s, err := factory.OpenStoreAs(w.Runtime(factory.StateFile), "rw")
	hosttest.Must(t, err)
	_, err = s.DB.Exec("CREATE TRIGGER damaged BEFORE INSERT ON head BEGIN SELECT RAISE(ABORT, 'damaged'); END")
	hosttest.Must(t, errors.Join(err, s.Close()))
	last := w.ManyEventsCome()
	f, err := host.Read(w.Root, &factory.Opener{Form: "mine"})
	hosttest.Must(t, err)
	if f.Book.Anew() {
		t.Fatal("the kept state is not used, so this shows nothing")
	}
	hosttest.Must(t, f.Close())
	w.ReadsLikeTheLedger("mine")
	if now, err := w.KeptAt(); err != nil || now.Sequence != last {
		t.Errorf("it is kept at %+v, %v, and the ledger has %d events", now, err, last)
	}
	if f := w.ReadsLikeTheLedger("mine"); f.Book.Anew() {
		t.Error("the whole ledger is read each time after it")
	}
}

func TestAFactoryWhoseStateCannotBeKeptIsReadFromItsLedger(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	hosttest.Write(t, filepath.Join(w.Runtime(factory.StateFile), "in the way"), "x")
	for range 2 {
		w.ReadsLikeTheLedger("mine")
		w.SaysOnceWhy("a folder is in the way", "story ls", "state.db cannot be opened or read: ")
	}
	if _, err := os.Stat(filepath.Join(w.Runtime(factory.StateFile), "in the way")); err != nil {
		t.Error(err)
	}
	for i := range factory.RemadeMost + 2 {
		w.MadeAgain(&factory.Opener{Command: fmt.Sprintf("number %d", i)}, 1, factory.ErrNoState)
	}
	if lines := w.Remade(); len(lines) != factory.RemadeMost || !strings.Contains(lines[0], "number 2 ") {
		t.Errorf("while nothing serves, %d lines wait, from %q on", len(lines), lines[:min(1, len(lines))])
	}
}

func TestAFactoryOpenedToReadRecordsNothing(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	before, err := w.Store.Read(0)
	hosttest.Must(t, err)
	for range 2 {
		f, err := host.Read(w.Root, &factory.Opener{Form: "mine"})
		hosttest.Must(t, err)
		if err := f.Book.Create("sto_new", engine.Created{Title: "new", Repository: "child"}, hosttest.Ann); !errors.Is(err, factory.ErrOnlyReads) {
			t.Errorf("a story is recorded by a command that only reads: %v", err)
		}
		hosttest.Must(t, f.Close())
	}
	after, err := w.Store.Read(0)
	hosttest.Must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the ledger had %d events and has %d", len(before), len(after))
	}
}

func TestServeKeepsTheStateThatItMadeAtItsStart(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	ledgerSays := func(text string, args ...any) {
		t.Helper()
		s, err := factory.OpenStoreAs(w.Runtime("ledger.db"), "rw")
		hosttest.Must(t, err)
		defer s.Close()
		_, err = s.DB.Exec(text, args...)
		hosttest.Must(t, err)
	}
	for _, c := range w.Damages() {
		c.Does()
		f, err := host.ToServe(w.Root, &factory.Opener{Form: "mine"})
		hosttest.Must(t, err)
		w.GoesLikeTheLedger(f)
		if !f.MakesState() {
			t.Fatalf("when %s, its state counts as in place", c.When)
		}
		hosttest.Must(t, f.Book.Note(factory.OpAside, "", share.SetAside{File: "file " + c.When, Host: "host 2"}, factory.Satelle))
		var first string
		hosttest.Must(t, w.Store.DB.QueryRow("SELECT event FROM events WHERE sequence = 1").Scan(&first))
		ledgerSays("DROP TRIGGER IF EXISTS events_fixed; UPDATE events SET event = '{}' WHERE sequence = 1")
		hosttest.Must(t, f.KeepsStart(t.Context()))
		ledgerSays("DROP TRIGGER IF EXISTS events_fixed; UPDATE events SET event = ? WHERE sequence = 1", first)
		last, err := w.Store.Last()
		hosttest.Must(t, err)
		if head, err := w.KeptAt(); err != nil || head.Form != "mine" || head.Sequence != last || f.MakesState() {
			t.Errorf("when %s, serve keeps %+v, %v, and the ledger has %d events", c.When, head, err, last)
		}
		hosttest.Must(t, f.Close())
		if f := w.ReadsLikeTheLedger("mine"); f.Book.Anew() {
			t.Errorf("when %s, a command does not go on from what serve kept", c.When)
		}
		if lines := w.Remade(); len(lines) != 0 {
			t.Errorf("when %s, a command made the state again: %q", c.When, lines)
		}
	}
}

func TestAServeThatGoesOnFromTheKeptStateSaysWhatTheWholeLedgerSays(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	goesOn := func(when string) {
		t.Helper()
		before, err := w.KeptAt()
		hosttest.Must(t, err)
		f, err := host.ToServe(w.Root, &factory.Opener{Form: "mine"})
		hosttest.Must(t, err)
		defer f.Close()
		if now, err := w.KeptAt(); err != nil || now != before || f.MakesState() || f.SaidAt.Load() == nil {
			t.Errorf("%s the kept state is not used, so this shows nothing: %+v, %v", when, now, err)
		}
		w.GoesLikeTheLedger(f)
	}
	w.ReadsLikeTheLedger("mine")
	goesOn("with nothing later")
	w.Gated("sto_later", "host 2", 1)
	hosttest.Must(t, w.Book.Note(factory.OpChecked, "", factory.Health{ID: 2, Host: "host 2", Agent: "coder", Program: "p", Model: "m", State: cloud.Failing}, factory.Satelle))
	goesOn("with a few later events")
	first, err := w.KeptAt()
	hosttest.Must(t, err)
	last := w.ManyEventsCome()
	w.ReadsLikeTheLedger("mine")
	if now, err := w.KeptAt(); err != nil || now == first || now.Sequence != last {
		t.Fatalf("no command wrote the state again: %+v, %v", now, err)
	}
	goesOn("after a command wrote it again")
}
