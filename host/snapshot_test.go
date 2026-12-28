package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *trial) saysAll(f *Factory) map[string]any {
	w.t.Helper()
	s, err := f.Status(w.t.Context())
	must(w.t, err)
	s.Machine = nil
	text, err := json.Marshal(s)
	must(w.t, err)
	told := map[string]any{"status": string(text)}
	for _, it := range f.Items() {
		whole, err := f.item(it.ID)
		must(w.t, err)
		log, err := f.Log(it.ID)
		must(w.t, err)
		told[it.ID], told["the log of "+it.ID] = whole, log
	}
	question := asked(w.t, nil, `"stories":{},"actions":{},"messages":{},"releases":{},"runs":{},"machines":{},"events":{}`)
	last, err := f.store.last()
	must(w.t, err)
	q := &inquiry{f: f, store: &bounded{Store: f.store, to: last}, book: f.Book, rights: rights{f: f}, at: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	must(w.t, errors.Join(q.meets(), q.sees()))
	line, err := question.Tell().Whole(&q.facts)
	must(w.t, err)
	if len(line.Parts["stories"].Rows) == 0 || len(line.Parts["actions"].Rows) == 0 || len(line.Parts["runs"].Rows) == 0 {
		w.t.Fatalf("the question gets too little to compare: %+v", line.Parts)
	}
	answer, err := line.JSON()
	must(w.t, err)
	told["the question"] = string(answer)
	return told
}

func (w *trial) readsLikeTheLedger(form string) *Factory {
	w.t.Helper()
	all, err := Open(w.Root)
	must(w.t, err)
	defer all.Close()
	f, err := Read(w.Root, form)
	must(w.t, err)
	got, want := w.saysAll(f), w.saysAll(all)
	if len(want) < 5 {
		w.t.Fatalf("the ledger holds too little to compare: %v", want)
	}
	for what := range want {
		if !reflect.DeepEqual(got[what], want[what]) {
			w.t.Errorf("%s is\n%+v\nand by the whole ledger\n%+v", what, got[what], want[what])
		}
	}
	must(w.t, f.Close())
	return f
}

func (w *trial) keptAt() (stateHead, error) {
	s, err := openShelf(w.runtime(stateFile))
	if err != nil {
		return stateHead{}, err
	}
	defer s.close()
	return s.stateHead, nil
}

func newKept(t *testing.T) *trial {
	t.Helper()
	w := newGated(t)
	w.gated("sto_open", "host 1", 1)
	w.gated("sto_over", "host 1", 2)
	it, err := w.item("sto_over")
	must(t, err)
	for _, open := range it.Open {
		r := open.Answer(engine.Passed, "good")
		r.Item = it.ID
		must(t, w.Book.Finish(r, satelle))
	}
	due, err := w.Book.Due()
	must(t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == it.ID && a.Kind == engine.KindMove })
	if i < 0 {
		t.Fatalf("sto_over is not due to move: %+v", due)
	}
	must(t, w.Book.Do(due[i], satelle, ""))
	must(t, w.Book.Troubled([]engine.Trouble{{Key: "lacks-tool quill", Kind: engine.KindBlocker, For: engine.ForOrchestrator, Title: "tool quill: missing", Items: []string{"sto_open"}}},
		func(engine.Trouble) bool { return true }, satelle))
	must(t, w.Book.Note(OpNotTaken, "sto_open", notTaken{Item: "sto_open", Host: "host 2", Event: "x", Reason: "too late"}, satelle))
	return w
}

type damage struct {
	when string
	does func()
}

func (w *trial) damages() []damage {
	t, path := w.t, w.runtime(stateFile)
	changes := func(text string) func() {
		return func() {
			s, err := openStore(path, "rw")
			must(t, err)
			defer s.Close()
			_, err = s.db.Exec(text)
			must(t, err)
		}
	}
	replaces := func(drop int, notes ...string) func() {
		return func() {
			mine, err := w.store.Read(0)
			must(t, err)
			common := mine[:len(mine)-drop]
			theirs := slices.Clone(common)
			for _, note := range notes {
				theirs = ledger.Append(theirs, ledger.Event{At: mine[0].At, Actor: "another", ActorKind: ledger.KindSatelle, Operation: "host.checked", Evidence: `{"Reason":"` + note + `"}`})
			}
			must(t, w.store.TakeOver(uint64(len(mine)), uint64(len(common)), theirs[len(common):]))
		}
	}
	return []damage{
		{"nothing is kept", func() {}},
		{"another program kept it", changes("UPDATE head SET form = 'another'")},
		{"an item is cut", changes("UPDATE bodies SET whole = substr(whole, 1, 20)")},
		{"a row is cut", changes("UPDATE items SET row = substr(row, 1, 20)")},
		{"the rest is cut", changes("UPDATE head SET rest = substr(rest, 1, 20)")},
		{"what was set aside is cut", changes("UPDATE head SET aside = substr(aside, 1, 5)")},
		{"a table is gone", changes("DROP TABLE sets")},
		{"the acts are gone", changes("DROP TABLE acts")},
		{"it is no database", func() { write(t, path, "this is no database, and it is long enough to look at") }},
		{"its events were replaced", replaces(1, "one", "two")},
		{"it is ahead of the ledger", replaces(2, "three")},
	}
}

