package host

import (
	"context"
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
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type toldLine struct {
	Anew  bool
	Last  json.RawMessage
	Parts map[string]struct {
		Whole bool
		Rows  []map[string]any
		Gone  []any
	}
}

func (l toldLine) ids(part string) (ids []string) {
	for _, r := range l.Parts[part].Rows {
		ids = append(ids, fmt.Sprint(r["id"]))
	}
	return ids
}

func asked(t *testing.T, after json.RawMessage, parts string) *query.Question {
	t.Helper()
	text := `{"version":1,"parts":{` + parts + `}`
	if after != nil {
		text += `,"after":` + string(after)
	}
	q, err := query.Read([]byte(text + "}"))
	must(t, err)
	return q
}

func (w *trial) queries(after json.RawMessage, goes Going, parts string) (lines []toldLine) {
	w.t.Helper()
	must(w.t, Query(w.t.Context(), w.Root, &Opener{Form: "mine"}, asked(w.t, after, parts), goes, func(text []byte) error {
		var l toldLine
		err := json.Unmarshal(text, &l)
		lines = append(lines, l)
		return err
	}))
	return lines
}

func (w *trial) streams(after json.RawMessage, parts string) (next func(what string) toldLine, end func()) {
	w.t.Helper()
	ctx, cancel := context.WithCancel(w.t.Context())
	lines, ended := make(chan toldLine, 100), make(chan error, 1)
	go func() {
		ended <- Query(ctx, w.Root, &Opener{Form: "mine"}, asked(w.t, after, parts), Going{Follow: true}, func(text []byte) error {
			var l toldLine
			err := json.Unmarshal(text, &l)
			lines <- l
			return err
		})
	}()
	end = func() {
		cancel()
		if err, first := <-ended; first && err != nil {
			w.t.Errorf("the stream ends with %v", err)
		}
	}
	return func(what string) (l toldLine) {
		w.t.Helper()
		select {
		case l = <-lines:
		case err := <-ended:
			w.t.Fatalf("the stream ended before %s: %v", what, err)
		case <-time.After(testutil.Patience):
			w.t.Fatalf("no line says %s", what)
		}
		return l
	}, end
}

func TestAStreamAnswersAnewWhenItsLastEventIsNoLongerInTheLedger(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	must(t, w.Book.Create("sto_mine", engine.Created{Repository: "child"}, ann))
	const parts = `"stories":{"give":["title"]},"events":{"order":["-id"],"most":1}`
	next, end := w.streams(nil, parts)
	first := next("the answer")
	if first.Anew || !slices.Equal(first.ids("stories"), []string{"sto_mine"}) {
		t.Fatalf("at first it says %+v", first)
	}
	mine, err := w.store.Read(0)
	must(t, err)
	last := len(mine) - 1
	other := mine[last]
	other.Subject = "sto_theirs"
	theirs := ledger.Append(slices.Clone(mine[:last]), other)[last:]
	must(t, w.store.TakeOver(uint64(len(mine)), uint64(last), theirs))
	anew := func(when string, l toldLine) {
		t.Helper()
		if !l.Anew || !l.Parts["stories"].Whole || !slices.Equal(l.ids("stories"), []string{"sto_theirs"}) || l.Parts["events"].Rows[0]["item"] != "sto_theirs" {
			t.Errorf("%s it says %+v", when, l)
		}
	}
	taken := next("that the ledger was taken over")
	anew("while it runs", taken)
	must(t, w.Book.Restart())
	must(t, w.Book.Create("sto_next", engine.Created{Repository: "child"}, ann))
	if l := next("the next story"); l.Anew || !slices.Equal(l.ids("stories"), []string{"sto_next"}) {
		t.Errorf("after it a new story is told as %+v", l)
	}
	end()
	late := w.queries(first.Last, Going{}, parts)
	if len(late) != 1 || !late[0].Anew || !slices.Equal(late[0].ids("stories"), []string{"sto_theirs", "sto_next"}) {
		t.Errorf("who goes on from an event that is gone gets %+v", late)
	}
	if on := w.queries(taken.Last, Going{}, parts); len(on) != 1 || on[0].Anew || !slices.Equal(on[0].ids("stories"), []string{"sto_next"}) {
		t.Errorf("who goes on from one that is there gets %+v", on)
	}
}

func TestAQuestionThatGoesOnOverSeveralPartsGivesEachChangeOnceAndFindsABreakBetweenThem(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	must(t, w.Book.Create("sto_mine", engine.Created{Repository: "child"}, ann))
	const parts, most = `"events":{"give":["did"]}`, 3 * partOfMany
	first := w.queries(nil, Going{}, parts)[0]
	before, err := w.store.last()
	must(t, err)
	w.long(most, "sto_mine")
	last, err := w.store.last()
	must(t, err)
	var want, got []string
	for n := before + 1; n <= last; n++ {
		want = append(want, fmt.Sprint(n))
	}
	for _, l := range w.queries(first.Last, Going{}, parts) {
		if l.Anew {
			t.Errorf("it answers anew: %+v", l)
		}
		got = append(got, l.ids("events")...)
	}
	if !slices.Equal(got, want) {
		t.Errorf("it gives the events %v, and %v came", got, want)
	}
	told := 0
	err = Query(t.Context(), w.Root, &Opener{Form: "mine"}, asked(t, first.Last, parts), Going{}, func([]byte) error {
		if told++; told == 1 {
			s, err := openStore(w.runtime("ledger.db"), "rw")
			must(t, err)
			defer s.Close()
			_, err = s.db.Exec("DROP TRIGGER events_fixed; UPDATE events SET event = replace(event, 'tag-', 'gat-') WHERE sequence = ?", int64(last))
			must(t, err)
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("event %d does not follow event %d: the chain is broken", last, last-1)) {
		t.Errorf("after an event of a later part was changed, the question ends with %v", err)
	}
	if told == 0 || told >= len(want) {
		t.Errorf("it gives %d lines before it finds that, of %d", told, len(want))
	}
}

func TestAStreamSaysWhichMachineStoppedServingAlsoAfterARestart(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	serve := func(nut, attic bool) {
		t.Helper()
		must(t, w.setJoined(func(*joined) *joined {
			return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{
				{ID: 1, Machine: "desk", This: true, Serves: true}, {ID: 2, Machine: "nut", Serves: nut}, {ID: 3, Machine: "attic", Serves: attic}}}
		}))
	}
	const parts = `"machines":{"where":{"serves":false},"give":["name"]}`
	serve(true, true)
	next, end := w.streams(nil, parts)
	if l := next("the answer"); len(l.Parts["machines"].Rows) != 0 {
		t.Fatalf("all serve, and it says %+v", l)
	}
	serve(false, true)
	stopped := next("that a machine stopped serving")
	if l := stopped; !slices.Equal(l.ids("machines"), []string{"2"}) || l.Parts["machines"].Whole {
		t.Errorf("when the nut stops it says %+v", l)
	}
	end()
	if l := w.queries(stopped.Last, Going{}, parts); len(l) != 1 || l[0].Parts != nil {
		t.Errorf("when nothing has changed meanwhile it says %+v", l)
	}
	serve(true, false)
	next, end = w.streams(stopped.Last, parts)
	if l := next("what changed meanwhile"); !slices.Equal(l.ids("machines"), []string{"3"}) || !l.Parts["machines"].Whole {
		t.Errorf("of another machine that stopped meanwhile it says %+v", l)
	}
	serve(true, true)
	if l := next("that all serve again"); fmt.Sprint(l.Parts["machines"].Gone) != "[3]" {
		t.Errorf("when all serve again it says %+v", l)
	}
	end()
}

func TestAQuestionSaysOnceThatTheStateWasMadeAgain(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	asks := func(after json.RawMessage, follow bool) (last json.RawMessage) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), testutil.Patience)
		defer cancel()
		must(t, Query(ctx, w.Root, &Opener{Command: "query", Form: "mine"}, asked(t, after, `"stories":{}`), Going{Follow: follow}, func(text []byte) error {
			var l toldLine
			err := json.Unmarshal(text, &l)
			last = l.Last
			cancel()
			return err
		}))
		if last == nil {
			t.Fatal("the question has no answer")
		}
		return last
	}
	silent := func(when string) {
		t.Helper()
		if lines := w.remade(); len(lines) != 0 {
			t.Errorf("%s the log gets %q", when, lines)
		}
	}
	inTheWay := w.runtime(stateFile)
	write(t, filepath.Join(inTheWay, "in the way"), "x")
	asks(nil, false)
	w.saysOnceWhy("a folder is in the way", "query", "state.db cannot be opened or read: ")
	must(t, os.RemoveAll(inTheWay))
	first := asks(nil, false)
	w.saysOnceWhy("nothing is kept", "query", "there is no state.db")
	asks(nil, false)
	silent("with a good state")
	before, err := w.store.last()
	must(t, err)
	must(t, w.Book.Create("sto_next", engine.Created{Repository: "child"}, ann))
	must(t, os.Remove(inTheWay))
	f, err := Read(w.Root, &Opener{Form: "mine"})
	must(t, errors.Join(err, f.Close()))
	asks(first, true)
	silent("for a question that follows")
	asks(first, false)
	w.saysOnceWhy("the question goes on from an older entry", "query",
		fmt.Sprintf("state.db does not fit the ledger: it is of entry %d, and the ledger is read only to entry %d", before+1, before))
}

