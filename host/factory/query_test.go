package factory_test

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
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAStreamAnswersAnewWhenItsLastEventIsNoLongerInTheLedger(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	hosttest.Must(t, w.Book.Create("sto_mine", engine.Created{Repository: "child"}, hosttest.Ann))
	const parts = `"stories":{"give":["title"]},"events":{"order":["-id"],"most":1}`
	next, end := w.Streams(nil, parts)
	first := next("the answer")
	if first.Anew || !slices.Equal(first.Ids("stories"), []string{"sto_mine"}) {
		t.Fatalf("at first it says %+v", first)
	}
	mine, err := w.Store.Read(0)
	hosttest.Must(t, err)
	last := len(mine) - 1
	other := mine[last]
	other.Subject = "sto_theirs"
	theirs := ledger.Append(slices.Clone(mine[:last]), other)[last:]
	hosttest.Must(t, w.Store.TakeOver(uint64(len(mine)), uint64(last), theirs))
	anew := func(when string, l hosttest.ToldLine) {
		t.Helper()
		if !l.Anew || !l.Parts["stories"].Whole || !slices.Equal(l.Ids("stories"), []string{"sto_theirs"}) || l.Parts["events"].Rows[0]["item"] != "sto_theirs" {
			t.Errorf("%s it says %+v", when, l)
		}
	}
	taken := next("that the ledger was taken over")
	anew("while it runs", taken)
	hosttest.Must(t, w.Book.Restart())
	hosttest.Must(t, w.Book.Create("sto_next", engine.Created{Repository: "child"}, hosttest.Ann))
	if l := next("the next story"); l.Anew || !slices.Equal(l.Ids("stories"), []string{"sto_next"}) {
		t.Errorf("after it a new story is told as %+v", l)
	}
	end()
	late := w.Queries(first.Last, factory.Going{}, parts)
	if len(late) != 1 || !late[0].Anew || !slices.Equal(late[0].Ids("stories"), []string{"sto_theirs", "sto_next"}) {
		t.Errorf("who goes on from an event that is gone gets %+v", late)
	}
	if on := w.Queries(taken.Last, factory.Going{}, parts); len(on) != 1 || on[0].Anew || !slices.Equal(on[0].Ids("stories"), []string{"sto_next"}) {
		t.Errorf("who goes on from one that is there gets %+v", on)
	}
}

func TestAStreamSaysWhichMachineStoppedServingAlsoAfterARestart(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	serve := func(nut, attic bool) {
		t.Helper()
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{
				{ID: 1, Machine: "desk", This: true, Serves: true}, {ID: 2, Machine: "nut", Serves: nut}, {ID: 3, Machine: "attic", Serves: attic}}}
		}))
	}
	const parts = `"machines":{"where":{"serves":false},"give":["name"]}`
	serve(true, true)
	next, end := w.Streams(nil, parts)
	if l := next("the answer"); len(l.Parts["machines"].Rows) != 0 {
		t.Fatalf("all serve, and it says %+v", l)
	}
	serve(false, true)
	stopped := next("that a machine stopped serving")
	if l := stopped; !slices.Equal(l.Ids("machines"), []string{"2"}) || l.Parts["machines"].Whole {
		t.Errorf("when the nut stops it says %+v", l)
	}
	end()
	if l := w.Queries(stopped.Last, factory.Going{}, parts); len(l) != 1 || l[0].Parts != nil {
		t.Errorf("when nothing has changed meanwhile it says %+v", l)
	}
	serve(true, false)
	next, end = w.Streams(stopped.Last, parts)
	if l := next("what changed meanwhile"); !slices.Equal(l.Ids("machines"), []string{"3"}) || !l.Parts["machines"].Whole {
		t.Errorf("of another machine that stopped meanwhile it says %+v", l)
	}
	serve(true, true)
	if l := next("that all serve again"); fmt.Sprint(l.Parts["machines"].Gone) != "[3]" {
		t.Errorf("when all serve again it says %+v", l)
	}
	end()
}