func TestAKeptStateThatIsMissingOfAnotherProgramOrOfAnotherLedgerIsMadeAgain(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	for _, c := range w.damages() {
		c.does()
		if c.when == "the acts are gone" {
			f, err := Read(w.Root, "mine")
			must(t, err)
			if f.Book.Did("an act") || !f.Book.Anew() {
				t.Error("a state without its acts is used to say what was done")
			}
			must(t, f.Close())
		}
		w.readsLikeTheLedger("mine")
		head, err := w.keptAt()
		last, unread := w.store.last()
		must(t, errors.Join(err, unread))
		if head.form != "mine" || head.sequence != last || !w.store.holds(head.sequence, head.hash) {
			t.Errorf("when %s, what is kept afterwards is of %+v, and the ledger has %d events", c.when, head, last)
		}
		if f := w.readsLikeTheLedger("mine"); f.Book.Anew() {
			t.Errorf("when %s, the whole ledger is read each time after it", c.when)
		}
	}
}

func TestAChangeIsRecordedAndTheStateKeptAgainWhenTheKeptOneCannotBeUsed(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	for i, c := range w.damages() {
		c.does()
		before, err := w.store.last()
		must(t, err)
		by, tag := ann, fmt.Sprintf("tag-%d", i)
		by.Roles, by.Act = []string{engine.Orchestrator}, "act "+tag
		f, err := Record(w.Root, "mine")
		must(t, err)
		changed, err := f.Book.Tag([]string{"sto_over"}, []string{tag}, nil, by)
		if err != nil || !slices.Equal(changed, []string{"sto_over"}) {
			t.Errorf("when %s, the change says %v, %v", c.when, changed, err)
		}
		must(t, f.Close())
		events, err := w.store.Read(before)
		must(t, err)
		if len(events) != 1 || events[0].Operation != engine.OpTagged || events[0].Subject != "sto_over" || !strings.Contains(events[0].Evidence, tag) {
			t.Errorf("when %s, the change recorded %+v", c.when, events)
		}
		if head, err := w.keptAt(); err != nil || head.form != "mine" || head.sequence != before+1 {
			t.Errorf("when %s, the state is kept at %+v, %v, and the ledger has %d events", c.when, head, err, before+1)
		}
		next, err := Record(w.Root, "mine")
		must(t, err)
		if _, err := next.Book.Tag([]string{"sto_over"}, []string{"other"}, nil, by); !errors.Is(err, engine.ErrDone) {
			t.Errorf("when %s, the next change does the same act again: %v", c.when, err)
		}
		if next.Book.Anew() {
			t.Errorf("when %s, the next change reads the whole ledger", c.when)
		}
		must(t, next.Close())
	}
}

func TestAChangeFromAKeptStateIsJudgedAgainWithWhatAnotherProcessRecorded(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	must(t, w.Book.TakeRunning(nil, "the files", satelle))
	w.readsLikeTheLedger("mine")
	one := []engine.RunningChange{{Key: engine.RunningMax, To: "1"}}
	fits := func(engine.Running) error { return nil }
	during := func(other func(*Factory) error, changes []engine.RunningChange) (judged int, err error) {
		t.Helper()
		f, err := Record(w.Root, "mine")
		must(t, err)
		defer f.Close()
		err = f.Book.SetRunning(changes, "less load", func(engine.Running) error {
			if judged++; judged == 1 {
				second, err := Record(w.Root, "mine")
				must(t, err)
				must(t, errors.Join(other(second), second.Close()))
			}
			return nil
		}, ann)
		if f.Book.Anew() {
			t.Error("the kept state is not used, so this shows nothing")
		}
		return judged, err
	}
	set := func() (n int) {
		events, err := w.store.Read(0)
		must(t, errors.Join(err, ledger.Verify(events)))
		for _, e := range events {
			if e.Operation == engine.OpRunningSet {
				n++
			}
		}
		return n
	}
	_, err := during(func(f *Factory) error { return f.Book.SetRunning(one, "less load", fits, ann) }, one)
	holds(t, err, engine.RunningMax+" is 1 already")
	if n := set(); n != 1 {
		t.Errorf("the ledger holds the setting %d times", n)
	}
	judged, err := during(func(f *Factory) error {
		return f.Book.Note("host.checked", "", map[string]string{"Reason": "x"}, satelle)
	},
		[]engine.RunningChange{{Key: engine.RunningMax, To: "2"}})
	must(t, err)
	if n := set(); n != 2 || judged != 2 {
		t.Errorf("after something else came between, the ledger holds %d settings, and the change was judged %d times", n, judged)
	}
}

