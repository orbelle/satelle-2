package host

import (
	"bytes"
	"context"
	"database/sql"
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

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (f *Factory) Items() (items []engine.Item) {
	f.EachItem(func(it engine.Item) error {
		items = append(items, it)
		return nil
	})
	return items
}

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
	var answer bytes.Buffer
	must(w.t, question.Tell().Whole(&q.facts, false, &answer))
	var line toldLine
	must(w.t, json.Unmarshal(answer.Bytes(), &line))
	if len(line.Parts["stories"].Rows) == 0 || len(line.Parts["actions"].Rows) == 0 || len(line.Parts["runs"].Rows) == 0 {
		w.t.Fatalf("the question gets too little to compare: %+v", line.Parts)
	}
	told["the question"] = answer.String()
	return told
}

func (w *trial) goesLikeTheLedger(f *Factory) {
	w.t.Helper()
	all, err := Open(w.Root)
	must(w.t, err)
	defer all.Close()
	says := func(f *Factory) map[string]any {
		said := w.saysAll(f)
		f.Book.View(func(_ engine.Applied, state engine.State) { said["what landed"] = state.Landings("child") })
		sides, err := f.setAsides()
		must(w.t, err)
		noted, err := f.toldNow()
		must(w.t, err)
		said["what was set aside"], said["what was noted of agents"] = sides, noted
		return said
	}
	got, want := says(f), says(all)
	if len(want["what landed"].(engine.Landings).Landed) == 0 || len(want["what was set aside"].(query.Asides).Missed) == 0 || len(want["what was noted of agents"].(told).of) == 0 {
		w.t.Fatalf("the ledger holds too little to compare: %v", want)
	}
	for what := range want {
		if !reflect.DeepEqual(got[what], want[what]) {
			w.t.Errorf("%s is\n%+v\nand by the whole ledger\n%+v", what, got[what], want[what])
		}
	}
}

func TestAServeThatGoesOnFromTheKeptStateSaysWhatTheWholeLedgerSays(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	goesOn := func(when string) {
		t.Helper()
		before, err := w.keptAt()
		must(t, err)
		f, err := ToServe(w.Root, &Opener{Form: "mine"})
		must(t, err)
		defer f.Close()
		if now, err := w.keptAt(); err != nil || now != before || f.makesState() || f.saidAt.Load() == nil {
			t.Errorf("%s the kept state is not used, so this shows nothing: %+v, %v", when, now, err)
		}
		w.goesLikeTheLedger(f)
	}
	w.readsLikeTheLedger("mine")
	goesOn("with nothing later")
	w.gated("sto_later", "host 2", 1)
	must(t, w.Book.Note(OpChecked, "", health{ID: 2, Host: "host 2", Agent: "coder", Program: "p", Model: "m", State: cloud.Failing}, satelle))
	goesOn("with a few later events")
	first, err := w.keptAt()
	must(t, err)
	last := w.manyEventsCome()
	w.readsLikeTheLedger("mine")
	if now, err := w.keptAt(); err != nil || now == first || now.sequence != last {
		t.Fatalf("no command wrote the state again: %+v, %v", now, err)
	}
	goesOn("after a command wrote it again")
}

func (w *trial) readsLikeTheLedger(form string) *Factory {
	w.t.Helper()
	all, err := Open(w.Root)
	must(w.t, err)
	defer all.Close()
	f, err := Read(w.Root, &Opener{Command: "story ls", Form: form})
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
	must(t, w.Book.Note(OpChecked, "", health{ID: 1, Host: "host 1", Agent: "coder", Program: "p", Model: "m", State: cloud.Working}, satelle))
	return w
}

type damage struct {
	when string
	does func()
	why  string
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
	const unread = "state.db cannot be opened or read: "
	return []damage{
		{"nothing is kept", func() {}, `there is no state.db`},
		{"another program kept it", changes("UPDATE head SET form = 'another'"), `state.db is of another form: it has "another", and this program has "mine"`},
		{"an item is cut", changes("UPDATE bodies SET whole = substr(whole, 1, 20)"), unread},
		{"a row is cut", changes("UPDATE items SET row = substr(row, 1, 20)"), unread},
		{"the rest is cut", changes("UPDATE head SET rest = substr(rest, 1, 20)"), unread},
		{"what was set aside is cut", changes("UPDATE head SET aside = substr(aside, 1, 5)"), unread},
		{"a table is gone", changes("DROP TABLE sets"), unread},
		{"the acts are gone", changes("DROP TABLE acts"), unread},
		{"it is no database", func() { write(t, path, "this is no database, and it is long enough to look at") }, unread},
		{"its events were replaced", replaces(1, "one", "two"), `state.db does not fit the ledger: it is of entry `},
		{"it is ahead of the ledger", replaces(2, "three"), `state.db does not fit the ledger: it is of entry `},
	}
}

