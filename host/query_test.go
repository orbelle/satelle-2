package host

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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
	must(w.t, Query(w.t.Context(), w.Root, "mine", asked(w.t, after, parts), goes, func(text []byte) error {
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
		ended <- Query(ctx, w.Root, "mine", asked(w.t, after, parts), Going{Follow: true}, func(text []byte) error {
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

func TestAStreamSaysWhichMachineStoppedServingAlsoAfterARestart(t *testing.T) {
	t.Parallel()
	w := newGated(t)
	serve := func(nuc, attic bool) {
		t.Helper()
		must(t, w.setJoined(func(*joined) *joined {
			return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: []cloud.Host{
				{ID: 1, Machine: "desk", This: true, Serves: true}, {ID: 2, Machine: "nuc", Serves: nuc}, {ID: 3, Machine: "attic", Serves: attic}}}
		}))
	}
	const parts = `"machines":{"where":{"serves":false},"give":["name"]},"issues":{"give":["trouble","machines"]}`
	serve(true, true)
	next, end := w.streams(nil, parts)
	if l := next("the answer"); len(l.Parts["machines"].Rows)+len(l.Parts["issues"].Rows) != 0 {
		t.Fatalf("all serve, and it says %+v", l)
	}
	serve(false, true)
	stopped := next("that a machine stopped serving")
	if l := stopped; !slices.Equal(l.ids("machines"), []string{"2"}) || !slices.Equal(l.ids("issues"), []string{"issue-away-2"}) || l.Parts["machines"].Whole {
		t.Errorf("when the nuc stops it says %+v", l)
	}
	end()
	if l := w.queries(stopped.Last, Going{}, parts); len(l) != 1 || l[0].Parts != nil {
		t.Errorf("when nothing has changed meanwhile it says %+v", l)
	}
	serve(true, false)
	next, end = w.streams(stopped.Last, parts)
	if l := next("what changed meanwhile"); !slices.Equal(l.ids("machines"), []string{"3"}) || !slices.Equal(l.ids("issues"), []string{"issue-away-3"}) || !l.Parts["machines"].Whole {
		t.Errorf("of another machine that stopped meanwhile it says %+v", l)
	}
	serve(true, true)
	if l := next("that all serve again"); fmt.Sprint(l.Parts["machines"].Gone, l.Parts["issues"].Gone) != "[3] [issue-away-3]" {
		t.Errorf("when all serve again it says %+v", l)
	}
	end()
}