func TestAQuestionThatNeedsNoStateIsAnsweredAlikeWhateverBecameOfTheKeptState(t *testing.T) {
	t.Parallel()
	w := newKept(t)
	must(t, w.setJoined(func(*joined) *joined {
		return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: "desk", This: true, Serves: true}, {ID: 2, Machine: "nut"}}}
	}))
	w.sets("nut", "machine_tags=a,b")
	must(t, w.Book.Note(OpNotTaken, "sto_open", notTaken{Item: "sto_open", Host: "host 2", Event: "y", Reason: "too late"}, satelle))
	kept := func() (all [2]string) {
		for i, end := range []string{"", "-wal"} {
			data, err := os.ReadFile(w.runtime(stateFile + end))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			all[i] = fmt.Sprint(err == nil, string(data))
		}
		return all
	}
	last := func(l toldLine) (m query.Mark) {
		t.Helper()
		must(t, json.Unmarshal(l.Last, &m))
		if m.At.IsZero() || m.Event == 0 || m.Hash == "" {
			t.Errorf("the last is %+v", m)
		}
		m.At = time.Time{}
		return m
	}
	const give = `"give":["at","actor","actor_kind","did","item","step","reason","evidence"]`
	for _, c := range append(w.damages(), damage{when: "it can be used", does: func() {}}) {
		c.does()
		before := kept()
		end, err := w.store.last()
		must(t, err)
		for _, q := range []struct {
			parts string
			rows  int
		}{
			{fmt.Sprintf(`"events":{"where":{"id":{"min":%d}},%s}`, end-2, give), 3},
			{fmt.Sprintf(`"events":{"where":{"id":{"min":%d}},%s}`, end+1, give), 0},
			{`"events":{"where":{"id":{"min":2}},"order":["-id"],"most":2,` + give + `}`, 2},
			{`"events":{"where":{"id":{"min":2},"item":"sto_over","did":"created"},` + give + `}`, 1},
			{fmt.Sprintf(`"machines":{},"events":{"where":{"id":[2,%d]},%s}`, end, give), 2},
		} {
			got := w.queries(nil, Going{}, q.parts)
			if kept() != before {
				t.Fatalf("when %s, %s changes what is kept", c.when, q.parts)
			}
			if len(got) != 1 || len(got[0].Parts["events"].Rows) != q.rows || !got[0].Parts["events"].Whole || last(got[0]).Event != end {
				t.Fatalf("when %s, %s gets %+v", c.when, q.parts, got)
			}
			if c.when != "it can be used" {
				continue
			}
			want := w.queries(nil, Going{}, q.parts+`,"stories":{}`)[0]
			delete(want.Parts, "stories")
			if !reflect.DeepEqual(got[0].Parts, want.Parts) || last(got[0]) != last(want) {
				t.Errorf("%s gets\n%+v\nand with the state\n%+v", q.parts, got[0], want)
			}
			before = kept()
		}
		tagged := w.queries(nil, Going{}, `"machines":{"where":{"tags":"b"},"give":["name"]}`)[0]
		if rows := fmt.Sprint(tagged.Parts["machines"].Rows); !strings.Contains(rows, "nut") || strings.Contains(rows, "desk") {
			t.Errorf("when %s, the machines with the tag that was set are %s", c.when, rows)
		}
		damaged := w.queries(nil, Going{}, fmt.Sprintf(`"machines":{},"events":{"where":{"id":{"min":2}},%s}`, give))[0]
		usable := w.queries(nil, Going{}, fmt.Sprintf(`"machines":{},"stories":{},"events":{"where":{"id":{"min":2}},%s}`, give))[0]
		delete(usable.Parts, "stories")
		if !reflect.DeepEqual(damaged.Parts, usable.Parts) || last(damaged) != last(usable) {
			t.Errorf("when %s, it gets\n%+v\nand with the state\n%+v", c.when, damaged, usable)
		}
	}
}