func TestAKeptStateThatIsMissingOfAnotherProgramOrOfAnotherLedgerIsMadeAgain(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	for _, c := range w.damages() {
		c.does()
		if c.when == "the acts are gone" {
			f, err := Read(w.Root, &Opener{Form: "mine"})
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

func (w *trial) remade() (lines []string) {
	w.t.Helper()
	w.tellRemade(func(line string) { lines = append(lines, line) }, func(fault string) { w.t.Error(fault) })
	return lines
}

func (w *trial) saysOnceWhy(when, command, why string) string {
	w.t.Helper()
	lines := w.remade()
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "the state was made again for satelle "+command+" at ") || !strings.Contains(lines[0], "Z: "+why) {
		w.t.Fatalf("when %s, the log gets %q, and not one line with %q", when, lines, why)
	}
	return lines[0]
}

func TestACommandSaysWhyItCouldNotUseTheKeptState(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	reads := func() {
		t.Helper()
		f, err := Read(w.Root, &Opener{Command: "status", Form: "mine"})
		must(t, err)
		f.Book.Did("an act")
		w.saysAll(f)
		must(t, f.Close())
	}
	for _, c := range w.damages() {
		c.does()
		reads()
		w.saysOnceWhy(c.when, "status", c.why)
		reads()
		if lines := w.remade(); len(lines) != 0 {
			t.Errorf("after %s was mended, the log gets %q", c.when, lines)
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
		f, err := Record(w.Root, &Opener{Form: "mine"})
		must(t, err)
		changed, err := f.Book.Tag([]string{"sto_over"}, []string{tag}, nil, "", by)
		if err != nil || !slices.Equal(changed, []string{"sto_over"}) {
			t.Errorf("when %s, the change says %v, %v", c.when, changed, err)
		}
		must(t, f.Close())
		events, err := w.store.Read(before)
		must(t, err)
		if len(events) != 1 || events[0].Operation != engine.OpTagged || events[0].Subject != "sto_over" || !strings.Contains(events[0].Evidence, tag) {
			t.Errorf("when %s, the change recorded %+v", c.when, events)
		}
		if head, err := w.keptAt(); err != nil || head.form != "mine" || head.sequence < before {
			t.Errorf("when %s, the state is kept at %+v, %v, and before the change the ledger had %d events", c.when, head, err, before)
		}
		next, err := Record(w.Root, &Opener{Form: "mine"})
		must(t, err)
		if _, err := next.Book.Tag([]string{"sto_over"}, []string{"other"}, nil, "", by); !errors.Is(err, engine.ErrDone) {
			t.Errorf("when %s, the next change does the same act again: %v", c.when, err)
		}
		if next.Book.Anew() {
			t.Errorf("when %s, the next change reads the whole ledger", c.when)
		}
		must(t, next.Close())
		must(t, os.Remove(w.runtime(stateFile)))
		w.readsLikeTheLedger("mine")
	}
}

func TestAChangeThatIsEndedBeforeItIsRecordedRecordsNothing(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	before, err := w.store.last()
	must(t, err)
	ctx, end := context.WithCancel(t.Context())
	f, err := Record(w.Root, &Opener{Form: "mine", Ends: ctx})
	must(t, err)
	end()
	by := ann
	by.Roles = []string{engine.Orchestrator}
	if _, err := f.Book.Tag([]string{"sto_over"}, []string{"late"}, nil, "", by); !errors.Is(err, ErrEnded) {
		t.Errorf("the change says %v", err)
	}
	must(t, f.Close())
	if last, err := w.store.last(); err != nil || last != before {
		t.Errorf("the ledger had %d events, and has %d: %v", before, last, err)
	}
	if head, err := w.keptAt(); err != nil || head.sequence != before {
		t.Errorf("the state is kept at %+v, %v, and the ledger has %d events", head, err, before)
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
		f, err := Record(w.Root, &Opener{Form: "mine"})
		must(t, err)
		defer f.Close()
		err = f.Book.SetRunning(changes, "less load", func(engine.Running) error {
			if judged++; judged == 1 {
				second, err := Record(w.Root, &Opener{Form: "mine"})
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
		f, err := Read(w.Root, &Opener{Command: "status", Form: "mine"})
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
	w.saysOnceWhy("nothing is kept", "story ls", "there is no state.db")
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
	if lines := w.remade(); len(lines) != 0 {
		t.Errorf("the kept state was used each time, and the log gets %q", lines)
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
	f, err := Read(w.Root, &Opener{Form: "mine"})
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
		w.saysOnceWhy("a folder is in the way", "story ls", "state.db cannot be opened or read: ")
	}
	if _, err := os.Stat(filepath.Join(w.runtime(stateFile), "in the way")); err != nil {
		t.Error(err)
	}
	for i := range remadeMost + 2 {
		w.madeAgain(&Opener{Command: fmt.Sprintf("number %d", i)}, 1, errNoState)
	}
	if lines := w.remade(); len(lines) != remadeMost || !strings.Contains(lines[0], "number 2 ") {
		t.Errorf("while nothing serves, %d lines wait, from %q on", len(lines), lines[:min(1, len(lines))])
	}
}

func TestAFactoryOpenedToReadRecordsNothing(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	before, err := w.store.Read(0)
	must(t, err)
	for range 2 {
		f, err := Read(w.Root, &Opener{Form: "mine"})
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

func (w *trial) long(size int, subject string) {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	n := len(events)
	for i, left := 0, size; left > 0; i, left = i+1, left-3<<20 {
		big := ledger.Event{At: events[n-1].At, Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: OpChecked, Evidence: `{"Reason":"` + strings.Repeat("x", 3<<20) + `"}`}
		tag := ledger.Event{At: events[n-1].At, Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: engine.OpTagged, Subject: subject, Evidence: fmt.Sprintf(`{"Added":["tag-%d"]}`, i)}
		events = ledger.Append(ledger.Append(events, big), tag)
	}
	must(w.t, w.store.Append(events[n:]))
}

func (w *trial) keptRows() map[string][]byte {
	w.t.Helper()
	s, err := openShelf(w.runtime(stateFile))
	must(w.t, err)
	defer s.close()
	rows := map[string][]byte{}
	for what, text := range map[string]string{
		"item ": "SELECT id, small || ' ' || place || ' ' || hex(row) FROM items",
		"body ": "SELECT id, whole FROM bodies",
		"rest ": "SELECT sequence || hash, rest FROM head",
		"past ": "SELECT sequence || hash, past FROM head",
	} {
		must(w.t, s.each(text, func(r *sql.Rows) error {
			var of string
			var data []byte
			err := r.Scan(&of, &data)
			rows[what+of] = data
			return err
		}))
	}
	return rows
}

func TestAStateMadeWithItemsPutAsideIsKeptAsTheWholeLedgerGivesIt(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	w.long(2*asideAfter+asideAfter/2, "sto_over")
	f := w.readsLikeTheLedger("mine")
	if f.reads.aside.end == 0 {
		t.Fatal("nothing was put aside, so this shows nothing")
	}
	if f.reads.aside.file != nil {
		t.Error("the file with what was put aside is still open")
	}
	got := w.keptRows()
	if f := w.readsLikeTheLedger("mine"); f.Book.Anew() {
		t.Error("the next command does not go on from what was kept")
	}
	if left, err := filepath.Glob(w.runtime("laid-*")); err != nil || len(left) != 0 {
		t.Errorf("%v is left behind: %v", left, err)
	}
	must(t, os.Remove(w.runtime(stateFile)))
	serve, err := ToServe(w.Root, &Opener{Form: "mine"})
	must(t, err)
	must(t, errors.Join(serve.keepsStart(t.Context()), serve.Close()))
	want := w.keptRows()
	if len(got) < 6 || len(got) != len(want) {
		t.Errorf("%d rows are kept, and serve keeps %d", len(got), len(want))
	}
	for what := range want {
		if !bytes.Equal(got[what], want[what]) {
			t.Errorf("%s is kept as\n%.500q\nand by serve as\n%.500q", what, got[what], want[what])
		}
	}
}

func TestServeKeepsTheStateThatItMadeAtItsStart(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	ledgerSays := func(text string, args ...any) {
		t.Helper()
		s, err := openStore(w.runtime("ledger.db"), "rw")
		must(t, err)
		defer s.Close()
		_, err = s.db.Exec(text, args...)
		must(t, err)
	}
	for _, c := range w.damages() {
		c.does()
		f, err := ToServe(w.Root, &Opener{Form: "mine"})
		must(t, err)
		w.goesLikeTheLedger(f)
		if !f.makesState() {
			t.Fatalf("when %s, its state counts as in place", c.when)
		}
		must(t, f.Book.Note(OpAside, "", setAside{File: "file " + c.when, Host: "host 2"}, satelle))
		var first string
		must(t, w.store.db.QueryRow("SELECT event FROM events WHERE sequence = 1").Scan(&first))
		ledgerSays("DROP TRIGGER IF EXISTS events_fixed; UPDATE events SET event = '{}' WHERE sequence = 1")
		must(t, f.keepsStart(t.Context()))
		ledgerSays("DROP TRIGGER IF EXISTS events_fixed; UPDATE events SET event = ? WHERE sequence = 1", first)
		last, err := w.store.last()
		must(t, err)
		if head, err := w.keptAt(); err != nil || head.form != "mine" || head.sequence != last || f.makesState() {
			t.Errorf("when %s, serve keeps %+v, %v, and the ledger has %d events", c.when, head, err, last)
		}
		must(t, f.Close())
		if f := w.readsLikeTheLedger("mine"); f.Book.Anew() {
			t.Errorf("when %s, a command does not go on from what serve kept", c.when)
		}
		if lines := w.remade(); len(lines) != 0 {
			t.Errorf("when %s, a command made the state again: %q", c.when, lines)
		}
	}
}