func TestAKeptStateFollowsTheLedgerAndIsWrittenAgainOnceManyEventsCame(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	aside := func(file string) {
		must(t, w.Book.Note(OpAside, "", setAside{File: file, Host: "host 2"}, satelle))
	}
	knows := func(files ...string) {
		t.Helper()
		f, err := Read(w.Root, "mine")
		must(t, err)
		defer f.Close()
		if f.Book.Anew() {
			t.Error("the kept state is not used, so this shows nothing")
		}
		for _, file := range files {
			if is, err := f.recorded(file); err != nil || !is {
				t.Errorf("that %s was set aside is not known from the kept state: %v", file, err)
			}
		}
	}
	aside("file one")
	w.readsLikeTheLedger("mine")
	knows("file one")
	first, err := w.keptAt()
	must(t, err)
	must(t, w.Book.Create("sto_later", engine.Created{Title: "later", Repository: "child"}, ann))
	must(t, w.Book.Note(OpNotTaken, "sto_later", notTaken{Item: "sto_later", Host: "host 2", Event: "y", Reason: "too late"}, satelle))
	w.readsLikeTheLedger("mine")
	if now, err := w.keptAt(); err != nil || now != first {
		t.Errorf("it is written again after two events: %+v, %v", now, err)
	}
	aside("file two")
	knows("file one", "file two")
	last := w.manyEventsCome()
	w.readsLikeTheLedger("mine")
	if now, err := w.keptAt(); err != nil || now.sequence != last {
		t.Errorf("it is kept at %+v, %v, and the ledger has %d events", now, err, last)
	}
	if f := w.readsLikeTheLedger("mine"); f.Book.Anew() || f.Book.Later() != 0 {
		t.Error("what was written again is not used")
	}
}

func (w *trial) manyEventsCome() uint64 {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	n := len(events)
	for range stateAfter {
		events = ledger.Append(events, ledger.Event{At: events[0].At, Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "host.checked", Evidence: "{}"})
	}
	must(w.t, w.store.Append(events[n:]))
	return uint64(len(events))
}

func TestAnEndedStoryIsStillThereAfterTheKeptStateCouldNotBeWrittenAgain(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	w.readsLikeTheLedger("mine")
	s, err := openStore(w.runtime(stateFile), "rw")
	must(t, err)
	_, err = s.db.Exec("CREATE TRIGGER damaged BEFORE INSERT ON head BEGIN SELECT RAISE(ABORT, 'damaged'); END")
	must(t, errors.Join(err, s.Close()))
	last := w.manyEventsCome()
	f, err := Read(w.Root, "mine")
	must(t, err)
	if f.Book.Anew() {
		t.Fatal("the kept state is not used, so this shows nothing")
	}
	must(t, f.Close())
	w.readsLikeTheLedger("mine")
	if now, err := w.keptAt(); err != nil || now.sequence != last {
		t.Errorf("it is kept at %+v, %v, and the ledger has %d events", now, err, last)
	}
	if f := w.readsLikeTheLedger("mine"); f.Book.Anew() {
		t.Error("the whole ledger is read each time after it")
	}
}

func TestAFactoryWhoseStateCannotBeKeptIsReadFromItsLedger(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	write(t, filepath.Join(w.runtime(stateFile), "in the way"), "x")
	for range 2 {
		w.readsLikeTheLedger("mine")
	}
	if _, err := os.Stat(filepath.Join(w.runtime(stateFile), "in the way")); err != nil {
		t.Error(err)
	}
}

func TestAFactoryOpenedToReadRecordsNothing(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	before, err := w.store.Read(0)
	must(t, err)
	for range 2 {
		f, err := Read(w.Root, "mine")
		must(t, err)
		if err := f.Book.Create("sto_new", engine.Created{Title: "new", Repository: "child"}, ann); !errors.Is(err, errOnlyReads) {
			t.Errorf("a story is recorded by a command that only reads: %v", err)
		}
		must(t, f.Close())
	}
	after, err := w.store.Read(0)
	must(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the ledger had %d events and has %d", len(before), len(after))
	}
}