func TestTheEventsOfAnAnswerAreWrittenWhileTheyAreReadAndABreakLeavesNoWholeAnswer(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	was, err := w.store.Read(0)
	must(t, err)
	const rows = 12
	all := slices.Clone(was)
	for i := range rows + 1 {
		all = ledger.Append(all, ledger.Event{At: fmt.Sprintf("2026-12-26T01:02:%02dZ", (i+5)%rows), Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: OpChecked, Evidence: fmt.Sprintf(`{"Reason":%q}`, strings.Repeat("x", 20<<10))})
	}
	must(t, w.store.Append(all[len(was):]))
	first := len(was) + 1
	last := first + rows - 1
	breaks := func(sequence int) (mends func()) {
		t.Helper()
		changes := func(text string, args ...any) {
			_, err := w.store.db.Exec("DROP TRIGGER IF EXISTS events_fixed")
			must(t, err)
			_, err = w.store.db.Exec(text, args...)
			must(t, err)
		}
		changes("UPDATE events SET event = json_set(event, '$.At', 7) WHERE sequence = ?", sequence)
		return func() {
			text, err := json.Marshal(all[sequence-1])
			must(t, err)
			changes("UPDATE events SET event = ? WHERE sequence = ?", string(text), sequence)
		}
	}
	for _, c := range []struct {
		order          string
		starts, breaks int
		later          bool
	}{{"id", first, last, false}, {"-id", last, first, false}, {"at", first + 7, first + 6, true}} {
		mends := func() {}
		if !c.later {
			mends = breaks(c.breaks)
		}
		var told strings.Builder
		question := asked(t, nil, fmt.Sprintf(`"events":{"where":{"id":{"min":%d,"max":%d}},"give":["at","evidence"],"order":[%q]}`, first, last, c.order))
		err := Query(t.Context(), w.Root, &Opener{Form: "mine"}, question, Going{}, func(text []byte) error {
			if told.Len() == 0 && c.later {
				mends = breaks(c.breaks)
			}
			told.Write(text)
			return nil
		})
		mends()
		if err == nil {
			t.Errorf("in the order of %s an event that cannot be read is no error", c.order)
		}
		if !strings.Contains(told.String(), fmt.Sprintf(`"rows":[{"id":%d,`, c.starts)) || strings.Contains(told.String(), fmt.Sprintf(`{"id":%d,`, c.breaks)) {
			t.Errorf("in the order of %s, before the last event is read, it has told %d bytes: %.200s", c.order, told.Len(), told.String())
		}
		if json.Valid([]byte(told.String())) {
			t.Errorf("in the order of %s an answer that broke off is whole JSON", c.order)
		}
	}
}