func TestAQuestionSaysOnceThatTheStateWasMadeAgain(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	asks := func(after json.RawMessage, follow bool) (last json.RawMessage) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), testutil.Patience)
		defer cancel()
		hosttest.Must(t, factory.Query(ctx, w.Root, &factory.Opener{Command: "query", Form: "mine"}, hosttest.Asked(t, after, `"stories":{}`), factory.Going{Follow: follow}, func(text []byte) error {
			var l hosttest.ToldLine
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
		if lines := w.Remade(); len(lines) != 0 {
			t.Errorf("%s the log gets %q", when, lines)
		}
	}
	inTheWay := w.Runtime(factory.StateFile)
	hosttest.Write(t, filepath.Join(inTheWay, "in the way"), "x")
	asks(nil, false)
	w.SaysOnceWhy("a folder is in the way", "query", "state.db cannot be opened or read: ")
	hosttest.Must(t, os.RemoveAll(inTheWay))
	first := asks(nil, false)
	w.SaysOnceWhy("nothing is kept", "query", "there is no state.db")
	asks(nil, false)
	silent("with a good state")
	before, err := w.Store.Last()
	hosttest.Must(t, err)
	hosttest.Must(t, w.Book.Create("sto_next", engine.Created{Repository: "child"}, hosttest.Ann))
	hosttest.Must(t, os.Remove(inTheWay))
	f, err := host.Read(w.Root, &factory.Opener{Form: "mine"})
	hosttest.Must(t, errors.Join(err, f.Close()))
	asks(first, true)
	silent("for a question that follows")
	asks(first, false)
	w.SaysOnceWhy("the question goes on from an older entry", "query",
		fmt.Sprintf("state.db does not fit the ledger: it is of entry %d, and the ledger is read only to entry %d", before+1, before))
}

func TestAQuestionThatNeedsNoStateIsAnsweredAlikeWhateverBecameOfTheKeptState(t *testing.T) {
	testutil.Beside(t)
	w := newKept(t)
	hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
		return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{{ID: 1, Machine: "desk", This: true, Serves: true}, {ID: 2, Machine: "nut"}}}
	}))
	w.Sets("nut", "machine_tags=a,b")
	hosttest.Must(t, w.Book.Note(factory.OpNotTaken, "sto_open", work.NotTaken{Item: "sto_open", Host: "host 2", Event: "y", Reason: "too late"}, factory.Satelle))
	kept := func() (all [2]string) {
		for i, end := range []string{"", "-wal"} {
			data, err := os.ReadFile(w.Runtime(factory.StateFile + end))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			all[i] = fmt.Sprint(err == nil, string(data))
		}
		return all
	}
	last := func(l hosttest.ToldLine) (m query.Mark) {
		t.Helper()
		hosttest.Must(t, json.Unmarshal(l.Last, &m))
		if m.At.IsZero() || m.Event == 0 || m.Hash == "" {
			t.Errorf("the last is %+v", m)
		}
		m.At = time.Time{}
		return m
	}
	const give = `"give":["at","actor","actor_kind","did","item","step","reason","evidence"]`
	for _, c := range append(w.Damages(), hosttest.Damage{When: "it can be used", Does: func() {}}) {
		c.Does()
		before := kept()
		end, err := w.Store.Last()
		hosttest.Must(t, err)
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
			got := w.Queries(nil, factory.Going{}, q.parts)
			if kept() != before {
				t.Fatalf("when %s, %s changes what is kept", c.When, q.parts)
			}
			if len(got) != 1 || len(got[0].Parts["events"].Rows) != q.rows || !got[0].Parts["events"].Whole || last(got[0]).Event != end {
				t.Fatalf("when %s, %s gets %+v", c.When, q.parts, got)
			}
			if c.When != "it can be used" {
				continue
			}
			want := w.Queries(nil, factory.Going{}, q.parts+`,"stories":{}`)[0]
			delete(want.Parts, "stories")
			if !reflect.DeepEqual(got[0].Parts, want.Parts) || last(got[0]) != last(want) {
				t.Errorf("%s gets\n%+v\nand with the state\n%+v", q.parts, got[0], want)
			}
			before = kept()
		}
		tagged := w.Queries(nil, factory.Going{}, `"machines":{"where":{"tags":"b"},"give":["name"]}`)[0]
		if rows := fmt.Sprint(tagged.Parts["machines"].Rows); !strings.Contains(rows, "nut") || strings.Contains(rows, "desk") {
			t.Errorf("when %s, the machines with the tag that was set are %s", c.When, rows)
		}
		damaged := w.Queries(nil, factory.Going{}, fmt.Sprintf(`"machines":{},"events":{"where":{"id":{"min":2}},%s}`, give))[0]
		usable := w.Queries(nil, factory.Going{}, fmt.Sprintf(`"machines":{},"stories":{},"events":{"where":{"id":{"min":2}},%s}`, give))[0]
		delete(usable.Parts, "stories")
		if !reflect.DeepEqual(damaged.Parts, usable.Parts) || last(damaged) != last(usable) {
			t.Errorf("when %s, it gets\n%+v\nand with the state\n%+v", c.When, damaged, usable)
		}
	}
}

func TestTheEventsOfAnAnswerAreWrittenWhileTheyAreReadAndABreakLeavesNoWholeAnswer(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewGated(t)
	was, err := w.Store.Read(0)
	hosttest.Must(t, err)
	const rows = 12
	all := slices.Clone(was)
	for i := range rows + 1 {
		all = ledger.Append(all, ledger.Event{At: fmt.Sprintf("2026-12-26T01:02:%02dZ", (i+5)%rows), Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: factory.OpChecked, Evidence: fmt.Sprintf(`{"Reason":%q}`, strings.Repeat("x", 20<<10))})
	}
	hosttest.Must(t, w.Store.Append(all[len(was):]))
	first := len(was) + 1
	last := first + rows - 1
	breaks := func(sequence int) (mends func()) {
		t.Helper()
		changes := func(text string, args ...any) {
			_, err := w.Store.DB.Exec("DROP TRIGGER IF EXISTS events_fixed")
			hosttest.Must(t, err)
			_, err = w.Store.DB.Exec(text, args...)
			hosttest.Must(t, err)
		}
		changes("UPDATE events SET event = json_set(event, '$.At', 7) WHERE sequence = ?", sequence)
		return func() {
			text, err := json.Marshal(all[sequence-1])
			hosttest.Must(t, err)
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
		question := hosttest.Asked(t, nil, fmt.Sprintf(`"events":{"where":{"id":{"min":%d,"max":%d}},"give":["at","evidence"],"order":[%q]}`, first, last, c.order))
		err := factory.Query(t.Context(), w.Root, &factory.Opener{Form: "mine"}, question, factory.Going{}, func(text []byte) error {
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
