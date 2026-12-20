package hub

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

// growHistoryHub is a hub of items items whose ledger holds events events,
// most of them on finished items, in the operations a factory's history
// carries.
func growHistoryHub(t *testing.T, items, events int) *grownHub {
	t.Helper()
	x := historytest.Build(t, testutil.TempDir(t))
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	done, _ := json.Marshal(s.Items[x.Done])
	var ids []string
	for i := 0; len(s.Items) < items; i++ {
		id := fmt.Sprintf("sto_%08x", 0x40000000+i)
		var it factory.Item
		_ = json.Unmarshal(done, &it)
		it.ID, it.Fields = id, map[string]string{"title": "finished " + id}
		it.Source, it.SourceDigest = "stories/"+id+".md", fmt.Sprintf("sha256:%064x", 0x40000000+i)
		s.Items[id] = &it
		ids = append(ids, id)
	}
	ops := []struct{ op, ev string }{
		{"story.note", "{}"}, {factory.OpSelected, `{"chosen":"claude"}`}, {"claim", "{}"}, {"push", "{}"},
		{"train.step", `{"step":"merged"}`}, {"gate.result", `{"gate":"unit","pass":true}`},
	}
	for i := 0; len(s.Events) < events; i++ {
		last := s.Events[len(s.Events)-1]
		o := ops[i%len(ops)]
		e := factory.Event{Sequence: last.Sequence + 1, Prev: last.Hash, At: last.At, Actor: "bob", ActorKind: last.ActorKind,
			Operation: o.op, Subject: ids[i%len(ids)], Evidence: o.ev}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
	}
	s.Sequence = uint64(len(s.Events))
	store := &memLedger{}
	if err := store.Commit(factory.Head{}, s.Events, factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	dir := testutil.TempDir(t)
	_ = os.WriteFile(filepath.Join(dir, "lock"), nil, 0o600)
	f := &factory.Factory{Dir: dir, Store: factory.NewCachedLedger(store)}
	g := &grownHub{x: x, store: store, f: f, h: NewHandler(f), items: items}
	if g.token, err = AddToken(f, "bob", "bob"); err != nil {
		t.Fatal(err)
	}
	return g
}

// headRound is one new head as a hub serves it: a command commits, a
// follower reads the changes and a driver's reach reads the active fold.
func (g *grownHub) headRound(t *testing.T, round int) {
	n := g.head(t)
	if _, err := g.f.TagStory("bob", g.x.Active, []string{fmt.Sprintf("round-%d", round)}, nil); err != nil {
		t.Fatal(err)
	}
	g.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n, FoldChanges))
	g.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n, FoldActive))
}

func TestAC2EachHeadScansOnlyTheEventsItAppended(t *testing.T) {
	g := growHistoryHub(t, 200, 5_000)
	g.headRound(t, 0)
	v := factory.View(g.f)
	first := v.HistoryScanned()
	if first < 5_000 {
		t.Fatalf("AC2: the first head scanned %d events of %d", first, g.head(t))
	}
	for round := 1; round <= 5; round++ {
		before, at := v.HistoryScanned(), g.head(t)
		g.headRound(t, round)
		appended := g.head(t) - at
		if got := v.HistoryScanned() - before; got != appended {
			t.Fatalf("AC2: a head that appended %d events scanned %d", appended, got)
		}
	}
	w := g.watchOf()
	if n := w.activeEncodes.Load(); n != 6 {
		t.Fatalf("AC2: the active fold was encoded %d times for 6 heads", n)
	}
	g.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", g.head(t)-1, FoldActive))
	if n := w.activeEncodes.Load(); n != 6 {
		t.Fatalf("AC2: a second read of the same head encoded the active fold again (%d)", n)
	}
}

func (g *grownHub) watchOf() *headWatch { return watchOf(g.f, nil, 0) }
