package host

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
		whole, err := f.Item(it.ID)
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
	it, err := w.Item("sto_over")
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

func TestAKeptStateThatIsMissingOfAnotherProgramOrOfAnotherLedgerIsMadeAgain(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	path := w.runtime(stateFile)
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
	for _, c := range []struct {
		when string
		does func()
	}{
		{"nothing is kept", func() {}},
		{"another program kept it", changes("UPDATE head SET form = 'another'")},
		{"an item is cut", changes("UPDATE bodies SET whole = substr(whole, 1, 20)")},
		{"a row is cut", changes("UPDATE items SET row = substr(row, 1, 20)")},
		{"the rest is cut", changes("UPDATE head SET rest = substr(rest, 1, 20)")},
		{"what was set aside is cut", changes("UPDATE head SET aside = substr(aside, 1, 5)")},
		{"a table is gone", changes("DROP TABLE sets")},
		{"it is no database", func() { write(t, path, "this is no database, and it is long enough to look at") }},
		{"its events were replaced", replaces(1, "one", "two")},
		{"it is ahead of the ledger", replaces(2, "three")},
	} {
		c.does()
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
